package dsp

import (
	"math"
	"testing"
)

// TestWindowEndpoints pins the defining property of each window. Getting the
// denominator wrong (size instead of size-1) shifts every value slightly and is
// invisible in a spectrogram — this is the check that catches it.
func TestWindowEndpoints(t *testing.T) {
	const size = 1024

	tests := []struct {
		kind      WindowKind
		first     float64
		mid       float64
		tolerance float64
	}{
		{WindowHann, 0, 1, 1e-6},
		{WindowHamming, 0.08, 1, 1e-6},
		{WindowBlackman, 0, 1, 1e-6},
	}

	for _, tc := range tests {
		t.Run(string(tc.kind), func(t *testing.T) {
			w, err := NewWindow(tc.kind, size)
			if err != nil {
				t.Fatalf("NewWindow: %v", err)
			}
			if len(w) != size {
				t.Fatalf("len = %d, want %d", len(w), size)
			}
			if math.Abs(w[0]-tc.first) > tc.tolerance {
				t.Errorf("w[0] = %v, want %v", w[0], tc.first)
			}
			// Symmetric form: the last point equals the first.
			if math.Abs(w[size-1]-tc.first) > tc.tolerance {
				t.Errorf("w[last] = %v, want %v", w[size-1], tc.first)
			}
			if peak := w[size/2]; math.Abs(peak-tc.mid) > 0.01 {
				t.Errorf("centre = %v, want ~%v", peak, tc.mid)
			}
		})
	}
}

func TestWindowSymmetry(t *testing.T) {
	const size = 512
	for _, kind := range []WindowKind{WindowHann, WindowHamming, WindowBlackman} {
		w, err := NewWindow(kind, size)
		if err != nil {
			t.Fatalf("NewWindow(%s): %v", kind, err)
		}
		for i := 0; i < size/2; i++ {
			if math.Abs(w[i]-w[size-1-i]) > 1e-12 {
				t.Fatalf("%s is asymmetric at %d: %v vs %v", kind, i, w[i], w[size-1-i])
			}
		}
	}
}

func TestWindowInUnitRange(t *testing.T) {
	for _, kind := range []WindowKind{WindowHann, WindowHamming, WindowBlackman} {
		w, err := NewWindow(kind, 256)
		if err != nil {
			t.Fatalf("NewWindow(%s): %v", kind, err)
		}
		for i, v := range w {
			if v < -1e-12 || v > 1+1e-12 {
				t.Fatalf("%s[%d] = %v, outside [0, 1]", kind, i, v)
			}
		}
	}
}

// TestWindowHannKnownValues checks against the formula evaluated by hand, so a
// transcription error in the implementation cannot pass by matching itself.
func TestWindowHannKnownValues(t *testing.T) {
	const size = 8
	w, err := NewWindow(WindowHann, size)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	for n := 0; n < size; n++ {
		want := 0.5 * (1 - math.Cos(2*math.Pi*float64(n)/float64(size-1)))
		if math.Abs(w[n]-want) > 1e-12 {
			t.Errorf("w[%d] = %v, want %v", n, w[n], want)
		}
	}
}

func TestWindowRejectsBadInput(t *testing.T) {
	if _, err := NewWindow(WindowHann, 0); err == nil {
		t.Error("NewWindow(size 0): want an error")
	}
	if _, err := NewWindow(WindowHann, -5); err == nil {
		t.Error("NewWindow(negative): want an error")
	}
	if _, err := NewWindow("triangular", 256); err == nil {
		t.Error("NewWindow(unknown kind): want an error")
	}
}

// TestWindowSizeOne guards the size-1 special case: every formula divides by
// size-1, which would be a division by zero.
func TestWindowSizeOne(t *testing.T) {
	w, err := NewWindow(WindowHann, 1)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	if len(w) != 1 || w[0] != 1 {
		t.Errorf("size-1 window = %v, want [1]", w)
	}
}

func TestApplyWindow(t *testing.T) {
	src := []float64{1, 1, 1, 1}
	w := []float64{0, 0.5, 0.5, 0}
	dst := make([]float64, 4)

	if err := ApplyWindow(dst, src, w); err != nil {
		t.Fatalf("ApplyWindow: %v", err)
	}
	for i := range w {
		if dst[i] != w[i] {
			t.Errorf("dst[%d] = %v, want %v", i, dst[i], w[i])
		}
	}
}

func TestApplyWindowInPlace(t *testing.T) {
	buf := []float64{2, 2, 2, 2}
	w := []float64{0, 1, 1, 0}

	if err := ApplyWindow(buf, buf, w); err != nil {
		t.Fatalf("ApplyWindow: %v", err)
	}
	want := []float64{0, 2, 2, 0}
	for i := range want {
		if buf[i] != want[i] {
			t.Errorf("buf[%d] = %v, want %v", i, buf[i], want[i])
		}
	}
}

func TestApplyWindowMismatchedLengths(t *testing.T) {
	if err := ApplyWindow(make([]float64, 4), []float64{1, 2, 3}, []float64{1, 2}); err == nil {
		t.Error("want an error when the window and signal disagree")
	}
	if err := ApplyWindow(make([]float64, 2), []float64{1, 2, 3}, []float64{1, 2, 3}); err == nil {
		t.Error("want an error when the destination is too small")
	}
}

// TestWindowReducesLeakage is the reason windowing exists at all: an unwindowed
// frame of a tone that does not fall on a bin centre smears energy across the
// whole spectrum, and peak picking cannot localise it.
func TestWindowReducesLeakage(t *testing.T) {
	const (
		n  = 1024
		fs = 11025.0
	)
	// Deliberately between bins — bin width here is ~10.77 Hz.
	freq := 1000.0 + 0.5*fs/n

	raw := make([]complex128, n)
	for i := range raw {
		raw[i] = complex(math.Sin(2*math.Pi*freq*float64(i)/fs), 0)
	}

	w, err := NewWindow(WindowHann, n)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	windowed := make([]complex128, n)
	for i := range windowed {
		windowed[i] = complex(real(raw[i])*w[i], 0)
	}

	leakRaw := sidelobeEnergy(t, raw, freq, fs, n)
	leakWin := sidelobeEnergy(t, windowed, freq, fs, n)

	t.Logf("energy outside ±4 bins — rectangular %.4f, Hann %.4f", leakRaw, leakWin)
	if leakWin >= leakRaw {
		t.Errorf("Hann did not reduce leakage: %.4f vs %.4f", leakWin, leakRaw)
	}
}

// sidelobeEnergy is the fraction of total spectral energy sitting more than four
// bins away from the tone.
func sidelobeEnergy(t *testing.T, x []complex128, freq, fs float64, n int) float64 {
	t.Helper()
	X, err := FFT(x)
	if err != nil {
		t.Fatalf("FFT: %v", err)
	}

	centre := int(math.Round(freq * float64(n) / fs))
	var total, outside float64
	for k := 0; k <= n/2; k++ {
		e := real(X[k])*real(X[k]) + imag(X[k])*imag(X[k])
		total += e
		if k < centre-4 || k > centre+4 {
			outside += e
		}
	}
	if total == 0 {
		return 0
	}
	return outside / total
}
