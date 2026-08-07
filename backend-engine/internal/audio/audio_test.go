package audio

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

func testConfig() config.Audio {
	c := config.Default().Audio
	c.TargetSampleRate = 44100
	return c
}

// TestDecodeNativeWAVPath confirms a WAV already at the target rate is parsed
// in-process. It runs without ffmpeg on PATH, which is the point: the common case in
// the test suite and in ingest should not pay for an exec.
func TestDecodeNativeWAVPath(t *testing.T) {
	const rate = 44100
	signal := sine(440, 1.5, rate, 0.6)
	raw := newWAVBuilder(rate, 1).mono(signal).bytes(t)

	got, err := Decode(context.Background(), bytes.NewReader(raw), testConfig())
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.SampleRate != rate {
		t.Errorf("SampleRate = %d, want %d", got.SampleRate, rate)
	}
	if math.Abs(got.Duration-1.5) > 1e-9 {
		t.Errorf("Duration = %v, want 1.5", got.Duration)
	}
	if peak := got.Peak(); math.Abs(peak-0.6) > 1e-3 {
		t.Errorf("Peak = %v, want ~0.6", peak)
	}
	for i, s := range got.Samples {
		if s < -1 || s > 1 {
			t.Fatalf("sample %d = %v, outside [-1, 1]", i, s)
		}
	}
}

// TestDecodeKeepsNativeRate covers TargetSampleRate = 0, the inspection mode that
// leaves each file at whatever rate it was recorded at.
func TestDecodeKeepsNativeRate(t *testing.T) {
	const rate = 22050
	raw := newWAVBuilder(rate, 1).mono(sine(440, 1.2, rate, 0.5)).bytes(t)

	cfg := testConfig()
	cfg.TargetSampleRate = 0

	got, err := Decode(context.Background(), bytes.NewReader(raw), cfg)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.SampleRate != rate {
		t.Errorf("SampleRate = %d, want %d", got.SampleRate, rate)
	}
}

func TestDecodeValidation(t *testing.T) {
	const rate = 44100

	tests := []struct {
		name    string
		seconds float64
		mutate  func(*config.Audio)
		want    error
	}{
		{
			name:    "too_short",
			seconds: 0.2,
			mutate:  func(c *config.Audio) { c.MinDuration = time.Second },
			want:    ErrTooShort,
		},
		{
			name:    "too_long",
			seconds: 2,
			mutate:  func(c *config.Audio) { c.MaxDuration = time.Second },
			want:    ErrTooLong,
		},
		{
			name:    "sample_rate_too_low",
			seconds: 2,
			mutate:  func(c *config.Audio) { c.MinSampleRate = rate + 1 },
			want:    ErrSampleRateTooLow,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := newWAVBuilder(rate, 1).mono(silence(tc.seconds, rate)).bytes(t)
			cfg := testConfig()
			tc.mutate(&cfg)

			if _, err := Decode(context.Background(), bytes.NewReader(raw), cfg); !errors.Is(err, tc.want) {
				t.Errorf("Decode error = %v, want %v", err, tc.want)
			}
		})
	}
}

// TestDecodeInputTooLarge checks that the cap is reported as a size problem rather
// than being mislabelled as a corrupt file.
func TestDecodeInputTooLarge(t *testing.T) {
	const rate = 44100
	raw := newWAVBuilder(rate, 1).mono(sine(440, 2, rate, 0.5)).bytes(t)

	cfg := testConfig()
	cfg.MaxInputBytes = 1024

	if _, err := Decode(context.Background(), bytes.NewReader(raw), cfg); !errors.Is(err, ErrInputTooLarge) {
		t.Errorf("Decode error = %v, want ErrInputTooLarge", err)
	}
}

func TestDecodeFile(t *testing.T) {
	const rate = 44100
	signal := sine(440, 1.2, rate, 0.5)

	path := filepath.Join(t.TempDir(), "tone.wav")
	if err := os.WriteFile(path, newWAVBuilder(rate, 1).mono(signal).bytes(t), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	got, err := DecodeFile(context.Background(), path, testConfig())
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	if len(got.Samples) != len(signal) {
		t.Errorf("len(Samples) = %d, want %d", len(got.Samples), len(signal))
	}
}

func TestDecodeFileMissing(t *testing.T) {
	_, err := DecodeFile(context.Background(), filepath.Join(t.TempDir(), "absent.wav"), testConfig())
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("DecodeFile error = %v, want os.ErrNotExist", err)
	}
}

// TestDecodeFileTooLargeIsCheapClaims the oversize rejection happens on the stat,
// before any decoding work.
func TestDecodeFileTooLarge(t *testing.T) {
	const rate = 44100
	path := filepath.Join(t.TempDir(), "big.wav")
	if err := os.WriteFile(path, newWAVBuilder(rate, 1).mono(sine(440, 2, rate, 0.5)).bytes(t), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	cfg := testConfig()
	cfg.MaxInputBytes = 512

	if _, err := DecodeFile(context.Background(), path, cfg); !errors.Is(err, ErrInputTooLarge) {
		t.Errorf("DecodeFile error = %v, want ErrInputTooLarge", err)
	}
}

func TestDecodeCancelledContext(t *testing.T) {
	const rate = 44100
	raw := newWAVBuilder(rate, 1).mono(sine(440, 1.2, rate, 0.5)).bytes(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// The native path does not check the context mid-parse — it is pure CPU over an
	// already-bounded buffer — so this documents that a cancelled context is not an
	// error for WAV input. The ffmpeg path, which can block indefinitely, does.
	if _, err := Decode(ctx, bytes.NewReader(raw), testConfig()); err != nil {
		t.Errorf("Decode with cancelled context: %v", err)
	}
}

// corpusExts is an allowlist rather than "anything with an extension": a dotfile
// like .gitkeep has a non-empty filepath.Ext, so the obvious check picks it up and
// hands it to ffmpeg.
var corpusExts = map[string]bool{
	".wav": true, ".mp3": true, ".flac": true, ".m4a": true,
	".ogg": true, ".opus": true, ".webm": true, ".aac": true,
}

// TestDecodeCorpus runs over whatever real audio is sitting in testdata/audio. The
// directory is empty in a clean checkout, so this is a no-op until someone drops
// files in; the synthesised cases above are what CI actually enforces.
func TestDecodeCorpus(t *testing.T) {
	entries, err := os.ReadDir("../../testdata/audio")
	if err != nil {
		t.Skipf("no corpus directory: %v", err)
	}

	cfg := testConfig()
	var seen int
	for _, e := range entries {
		if e.IsDir() || !corpusExts[strings.ToLower(filepath.Ext(e.Name()))] {
			continue
		}
		seen++
		t.Run(e.Name(), func(t *testing.T) {
			path := filepath.Join("../../testdata/audio", e.Name())
			got, err := DecodeFile(context.Background(), path, cfg)
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			if got.SampleRate != cfg.TargetSampleRate {
				t.Errorf("SampleRate = %d, want %d", got.SampleRate, cfg.TargetSampleRate)
			}
			if got.Peak() == 0 {
				t.Error("decoded to silence")
			}
			t.Logf("%s: %.1fs, %d ch, peak %.3f", e.Name(), got.Duration, got.Channels, got.Peak())
		})
	}
	if seen == 0 {
		t.Skip("testdata/audio holds no audio files")
	}
}
