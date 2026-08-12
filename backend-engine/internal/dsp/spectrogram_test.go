package dsp

import (
	"math"
	"testing"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

func testDSP() config.DSP { return config.DefaultDSP() }

// audioOf wraps samples as decoded audio at the rate the DSP settings expect.
func audioOf(samples []float64, cfg config.DSP) *audio.AudioData {
	rate := cfg.DecodeSampleRate()
	return &audio.AudioData{
		Samples:    samples,
		SampleRate: rate,
		Duration:   float64(len(samples)) / float64(rate),
		Channels:   1,
	}
}

// peakBin returns the strongest bin of a frame, ignoring DC.
func peakBin(frame []float64) (int, float64) {
	best, bestBin := 0.0, 0
	for b := 1; b < len(frame); b++ {
		if frame[b] > best {
			best, bestBin = frame[b], b
		}
	}
	return bestBin, best
}

// TestSpectrogramKnownTone is the end-to-end version of the verification
// identity: a 1 kHz tone, decoded at 44.1 kHz, decimated to 11.025 kHz and
// analysed with a 1024-point window, must land on bin round(1000*1024/11025) = 93.
//
// If the decimation ratio, the window size or the frequency axis is wrong, this
// is where it shows.
func TestSpectrogramKnownTone(t *testing.T) {
	cfg := testDSP()
	signal := tone(1000, 2.0, float64(cfg.DecodeSampleRate()), 0.8)

	spec, err := Spectrogram(audioOf(signal, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}
	if len(spec) < 10 {
		t.Fatalf("got %d frames, expected many", len(spec))
	}

	want := int(math.Round(1000 * float64(cfg.WindowSize) / float64(cfg.SampleRate)))
	if want != 93 {
		t.Fatalf("test premise is wrong: computed bin %d, expected 93", want)
	}

	// Skip the first frames: the IIR filter starts from rest and its transient
	// smears the first few windows.
	for f := 5; f < len(spec)-1; f++ {
		got, _ := peakBin(spec[f])
		if got < want-1 || got > want+1 {
			t.Fatalf("frame %d peaked at bin %d, want %d ± 1", f, got, want)
		}
	}
	t.Logf("%s", SpectrogramSummary(spec, cfg))
}

// TestSpectrogramFrequencyAxis walks several tones across the indexed band and
// checks each lands where BinFreq says it should.
func TestSpectrogramFrequencyAxis(t *testing.T) {
	cfg := testDSP()

	for _, freq := range []float64{200, 500, 1000, 2000, 3000, 4000} {
		t.Run(freqName(freq), func(t *testing.T) {
			signal := tone(freq, 1.0, float64(cfg.DecodeSampleRate()), 0.8)
			spec, err := Spectrogram(audioOf(signal, cfg), cfg)
			if err != nil {
				t.Fatalf("Spectrogram: %v", err)
			}

			mid := len(spec) / 2
			got, _ := peakBin(spec[mid])
			want := int(math.Round(freq / cfg.BinWidth()))

			if got < want-1 || got > want+1 {
				t.Errorf("%.0f Hz peaked at bin %d (%.0f Hz), want bin %d",
					freq, got, BinFreq(got, cfg), want)
			}
		})
	}
}

// TestSpectrogramDimensions pins the output shape, which Phase 3 indexes into
// directly.
func TestSpectrogramDimensions(t *testing.T) {
	cfg := testDSP()
	const seconds = 3.0

	signal := tone(440, seconds, float64(cfg.DecodeSampleRate()), 0.5)
	spec, err := Spectrogram(audioOf(signal, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}

	decimated := len(signal) / cfg.DSPRatio
	wantFrames := FrameCount(decimated, cfg)
	if len(spec) != wantFrames {
		t.Errorf("got %d frames, want %d", len(spec), wantFrames)
	}
	if cfg.Bins() != 513 {
		t.Fatalf("test premise: Bins() = %d, want 513", cfg.Bins())
	}
	for f, frame := range spec {
		if len(frame) != 513 {
			t.Fatalf("frame %d has %d bins, want 513", f, len(frame))
		}
	}

	// The frame count should account for very nearly the whole recording.
	covered := float64(len(spec)) * cfg.FrameDuration()
	if math.Abs(covered-seconds) > 0.1 {
		t.Errorf("frames cover %.2fs of a %.2fs recording", covered, seconds)
	}
}

// TestSpectrogramAliasRejection is the pipeline-level counterpart to the
// resample test: an out-of-band tone must not produce a *stronger* peak than the
// in-band tone it would be confused with.
func TestSpectrogramAliasRejection(t *testing.T) {
	cfg := testDSP()
	fs := float64(cfg.DecodeSampleRate())

	out := tone(8000, 1.0, fs, 1.0)
	in := tone(3025, 1.0, fs, 1.0) // where 8 kHz folds to

	outSpec, err := Spectrogram(audioOf(out, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}
	inSpec, err := Spectrogram(audioOf(in, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}

	mid := len(outSpec) / 2
	_, aliasPeak := peakBin(outSpec[mid])
	_, realPeak := peakBin(inSpec[mid/1])

	ratio := aliasPeak / realPeak
	t.Logf("alias peak %.3f vs genuine 3025 Hz peak %.3f — ratio %.3f", aliasPeak, realPeak, ratio)

	if ratio > 1 {
		t.Errorf("an out-of-band tone produced a stronger peak (%.3f) than a genuine "+
			"in-band one (%.3f); anti-aliasing is not working", aliasPeak, realPeak)
	}
}

func TestSpectrogramRejectsWrongSampleRate(t *testing.T) {
	cfg := testDSP()
	a := &audio.AudioData{
		Samples:    tone(440, 1, 22050, 0.5),
		SampleRate: 22050, // not cfg.DecodeSampleRate()
		Channels:   1,
	}
	if _, err := Spectrogram(a, cfg); err == nil {
		t.Error("want an error when the audio rate disagrees with the DSP settings")
	}
}

func TestSpectrogramRejectsEmpty(t *testing.T) {
	cfg := testDSP()
	if _, err := Spectrogram(nil, cfg); err == nil {
		t.Error("Spectrogram(nil): want an error")
	}
	if _, err := Spectrogram(audioOf(nil, cfg), cfg); err == nil {
		t.Error("Spectrogram(empty): want an error")
	}
}

func TestSpectrogramRejectsInvalidConfig(t *testing.T) {
	cfg := testDSP()
	cfg.WindowSize = 1000 // not a power of two

	if _, err := Spectrogram(audioOf(tone(440, 1, 44100, 0.5), cfg), cfg); err == nil {
		t.Error("want an error for a non-power-of-two window")
	}
}

// TestSpectrogramShortAudio covers the clip that is shorter than one window: it
// should still produce a single zero-padded frame rather than nothing, so callers
// do not each need their own length check.
func TestSpectrogramShortAudio(t *testing.T) {
	cfg := testDSP()
	// 512 samples at 11025 Hz after decimation — half a window.
	signal := tone(1000, 512*float64(cfg.DSPRatio)/float64(cfg.DecodeSampleRate()),
		float64(cfg.DecodeSampleRate()), 0.5)

	spec, err := Spectrogram(audioOf(signal, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}
	if len(spec) != 1 {
		t.Errorf("got %d frames for sub-window audio, want 1", len(spec))
	}
}

func TestFrameCount(t *testing.T) {
	cfg := testDSP() // window 1024, hop 512

	tests := []struct {
		samples int
		want    int
	}{
		{0, 0},
		{1, 1},
		{512, 1},
		{1024, 1},
		{1536, 2},
		{2048, 3},
		{11025, 1 + (11025-1024)/512},
	}
	for _, tc := range tests {
		if got := FrameCount(tc.samples, cfg); got != tc.want {
			t.Errorf("FrameCount(%d) = %d, want %d", tc.samples, got, tc.want)
		}
	}
}

func TestFrameTimeAndBinFreq(t *testing.T) {
	cfg := testDSP()

	if got := FrameTime(0, cfg); got != 0 {
		t.Errorf("FrameTime(0) = %v, want 0", got)
	}
	// One hop is 512/11025 s ≈ 46.4 ms.
	if got := FrameTime(1, cfg); math.Abs(got-0.046440) > 1e-5 {
		t.Errorf("FrameTime(1) = %v, want ~0.04644", got)
	}
	if got := BinFreq(0, cfg); got != 0 {
		t.Errorf("BinFreq(0) = %v, want 0", got)
	}
	if got := BinFreq(93, cfg); math.Abs(got-1001.3) > 1 {
		t.Errorf("BinFreq(93) = %v, want ~1000", got)
	}
}

func BenchmarkSpectrogram30s(b *testing.B) {
	cfg := testDSP()
	signal := tone(440, 30, float64(cfg.DecodeSampleRate()), 0.5)
	a := audioOf(signal, cfg)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Spectrogram(a, cfg); err != nil {
			b.Fatalf("Spectrogram: %v", err)
		}
	}
}
