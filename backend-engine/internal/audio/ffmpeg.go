package audio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// stderrLimit caps how much ffmpeg diagnostic output is retained for error
// messages. Failures report the cause in the first line or two; a corrupt file can
// otherwise produce megabytes of frame-level complaints.
const stderrLimit = 4 << 10

// CheckFFmpeg reports whether the decoder is usable. Commands call this at startup
// so a missing binary fails immediately with an actionable message, rather than on
// the first non-WAV file part-way through an ingest run.
func CheckFFmpeg(cfg config.Audio) error {
	if _, err := exec.LookPath(cfg.FFmpegPath); err != nil {
		return fmt.Errorf("%w: %q is not executable (install ffmpeg, or set SHAZAM_FFMPEG_PATH): %v",
			ErrFFmpegMissing, cfg.FFmpegPath, err)
	}
	return nil
}

// decodeFFmpeg decodes any format ffmpeg understands by piping the encoded stream
// through it and parsing the WAV it writes back.
//
// Both ends are pipes, so nothing touches disk. That is not only tidiness: ingest
// runs decode thousands of files concurrently, and temp files would turn that into
// an I/O problem and a cleanup problem at the same time.
func decodeFFmpeg(ctx context.Context, r io.Reader, cfg config.Audio) (*AudioData, error) {
	if err := CheckFFmpeg(cfg); err != nil {
		return nil, err
	}

	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-nostdin", // never try to read the terminal; this process owns stdin
		"-i", "pipe:0",
		"-vn",           // drop embedded cover art, which is a video stream to ffmpeg
		"-map", "0:a:0", // first audio stream only; some containers carry several
	}
	if cfg.TargetSampleRate > 0 {
		args = append(args, "-ar", strconv.Itoa(cfg.TargetSampleRate))
	}
	// Deliberately no -ac: ffmpeg decodes and resamples, this package downmixes.
	// Sharing one downmix implementation with the native WAV path is what keeps a
	// WAV and its MP3 twin producing the same fingerprint, and it preserves the
	// original channel count for AudioData.Channels.
	args = append(args, "-f", "wav", "-acodec", "pcm_s16le", "pipe:1")

	cmd := exec.CommandContext(ctx, cfg.FFmpegPath, args...)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("%w: stdin pipe: %v", ErrDecodeFailed, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("%w: stdout pipe: %v", ErrDecodeFailed, err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitWriter{w: &stderr, n: stderrLimit}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: starting ffmpeg: %v", ErrDecodeFailed, err)
	}

	// Feed stdin from a goroutine. Doing it inline would deadlock as soon as the
	// input outgrows the pipe buffer: ffmpeg blocks writing output nobody is
	// reading, we block writing input it has stopped reading.
	var (
		wg      sync.WaitGroup
		copyErr error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, copyErr = io.Copy(stdin, r)
		stdin.Close()
	}()

	a, decodeErr := decodeWAV(stdout, cfg.MaxInputBytes)

	// Drain whatever is left before waiting, or ffmpeg blocks writing to a full
	// pipe and cmd.Wait never returns.
	_, _ = io.Copy(io.Discard, stdout)
	wg.Wait()
	waitErr := cmd.Wait()

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("%w: ffmpeg %v", ErrDecodeFailed, ctxErr)
	}
	if waitErr != nil {
		return nil, fmt.Errorf("%w: ffmpeg: %v%s", ErrDecodeFailed, waitErr, stderrTail(&stderr))
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("%w: parsing ffmpeg output: %v%s", ErrDecodeFailed, decodeErr, stderrTail(&stderr))
	}
	// Exceeding the input cap is always fatal, even though ffmpeg will happily
	// return a valid partial decode of everything it received first.
	if errors.Is(copyErr, ErrInputTooLarge) {
		return nil, copyErr
	}
	// Any other write failure only matters if no audio came back; ffmpeg closes the
	// pipe once it has decoded enough, which surfaces here as a broken pipe.
	if copyErr != nil && !errors.Is(copyErr, io.ErrClosedPipe) && len(a.Samples) == 0 {
		return nil, fmt.Errorf("%w: writing to ffmpeg: %v", ErrDecodeFailed, copyErr)
	}
	return a, nil
}

// stderrTail formats captured diagnostics for inclusion in an error message.
func stderrTail(b *bytes.Buffer) string {
	s := strings.TrimSpace(b.String())
	if s == "" {
		return ""
	}
	return ": " + strings.ReplaceAll(s, "\n", "; ")
}

// limitWriter discards everything past the first n bytes.
type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	// Always report the full length: a short write without an error breaks the
	// io.Writer contract, and exec would treat it as a failed capture.
	total := len(p)
	if l.n <= 0 {
		return total, nil
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.w.Write(p)
	l.n -= n
	return total, err
}
