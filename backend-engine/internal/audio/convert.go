package audio

import (
	"fmt"
	"math"
)

// Sample conversion scales.
//
// Both directions use 2^(bits-1) rather than the asymmetric 2^(bits-1)-1 that some
// encoders use for the forward direction. The int range is asymmetric — [-32768,
// 32767] for 16-bit — so no single scale is exact both ways; dividing by 32768
// keeps the mapping a clean power of two, makes float→int→float a lossless
// round-trip for representable values, and costs only that full-scale positive is
// 32767/32768 rather than 1.0.
const (
	scale8  = 128
	scale16 = 32768
	scale24 = 8388608
	scale32 = 2147483648
)

// downmix collapses interleaved multi-channel samples to mono by averaging.
//
// Averaging rather than taking the left channel keeps content that is panned hard to
// one side, which matters for older stereo mixes where instruments sit fully in one
// channel. It does attenuate out-of-phase material, but that is rare in music and the
// alternative — mid/side extraction — buys nothing for peak detection.
func downmix(interleaved []float64, channels int) []float64 {
	if channels <= 1 {
		return interleaved
	}
	frames := len(interleaved) / channels
	mono := make([]float64, frames)
	for i := 0; i < frames; i++ {
		var sum float64
		base := i * channels
		for c := 0; c < channels; c++ {
			sum += interleaved[base+c]
		}
		mono[i] = sum / float64(channels)
	}
	return mono
}

// Slice returns the half-open interval [startSec, endSec) as a new AudioData.
//
// The returned samples alias the receiver's backing array; callers that mutate must
// copy first. Slicing is used to build query clips from full recordings in tests and
// in the evaluation harness, where copying whole tracks would dominate runtime.
func (a *AudioData) Slice(startSec, endSec float64) (*AudioData, error) {
	if startSec < 0 || endSec < startSec {
		return nil, fmt.Errorf("audio: invalid slice [%v, %v)", startSec, endSec)
	}
	start := int(startSec * float64(a.SampleRate))
	end := int(endSec * float64(a.SampleRate))
	if start > len(a.Samples) {
		start = len(a.Samples)
	}
	if end > len(a.Samples) {
		end = len(a.Samples)
	}
	return newAudioData(a.Samples[start:end], a.SampleRate, a.Channels), nil
}

// Peak returns the largest absolute sample value, or 0 for empty audio. It reports
// whether a recording is clipped or near-silent before it reaches the DSP chain.
func (a *AudioData) Peak() float64 {
	var peak float64
	for _, s := range a.Samples {
		if v := math.Abs(s); v > peak {
			peak = v
		}
	}
	return peak
}

// clampUnit constrains a sample to [-1, 1]. Float WAVs are not guaranteed to stay in
// range — plenty of encoders write values slightly past full scale — and the DSP
// chain assumes normalised input.
func clampUnit(v float64) float64 {
	switch {
	case v > 1:
		return 1
	case v < -1:
		return -1
	case math.IsNaN(v):
		// A NaN would propagate through the FFT and poison an entire spectrogram.
		return 0
	}
	return v
}
