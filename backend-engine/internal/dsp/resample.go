package dsp

import "fmt"

// Decimate keeps every factor-th sample, returning a new slice.
//
// This is *only* the resampling step. It performs no filtering, and calling it
// on unfiltered audio is the single most common way to get this algorithm wrong
// — see Downsample.
func Decimate(samples []float64, factor int) ([]float64, error) {
	if factor < 1 {
		return nil, fmt.Errorf("dsp: decimation factor must be at least 1, got %d", factor)
	}
	if factor == 1 {
		out := make([]float64, len(samples))
		copy(out, samples)
		return out, nil
	}

	out := make([]float64, 0, (len(samples)+factor-1)/factor)
	for i := 0; i < len(samples); i += factor {
		out = append(out, samples[i])
	}
	return out, nil
}

// Downsample low-passes and then decimates, in that order.
//
// **The order is not negotiable.** Decimating first folds everything above the
// new Nyquist frequency back down into the band that matters, and the resulting
// spectrogram looks entirely plausible while being wrong — a 8 kHz tone
// reappears as a strong peak at 3 kHz that was never in the recording. Peak
// picking then happily fingerprints the artefact. This is the most common bug in
// from-scratch implementations of this algorithm, and it is invisible without a
// test that looks for it specifically.
//
// The filter is applied at the *original* rate, before any samples are dropped.
//
// A caveat worth stating plainly: with order 1 this leaves real aliasing behind.
// A single pole passes 0.45 of an 8 kHz tone for a 5 kHz cutoff at 44.1 kHz, so
// a loud tone above Nyquist still folds down at appreciable amplitude. Order 1
// matches the reference implementation; raising it is measurably better (see
// TestDownsampleResidualAliasing for the numbers) and is left for the Phase 9
// sweep rather than diverging from the reference now.
func Downsample(samples []float64, factor int, cutoffHz, sampleRate float64, order int) ([]float64, error) {
	if factor == 1 {
		return Decimate(samples, 1)
	}

	// Copy first: filtering is in place and the caller's audio is not ours.
	filtered := make([]float64, len(samples))
	copy(filtered, samples)

	if err := LowPassCascade(filtered, cutoffHz, sampleRate, order); err != nil {
		return nil, err
	}
	return Decimate(filtered, factor)
}
