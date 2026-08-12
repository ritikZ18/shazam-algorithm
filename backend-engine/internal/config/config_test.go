package config

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestDefaultIsValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("Default() must be usable as-is: %v", err)
	}
}

// TestDefaultDSPMatchesReference pins the parameters taken from the seek-tune
// reference. Changing any of them invalidates every fingerprint already indexed, so
// this test exists to make that a deliberate act rather than a stray edit.
func TestDefaultDSPMatchesReference(t *testing.T) {
	d := DefaultDSP()
	tests := []struct {
		name      string
		got, want float64
	}{
		{"SampleRate", float64(d.SampleRate), 11025},
		{"DSPRatio", float64(d.DSPRatio), 4},
		{"WindowSize", float64(d.WindowSize), 1024},
		{"HopSize", float64(d.HopSize), 512},
		{"MaxFreq", d.MaxFreq, 5000},
		{"TargetZone", float64(d.TargetZone), 5},
		{"OffsetBucket", float64(d.OffsetBucket), 100},
	}
	for _, tc := range tests {
		if tc.got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}

func TestDSPDerivedValues(t *testing.T) {
	d := DefaultDSP()

	if got := d.DecodeSampleRate(); got != 44100 {
		t.Errorf("DecodeSampleRate = %d, want 44100", got)
	}
	if got := d.Bins(); got != 513 {
		t.Errorf("Bins = %d, want 513", got)
	}
	if got := d.BinWidth(); math.Abs(got-10.7666) > 0.001 {
		t.Errorf("BinWidth = %v, want ~10.767 Hz", got)
	}
	// 5000 Hz / 10.767 Hz per bin lands just past bin 464.
	if got := d.MaxBin(); got != 464 {
		t.Errorf("MaxBin = %d, want 464", got)
	}
	if got := d.FrameDuration(); math.Abs(got-0.04644) > 1e-5 {
		t.Errorf("FrameDuration = %v, want ~46.4 ms", got)
	}
}

// TestDSPMaxBinStaysInRange guards the clamp: a cutoff at Nyquist must not produce
// an index past the last bin, which would panic in the peak extractor.
func TestDSPMaxBinStaysInRange(t *testing.T) {
	d := DefaultDSP()
	d.MaxFreq = float64(d.SampleRate) / 2

	if got := d.MaxBin(); got >= d.Bins() {
		t.Errorf("MaxBin = %d, must be below Bins = %d", got, d.Bins())
	}
}

func TestDSPValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*DSP)
		wantSub string
	}{
		{"default_is_valid", func(*DSP) {}, ""},
		{"zero_sample_rate", func(d *DSP) { d.SampleRate = 0 }, "sample rate"},
		{"negative_sample_rate", func(d *DSP) { d.SampleRate = -1 }, "sample rate"},
		{"zero_ratio", func(d *DSP) { d.DSPRatio = 0 }, "ratio"},
		{"non_power_of_two_window", func(d *DSP) { d.WindowSize = 1000 }, "power of two"},
		{"zero_window", func(d *DSP) { d.WindowSize = 0 }, "power of two"},
		{"hop_exceeds_window", func(d *DSP) { d.HopSize = 2048 }, "hop size"},
		{"zero_hop", func(d *DSP) { d.HopSize = 0 }, "hop size"},
		{"zero_max_freq", func(d *DSP) { d.MaxFreq = 0 }, "max frequency"},
		{"max_freq_above_nyquist", func(d *DSP) { d.MaxFreq = 9000 }, "Nyquist"},
		{"zero_target_zone", func(d *DSP) { d.TargetZone = 0 }, "target zone"},
		{"zero_offset_bucket", func(d *DSP) { d.OffsetBucket = 0 }, "offset bucket"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := DefaultDSP()
			tc.mutate(&d)

			err := d.Validate()
			if tc.wantSub == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate: want an error mentioning %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("Validate error = %q, want it to mention %q", err, tc.wantSub)
			}
		})
	}
}

// TestDSPSignatureDistinguishesParameters is what lets the index refuse a query
// built with different settings. A signature that collided across parameter sets
// would let incompatible fingerprints be compared and silently never match.
func TestDSPSignatureDistinguishesParameters(t *testing.T) {
	base := DefaultDSP()
	if base.Signature() != DefaultDSP().Signature() {
		t.Fatal("Signature is not stable across calls")
	}

	mutations := []struct {
		name   string
		mutate func(*DSP)
	}{
		{"sample_rate", func(d *DSP) { d.SampleRate = 22050 }},
		{"ratio", func(d *DSP) { d.DSPRatio = 2 }},
		{"window", func(d *DSP) { d.WindowSize = 2048 }},
		{"hop", func(d *DSP) { d.HopSize = 256 }},
		{"max_freq", func(d *DSP) { d.MaxFreq = 4000 }},
		{"target_zone", func(d *DSP) { d.TargetZone = 3 }},
		{"offset_bucket", func(d *DSP) { d.OffsetBucket = 50 }},
	}

	seen := map[string]string{base.Signature(): "default"}
	for _, m := range mutations {
		d := DefaultDSP()
		m.mutate(&d)
		sig := d.Signature()
		if prev, ok := seen[sig]; ok {
			t.Errorf("%s produces the same signature as %s", m.name, prev)
		}
		seen[sig] = m.name
	}
}

func TestAudioValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Audio)
		wantSub string
	}{
		{"default_is_valid", func(*Audio) {}, ""},
		{"native_rate_is_allowed", func(a *Audio) { a.TargetSampleRate = 0 }, ""},
		{"negative_rate", func(a *Audio) { a.TargetSampleRate = -1 }, "sample rate"},
		{"empty_ffmpeg_path", func(a *Audio) { a.FFmpegPath = "" }, "ffmpeg path"},
		{"zero_timeout", func(a *Audio) { a.DecodeTimeout = 0 }, "timeout"},
		{"zero_min_duration", func(a *Audio) { a.MinDuration = 0 }, "min duration"},
		{"inverted_durations", func(a *Audio) { a.MaxDuration = time.Millisecond }, "max duration"},
		{"zero_min_sample_rate", func(a *Audio) { a.MinSampleRate = 0 }, "min sample rate"},
		{"zero_max_bytes", func(a *Audio) { a.MaxInputBytes = 0 }, "max input bytes"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := Default().Audio
			tc.mutate(&a)

			err := a.Validate()
			if tc.wantSub == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("Validate error = %v, want it to mention %q", err, tc.wantSub)
			}
		})
	}
}

func TestLoadEmptyEnvironmentMatchesDefault(t *testing.T) {
	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.DSP != Default().DSP {
		t.Errorf("DSP = %+v, want %+v", got.DSP, Default().DSP)
	}
	if got.Audio != Default().Audio {
		t.Errorf("Audio = %+v, want %+v", got.Audio, Default().Audio)
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("SHAZAM_DSP_WINDOW_SIZE", "2048")
	t.Setenv("SHAZAM_DSP_MAX_FREQ", "4000")
	t.Setenv("SHAZAM_FFMPEG_PATH", "/opt/bin/ffmpeg")
	t.Setenv("SHAZAM_AUDIO_MAX_DURATION", "20m")
	t.Setenv("SHAZAM_AUDIO_MAX_INPUT_BYTES", "1048576")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.DSP.WindowSize != 2048 {
		t.Errorf("WindowSize = %d, want 2048", got.DSP.WindowSize)
	}
	if got.DSP.MaxFreq != 4000 {
		t.Errorf("MaxFreq = %v, want 4000", got.DSP.MaxFreq)
	}
	if got.Audio.FFmpegPath != "/opt/bin/ffmpeg" {
		t.Errorf("FFmpegPath = %q", got.Audio.FFmpegPath)
	}
	if got.Audio.MaxDuration != 20*time.Minute {
		t.Errorf("MaxDuration = %v, want 20m", got.Audio.MaxDuration)
	}
	if got.Audio.MaxInputBytes != 1<<20 {
		t.Errorf("MaxInputBytes = %d, want 1048576", got.Audio.MaxInputBytes)
	}
}

// TestLoadDecodeRateFollowsDSP is the coupling that keeps the decimation chain
// intact: overriding the working rate alone must move the decode rate with it,
// otherwise the ratio silently stops being a whole number.
func TestLoadDecodeRateFollowsDSP(t *testing.T) {
	t.Setenv("SHAZAM_DSP_SAMPLE_RATE", "22050")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Audio.TargetSampleRate != 88200 {
		t.Errorf("TargetSampleRate = %d, want 88200 (22050 x 4)", got.Audio.TargetSampleRate)
	}
}

func TestLoadPinnedAudioRateWins(t *testing.T) {
	t.Setenv("SHAZAM_DSP_SAMPLE_RATE", "22050")
	t.Setenv("SHAZAM_AUDIO_SAMPLE_RATE", "48000")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Audio.TargetSampleRate != 48000 {
		t.Errorf("TargetSampleRate = %d, want the explicit 48000", got.Audio.TargetSampleRate)
	}
}

// TestLoadReportsEveryParseFailure checks the accumulating reader: fixing a
// misconfigured deployment one restart at a time is why this is not fail-fast.
func TestLoadReportsEveryParseFailure(t *testing.T) {
	t.Setenv("SHAZAM_DSP_WINDOW_SIZE", "not-a-number")
	t.Setenv("SHAZAM_AUDIO_MAX_DURATION", "not-a-duration")
	t.Setenv("SHAZAM_DSP_MAX_FREQ", "not-a-float")

	_, err := Load()
	if err == nil {
		t.Fatal("Load: want an error for unparseable values")
	}
	for _, want := range []string{"DSP_WINDOW_SIZE", "AUDIO_MAX_DURATION", "DSP_MAX_FREQ"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestLoadRejectsInvalidCombination(t *testing.T) {
	t.Setenv("SHAZAM_DSP_MAX_FREQ", "9000") // above Nyquist for 11025 Hz

	if _, err := Load(); err == nil {
		t.Fatal("Load: want a validation error for a cutoff above Nyquist")
	}
}
