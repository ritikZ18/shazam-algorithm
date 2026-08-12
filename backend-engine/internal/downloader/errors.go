package downloader

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/ytdlp"
)

// The failure modes a download actually has.
//
// These exist because "it didn't work" is not an answer anyone can act on, and
// because the right response differs completely between them: a geo-block needs a
// different source, an age gate needs credentials, a removed video needs
// re-resolution, and an out-of-date yt-dlp needs the operator. Surfacing raw
// stderr instead pushes that triage onto the user, who has no idea what an
// extractor is.
var (
	// ErrNotFound means the video is gone — deleted, private, or never existed.
	ErrNotFound = errors.New("downloader: the source is no longer available")

	// ErrGeoBlocked means the video is not available from this machine's country.
	ErrGeoBlocked = errors.New("downloader: the source is blocked in this region")

	// ErrAgeRestricted means the source needs a signed-in account.
	ErrAgeRestricted = errors.New("downloader: the source is age-restricted")

	// ErrThrottled means the host is rate-limiting us. Back off; do not retry in
	// a tight loop, which is how a slow download becomes a blocked IP.
	ErrThrottled = errors.New("downloader: rate-limited by the source")

	// ErrExtractorOutdated means yt-dlp cannot parse the site any more.
	//
	// This is maintenance, not a bug in this code. Extractors chase YouTube's
	// changes and a pinned version eventually stops working; the fix is to bump
	// YTDLP_VERSION, which is why the version is reported in /api/v1/stats.
	ErrExtractorOutdated = errors.New("downloader: yt-dlp is out of date for this source")

	// ErrToolMissing means yt-dlp or ffmpeg is not installed.
	ErrToolMissing = errors.New("downloader: yt-dlp is not installed")

	// ErrTimeout means the download exceeded its deadline.
	ErrTimeout = errors.New("downloader: the download timed out")

	// ErrNoCandidate means resolution found nothing worth downloading — either
	// the search returned nothing, or everything it returned was a live version,
	// a cover, or some other recording that is not the one indexed.
	ErrNoCandidate = errors.New("downloader: no usable source found for this song")

	// ErrVerificationFailed means the downloaded audio does not fingerprint as
	// the song that was asked for. The resolver picked the wrong video.
	ErrVerificationFailed = errors.New("downloader: the downloaded audio is not this song")

	// ErrCancelled means the job was cancelled or the service is shutting down.
	ErrCancelled = errors.New("downloader: cancelled")

	// ErrUnknownSong means the requested song is not in the index. A caller
	// mistake rather than a download failure, and reported at request time so the
	// typo surfaces immediately instead of a minute later in a job status.
	ErrUnknownSong = errors.New("downloader: no such song in the index")

	// ErrUnsupportedFormat means the requested container is not one we produce.
	ErrUnsupportedFormat = errors.New("downloader: unsupported audio format")
)

// translate turns whatever the fetcher returned into one of the errors above.
//
// The boundary where yt-dlp's vocabulary stops. Above this line the rest of the
// program reasons in terms of "geo-blocked" and "removed"; below it there is a
// process exit status and a page of stderr, and the two must not be confused —
// which is why every path here produces a typed error even when the mapping is a
// guess, and the raw text only ever travels as wrapped detail for the log.
func translate(err error, stderr string) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, context.Canceled):
		return ErrCancelled
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, ytdlp.ErrRunTimeout):
		return fmt.Errorf("%w: %v", ErrTimeout, err)
	case errors.Is(err, ytdlp.ErrNotInstalled):
		return fmt.Errorf("%w: %v", ErrToolMissing, err)
	}

	// An exit status carries the explanation in its output, so classification
	// happens there. Anything the patterns do not recognise is still a failed
	// download; it just does not get a specific recovery path.
	var exit *ytdlp.ExitError
	if errors.As(err, &exit) {
		return classifyStderr(exit.Stderr, ErrDownloadFailed)
	}
	if stderr != "" {
		return classifyStderr(stderr, ErrDownloadFailed)
	}
	return fmt.Errorf("%w: %v", ErrDownloadFailed, err)
}

// ErrDownloadFailed is the fallback: something went wrong and none of the known
// patterns explain it. Deliberately not retryable — retrying a failure nobody
// understands just spends the same minutes again.
var ErrDownloadFailed = errors.New("downloader: the download failed")

// stderrPattern maps a yt-dlp diagnostic onto a typed error.
//
// Matched case-insensitively on substrings rather than parsed, because yt-dlp's
// messages are not a stable interface — they are prose, and they change between
// versions. A missed pattern degrades to a generic failure, which is acceptable;
// a wrong pattern would send the caller down the wrong recovery path, which is
// not. So each is specific enough to be unambiguous.
type stderrPattern struct {
	needles []string
	err     error
}

var stderrPatterns = []stderrPattern{
	// Order matters: the more specific ones first, because several of these
	// messages also contain the word "unavailable".
	{[]string{"sign in to confirm your age", "age-restricted", "age restricted", "confirm you're not a bot"}, ErrAgeRestricted},
	// "in your country" rather than the three full sentences it appears in.
	// yt-dlp phrases this at least four ways — "not available in your country",
	// "the uploader has not made this video available in your country", "who has
	// blocked it in your country on copyright grounds" — and matching each in full
	// is a list that goes out of date silently. The fragment appears in nothing
	// else, and it sits above the ErrNotFound patterns on purpose: the copyright
	// variant also says "Video unavailable", and the country is the more useful
	// half of that answer.
	{[]string{"in your country", "geo restricted", "geo-restricted", "not available from your location"}, ErrGeoBlocked},
	{[]string{"http error 429", "too many requests", "rate-limit", "rate limit"}, ErrThrottled},
	{[]string{"video unavailable", "this video is unavailable", "video has been removed", "private video", "does not exist", "http error 404", "account associated with this video has been terminated"}, ErrNotFound},
	{[]string{"unable to extract", "unsupported url", "please report this issue", "extractor", "update to the latest version"}, ErrExtractorOutdated},
	{[]string{"executable not found", "no such file or directory"}, ErrToolMissing},
}

// classifyStderr maps yt-dlp's output onto a typed error.
//
// The raw text is kept as the wrapped detail so an operator reading logs can
// still see what actually happened; it is the *user-facing* layer that must never
// see it.
func classifyStderr(stderr string, fallback error) error {
	lower := strings.ToLower(stderr)
	for _, p := range stderrPatterns {
		for _, needle := range p.needles {
			if strings.Contains(lower, needle) {
				return fmt.Errorf("%w: %s", p.err, firstDiagnostic(stderr))
			}
		}
	}
	if fallback == nil {
		return nil
	}
	return fmt.Errorf("%w: %s", fallback, firstDiagnostic(stderr))
}

// errorLine matches yt-dlp's own error prefix.
var errorLine = regexp.MustCompile(`(?i)^\s*(ERROR|WARNING):\s*`)

// firstDiagnostic reduces yt-dlp's output to the one line worth reading.
//
// A failed run emits progress, warnings about formats, and a stack trace. The
// line that says what went wrong is the one prefixed ERROR, and if there is none,
// the last non-empty line is the best guess.
func firstDiagnostic(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")

	for _, l := range lines {
		if errorLine.MatchString(l) {
			return truncate(strings.TrimSpace(errorLine.ReplaceAllString(l, "")), 200)
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return truncate(l, 200)
		}
	}
	return "no output"
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

// Retryable reports whether trying a different source could succeed.
//
// Geo-blocks, removals and wrong-video verification failures are all properties
// of the candidate, so another candidate may work. Throttling and a missing tool
// are properties of this machine, and retrying just burns quota.
func Retryable(err error) bool {
	switch {
	case errors.Is(err, ErrNotFound),
		errors.Is(err, ErrGeoBlocked),
		errors.Is(err, ErrAgeRestricted),
		errors.Is(err, ErrVerificationFailed):
		return true
	default:
		return false
	}
}
