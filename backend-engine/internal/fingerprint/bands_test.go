package fingerprint

import (
	"testing"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// TestDefaultBandsMatchReference pins the band table against the reference
// implementation. These edges decide which frequencies compete with which, so
// changing one invalidates every fingerprint in the index — this test exists to
// make that a deliberate act.
func TestDefaultBandsMatchReference(t *testing.T) {
	want := []Band{{0, 10}, {10, 20}, {20, 40}, {40, 80}, {80, 160}, {160, 512}}

	got := DefaultBands()
	if len(got) != len(want) {
		t.Fatalf("got %d bands, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("band %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestDefaultBandsAreACopy(t *testing.T) {
	first := DefaultBands()
	first[0] = Band{99, 100}

	if second := DefaultBands(); second[0] != (Band{0, 10}) {
		t.Error("DefaultBands returned a slice aliasing package state")
	}
}

// TestBandsAreContiguous checks the bands tile the spectrum without gaps or
// overlaps. A gap means bins that can never produce a peak; an overlap means one
// bin competing with itself across two bands.
func TestBandsAreContiguous(t *testing.T) {
	cfg := config.DefaultDSP()
	bands, err := BandsFor(cfg)
	if err != nil {
		t.Fatalf("BandsFor: %v", err)
	}

	if bands[0].Lo != 0 {
		t.Errorf("first band starts at %d, want 0", bands[0].Lo)
	}
	for i := 1; i < len(bands); i++ {
		if bands[i].Lo != bands[i-1].Hi {
			t.Errorf("gap or overlap between band %d (ends %d) and %d (starts %d)",
				i-1, bands[i-1].Hi, i, bands[i].Lo)
		}
	}
}

func TestBandsAreLogarithmic(t *testing.T) {
	bands := DefaultBands()
	for i := 1; i < len(bands); i++ {
		if bands[i].Width() < bands[i-1].Width() {
			t.Errorf("band %d (%d bins) is narrower than band %d (%d bins); "+
				"log bands must widen with frequency",
				i, bands[i].Width(), i-1, bands[i-1].Width())
		}
	}
}

// TestBandsForScalesWithWindow is what keeps a Phase 9 window sweep from either
// indexing out of range or silently ignoring half the spectrum.
func TestBandsForScalesWithWindow(t *testing.T) {
	for _, window := range []int{256, 512, 1024, 2048, 4096} {
		t.Run(windowName(window), func(t *testing.T) {
			cfg := config.DefaultDSP()
			cfg.WindowSize = window
			if cfg.HopSize > window {
				cfg.HopSize = window / 2
			}

			bands, err := BandsFor(cfg)
			if err != nil {
				t.Fatalf("BandsFor: %v", err)
			}
			if len(bands) == 0 {
				t.Fatal("no bands")
			}

			bins := cfg.Bins()
			for i, b := range bands {
				if b.Lo < 0 || b.Hi > bins {
					t.Errorf("band %d = %v exceeds the %d available bins", i, b, bins)
				}
				if b.Width() <= 0 {
					t.Errorf("band %d = %v is empty", i, b)
				}
			}

			// The top band should reach the usable limit, or the highest
			// frequencies can never produce a peak.
			top := bands[len(bands)-1]
			if top.Hi < bins/2 {
				t.Errorf("top band ends at %d of %d bins — most of the spectrum is unreachable",
					top.Hi, bins)
			}
			t.Logf("window %d: %v", window, bands)
		})
	}
}

// TestBandsForCoversSameFrequencies is the point of scaling: a band should span
// the same Hz range whatever the resolution.
func TestBandsForCoversSameFrequencies(t *testing.T) {
	base := config.DefaultDSP()
	baseBands, err := BandsFor(base)
	if err != nil {
		t.Fatalf("BandsFor: %v", err)
	}

	wide := config.DefaultDSP()
	wide.WindowSize = 2048
	wide.HopSize = 1024
	wideBands, err := BandsFor(wide)
	if err != nil {
		t.Fatalf("BandsFor: %v", err)
	}

	if len(baseBands) != len(wideBands) {
		t.Fatalf("band counts differ: %d vs %d", len(baseBands), len(wideBands))
	}
	for i := range baseBands {
		baseHz := float64(baseBands[i].Hi) * base.BinWidth()
		wideHz := float64(wideBands[i].Hi) * wide.BinWidth()
		if diff := baseHz - wideHz; diff > 20 || diff < -20 {
			t.Errorf("band %d ends at %.0f Hz with a 1024 window but %.0f Hz with 2048",
				i, baseHz, wideHz)
		}
	}
}

func TestBandsForRejectsInvalidConfig(t *testing.T) {
	cfg := config.DefaultDSP()
	cfg.WindowSize = 1000 // not a power of two

	if _, err := BandsFor(cfg); err == nil {
		t.Error("BandsFor: want an error for an invalid config")
	}
}

func TestBandWidth(t *testing.T) {
	if got := (Band{10, 40}).Width(); got != 30 {
		t.Errorf("Width = %d, want 30", got)
	}
}

func windowName(n int) string {
	switch n {
	case 256:
		return "w256"
	case 512:
		return "w512"
	case 1024:
		return "w1024"
	case 2048:
		return "w2048"
	default:
		return "w4096"
	}
}
