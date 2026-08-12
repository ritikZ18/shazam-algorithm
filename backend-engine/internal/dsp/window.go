package dsp

import (
	"fmt"
	"math"
)

// WindowKind selects a window function.
//
// Framing without a window makes each frame's edges a discontinuity, and the FFT
// reads a discontinuity as broadband energy. That leakage smears every real peak
// across its neighbours, which is fatal here: peak picking in Phase 3 depends on
// peaks being sharp enough to localise to a single bin.
type WindowKind string

const (
	// WindowHann is the default. Its sidelobes roll off fast enough to keep
	// peaks sharp, at the cost of a mainlobe two bins wide.
	WindowHann WindowKind = "hann"
	// WindowHamming has a marginally lower first sidelobe but a higher floor
	// further out.
	WindowHamming WindowKind = "hamming"
	// WindowBlackman trades a wider mainlobe for a much lower sidelobe floor.
	// Worth trying in the Phase 9 sweep against noisy recordings.
	WindowBlackman WindowKind = "blackman"
)

// NewWindow builds a window vector of the given size.
//
// Built once and reused across every frame — recomputing cosines per frame would
// cost more than the FFT it feeds.
//
// These are the symmetric forms, dividing by size-1. The periodic forms (divide
// by size) are marginally better for spectral analysis of continuous signals, but
// the symmetric form is what the reference implementation uses and matching it
// keeps fingerprints comparable.
func NewWindow(kind WindowKind, size int) ([]float64, error) {
	if size <= 0 {
		return nil, fmt.Errorf("dsp: window size must be positive, got %d", size)
	}
	w := make([]float64, size)
	if size == 1 {
		// Every formula below divides by size-1.
		w[0] = 1
		return w, nil
	}

	denom := float64(size - 1)
	for n := range w {
		x := 2 * math.Pi * float64(n) / denom
		switch kind {
		case WindowHann:
			w[n] = 0.5 * (1 - math.Cos(x))
		case WindowHamming:
			w[n] = 0.54 - 0.46*math.Cos(x)
		case WindowBlackman:
			w[n] = 0.42 - 0.5*math.Cos(x) + 0.08*math.Cos(2*x)
		default:
			return nil, fmt.Errorf("dsp: unknown window %q", kind)
		}
	}
	return w, nil
}

// ApplyWindow multiplies src by the window into dst, which may alias src.
func ApplyWindow(dst, src, window []float64) error {
	if len(src) != len(window) {
		return fmt.Errorf("dsp: %d samples against a %d-point window", len(src), len(window))
	}
	if len(dst) < len(src) {
		return fmt.Errorf("dsp: destination holds %d, need %d", len(dst), len(src))
	}
	for i, v := range src {
		dst[i] = v * window[i]
	}
	return nil
}
