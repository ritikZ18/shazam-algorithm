package downloader

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/resolve"
)

// State is where a download has got to.
//
// A state machine rather than a boolean, because a download takes ten to sixty
// seconds and "still working" is not an answer a user will accept for that long.
// Each state names a distinct kind of waiting: resolving is a search, downloading
// has a progress fraction, verifying is the engine checking its own work. A
// client that shows the state shows something true at every moment.
type State string

const (
	StateQueued      State = "queued"
	StateResolving   State = "resolving"
	StateDownloading State = "downloading"
	StateVerifying   State = "verifying"
	StateReady       State = "ready"
	StateFailed      State = "failed"
	StateCancelled   State = "cancelled"
)

// Terminal reports whether a state will never change again.
func (s State) Terminal() bool {
	switch s {
	case StateReady, StateFailed, StateCancelled:
		return true
	}
	return false
}

// Job is a snapshot of one download.
//
// A snapshot, and by value, because the live job is mutated by a worker
// goroutine while HTTP handlers read it. Handing out a pointer would be a data
// race that shows up as a torn read under load and never in a test — the state
// says ready and the path is still empty.
type Job struct {
	ID     string
	SongID uint32

	Format  string
	Quality string

	State State

	// Progress is the download fraction, 0..1. It covers the transfer only, not
	// resolution or verification: a single bar spanning three stages of wildly
	// different and unknowable durations is a bar that lies. State says which
	// stage; this says how far through the one that has a measurable length.
	Progress float64

	// Path is the finished file, set when State is StateReady.
	Path string

	// Err is the typed failure, for callers that can act on it — see Retryable.
	Err error

	// Message is the same failure written for a person. Never raw yt-dlp output.
	Message string

	// Sources is the ranked shortlist resolution produced, best first.
	//
	// Exposed rather than kept internal because it is the honest answer to "why
	// this file?", and because when the engine picks wrong the user can see what
	// else was available and choose. It is populated as soon as resolution
	// finishes, so a client can show the list while the download is still running.
	Sources []resolve.Option

	// Chosen indexes Sources: which candidate produced this file, or is being
	// tried now. -1 before resolution finishes.
	Chosen int

	// Attempts counts candidates tried. More than one means verification caught a
	// wrong recording and the job fell through to the next source.
	Attempts int

	CreatedAt time.Time
	UpdatedAt time.Time
}

// SongTitle and SongArtist for the served filename travel separately, looked up
// at serve time from the store: a job that has been sitting in the map for an
// hour should not be serving a title that has since been corrected.

// Request asks for one song in one format.
type Request struct {
	SongID uint32

	// Format is the audio container. Empty uses the service default.
	Format string

	// Quality is yt-dlp's --audio-quality. Empty uses the service default.
	Quality string
}

// ErrBusy means the queue is full.
//
// Returned rather than blocking, and rather than growing the queue without
// limit. Every queued job is a promise to spawn a yt-dlp process, and a queue
// that accepts everything under load turns a slow afternoon into an hour of
// downloads nobody is still waiting for.
var ErrBusy = errors.New("downloader: too many downloads queued")

// ErrUnknownJob means no job has that ID — it never existed, or it has aged out.
var ErrUnknownJob = errors.New("downloader: no such download")

// ErrClosed means the service is shutting down.
var ErrClosed = errors.New("downloader: service is closed")

// job is the live, mutable state behind a Job.
type job struct {
	mu sync.Mutex

	id      string
	songID  uint32
	format  string
	quality string

	state    State
	progress float64
	path     string
	err      error
	message  string

	sources  []resolve.Option
	chosen   int
	attempts int

	createdAt time.Time
	updatedAt time.Time

	// cancel stops this job's work. Nil until a worker picks it up, which is why
	// cancelling a queued job sets the state and lets the worker notice rather
	// than reaching for a function that is not there yet.
	cancel context.CancelFunc
}

func newJob(id string, req Request, format, quality string) *job {
	now := time.Now()
	return &job{
		id:        id,
		songID:    req.SongID,
		format:    format,
		quality:   quality,
		state:     StateQueued,
		chosen:    -1,
		createdAt: now,
		updatedAt: now,
	}
}

// snapshot copies the job for a reader.
func (j *job) snapshot() Job {
	j.mu.Lock()
	defer j.mu.Unlock()

	out := Job{
		ID:        j.id,
		SongID:    j.songID,
		Format:    j.format,
		Quality:   j.quality,
		State:     j.state,
		Progress:  j.progress,
		Path:      j.path,
		Err:       j.err,
		Message:   j.message,
		Chosen:    j.chosen,
		Attempts:  j.attempts,
		CreatedAt: j.createdAt,
		UpdatedAt: j.updatedAt,
	}
	if len(j.sources) > 0 {
		// Copied, not aliased. resolve.Option is all value types, so one copy of
		// the backing array is enough to stop a caller ranging over a slice the
		// worker is still appending to.
		out.Sources = make([]resolve.Option, len(j.sources))
		copy(out.Sources, j.sources)
	}
	return out
}

func (j *job) setState(s State) {
	j.mu.Lock()
	defer j.mu.Unlock()
	// A cancelled job stays cancelled. The worker can be mid-download when the
	// cancel lands, and the next stage transition would otherwise overwrite the
	// only record of why it stopped.
	if j.state == StateCancelled {
		return
	}
	j.state = s
	j.updatedAt = time.Now()
}

func (j *job) setProgress(f float64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.progress = f
	j.updatedAt = time.Now()
}

func (j *job) setSources(opts []resolve.Option) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.sources = opts
	j.updatedAt = time.Now()
}

func (j *job) startAttempt(index int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.chosen = index
	j.attempts++
	j.progress = 0
	j.updatedAt = time.Now()
}

func (j *job) succeed(path string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state == StateCancelled {
		return
	}
	j.state, j.path, j.progress = StateReady, path, 1
	j.err, j.message = nil, ""
	j.updatedAt = time.Now()
}

func (j *job) fail(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state == StateCancelled {
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, ErrCancelled) {
		j.state = StateCancelled
	} else {
		j.state = StateFailed
	}
	j.err, j.message = err, Explain(err)
	j.updatedAt = time.Now()
}

func (j *job) markCancelled() {
	j.mu.Lock()
	if j.state.Terminal() {
		j.mu.Unlock()
		return
	}
	j.state = StateCancelled
	j.err, j.message = ErrCancelled, Explain(ErrCancelled)
	j.updatedAt = time.Now()
	cancel := j.cancel
	j.mu.Unlock()

	// Outside the lock: cancel unblocks the worker, which will immediately try to
	// take this same mutex on its way to recording the failure.
	if cancel != nil {
		cancel()
	}
}

func (j *job) setCancel(c context.CancelFunc) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state == StateCancelled {
		return false
	}
	j.cancel = c
	return true
}

// newID returns an opaque job identifier.
//
// From crypto/rand rather than a counter, because the ID appears in a URL that
// serves a file. A sequential ID would let anyone holding one enumerate every
// other download on the instance, which on a shared engine is other people's.
func newID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("downloader: generating job id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// Explain renders a failure as a sentence for a person.
//
// The typed errors already read reasonably, so this mostly strips the package
// prefix and adds the one piece of advice each failure has. What it never does is
// pass through the wrapped detail, which is yt-dlp's stderr — that belongs in the
// log, where an operator can see it, and nowhere near a user who has no idea what
// an extractor is.
func Explain(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNoCandidate):
		return "No source could be found for this song."
	case errors.Is(err, ErrVerificationFailed):
		return "The audio that came back is a different recording."
	case errors.Is(err, ErrNotFound):
		return "The source is no longer available."
	case errors.Is(err, ErrGeoBlocked):
		return "The source is blocked in this region."
	case errors.Is(err, ErrAgeRestricted):
		return "The source is age-restricted and needs a signed-in account."
	case errors.Is(err, ErrThrottled):
		return "The source is rate-limiting us. Try again in a few minutes."
	case errors.Is(err, ErrExtractorOutdated):
		return "yt-dlp is out of date for this source and needs updating."
	case errors.Is(err, ErrToolMissing):
		return "yt-dlp is not installed on the engine."
	case errors.Is(err, ErrTimeout):
		return "The download took too long and was stopped."
	case errors.Is(err, ErrCancelled):
		return "The download was cancelled."
	default:
		return "The download failed."
	}
}

// normaliseFormat lowercases and defaults a requested format.
func normaliseFormat(format, def string) string {
	if f := strings.ToLower(strings.TrimSpace(format)); f != "" {
		return f
	}
	return def
}
