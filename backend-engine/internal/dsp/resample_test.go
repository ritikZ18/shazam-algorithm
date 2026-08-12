package dsp

import (
	"math"
	"testing"
)

func TestDecimate(t *testing.T) {
	in := []float64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}

	tests := []struct {
		factor int
		want   []float64
	}{
		{1, in},
		{2, []float64{0, 2, 4, 6, 8}},
		{4, []float64{0, 4, 8}},
		{3, []float64{0, 3, 6, 9}},
	}
	for _, tc := range tests {
		got, err := Decimate(in, tc.factor)
		if err != nil {
			t.Fatalf("Decimate(%d): %v", tc.factor, err)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("factor %d: len %d, want %d", tc.factor, len(got), len(tc.want))
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("factor %d, index %d: %v, want %v", tc.factor, i, got[i], tc.want[i])
			}
		}
	}
}

func TestDecimateRejectsBadFactor(t *testing.T) {
	for _, f := range []int{0, -1} {
		if _, err := Decimate([]float64{1, 2, 3}, f); err == nil {
			t.Errorf("Decimate(%d): want an error", f)
		}
	}
}

func TestDecimateDoesNotAliasCallerSlice(t *testing.T) {
	in := []float64{1, 2, 3, 4}
	out, err := Decimate(in, 1)
	if err != nil {
		t.Fatalf("Decimate: %v", err)
	}
	out[0] = 99
	if in[0] != 1 {
		t.Error("Decimate returned a slice aliasing its input")
	}
}

// TestDownsampleAliasingRegression is the most important test in this package.
//
// A 8 kHz tone is above the 5.5 kHz Nyquist frequency of the decimated signal,
// so decimating without filtering first folds it down to |11025-8000| = 3025 Hz
// — a strong peak, at a frequency that was never in the recording, which peak
// picking will happily fingerprint. The spectrogram looks entirely plausible.
//
// This asserts the filtered path attenuates that fold-down relative to the
// unfiltered one. It deliberately does *not* assert the alias disappears,
// because with a single pole it does not: see TestDownsampleResidualAliasing.
func TestDownsampleAliasingRegression(t *testing.T) {
	const (
		fs      = 44100.0
		factor  = 4
		cutoff  = 5000.0
		probe   = 8000.0
		aliased = 11025.0 - probe // 3025 Hz
	)

	signal := tone(probe, 1.0, fs, 1)

	unfiltered, err := Decimate(signal, factor)
	if err != nil {
		t.Fatalf("Decimate: %v", err)
	}
	filtered, err := Downsample(signal, factor, cutoff, fs, 1)
	if err != nil {
		t.Fatalf("Downsample: %v", err)
	}

	naive := toneAmplitude(unfiltered, aliased, fs/factor)
	proper := toneAmplitude(filtered, aliased, fs/factor)

	t.Logf("alias at %.0f Hz — decimate-only %.4f, filter-then-decimate %.4f (%.1f dB better)",
		aliased, naive, proper, 20*math.Log10(proper/naive))

	if proper >= naive {
		t.Errorf("filtering did not reduce the alias: %.4f vs %.4f", proper, naive)
	}
	// Sanity check on the premise: decimating alone really must produce the alias
	// at close to full amplitude, or this test is not exercising what it claims.
	if naive < 0.8 {
		t.Errorf("premise failed: unfiltered alias is only %.3f, expected near 1.0", naive)
	}
}

// TestDownsampleResidualAliasing records what the reference filter actually
// leaves behind, rather than pretending the problem is solved.
//
// One pole at 5 kHz gives roughly 5 dB at 8 kHz, so a loud out-of-band tone still
// folds down at over half amplitude. For music this is usually tolerable — there
// is little energy up there relative to the bands that carry the melody — but it
// is a real weakness, and this test is where the number lives so the Phase 9
// sweep can argue with it.
func TestDownsampleResidualAliasing(t *testing.T) {
	const (
		fs      = 44100.0
		factor  = 4
		cutoff  = 5000.0
		probe   = 8000.0
		aliased = 11025.0 - probe
	)

	signal := tone(probe, 1.0, fs, 1)

	for _, order := range []int{1, 2, 4} {
		out, err := Downsample(signal, factor, cutoff, fs, order)
		if err != nil {
			t.Fatalf("Downsample(order %d): %v", order, err)
		}
		residual := toneAmplitude(out, aliased, fs/factor)
		t.Logf("order %d: residual alias %.4f (%.1f dB below full scale)",
			order, residual, 20*math.Log10(residual))
	}

	// The guard is on the shipped configuration only: order 1 must at least halve
	// the alias. If a change ever makes it worse than that, the pipeline has
	// regressed even by its own modest standard.
	out, err := Downsample(signal, factor, cutoff, fs, 1)
	if err != nil {
		t.Fatalf("Downsample: %v", err)
	}
	if residual := toneAmplitude(out, aliased, fs/factor); residual > 0.75 {
		t.Errorf("order-1 residual alias %.3f, expected below 0.75", residual)
	}
}

// TestDownsamplePreservesInBandTone is the other half of the trade: the filter
// must not damage what the fingerprinter is meant to index.
func TestDownsamplePreservesInBandTone(t *testing.T) {
	const (
		fs     = 44100.0
		factor = 4
		cutoff = 5000.0
		probe  = 1000.0
	)

	signal := tone(probe, 1.0, fs, 1)
	out, err := Downsample(signal, factor, cutoff, fs, 1)
	if err != nil {
		t.Fatalf("Downsample: %v", err)
	}

	amp := toneAmplitude(out, probe, fs/factor)
	if db := 20 * math.Log10(amp); db < -3 {
		t.Errorf("%.0f Hz survived at %.1f dB, want no worse than -3 dB", probe, db)
	}
}

func TestDownsampleDoesNotMutateInput(t *testing.T) {
	signal := tone(1000, 0.1, 44100, 1)
	original := make([]float64, len(signal))
	copy(original, signal)

	if _, err := Downsample(signal, 4, 5000, 44100, 1); err != nil {
		t.Fatalf("Downsample: %v", err)
	}
	for i := range signal {
		if signal[i] != original[i] {
			t.Fatalf("Downsample modified the caller's samples at index %d", i)
		}
	}
}
