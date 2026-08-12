package dsp

import (
	"math"
	"math/cmplx"
	"testing"
)

// toneAmplitude measures the amplitude of a signal at a known frequency by
// projecting onto that frequency — a single-bin DFT. More precise than reading a
// spectrogram bin, because it does not care whether the tone falls on a bin
// centre.
func toneAmplitude(samples []float64, freqHz, sampleRate float64) float64 {
	var acc complex128
	for i, s := range samples {
		angle := -2 * math.Pi * freqHz * float64(i) / sampleRate
		acc += complex(s, 0) * cmplx.Exp(complex(0, angle))
	}
	return 2 * cmplx.Abs(acc) / float64(len(samples))
}

func tone(freqHz, seconds, sampleRate, amplitude float64) []float64 {
	n := int(seconds * sampleRate)
	out := make([]float64, n)
	for i := range out {
		out[i] = amplitude * math.Sin(2*math.Pi*freqHz*float64(i)/sampleRate)
	}
	return out
}

// TestLowPassResponse sweeps across the cutoff and checks the measured
// attenuation against the analytic first-order response, rather than against
// hard-coded decibel figures that would quietly stop meaning anything if the
// filter ever changed.
func TestLowPassResponse(t *testing.T) {
	const (
		fs     = 44100.0
		cutoff = 5000.0
		secs   = 0.5
	)

	for _, freq := range []float64{100, 500, 1000, 2500, 5000, 8000, 10000} {
		t.Run(freqName(freq), func(t *testing.T) {
			signal := tone(freq, secs, fs, 1)

			before := toneAmplitude(signal, freq, fs)
			if err := LowPass(signal, cutoff, fs); err != nil {
				t.Fatalf("LowPass: %v", err)
			}
			after := toneAmplitude(signal, freq, fs)

			got := after / before
			want := AttenuationAt(freq, cutoff, fs)

			// Tight, because the oracle is the exact discrete response rather
			// than the analog prototype. What slack remains covers the startup
			// transient — the filter begins at rest, and the first milliseconds
			// drag the measured amplitude down slightly.
			if math.Abs(got-want) > 0.01 {
				t.Errorf("gain at %.0f Hz = %.4f, discrete response %.4f", freq, got, want)
			}
			t.Logf("%5.0f Hz: %.3f (%.1f dB)", freq, got, 20*math.Log10(got))
		})
	}
}

// TestLowPassPassband is the property that actually matters for the pipeline:
// everything the fingerprinter indexes must survive the filter roughly intact.
func TestLowPassPassband(t *testing.T) {
	const (
		fs     = 44100.0
		cutoff = 5000.0
	)
	for _, freq := range []float64{100, 500, 1000, 2000} {
		signal := tone(freq, 0.5, fs, 1)
		before := toneAmplitude(signal, freq, fs)
		if err := LowPass(signal, cutoff, fs); err != nil {
			t.Fatalf("LowPass: %v", err)
		}
		gain := toneAmplitude(signal, freq, fs) / before

		if db := 20 * math.Log10(gain); db < -3 {
			t.Errorf("%.0f Hz attenuated by %.1f dB, want no worse than -3 dB", freq, db)
		}
	}
}

// TestLowPassCascadeSteepens documents the trade the pipeline is currently
// making. Order 1 is what the reference uses; this records how much better the
// alternatives are, so the Phase 9 sweep starts from measurements.
func TestLowPassCascadeSteepens(t *testing.T) {
	const (
		fs     = 44100.0
		cutoff = 5000.0
		probe  = 8000.0
	)

	var prev float64 = 1
	for _, order := range []int{1, 2, 3, 4} {
		signal := tone(probe, 0.5, fs, 1)
		before := toneAmplitude(signal, probe, fs)
		if err := LowPassCascade(signal, cutoff, fs, order); err != nil {
			t.Fatalf("LowPassCascade: %v", err)
		}
		gain := toneAmplitude(signal, probe, fs) / before

		t.Logf("order %d at %.0f Hz: gain %.4f (%.1f dB)", order, probe, gain, 20*math.Log10(gain))
		if gain >= prev {
			t.Errorf("order %d did not attenuate further than order %d", order, order-1)
		}
		prev = gain
	}
}

func TestLowPassPreservesDC(t *testing.T) {
	signal := make([]float64, 1000)
	for i := range signal {
		signal[i] = 0.5
	}
	if err := LowPass(signal, 5000, 44100); err != nil {
		t.Fatalf("LowPass: %v", err)
	}
	for i, v := range signal {
		if math.Abs(v-0.5) > 1e-9 {
			t.Fatalf("sample %d = %v, want a constant to pass unchanged", i, v)
		}
	}
}

func TestLowPassRejectsBadParameters(t *testing.T) {
	tests := []struct {
		name           string
		cutoff, sample float64
	}{
		{"zero_cutoff", 0, 44100},
		{"negative_cutoff", -1, 44100},
		{"zero_rate", 5000, 0},
		{"negative_rate", 5000, -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := LowPass(make([]float64, 10), tc.cutoff, tc.sample); err == nil {
				t.Error("want an error")
			}
		})
	}
	if err := LowPassCascade(make([]float64, 10), 5000, 44100, 0); err == nil {
		t.Error("LowPassCascade(order 0): want an error")
	}
}

func TestLowPassEmptyInput(t *testing.T) {
	if err := LowPass(nil, 5000, 44100); err != nil {
		t.Errorf("LowPass(nil): %v", err)
	}
}

func freqName(f float64) string {
	switch {
	case f < 1000:
		return "hz" + itoa(int(f))
	default:
		return "khz" + itoa(int(f/100))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
