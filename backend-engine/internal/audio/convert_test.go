package audio

import (
	"math"
	"testing"
)

func TestDownmix(t *testing.T) {
	tests := []struct {
		name        string
		interleaved []float64
		channels    int
		want        []float64
	}{
		{"mono_passthrough", []float64{0.1, 0.2, 0.3}, 1, []float64{0.1, 0.2, 0.3}},
		{"stereo_average", []float64{1, 0, 0.5, -0.5}, 2, []float64{0.5, 0}},
		{"stereo_cancellation", []float64{0.8, -0.8}, 2, []float64{0}},
		{"quad", []float64{1, 1, 1, 1, 0, 0, 0, 0}, 4, []float64{1, 0}},
		{"drops_partial_frame", []float64{1, 1, 0.5}, 2, []float64{1}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := downmix(tc.interleaved, tc.channels)
			if len(got) != len(tc.want) {
				t.Fatalf("len = %d, want %d", len(got), len(tc.want))
			}
			for i := range got {
				if math.Abs(got[i]-tc.want[i]) > 1e-12 {
					t.Errorf("frame %d = %v, want %v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestSlice(t *testing.T) {
	const rate = 1000
	a := newAudioData(make([]float64, 5000), rate, 1) // 5 seconds

	tests := []struct {
		name       string
		start, end float64
		wantLen    int
	}{
		{"middle", 1, 2, 1000},
		{"from_zero", 0, 0.5, 500},
		{"past_end_clamps", 4.5, 10, 500},
		{"start_past_end_is_empty", 6, 7, 0},
		{"empty_range", 2, 2, 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := a.Slice(tc.start, tc.end)
			if err != nil {
				t.Fatalf("Slice: %v", err)
			}
			if len(got.Samples) != tc.wantLen {
				t.Errorf("len(Samples) = %d, want %d", len(got.Samples), tc.wantLen)
			}
			if got.SampleRate != rate {
				t.Errorf("SampleRate = %d, want %d", got.SampleRate, rate)
			}
			wantDur := float64(tc.wantLen) / rate
			if math.Abs(got.Duration-wantDur) > 1e-9 {
				t.Errorf("Duration = %v, want %v", got.Duration, wantDur)
			}
		})
	}
}

func TestSliceRejectsInvalidRange(t *testing.T) {
	a := newAudioData(make([]float64, 100), 100, 1)
	for _, tc := range []struct{ start, end float64 }{{-1, 1}, {2, 1}} {
		if _, err := a.Slice(tc.start, tc.end); err == nil {
			t.Errorf("Slice(%v, %v): want an error", tc.start, tc.end)
		}
	}
}

func TestPeak(t *testing.T) {
	tests := []struct {
		name    string
		samples []float64
		want    float64
	}{
		{"empty", nil, 0},
		{"positive", []float64{0.1, 0.7, 0.3}, 0.7},
		{"negative_wins", []float64{0.1, -0.9, 0.3}, 0.9},
		{"silence", []float64{0, 0, 0}, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := &AudioData{Samples: tc.samples}
			if got := a.Peak(); got != tc.want {
				t.Errorf("Peak = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestClampUnit guards the DSP chain's precondition. The NaN case matters most: a
// single NaN sample propagates through the FFT and destroys a whole spectrogram,
// and float WAVs from some encoders do carry them.
func TestClampUnit(t *testing.T) {
	tests := []struct {
		name string
		in   float64
		want float64
	}{
		{"in_range", 0.5, 0.5},
		{"negative_in_range", -0.5, -0.5},
		{"above_full_scale", 1.7, 1},
		{"below_full_scale", -1.7, -1},
		{"nan_becomes_silence", math.NaN(), 0},
		{"positive_infinity", math.Inf(1), 1},
		{"negative_infinity", math.Inf(-1), -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := clampUnit(tc.in); got != tc.want {
				t.Errorf("clampUnit(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestEncodeInt16Saturates(t *testing.T) {
	tests := []struct {
		in   float64
		want int16
	}{
		{0, 0},
		{1, math.MaxInt16},
		{-1, math.MinInt16},
		{2, math.MaxInt16},
		{-2, math.MinInt16},
		{math.NaN(), 0},
	}
	for _, tc := range tests {
		if got := encodeInt16(tc.in); got != tc.want {
			t.Errorf("encodeInt16(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestDurationOf(t *testing.T) {
	a := newAudioData(make([]float64, 22050), 44100, 1)
	if got := a.DurationOf(); got != 500*1e6 {
		t.Errorf("DurationOf = %v, want 500ms", got)
	}
}
