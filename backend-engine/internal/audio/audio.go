// Package audio decodes arbitrary audio input into normalised mono float64 PCM.
//
// Everything downstream — the DSP chain, the fingerprinter, the matcher — consumes
// [AudioData] and nothing else, so this package is the only place that knows about
// containers, codecs, channel layouts and sample formats.
//
// WAV is parsed natively; every other format is handed to ffmpeg over a pipe. See
// the design notes on [Decode] for why the split is drawn there.
package audio

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// Errors reported by this package. Callers distinguish them with errors.Is —
// ingest, for instance, skips ErrTooShort files but aborts on ErrFFmpegMissing.
var (
	ErrMalformedWAV     = errors.New("audio: malformed WAV")
	ErrNoAudio          = errors.New("audio: no samples decoded")
	ErrTooShort         = errors.New("audio: recording is shorter than the minimum")
	ErrTooLong          = errors.New("audio: recording is longer than the maximum")
	ErrSampleRateTooLow = errors.New("audio: sample rate is below the minimum")
	ErrInputTooLarge    = errors.New("audio: input exceeds the maximum size")
	ErrFFmpegMissing    = errors.New("audio: ffmpeg not found")
	ErrDecodeFailed     = errors.New("audio: decode failed")
)

// AudioData is a decoded recording: mono PCM normalised to [-1, 1].
//
// Samples are mono because the fingerprint is built from a single spectrogram, and
// float64 because the DSP chain accumulates over thousands of frames where float32
// rounding is visible in peak selection.
type AudioData struct {
	Samples    []float64 // mono, normalised to [-1, 1]
	SampleRate int       // Hz
	Duration   float64   // seconds
	Channels   int       // original channel count, before downmix
}

// newAudioData builds an AudioData from mono samples, deriving the duration so it
// can never disagree with the sample count.
func newAudioData(samples []float64, sampleRate, channels int) *AudioData {
	return &AudioData{
		Samples:    samples,
		SampleRate: sampleRate,
		Duration:   float64(len(samples)) / float64(sampleRate),
		Channels:   channels,
	}
}

// supportedExtensions are the container formats worth handing to a decoder.
//
// An allowlist rather than "try everything and see", because a directory of
// music reliably contains things that are not music — cover art, playlists,
// .DS_Store, .gitkeep — and ffmpeg will spend real time discovering that for
// each of them. Worse, some demuxers do not fail: given 16 KiB of repeating
// bytes the amrnb demuxer reports a ten-second stream, logs a corrupt bitstream
// and exits zero, yielding full-scale noise that indexes perfectly happily.
var supportedExtensions = map[string]bool{
	".wav": true, ".wave": true,
	".mp3": true,
	".m4a": true, ".mp4": true, ".aac": true,
	".flac": true,
	".ogg":  true, ".oga": true, ".opus": true,
	".wma": true,
	".aif": true, ".aiff": true,
}

// IsSupportedFile reports whether a path looks like audio this engine will try
// to decode. Matching is on the extension alone — it is a filter for directory
// walks, not a verdict on the contents.
//
// Note filepath.Ext(".gitkeep") returns ".gitkeep", not "": a dotfile with no
// second dot is all extension. A membership test handles that correctly where
// "does it have an extension" would not.
func IsSupportedFile(path string) bool {
	return supportedExtensions[strings.ToLower(filepath.Ext(path))]
}

// DecodeFile decodes the recording at path.
func DecodeFile(ctx context.Context, path string, cfg config.Audio) (*AudioData, error) {
	f, err := os.Open(path)
	if err != nil {
		// os.Open returns a *PathError, which already reads "open <path>: ...".
		// Prefixing with the path again prints it twice.
		return nil, fmt.Errorf("audio: %w", err)
	}
	defer f.Close()

	// Reject oversized input before decoding rather than after, so a mis-tagged
	// 4-hour file costs a stat call instead of minutes of ffmpeg.
	if st, err := f.Stat(); err == nil && st.Size() > cfg.MaxInputBytes {
		return nil, fmt.Errorf("%w: %s is %d bytes, limit %d", ErrInputTooLarge, path, st.Size(), cfg.MaxInputBytes)
	}

	a, err := Decode(ctx, f, cfg)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return a, nil
}

// Decode reads an encoded recording and returns mono PCM at cfg.TargetSampleRate.
//
// WAV input already at the target rate is parsed in-process; everything else goes
// through ffmpeg. The split is drawn there deliberately. Container and codec handling
// is a swamp — MP3 alone has three MPEG versions, VBR and CBR, ID3 tags of arbitrary
// length, and encoder delay that shifts the sample timeline. Getting that wrong moves
// every timestamp and degrades match quality in a way that is very hard to trace back
// from a low match score. ffmpeg is correct and ubiquitous; the cost is one exec.
//
// Resampling is left to ffmpeg for the same reason: if a WAV and its MP3 twin took
// different resampling paths they would produce different fingerprints, which is a
// miserable bug to find in Phase 6.
func Decode(ctx context.Context, r io.Reader, cfg config.Audio) (*AudioData, error) {
	if cfg.DecodeTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cfg.DecodeTimeout)
		defer cancel()
	}

	// Bound the read before anything allocates on behalf of the input.
	br := bufio.NewReaderSize(&limitReader{r: r, n: cfg.MaxInputBytes}, 64<<10)

	a, err := decode(ctx, br, cfg)
	if err != nil {
		return nil, err
	}
	if err := a.Validate(cfg); err != nil {
		return nil, err
	}
	return a, nil
}

func decode(ctx context.Context, br *bufio.Reader, cfg config.Audio) (*AudioData, error) {
	// Peek never consumes, so the ffmpeg fallback still sees a complete stream.
	if f, err := peekWAVFormat(br); err == nil {
		if cfg.TargetSampleRate == 0 || f.SampleRate == cfg.TargetSampleRate {
			return decodeWAV(br, cfg.MaxInputBytes)
		}
		// Right container, wrong rate: fall through so ffmpeg resamples it.
	}
	return decodeFFmpeg(ctx, br, cfg)
}

// Validate reports whether the recording is usable for fingerprinting.
func (a *AudioData) Validate(cfg config.Audio) error {
	if len(a.Samples) == 0 {
		return ErrNoAudio
	}
	if a.SampleRate < cfg.MinSampleRate {
		return fmt.Errorf("%w: %d Hz, minimum %d Hz", ErrSampleRateTooLow, a.SampleRate, cfg.MinSampleRate)
	}
	d := a.DurationOf()
	if d < cfg.MinDuration {
		return fmt.Errorf("%w: %v, minimum %v", ErrTooShort, d.Round(time.Millisecond), cfg.MinDuration)
	}
	if d > cfg.MaxDuration {
		return fmt.Errorf("%w: %v, maximum %v", ErrTooLong, d.Round(time.Second), cfg.MaxDuration)
	}
	return nil
}

// DurationOf returns the duration as a time.Duration.
func (a *AudioData) DurationOf() time.Duration {
	return time.Duration(a.Duration * float64(time.Second))
}

// limitReader is io.LimitedReader with a distinguishable overrun error: the plain
// version reports EOF, which a decoder cannot tell apart from a truncated file.
type limitReader struct {
	r io.Reader
	n int64
}

func (l *limitReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, ErrInputTooLarge
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}
