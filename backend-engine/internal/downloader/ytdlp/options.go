package ytdlp

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Options configures one download.
type Options struct {
	// URL or search expression to fetch.
	URL string

	// OutputDir is where the finished file lands.
	OutputDir string

	// Format is the audio container: mp3, m4a, opus, flac, wav.
	Format string

	// Quality is yt-dlp's --audio-quality. "0" is best VBR.
	Quality string

	// Timeout caps the whole run. Zero uses DefaultTimeout.
	Timeout time.Duration

	// EmbedMetadata writes tags and cover art into the file.
	EmbedMetadata bool
}

// DefaultTimeout bounds one download.
//
// Generous, because a long track over a slow connection is legitimately minutes,
// and a timeout that fires on a working download is worse than one that fires
// late. But bounded: yt-dlp will sit on a stalled connection indefinitely, and
// an unkillable job holds a concurrency slot forever.
const DefaultTimeout = 10 * time.Minute

// SupportedFormats are the containers this bridge will ask for.
//
// An allowlist because Format reaches a command line. Nothing here is
// interpolated into a shell — arguments are passed as a slice — but a value that
// arrives from an HTTP request should still be checked against what the code
// intends to support rather than passed through and left to yt-dlp to reject.
var SupportedFormats = map[string]bool{
	"mp3": true, "m4a": true, "opus": true, "flac": true, "wav": true, "vorbis": true,
}

// Validate reports the first unusable option.
func (o Options) Validate() error {
	if strings.TrimSpace(o.URL) == "" {
		return fmt.Errorf("ytdlp: url is empty")
	}
	if o.OutputDir == "" {
		return fmt.Errorf("ytdlp: output directory is empty")
	}
	if !SupportedFormats[strings.ToLower(o.Format)] {
		return fmt.Errorf("ytdlp: unsupported format %q", o.Format)
	}
	return nil
}

func (o Options) timeout() time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	return DefaultTimeout
}

// Args builds the argument slice.
//
// A slice, never a formatted string, and this is the one rule in this package
// that is not negotiable. Song titles contain quotes, semicolons, backticks,
// dollar signs and newlines; the URL is derived from a search over user-supplied
// text. Any of those interpolated into a shell command is arbitrary code
// execution with a user-controlled input sitting directly upstream. exec.Command
// with a slice never invokes a shell, so none of those characters mean anything.
func (o Options) Args() []string {
	args := []string{
		// One video, whatever the URL looks like. A search or a playlist link
		// would otherwise download every entry — hundreds of files and hours of
		// bandwidth from what looked like a single request.
		"--no-playlist",
		"--no-warnings",
		// Never read a user config: the operator's ~/.config/yt-dlp could change
		// the output template or the format under us, and the resulting file
		// would not be where this code looks for it.
		"--ignore-config",
		"--no-colors",

		"--extract-audio",
		"--audio-format", strings.ToLower(o.Format),
		"--audio-quality", o.quality(),

		// One line per progress event rather than a redrawn carriage-return bar,
		// which is unparseable when piped.
		"--newline",
		"--progress-template", progressPrefix + "%(progress.downloaded_bytes)s/%(progress.total_bytes,progress.total_bytes_estimate)s",

		// Retries bounded. yt-dlp's default of 10 with backoff can sit on a dead
		// host for a very long time inside a slot another job is waiting for.
		"--retries", "3",
		"--fragment-retries", "3",
		"--socket-timeout", "30",

		"--paths", o.OutputDir,
		// The video ID, not the title. Titles contain slashes, NUL bytes, right-
		// to-left overrides and 300-character emoji strings; the ID is a short
		// opaque token, and the display name is applied when the file is served.
		"--output", "%(id)s.%(ext)s",
	}

	if o.EmbedMetadata {
		args = append(args, "--embed-metadata", "--embed-thumbnail")
	}
	return append(args, "--", o.URL)
}

func (o Options) quality() string {
	if o.Quality == "" {
		return "0"
	}
	return o.Quality
}

// SearchURL builds a yt-dlp search expression for the top n results.
//
// ytsearchN: is yt-dlp's own scheme and takes the query as plain text, so nothing
// needs escaping — but it does reach a process argument, so newlines are stripped
// to keep one query from becoming two.
func SearchURL(query string, n int) string {
	if n < 1 {
		n = 1
	}
	clean := strings.Join(strings.Fields(query), " ")
	return fmt.Sprintf("ytsearch%d:%s", n, clean)
}

// outputGlob is where a finished file is expected, given a video ID.
func outputGlob(dir, id, format string) string {
	return filepath.Join(dir, id+"."+strings.ToLower(format))
}
