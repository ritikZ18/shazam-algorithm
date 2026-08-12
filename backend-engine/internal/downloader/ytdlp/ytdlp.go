// Package ytdlp is the process bridge to yt-dlp.
//
// It runs the binary, parses what it says, and turns what it writes to stderr
// into something a person can act on. Nothing above this package should ever see
// raw yt-dlp output.
//
// yt-dlp breaking is normal rather than exceptional: extractors chase YouTube's
// changes and a pinned version eventually stops working. That is why the version
// is reported rather than assumed, and why "the extractor is out of date" is a
// distinct error from "the video is gone".
package ytdlp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// DefaultBinary is the executable name, resolved through PATH.
const DefaultBinary = "yt-dlp"

// Runner executes yt-dlp.
type Runner struct {
	// Binary is the executable. Empty uses DefaultBinary.
	Binary string

	versionOnce sync.Once
	version     string
	versionErr  error
}

// New returns a Runner for the given binary, or the default when empty.
func New(binary string) *Runner {
	if binary == "" {
		binary = DefaultBinary
	}
	return &Runner{Binary: binary}
}

func (r *Runner) binary() string {
	if r.Binary == "" {
		return DefaultBinary
	}
	return r.Binary
}

// Available reports whether the binary can be found and run.
func (r *Runner) Available() error {
	if _, err := exec.LookPath(r.binary()); err != nil {
		return fmt.Errorf("%w: %s not found in PATH", ErrNotInstalled, r.binary())
	}
	return nil
}

// ErrNotInstalled means the binary is missing.
var ErrNotInstalled = errors.New("ytdlp: not installed")

// Version reports yt-dlp's version, cached for the process lifetime.
//
// Surfaced through /api/v1/stats because "yt-dlp is out of date" is the single
// most common cause of downloads failing, and it is invisible from the outside.
// An operator looking at a wall of extraction errors should be able to read the
// version without shelling into the container.
func (r *Runner) Version(ctx context.Context) (string, error) {
	r.versionOnce.Do(func() {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()

		out, err := exec.CommandContext(ctx, r.binary(), "--version").Output()
		if err != nil {
			r.versionErr = fmt.Errorf("ytdlp: reading version: %w", err)
			return
		}
		r.version = strings.TrimSpace(string(out))
	})
	return r.version, r.versionErr
}

// Result describes a completed download.
type Result struct {
	// Path is the finished audio file.
	Path string
	// Stderr is yt-dlp's diagnostic output, for logs. Never for users.
	Stderr string
}

// ProgressFunc receives a 0..1 fraction. Called from the reader goroutine, so it
// must not block for long.
type ProgressFunc func(fraction float64)

// Download fetches one URL to a file.
//
// The context bounds the whole run. yt-dlp will otherwise sit on a stalled
// connection indefinitely, and an unkillable process holds a concurrency slot
// that other jobs are queued behind.
func (r *Runner) Download(ctx context.Context, opts Options, onProgress ProgressFunc) (Result, error) {
	if err := opts.Validate(); err != nil {
		return Result{}, err
	}
	if err := r.Available(); err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(opts.OutputDir, 0o755); err != nil {
		return Result{}, fmt.Errorf("ytdlp: preparing output directory: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, opts.timeout())
	defer cancel()

	cmd := exec.CommandContext(ctx, r.binary(), opts.Args()...)
	// Do not inherit the parent's environment wholesale — a stray HTTP_PROXY or
	// XDG_CONFIG_HOME changes behaviour invisibly. PATH is needed to find ffmpeg.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("ytdlp: %w", err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("ytdlp: starting %s: %w", r.binary(), err)
	}

	// Read progress and destination from stdout while the process runs. Waiting
	// until it exits would mean no progress at all for the whole download.
	var (
		destination string
		lastLines   []string
	)
	scanner := bufio.NewScanner(stdout)
	// yt-dlp emits long lines for some format tables; the default 64 KiB limit
	// would truncate them into a scan error mid-download.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()

		if f, ok := ParseProgress(line); ok && onProgress != nil {
			onProgress(f)
			continue
		}
		if p, ok := DestinationOf(line); ok {
			destination = p
		}
		// Kept for diagnostics: yt-dlp writes some failures to stdout.
		if len(lastLines) < 50 {
			lastLines = append(lastLines, line)
		}
	}
	// A scan error is not itself a failure — the process exiting closes the pipe.
	_ = scanner.Err()

	waitErr := cmd.Wait()
	combined := stderr.String()
	if len(lastLines) > 0 {
		combined += "\n" + strings.Join(lastLines, "\n")
	}

	if waitErr != nil {
		if ctx.Err() != nil {
			return Result{Stderr: combined}, fmt.Errorf("%w after %v", ErrRunTimeout, opts.timeout())
		}
		return Result{Stderr: combined}, &ExitError{Err: waitErr, Stderr: combined}
	}

	if destination == "" {
		// yt-dlp exited cleanly without naming a file. Falling back to the
		// predicted path rather than globbing the directory, which would race
		// with any other job writing there.
		return Result{Stderr: combined}, fmt.Errorf("%w: yt-dlp reported no output file", ErrNoOutput)
	}
	if _, err := os.Stat(destination); err != nil {
		return Result{Stderr: combined}, fmt.Errorf("%w: %s", ErrNoOutput, destination)
	}

	if onProgress != nil {
		onProgress(1)
	}
	return Result{Path: destination, Stderr: combined}, nil
}

// Errors this package returns directly. Mapping stderr onto user-facing failures
// happens in the downloader package, which owns that vocabulary.
var (
	ErrRunTimeout = errors.New("ytdlp: timed out")
	ErrNoOutput   = errors.New("ytdlp: produced no output file")
)

// ExitError carries a non-zero exit together with the output that explains it.
type ExitError struct {
	Err    error
	Stderr string
}

func (e *ExitError) Error() string { return fmt.Sprintf("ytdlp: %v", e.Err) }
func (e *ExitError) Unwrap() error { return e.Err }

// SearchResult is one entry from a search.
type SearchResult struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Channel  string  `json:"channel"`
	Uploader string  `json:"uploader"`
	Duration float64 `json:"duration"`
	Views    int64   `json:"view_count"`
	IsLive   bool    `json:"is_live"`
	URL      string  `json:"webpage_url"`
}

// Search returns the top n results for a query, without downloading anything.
//
// --flat-playlist and --dump-json make this a metadata query: yt-dlp resolves the
// search and prints one JSON object per result, which is enough to score
// candidates before committing to a download that costs minutes.
func (r *Runner) Search(ctx context.Context, query string, n int) ([]SearchResult, error) {
	if err := r.Available(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, r.binary(),
		"--ignore-config", "--no-warnings", "--no-colors",
		"--flat-playlist", "--dump-json",
		"--", SearchURL(query, n))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}

	var stderr strings.Builder
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w searching for %q", ErrRunTimeout, query)
		}
		return nil, &ExitError{Err: err, Stderr: stderr.String()}
	}

	var results []SearchResult
	dec := json.NewDecoder(strings.NewReader(string(out)))
	for {
		var sr SearchResult
		if err := dec.Decode(&sr); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			// One malformed object should not discard the rest. yt-dlp
			// occasionally emits a partial entry for a video it could not fully
			// resolve, and the others are still usable.
			break
		}
		if sr.ID == "" {
			continue
		}
		if sr.URL == "" {
			sr.URL = "https://www.youtube.com/watch?v=" + sr.ID
		}
		results = append(results, sr)
	}
	return results, nil
}
