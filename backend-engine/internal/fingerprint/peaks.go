package fingerprint

import (
	"fmt"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// Peak is one point of the constellation map.
type Peak struct {
	// Time is seconds from the start of the recording.
	Time float64

	// Freq is the FFT bin index, kept as a float so Phase 9 can refine it to
	// sub-bin precision by interpolating against its neighbours without changing
	// the type.
	//
	// Bins rather than Hz, deliberately. The reference stores Hz and then packs
	// hashes with uint32(freq/10) — but the bin width is 10.77 Hz, so dividing by
	// 10 is an arbitrary requantisation that makes some adjacent bins collide and
	// skips others. A bin index is already exactly 9 bits for a 1024-point window
	// (0–512), which is what the hash format wants, with nothing thrown away.
	Freq float64

	// Magnitude is the spectrogram value at the peak. Not needed to build a hash,
	// but it is what lets the overlay renderer show peak strength and lets Phase 9
	// control density by keeping the strongest N per frame.
	Magnitude float64
}

// FreqHz converts the bin index to Hz.
func (p Peak) FreqHz(cfg config.DSP) float64 { return p.Freq * cfg.BinWidth() }

// ExtractPeaks reduces a spectrogram to its constellation map.
//
// For each frame: take the strongest bin in each logarithmic band, average those
// band maxima, and keep the ones above that average.
//
// The threshold is the average of the current frame's own band maxima, which
// makes selection invariant to recording gain. An absolute threshold breaks the
// moment volume changes — a quiet passage yields nothing and a loud one yields
// every band — and the query here arrives from a phone microphone at an unknown
// distance, so gain invariance is not optional.
func ExtractPeaks(spec [][]float64, cfg config.DSP) ([]Peak, error) {
	if len(spec) == 0 {
		return nil, fmt.Errorf("fingerprint: cannot extract peaks from an empty spectrogram")
	}
	bands, err := BandsFor(cfg)
	if err != nil {
		return nil, err
	}

	// Frame time comes from the hop and the sample rate, not from dividing the
	// recording's duration by its frame count.
	//
	// This is not a stylistic difference. Frames cover (n-1)*hop + window samples,
	// which is longer than n*hop, so duration/frames overestimates the step — and
	// by a margin that depends on how long the recording is. A 10-second query
	// would get 0.6% longer frames than a 3-minute reference track, drifting the
	// two timelines apart by ~60 ms across the query. The offset histogram in
	// Phase 6 buckets at 100 ms, so that drift smears votes across neighbouring
	// buckets and flattens exactly the spike the score depends on.
	frameDuration := cfg.FrameDuration()

	type bandMax struct {
		magnitude float64
		bin       int
		found     bool
	}
	maxima := make([]bandMax, len(bands))

	var peaks []Peak
	for frameIdx, frame := range spec {
		for i, band := range bands {
			maxima[i] = bandMax{}
			hi := band.Hi
			if hi > len(frame) {
				hi = len(frame)
			}
			for bin := band.Lo; bin < hi; bin++ {
				if m := frame[bin]; !maxima[i].found || m > maxima[i].magnitude {
					maxima[i] = bandMax{magnitude: m, bin: bin, found: true}
				}
			}
		}

		var sum float64
		var counted int
		for _, m := range maxima {
			if m.found {
				sum += m.magnitude
				counted++
			}
		}
		if counted == 0 {
			continue
		}
		mean := sum / float64(counted)

		for _, m := range maxima {
			// Strictly greater, so a silent frame — where every band maximum is
			// zero and so is the mean — contributes nothing.
			if m.found && m.magnitude > mean {
				peaks = append(peaks, Peak{
					Time:      float64(frameIdx) * frameDuration,
					Freq:      float64(m.bin),
					Magnitude: m.magnitude,
				})
			}
		}
	}
	return peaks, nil
}

// Density reports peaks per second.
//
// This is the master tuning dial for the whole system: it multiplies through the
// fan-out into hashes per second, and from there into index size, query cost and
// accuracy. Below ~10/s a noisy query loses too many peaks and recall collapses;
// above ~60/s the index bloats and common hashes stop being selective.
func Density(peaks []Peak, seconds float64) float64 {
	if seconds <= 0 {
		return 0
	}
	return float64(len(peaks)) / seconds
}

// DurationOf returns the timestamp of the last peak, which is the span the
// constellation actually covers.
func DurationOf(peaks []Peak) float64 {
	if len(peaks) == 0 {
		return 0
	}
	// Peaks are emitted in frame order, so the last one is the latest.
	return peaks[len(peaks)-1].Time
}

// Summary is a one-line description for CLI output and test logs.
func Summary(peaks []Peak, seconds float64) string {
	return fmt.Sprintf("%d peaks over %.1fs — %.1f peaks/sec",
		len(peaks), seconds, Density(peaks, seconds))
}
