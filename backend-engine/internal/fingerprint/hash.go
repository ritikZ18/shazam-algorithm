package fingerprint

import (
	"errors"
	"fmt"
	"math"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// The address is the key of the entire index: 32 bits describing a pair of peaks
// by shape alone.
//
//	 31            23 22            14 13              0
//	┌────────────────┬────────────────┬─────────────────┐
//	│ anchor bin   9 │ target bin   9 │ Δtime ms     14 │
//	└────────────────┴────────────────┴─────────────────┘
//
// What is deliberately absent is *where in the track* the pair occurred. Two
// peaks 200 ms apart at bins 40 and 90 produce the same address at 0:03 as at
// 3:47, so a clip recorded from anywhere in a song hashes to keys the full track
// already produced. If absolute time were in the address instead, a hash made at
// 1:23 could only ever match a query that also began at exactly 1:23 — which is
// to say, never.
//
// The position still has to be recorded, and it goes in the value
// (models.Couple), where Phase 6 subtracts it from the query's own anchor time
// to recover the offset. Translation invariance in the key, position in the
// payload: that is the whole algorithm in one sentence.
const (
	// FreqBits is the width of each frequency field.
	//
	// The band table tops out at bin 511, which is exactly 9 bits with nothing
	// discarded — the reason Peak.Freq holds a bin index rather than Hz. The
	// reference stores Hz and packs uint32(freq/10), requantising a 10.77 Hz bin
	// by 10 and thereby making some adjacent bins collide while skipping others.
	FreqBits = 9

	// DeltaBits is the width of the time-gap field.
	//
	// 14 bits caps the anchor→target gap at 16.383 s. At ~24 peaks/sec and a
	// fan-out of 5, real gaps run about 200 ms, so this is headroom rather than a
	// constraint — but see ErrDeltaRange for why it is enforced anyway.
	DeltaBits = 14

	// MaxAddressableBin is the highest bin index the address can carry.
	MaxAddressableBin = 1<<FreqBits - 1 // 511

	// MaxDeltaMs is the longest anchor→target gap the address can carry.
	MaxDeltaMs = 1<<DeltaBits - 1 // 16383

	anchorShift = FreqBits + DeltaBits // 23
	targetShift = DeltaBits            // 14

	freqMask  = 1<<FreqBits - 1
	deltaMask = 1<<DeltaBits - 1
)

var (
	// ErrBinRange means a peak's frequency will not fit in a 9-bit field. This is
	// a configuration fault, not bad data: a window larger than 1024 samples puts
	// legitimate bins beyond bin 511 and needs a wider address format.
	ErrBinRange = errors.New("fingerprint: bin index does not fit the address")

	// ErrDeltaRange means the gap exceeds the 14-bit ceiling.
	//
	// Callers skip the pair. What they must never do is mask it: a truncated Δ
	// produces a wrong-but-perfectly-valid address, which surfaces later as a
	// phantom match against an unrelated song with no trace of where it came
	// from. A pair we decline to hash costs one hash; a pair we hash wrongly
	// costs an afternoon.
	ErrDeltaRange = errors.New("fingerprint: time delta does not fit the address")

	// ErrPeakOrder means the target precedes its anchor, which cannot happen for
	// a constellation in emission order and so indicates the caller reordered or
	// merged peak slices.
	//
	// Fatal rather than skipped, and specifically not folded into ErrDeltaRange:
	// the reference computes uint32((target.Time - anchor.Time) * 1000), and a
	// negative float converted to uint32 in Go is not defined to do anything in
	// particular. Whatever it does produce is a valid-looking address.
	ErrPeakOrder = errors.New("fingerprint: target peak precedes its anchor")
)

// Address is an unpacked address, for debugging and for the Phase 9 collision
// analysis. Nothing in the hot path uses it.
type Address struct {
	AnchorBin int
	TargetBin int
	DeltaMs   int
}

// PackAddress builds an address from already-validated integer fields.
//
// Every field is range-checked and none is masked. Masking is what turns an
// out-of-range value into a plausible one, and the point of this function is to
// make that impossible.
func PackAddress(anchorBin, targetBin, deltaMs int) (uint32, error) {
	if anchorBin < 0 || anchorBin > MaxAddressableBin {
		return 0, fmt.Errorf("%w: anchor bin %d outside [0,%d]", ErrBinRange, anchorBin, MaxAddressableBin)
	}
	if targetBin < 0 || targetBin > MaxAddressableBin {
		return 0, fmt.Errorf("%w: target bin %d outside [0,%d]", ErrBinRange, targetBin, MaxAddressableBin)
	}
	if deltaMs < 0 {
		return 0, fmt.Errorf("%w: %d ms", ErrPeakOrder, deltaMs)
	}
	if deltaMs > MaxDeltaMs {
		return 0, fmt.Errorf("%w: %d ms exceeds %d", ErrDeltaRange, deltaMs, MaxDeltaMs)
	}
	return uint32(anchorBin)<<anchorShift |
		uint32(targetBin)<<targetShift |
		uint32(deltaMs), nil
}

// UnpackAddress reverses PackAddress. It cannot fail: every 32-bit value is a
// well-formed address.
func UnpackAddress(addr uint32) Address {
	return Address{
		AnchorBin: int(addr >> anchorShift),
		TargetBin: int(addr >> targetShift & freqMask),
		DeltaMs:   int(addr & deltaMask),
	}
}

// AddressFor packs a peak pair.
func AddressFor(anchor, target Peak) (uint32, error) {
	anchorBin, err := peakBin(anchor)
	if err != nil {
		return 0, fmt.Errorf("anchor: %w", err)
	}
	targetBin, err := peakBin(target)
	if err != nil {
		return 0, fmt.Errorf("target: %w", err)
	}
	deltaMs, err := DeltaMs(anchor, target)
	if err != nil {
		return 0, err
	}
	return PackAddress(anchorBin, targetBin, deltaMs)
}

// DeltaMs is the anchor→target gap in whole milliseconds.
//
// Rounded, not truncated, and that is not cosmetic. Peak times are frame index
// times frame duration, so a gap of k frames should always give the same
// millisecond count — the hash is worthless otherwise, because the query and the
// reference would disagree about the same musical interval. But (j·d − i·d) is
// not exactly (j−i)·d in binary floating point, so a gap whose true value lands
// on an integer can compute as either 63.999… or 64.000… depending on where in
// the track it occurred. Truncation turns that into 63 or 64 — the same interval
// hashing two different ways, at random, within one song.
//
// Rounding absorbs the error. It is only unsafe when the true value sits exactly
// on x.5, which requires the frame duration in milliseconds to be a half-integer
// multiple — not the case for any configuration that reaches the 14-bit ceiling.
func DeltaMs(anchor, target Peak) (int, error) {
	delta := (target.Time - anchor.Time) * 1000
	switch {
	case math.IsNaN(delta):
		return 0, fmt.Errorf("%w: not a number", ErrDeltaRange)
	case delta < 0:
		return 0, fmt.Errorf("%w: %.1f ms", ErrPeakOrder, delta)
	case delta > MaxDeltaMs:
		// Also catches +Inf. Note the comparison is against the unrounded value,
		// so nothing that could round up to 16384 gets through.
		return 0, fmt.Errorf("%w: %.0f ms exceeds %d", ErrDeltaRange, delta, MaxDeltaMs)
	}
	return int(math.Round(delta)), nil
}

// peakBin rounds a peak's frequency to an integer bin index.
//
// Peak.Freq is a float so Phase 9 can interpolate to sub-bin precision; the
// address has no room for the fraction, so it is resolved here. The NaN and
// infinity guard is not paranoia — converting either to int in Go is
// implementation-defined, and the result would be a silently wrong address.
func peakBin(p Peak) (int, error) {
	if math.IsNaN(p.Freq) || math.IsInf(p.Freq, 0) {
		return 0, fmt.Errorf("%w: %v", ErrBinRange, p.Freq)
	}
	if p.Freq < math.MinInt32 || p.Freq > math.MaxInt32 {
		return 0, fmt.Errorf("%w: %v", ErrBinRange, p.Freq)
	}
	return int(math.Round(p.Freq)), nil
}

// Hz converts the two bin fields back to frequencies.
func (a Address) Hz(cfg config.DSP) (anchor, target float64) {
	w := cfg.BinWidth()
	return float64(a.AnchorBin) * w, float64(a.TargetBin) * w
}

func (a Address) String() string {
	return fmt.Sprintf("bin %d→%d, Δ%dms", a.AnchorBin, a.TargetBin, a.DeltaMs)
}
