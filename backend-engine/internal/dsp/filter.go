package dsp

import (
	"fmt"
	"math"
)

// LowPass applies a first-order IIR low-pass in place.
//
//	rc    = 1 / (2*pi*fc)
//	dt    = 1 / fs
//	alpha = dt / (rc + dt)
//	y[n]  = y[n-1] + alpha * (x[n] - y[n-1])
//
// This is the filter the reference implementation uses, and it is kept for
// fingerprint compatibility — but be clear about what it does and does not buy
// you. A single pole rolls off at roughly 6 dB/octave: with a 5 kHz cutoff at a
// 44.1 kHz rate, a tone at 8 kHz still comes through at 0.45 of its amplitude
// (-6.9 dB, measured). As an anti-aliasing filter ahead of 4:1 decimation that
// is weak; see LowPassCascade and the note on Downsample.
func LowPass(samples []float64, cutoffHz, sampleRate float64) error {
	if cutoffHz <= 0 {
		return fmt.Errorf("dsp: cutoff must be positive, got %v", cutoffHz)
	}
	if sampleRate <= 0 {
		return fmt.Errorf("dsp: sample rate must be positive, got %v", sampleRate)
	}
	if len(samples) == 0 {
		return nil
	}

	rc := 1 / (2 * math.Pi * cutoffHz)
	dt := 1 / sampleRate
	alpha := dt / (rc + dt)

	prev := samples[0]
	for i := 1; i < len(samples); i++ {
		prev += alpha * (samples[i] - prev)
		samples[i] = prev
	}
	return nil
}

// LowPassCascade applies the first-order section `order` times, giving roughly
// 6*order dB/octave.
//
// Cascading identical single-pole sections is not a Butterworth — the combined
// -3 dB point moves down as sections are added — but it is a strictly better
// anti-aliasing filter than one pole, costs one extra pass per section, and
// needs no new machinery. Order is a candidate for the Phase 9 sweep.
func LowPassCascade(samples []float64, cutoffHz, sampleRate float64, order int) error {
	if order < 1 {
		return fmt.Errorf("dsp: filter order must be at least 1, got %d", order)
	}
	for i := 0; i < order; i++ {
		if err := LowPass(samples, cutoffHz, sampleRate); err != nil {
			return err
		}
	}
	return nil
}

// AttenuationAt reports the magnitude response of a single first-order section
// at freqHz, as a linear factor in (0, 1].
//
// This is the response of the *discrete* filter, not the analog prototype. The
// familiar textbook form
//
//	1 / sqrt(1 + (f/fc)^2)
//
// describes the RC circuit the difference equation is derived from, and the two
// diverge as the frequency approaches Nyquist: at 8 kHz with a 5 kHz cutoff and
// a 44.1 kHz rate the analog form predicts 0.530 while the filter actually
// delivers 0.450. Using the analog formula as a test oracle produces failures
// that look like filter bugs and are not.
//
// For y[n] = y[n-1] + a*(x[n] - y[n-1]), the transfer function is
//
//	H(z) = a / (1 - (1-a)z^-1)
//
// evaluated on the unit circle at w = 2*pi*f/fs.
func AttenuationAt(freqHz, cutoffHz, sampleRate float64) float64 {
	if cutoffHz <= 0 || sampleRate <= 0 {
		return 0
	}
	rc := 1 / (2 * math.Pi * cutoffHz)
	dt := 1 / sampleRate
	alpha := dt / (rc + dt)

	w := 2 * math.Pi * freqHz / sampleRate
	pole := 1 - alpha
	return alpha / math.Hypot(1-pole*math.Cos(w), pole*math.Sin(w))
}
