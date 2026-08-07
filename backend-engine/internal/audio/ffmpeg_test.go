package audio

import (
	"bytes"
	"context"
	"math"
	"os/exec"
	"testing"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// requireFFmpeg skips a test when the decoder is unavailable, so the suite still
// runs on a host that has only Go. The container image always has it, and CI
// enforces the full set there.
func requireFFmpeg(t *testing.T) config.Audio {
	t.Helper()
	cfg := testConfig()
	if err := CheckFFmpeg(cfg); err != nil {
		t.Skipf("ffmpeg unavailable: %v", err)
	}
	return cfg
}

// encodeWith re-encodes a WAV into another container using ffmpeg, so the parity
// tests compare a real encoder's output rather than a hand-built approximation.
func encodeWith(t *testing.T, cfg config.Audio, wav []byte, args ...string) []byte {
	t.Helper()
	full := append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-i", "pipe:0"}, args...)
	full = append(full, "pipe:1")

	cmd := exec.Command(cfg.FFmpegPath, full...)
	cmd.Stdin = bytes.NewReader(wav)
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf

	if err := cmd.Run(); err != nil {
		t.Skipf("encoder unavailable for %v: %v: %s", args, err, errBuf.String())
	}
	return out.Bytes()
}

// TestFFmpegResamplesWAV covers the routing decision in Decode: a WAV at the wrong
// rate must not take the native path, because a fingerprint built at 22.05 kHz will
// never match one built at 44.1 kHz.
func TestFFmpegResamplesWAV(t *testing.T) {
	cfg := requireFFmpeg(t)

	const srcRate = 22050
	raw := newWAVBuilder(srcRate, 1).mono(sine(440, 2, srcRate, 0.5)).bytes(t)

	got, err := Decode(context.Background(), bytes.NewReader(raw), cfg)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.SampleRate != cfg.TargetSampleRate {
		t.Errorf("SampleRate = %d, want %d", got.SampleRate, cfg.TargetSampleRate)
	}
	if math.Abs(got.Duration-2) > 0.01 {
		t.Errorf("Duration = %v, want ~2s", got.Duration)
	}
}

// TestFFmpegFormatParity is the test this phase exists to make possible: the same
// recording, in different containers, must decode to the same timeline. If it does
// not, every fingerprint downstream is format-dependent and the index is worthless.
func TestFFmpegFormatParity(t *testing.T) {
	cfg := requireFFmpeg(t)

	const rate = 44100
	const seconds = 3.0
	source := newWAVBuilder(rate, 1).mono(sine(440, seconds, rate, 0.5)).bytes(t)

	reference, err := Decode(context.Background(), bytes.NewReader(source), cfg)
	if err != nil {
		t.Fatalf("decoding the WAV reference: %v", err)
	}

	tests := []struct {
		name string
		args []string
		// Lossy encoders pad the stream with encoder delay, so the decoded length
		// differs by up to one codec frame. FLAC is lossless and must be exact.
		toleranceSec float64
		// Amplitude is only assertable for lossless codecs. A perceptual encoder
		// handed a pure sine is free to reshape it: ffmpeg's AAC round-trip of this
		// fixture reads 0.80 across the priming samples and 0.065 in steady state,
		// against a 0.5 input. That does not matter to the algorithm, which keys on
		// where the spectral peaks are rather than how loud they are, so this test
		// asserts the timeline and leaves amplitude to the lossless cases.
		lossless bool
	}{
		{"mp3", []string{"-f", "mp3", "-b:a", "192k"}, 0.05, false},
		{"flac", []string{"-f", "flac"}, 0.001, true},
		{"ogg", []string{"-f", "ogg", "-c:a", "libvorbis"}, 0.05, false},
		{"m4a", []string{"-f", "ipod", "-c:a", "aac", "-movflags", "frag_keyframe+empty_moov"}, 0.05, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			encoded := encodeWith(t, cfg, source, tc.args...)
			if len(encoded) == 0 {
				t.Skip("encoder produced no output")
			}

			got, err := Decode(context.Background(), bytes.NewReader(encoded), cfg)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if got.SampleRate != rate {
				t.Errorf("SampleRate = %d, want %d", got.SampleRate, rate)
			}
			if diff := math.Abs(got.Duration - reference.Duration); diff > tc.toleranceSec {
				t.Errorf("Duration = %vs, WAV reference %vs, differs by %vs (tolerance %vs)",
					got.Duration, reference.Duration, diff, tc.toleranceSec)
			}
			if peak := got.Peak(); peak == 0 {
				t.Error("decoded to silence")
			} else if tc.lossless && (peak < 0.49 || peak > 0.51) {
				t.Errorf("Peak = %v, want 0.5 from a lossless round-trip", peak)
			}
		})
	}
}

// TestFFmpegPreservesChannelCount checks the deliberate omission of -ac from the
// ffmpeg arguments: downmixing here rather than in ffmpeg is what keeps
// AudioData.Channels truthful and the two decode paths identical.
func TestFFmpegPreservesChannelCount(t *testing.T) {
	cfg := requireFFmpeg(t)

	const rate = 44100
	left := sine(440, 1.5, rate, 0.5)
	right := sine(660, 1.5, rate, 0.5)
	source := newWAVBuilder(rate, 2).interleave(left, right).bytes(t)

	encoded := encodeWith(t, cfg, source, "-f", "flac")
	got, err := Decode(context.Background(), bytes.NewReader(encoded), cfg)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.Channels != 2 {
		t.Errorf("Channels = %d, want 2", got.Channels)
	}
	if len(got.Samples) != len(left) {
		t.Errorf("len(Samples) = %d, want %d mono frames", len(got.Samples), len(left))
	}
}

// TestFFmpegIgnoresVideoStream guards the -vn and -map 0:a:0 flags. Tagged music
// routinely carries embedded artwork, which is a video stream as far as ffmpeg is
// concerned; without those flags it muxes the image into the output and the WAV
// parser then chokes on it.
func TestFFmpegIgnoresVideoStream(t *testing.T) {
	cfg := requireFFmpeg(t)

	const rate = 44100
	source := newWAVBuilder(rate, 1).mono(sine(440, 1.5, rate, 0.5)).bytes(t)

	withVideo := encodeWith(t, cfg, source,
		"-f", "lavfi", "-i", "color=c=red:s=64x64:r=5:d=1.5",
		"-map", "0:a", "-map", "1:v",
		"-c:a", "aac", "-c:v", "mjpeg",
		"-f", "mp4", "-movflags", "frag_keyframe+empty_moov")
	if len(withVideo) == 0 {
		t.Skip("could not build a video-plus-audio fixture")
	}

	got, err := Decode(context.Background(), bytes.NewReader(withVideo), cfg)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if math.Abs(got.Duration-1.5) > 0.1 {
		t.Errorf("Duration = %v, want ~1.5s", got.Duration)
	}
	if got.Peak() == 0 {
		t.Error("decoded to silence: the audio stream was not selected")
	}
}

func TestFFmpegRejectsUndecodableInput(t *testing.T) {
	cfg := requireFFmpeg(t)

	tests := []struct {
		name  string
		input []byte
	}{
		{"empty", nil},
		{"zeros", make([]byte, 8)},
		{"short_noise", []byte("\x1f\x8b\x08\x00nonsense-not-audio-at-all\xff\xfe\x00\x11")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode(context.Background(), bytes.NewReader(tc.input), cfg); err == nil {
				t.Error("Decode: want an error for undecodable input")
			}
		})
	}
}

// TestFFmpegAcceptsPlausibleGarbage records a property that matters for ingest: a
// successful decode is not evidence the input was music.
//
// ffmpeg's demuxers are permissive by design. This particular byte pattern is picked
// up by the AMR-NB demuxer, which reports a 10-second 8 kHz mono stream, logs
// "Corrupt bitstream", and still exits 0 — yielding full-scale noise rather than the
// silence a caller might hope to filter on. Phase 7 therefore cannot lean on the
// decoder to screen its input, and this test is here so that assumption fails loudly
// if anyone later adds a "did it decode?" validity check.
func TestFFmpegAcceptsPlausibleGarbage(t *testing.T) {
	cfg := requireFFmpeg(t)

	garbage := bytes.Repeat([]byte{0xDE, 0xAD, 0xBE, 0xEF}, 4096)
	got, err := Decode(context.Background(), bytes.NewReader(garbage), cfg)
	if err != nil {
		t.Skipf("this ffmpeg build rejects the fixture: %v", err)
	}
	if got.Peak() == 0 {
		t.Error("expected noise, got silence: the fixture no longer exercises the case")
	}
	t.Logf("ffmpeg decoded %d bytes of non-audio into %.2fs at peak %.3f",
		len(garbage), got.Duration, got.Peak())
}

func TestCheckFFmpegMissing(t *testing.T) {
	cfg := testConfig()
	cfg.FFmpegPath = "definitely-not-a-real-binary-9f3a"
	if err := CheckFFmpeg(cfg); err == nil {
		t.Fatal("CheckFFmpeg: want an error for an absent binary")
	}
}

// TestFFmpegCancelledContext confirms a decode that is already doomed fails fast
// rather than running the encoder to completion.
func TestFFmpegCancelledContext(t *testing.T) {
	cfg := requireFFmpeg(t)

	const srcRate = 22050 // forces the ffmpeg path
	raw := newWAVBuilder(srcRate, 1).mono(sine(440, 2, srcRate, 0.5)).bytes(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := Decode(ctx, bytes.NewReader(raw), cfg); err == nil {
		t.Error("Decode: want an error for a cancelled context")
	}
}
