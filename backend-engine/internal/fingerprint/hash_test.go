package fingerprint

import (
	"errors"
	"math"
	"math/rand"
	"testing"
)

func TestPackUnpackRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		anchor := r.Intn(MaxAddressableBin + 1)
		target := r.Intn(MaxAddressableBin + 1)
		delta := r.Intn(MaxDeltaMs + 1)

		addr, err := PackAddress(anchor, target, delta)
		if err != nil {
			t.Fatalf("PackAddress(%d,%d,%d): %v", anchor, target, delta, err)
		}
		got := UnpackAddress(addr)
		if got.AnchorBin != anchor || got.TargetBin != target || got.DeltaMs != delta {
			t.Fatalf("round trip %#08x: got %+v, want {%d %d %d}",
				addr, got, anchor, target, delta)
		}
	}
}

// The three fields must not bleed into one another. Maxing each in turn and
// checking the other two stay zero is the direct test; maxing all three and
// checking the address is exactly 2^32-1 proves the layout leaves no gap.
func TestAddressFieldsDoNotBleed(t *testing.T) {
	cases := []struct {
		name                  string
		anchor, target, delta int
		want                  uint32
	}{
		{"all zero", 0, 0, 0, 0x00000000},
		{"anchor max", MaxAddressableBin, 0, 0, 0xFF800000},
		{"target max", 0, MaxAddressableBin, 0, 0x007FC000},
		{"delta max", 0, 0, MaxDeltaMs, 0x00003FFF},
		{"all max", MaxAddressableBin, MaxAddressableBin, MaxDeltaMs, 0xFFFFFFFF},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			addr, err := PackAddress(c.anchor, c.target, c.delta)
			if err != nil {
				t.Fatalf("PackAddress: %v", err)
			}
			if addr != c.want {
				t.Fatalf("got %#08x, want %#08x", addr, c.want)
			}
			got := UnpackAddress(addr)
			if got.AnchorBin != c.anchor || got.TargetBin != c.target || got.DeltaMs != c.delta {
				t.Fatalf("unpack %+v, want {%d %d %d}", got, c.anchor, c.target, c.delta)
			}
		})
	}

	// The fields tile 32 bits exactly. If this ever fails, the layout has grown
	// a gap or an overlap and every stored address is now unreadable.
	if FreqBits+FreqBits+DeltaBits != 32 {
		t.Fatalf("address layout is %d bits, not 32", FreqBits+FreqBits+DeltaBits)
	}
}

// Out-of-range input must be refused. Masking it would produce a valid-looking
// address for a pair that does not exist, which is a phantom match with no
// evidence trail.
func TestPackAddressRefusesOutOfRange(t *testing.T) {
	cases := []struct {
		name                  string
		anchor, target, delta int
		want                  error
	}{
		{"anchor over", MaxAddressableBin + 1, 0, 0, ErrBinRange},
		{"target over", 0, MaxAddressableBin + 1, 0, ErrBinRange},
		{"anchor negative", -1, 0, 0, ErrBinRange},
		{"target negative", 0, -1, 0, ErrBinRange},
		{"delta over", 0, 0, MaxDeltaMs + 1, ErrDeltaRange},
		{"delta far over", 0, 0, 1 << 20, ErrDeltaRange},
		{"delta negative", 0, 0, -1, ErrPeakOrder},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			addr, err := PackAddress(c.anchor, c.target, c.delta)
			if !errors.Is(err, c.want) {
				t.Fatalf("got err %v, want %v", err, c.want)
			}
			if addr != 0 {
				t.Fatalf("got address %#08x on error; a rejected pair must not "+
					"produce an address at all", addr)
			}
		})
	}
}

// The specific failure this guards: 16384 ms masked to 14 bits is 0, so a pair
// 16.384 s apart would hash identically to one 0 ms apart.
func TestDeltaOverflowIsNotTruncated(t *testing.T) {
	zero, err := PackAddress(5, 7, 0)
	if err != nil {
		t.Fatalf("PackAddress: %v", err)
	}
	if _, err := PackAddress(5, 7, MaxDeltaMs+1); !errors.Is(err, ErrDeltaRange) {
		t.Fatalf("got %v, want ErrDeltaRange", err)
	}
	// And via the peak path, which is how it actually arrives.
	anchor := Peak{Time: 0, Freq: 5}
	target := Peak{Time: float64(MaxDeltaMs+1) / 1000, Freq: 7}
	got, err := AddressFor(anchor, target)
	if !errors.Is(err, ErrDeltaRange) {
		t.Fatalf("AddressFor: got %v, want ErrDeltaRange", err)
	}
	if got == zero {
		t.Fatal("a 16384 ms gap produced the same address as a 0 ms gap")
	}
}

// The boundary sits on the *unrounded* gap: 16383.0 ms is the last value
// accepted, and anything above it is refused whether or not it would have rounded
// back into range.
//
// That costs the top half-millisecond of a 16-second field, which no
// configuration can reach — real gaps are ~200 ms. What it buys is that no
// rounding can ever produce 16384, so the "would this wrap to zero" question has
// one answer instead of depending on where the value came from.
func TestDeltaBoundary(t *testing.T) {
	cases := []struct {
		seconds float64
		ok      bool
	}{
		{16.382, true},
		{16.383, true},
		{16.3834, false}, // rounds to 16383, still refused — the check is unrounded
		{16.3836, false}, // would round to 16384 — must never be wrapped
		{16.384, false},
	}
	for _, c := range cases {
		anchor := Peak{Time: 0, Freq: 1}
		target := Peak{Time: c.seconds, Freq: 2}
		ms, err := DeltaMs(anchor, target)
		switch {
		case c.ok && err != nil:
			t.Fatalf("%.4fs: got %v, want acceptance", c.seconds, err)
		case c.ok && ms > MaxDeltaMs:
			t.Fatalf("%.4fs: accepted as %d ms, past the %d ceiling", c.seconds, ms, MaxDeltaMs)
		case !c.ok && err == nil:
			t.Fatalf("%.4fs: accepted as %d ms, want rejection", c.seconds, ms)
		}
	}
}

// A target before its anchor cannot happen for peaks in emission order, so it
// means the caller reordered them. It must be an error and not a huge unsigned
// delta: the reference's uint32(negative float) conversion is undefined in Go and
// whatever it yields is a valid-looking address.
func TestNegativeDeltaIsRefused(t *testing.T) {
	anchor := Peak{Time: 2.0, Freq: 10}
	target := Peak{Time: 1.0, Freq: 20}
	if _, err := AddressFor(anchor, target); !errors.Is(err, ErrPeakOrder) {
		t.Fatalf("got %v, want ErrPeakOrder", err)
	}
}

func TestNonFiniteInputIsRefused(t *testing.T) {
	good := Peak{Time: 0, Freq: 10}
	cases := []struct {
		name           string
		anchor, target Peak
	}{
		{"NaN freq", Peak{Time: 0, Freq: math.NaN()}, good},
		{"Inf freq", Peak{Time: 0, Freq: math.Inf(1)}, good},
		{"NaN time", good, Peak{Time: math.NaN(), Freq: 10}},
		{"Inf time", good, Peak{Time: math.Inf(1), Freq: 10}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := AddressFor(c.anchor, c.target); err == nil {
				t.Fatal("accepted a non-finite peak")
			}
		})
	}
}

// A pair's address must depend on the gap and the two bins, and on nothing else.
func TestAddressIsTranslationInvariant(t *testing.T) {
	base := []float64{0, 0.5, 17.25, 180, 3600}
	var want uint32
	for i, shift := range base {
		anchor := Peak{Time: shift, Freq: 42}
		target := Peak{Time: shift + 0.2, Freq: 137}
		got, err := AddressFor(anchor, target)
		if err != nil {
			t.Fatalf("shift %.2f: %v", shift, err)
		}
		if i == 0 {
			want = got
			continue
		}
		if got != want {
			t.Fatalf("shift %.2fs changed the address: %#08x, want %#08x", shift, got, want)
		}
	}
}

func TestDifferentDeltaGivesDifferentAddress(t *testing.T) {
	anchor := Peak{Time: 1, Freq: 42}
	seen := map[uint32]float64{}
	for _, gap := range []float64{0, 0.05, 0.1, 0.2, 0.5, 1.0} {
		addr, err := AddressFor(anchor, Peak{Time: 1 + gap, Freq: 137})
		if err != nil {
			t.Fatalf("gap %.2f: %v", gap, err)
		}
		if prev, ok := seen[addr]; ok {
			t.Fatalf("gaps %.2fs and %.2fs share address %#08x", prev, gap, addr)
		}
		seen[addr] = gap
	}
}

// Rounding rather than truncating the millisecond gap.
//
// A gap of k frames must always give the same millisecond count, or the query and
// the reference disagree about the same musical interval and the hash is
// worthless. (j·d − i·d) is not exactly (j−i)·d in floating point, so a gap whose
// true value is an integer can compute either side of it. Truncation turns that
// into two different integers for the same interval; rounding does not.
func TestDeltaIsStableAcrossThePiece(t *testing.T) {
	// Frame durations chosen to include ones that land on exact millisecond
	// values, where truncation is most fragile.
	configs := []struct{ rate, hop int }{
		{11025, 512}, // the default: 46.4399… ms
		{8000, 512},  // 64.0 ms exactly
		{16000, 256}, // 16.0 ms exactly
		{22050, 441}, // 20.0 ms exactly
		{44100, 1024},
	}

	for _, c := range configs {
		frame := float64(c.hop) / float64(c.rate)

		for _, gap := range []int{1, 2, 3, 5, 8, 13} {
			var wantRound int
			truncSeen := map[int]int{}

			// Walk the whole reachable timeline: the point is that the answer must
			// not depend on *where* in the track the pair sits.
			for i := 0; i < 20000; i++ {
				anchor := Peak{Time: float64(i) * frame, Freq: 1}
				target := Peak{Time: float64(i+gap) * frame, Freq: 2}

				ms, err := DeltaMs(anchor, target)
				if err != nil {
					t.Fatalf("%d Hz hop %d, frame %d gap %d: %v", c.rate, c.hop, i, gap, err)
				}
				if i == 0 {
					wantRound = ms
				} else if ms != wantRound {
					t.Fatalf("%d Hz hop %d gap %d: frame %d gave %d ms, frame 0 gave %d ms — "+
						"the same interval is hashing two ways", c.rate, c.hop, gap, i, ms, wantRound)
				}

				trunc := int((target.Time - anchor.Time) * 1000)
				truncSeen[trunc]++
			}

			if len(truncSeen) > 1 {
				t.Logf("%5d Hz hop %4d gap %2d: rounding gives %d ms everywhere; "+
					"truncation would give %v", c.rate, c.hop, gap, wantRound, truncSeen)
			}
		}
	}
}

func FuzzAddressRoundTrip(f *testing.F) {
	f.Add(uint32(0))
	f.Add(uint32(0xFFFFFFFF))
	f.Add(uint32(0x0A1C0032))

	f.Fuzz(func(t *testing.T, addr uint32) {
		parts := UnpackAddress(addr)
		if parts.AnchorBin < 0 || parts.AnchorBin > MaxAddressableBin {
			t.Fatalf("unpacked anchor bin %d out of range", parts.AnchorBin)
		}
		if parts.TargetBin < 0 || parts.TargetBin > MaxAddressableBin {
			t.Fatalf("unpacked target bin %d out of range", parts.TargetBin)
		}
		if parts.DeltaMs < 0 || parts.DeltaMs > MaxDeltaMs {
			t.Fatalf("unpacked delta %d out of range", parts.DeltaMs)
		}
		back, err := PackAddress(parts.AnchorBin, parts.TargetBin, parts.DeltaMs)
		if err != nil {
			t.Fatalf("repacking an unpacked address failed: %v", err)
		}
		if back != addr {
			t.Fatalf("round trip %#08x → %+v → %#08x", addr, parts, back)
		}
	})
}
