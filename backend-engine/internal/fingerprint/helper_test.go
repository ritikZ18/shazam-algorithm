package fingerprint

import (
	"math"
	"math/rand"
	"testing"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/dsp"
)

func testDSP() config.DSP { return config.DefaultDSP() }

func tone(freqHz, seconds, sampleRate, amplitude float64) []float64 {
	n := int(seconds * sampleRate)
	out := make([]float64, n)
	for i := range out {
		out[i] = amplitude * math.Sin(2*math.Pi*freqHz*float64(i)/sampleRate)
	}
	return out
}

// mix sums signals sample-wise, truncating to the shortest.
func mix(signals ...[]float64) []float64 {
	if len(signals) == 0 {
		return nil
	}
	n := len(signals[0])
	for _, s := range signals[1:] {
		if len(s) < n {
			n = len(s)
		}
	}
	out := make([]float64, n)
	for _, s := range signals {
		for i := 0; i < n; i++ {
			out[i] += s[i]
		}
	}
	return out
}

// noise returns white noise with the given RMS amplitude.
func noise(n int, rms float64, seed int64) []float64 {
	r := rand.New(rand.NewSource(seed))
	out := make([]float64, n)
	for i := range out {
		out[i] = r.NormFloat64() * rms
	}
	return out
}

// addNoiseAtSNR mixes noise into signal at the requested signal-to-noise ratio.
//
// Measured against the signal's actual RMS rather than its peak, because SNR is
// conventionally a power ratio and using the peak would silently make the test
// far gentler than its name claims.
func addNoiseAtSNR(signal []float64, snrDB float64, seed int64) []float64 {
	var sumSquares float64
	for _, s := range signal {
		sumSquares += s * s
	}
	signalRMS := math.Sqrt(sumSquares / float64(len(signal)))
	noiseRMS := signalRMS / math.Pow(10, snrDB/20)

	n := noise(len(signal), noiseRMS, seed)
	out := make([]float64, len(signal))
	for i := range signal {
		out[i] = signal[i] + n[i]
	}
	return out
}

// spectrogramOf decodes nothing — it wraps raw samples as audio at the rate the
// DSP settings expect and runs the STFT.
func spectrogramOf(t testing.TB, samples []float64, cfg config.DSP) [][]float64 {
	t.Helper()
	rate := cfg.DecodeSampleRate()
	a := &audio.AudioData{
		Samples:    samples,
		SampleRate: rate,
		Duration:   float64(len(samples)) / float64(rate),
		Channels:   1,
	}
	spec, err := dsp.Spectrogram(a, cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}
	return spec
}

func peaksOf(t testing.TB, samples []float64, cfg config.DSP) []Peak {
	t.Helper()
	peaks, err := ExtractPeaks(spectrogramOf(t, samples, cfg), cfg)
	if err != nil {
		t.Fatalf("ExtractPeaks: %v", err)
	}
	return peaks
}

// binOf is the bin a frequency should land in.
func binOf(freqHz float64, cfg config.DSP) int {
	return int(math.Round(freqHz / cfg.BinWidth()))
}

// bandIndexOf reports which band a bin falls in, or -1.
func bandIndexOf(bin int, bands []Band) int {
	for i, b := range bands {
		if bin >= b.Lo && bin < b.Hi {
			return i
		}
	}
	return -1
}

// musicLike synthesises something with harmonic and percussive structure, which
// is what a density figure taken from a pure tone would badly misrepresent.
func musicLike(seconds, sampleRate float64) []float64 {
	n := int(seconds * sampleRate)
	out := make([]float64, n)
	chord := []float64{130.81, 164.81, 196.00, 261.63, 329.63, 392.00}

	for i := range out {
		t := float64(i) / sampleRate
		var v float64
		for h, f := range chord {
			v += (0.16 / float64(h+1)) * math.Sin(2*math.Pi*f*t)
		}
		// A percussive hit every 500 ms, decaying, with broadband content.
		if ph := math.Mod(t, 0.5); ph < 0.08 {
			env := math.Exp(-ph * 60)
			v += 0.35 * env * math.Sin(2*math.Pi*1800*t)
			v += 0.25 * env * math.Sin(2*math.Pi*3200*t)
			v += 0.20 * env * math.Sin(2*math.Pi*900*t)
		}
		out[i] = math.Max(-1, math.Min(1, v))
	}
	return out
}
