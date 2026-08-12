package dsp

import (
	"fmt"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// antiAliasOrder is the number of cascaded first-order sections used ahead of
// decimation. One matches the reference implementation; see Downsample for what
// that costs.
const antiAliasOrder = 1

// Spectrogram turns a decoded recording into a magnitude spectrogram.
//
// The pipeline, in the only order that is correct:
//
//	low-pass at MaxFreq (at the original rate)
//	  -> decimate by DSPRatio
//	  -> frame into WindowSize blocks every HopSize samples
//	  -> apply the window
//	  -> FFT
//	  -> magnitude, keeping bins [0, WindowSize/2]
//
// The result is [frames][bins], where bins is WindowSize/2+1. Bins above
// WindowSize/2 are the conjugate mirror of those below it for real input, so
// they carry no information and are dropped.
//
// Frame f covers the audio starting at f*HopSize/SampleRate seconds, and bin b
// is centred on b*SampleRate/WindowSize Hz. Phase 3 needs both; they are derived
// from cfg rather than returned, so there is one definition of each.
func Spectrogram(a *audio.AudioData, cfg config.DSP) ([][]float64, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if a == nil || len(a.Samples) == 0 {
		return nil, fmt.Errorf("dsp: no samples to analyse")
	}

	// The decimation ratio is only meaningful against the rate the audio was
	// decoded at. Silently accepting a mismatch would produce a spectrogram whose
	// frequency axis is wrong by exactly the ratio of the two rates — which looks
	// completely normal and matches nothing.
	if want := cfg.DecodeSampleRate(); a.SampleRate != want {
		return nil, fmt.Errorf(
			"dsp: audio is %d Hz but the DSP settings expect %d Hz (%d Hz x %d)",
			a.SampleRate, want, cfg.SampleRate, cfg.DSPRatio)
	}

	working, err := Downsample(
		a.Samples, cfg.DSPRatio, cfg.MaxFreq, float64(a.SampleRate), antiAliasOrder)
	if err != nil {
		return nil, err
	}

	return spectrogramOf(working, cfg)
}

// spectrogramOf runs the STFT over already-decimated samples at cfg.SampleRate.
func spectrogramOf(samples []float64, cfg config.DSP) ([][]float64, error) {
	plan, err := PlanFor(cfg.WindowSize)
	if err != nil {
		return nil, err
	}
	window, err := NewWindow(WindowHann, cfg.WindowSize)
	if err != nil {
		return nil, err
	}

	frames := FrameCount(len(samples), cfg)
	if frames == 0 {
		return nil, fmt.Errorf(
			"dsp: %d samples is too short to analyse at window %d",
			len(samples), cfg.WindowSize)
	}

	bins := cfg.Bins()
	out := make([][]float64, frames)

	// One scratch buffer for the whole run rather than one per frame. At ~21.5
	// frames per second of audio this is the allocation that would otherwise
	// dominate the profile.
	scratch := make([]complex128, cfg.WindowSize)

	for f := 0; f < frames; f++ {
		start := f * cfg.HopSize

		for i := 0; i < cfg.WindowSize; i++ {
			// Zero-pad past the end. Only the final frame can be short, and only
			// when the audio does not divide evenly into hops.
			var v float64
			if s := start + i; s < len(samples) {
				v = samples[s]
			}
			scratch[i] = complex(v*window[i], 0)
		}

		plan.Forward(scratch)

		row := make([]float64, bins)
		Magnitudes(row, scratch)
		out[f] = row
	}
	return out, nil
}

// FrameCount reports how many STFT frames a run of samples produces.
//
// Only whole frames are analysed, except that audio shorter than a single window
// still yields one zero-padded frame rather than nothing — returning an empty
// spectrogram for a 40 ms clip would push the same length check into every
// caller.
func FrameCount(samples int, cfg config.DSP) int {
	if samples <= 0 || cfg.WindowSize <= 0 || cfg.HopSize <= 0 {
		return 0
	}
	if samples < cfg.WindowSize {
		return 1
	}
	return 1 + (samples-cfg.WindowSize)/cfg.HopSize
}

// FrameTime returns the start time of frame f, in seconds.
func FrameTime(f int, cfg config.DSP) float64 {
	return float64(f) * cfg.FrameDuration()
}

// BinFreq returns the centre frequency of bin b, in Hz.
func BinFreq(b int, cfg config.DSP) float64 {
	return float64(b) * cfg.BinWidth()
}
