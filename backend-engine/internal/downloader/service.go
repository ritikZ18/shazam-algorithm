package downloader

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/cache"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/resolve"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/ytdlp"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
)

// Fetcher retrieves one URL to a directory. Satisfied by *ytdlp.Runner, and by a
// stub in tests — nothing here should need a network or a real binary to be
// exercised.
type Fetcher interface {
	Download(ctx context.Context, opts ytdlp.Options, onProgress ytdlp.ProgressFunc) (ytdlp.Result, error)
}

// Verifier reports whether a downloaded file is the song that was asked for.
//
// Returns nil when it is, ErrVerificationFailed when it is demonstrably not, and
// any other error when the check could not be made. The distinction matters: a
// wrong recording means try the next candidate, while a decode that fell over
// says nothing about the file's identity.
type Verifier interface {
	Verify(ctx context.Context, path string, songID uint32) error
}

// Config wires the service to everything it needs.
type Config struct {
	Store    store.Storage
	Resolver *resolve.Resolver
	Fetcher  Fetcher
	Cache    *cache.Cache

	// Verifier checks the download is the right recording. Nil disables the
	// check, which is supported and not recommended: without it a wrong pick by
	// the resolver reaches the user as a file that plays and is not the song.
	Verifier Verifier

	// Format and Quality are the defaults for requests that do not specify.
	Format  string
	Quality string

	// Workers caps simultaneous downloads. Zero uses DefaultWorkers.
	Workers int

	// QueueDepth bounds how many jobs may wait. Zero uses DefaultQueueDepth.
	QueueDepth int

	// MaxAttempts caps how many candidates one job will try before giving up.
	// Zero uses DefaultMaxAttempts.
	MaxAttempts int

	// JobTTL is how long a finished job stays readable. Zero uses DefaultJobTTL.
	JobTTL time.Duration

	// DownloadTimeout bounds a single attempt. Zero uses yt-dlp's own default.
	DownloadTimeout time.Duration

	// TempDir is where downloads land before verification. Empty uses the system
	// temp directory. Worth setting to the same filesystem as the cache, so
	// storing a finished file is a rename rather than a copy.
	TempDir string

	// EmbedMetadata writes tags and cover art into the file.
	EmbedMetadata bool

	Logger *slog.Logger
}

const (
	// DefaultWorkers caps simultaneous downloads.
	//
	// Two, and low on purpose. Parallel yt-dlp processes are the fastest route to
	// a rate-limit block, and each one also spawns an ffmpeg that will happily
	// take a core to itself — on the modest machine this engine is designed to run
	// on, four concurrent downloads make the recognition endpoint slower than the
	// downloads they are racing.
	DefaultWorkers = 2

	// DefaultQueueDepth bounds the waiting list.
	DefaultQueueDepth = 64

	// DefaultMaxAttempts caps candidates tried per job.
	//
	// Three. Each attempt is a full download, so this is minutes of work and
	// somebody's bandwidth; if the top three ranked sources all fail or all
	// verify as the wrong recording, the shortlist is wrong and trying its tail
	// is not going to fix that.
	DefaultMaxAttempts = 3

	// DefaultJobTTL is how long a finished job remains readable.
	//
	// An hour: long enough that a client which lost its connection can come back
	// and find its download, short enough that the map does not accumulate a day
	// of history. The cached *file* outlives the job by design — the job is a
	// record of one request, the cache is the result.
	DefaultJobTTL = time.Hour
)

// Service runs downloads in the background.
//
// Background because a download takes ten to sixty seconds, which is far past
// what an HTTP request should hold open — a client that disconnects mid-download
// would otherwise kill work that a second client is about to ask for again.
type Service struct {
	cfg Config
	log *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc

	queue chan *job
	wg    sync.WaitGroup

	mu     sync.Mutex
	closed bool
	byID   map[string]*job

	// active indexes in-flight jobs by cache key, which is what makes two
	// simultaneous requests for the same track download it once. It holds only
	// running jobs: a finished one is answered from the cache, and a failed one
	// should be retried rather than have its failure replayed to everybody.
	active map[string]*job
}

// New starts a download service. Close it to stop the workers.
func New(cfg Config) (*Service, error) {
	switch {
	case cfg.Store == nil:
		return nil, errors.New("downloader: store is required")
	case cfg.Resolver == nil:
		return nil, errors.New("downloader: resolver is required")
	case cfg.Fetcher == nil:
		return nil, errors.New("downloader: fetcher is required")
	case cfg.Cache == nil:
		return nil, errors.New("downloader: cache is required")
	}

	if cfg.Format = normaliseFormat(cfg.Format, "mp3"); !ytdlp.SupportedFormats[cfg.Format] {
		return nil, fmt.Errorf("downloader: unsupported default format %q", cfg.Format)
	}
	if cfg.Workers <= 0 {
		cfg.Workers = DefaultWorkers
	}
	if cfg.QueueDepth <= 0 {
		cfg.QueueDepth = DefaultQueueDepth
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = DefaultMaxAttempts
	}
	if cfg.JobTTL <= 0 {
		cfg.JobTTL = DefaultJobTTL
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		cfg:    cfg,
		log:    cfg.Logger.With("component", "downloader"),
		ctx:    ctx,
		cancel: cancel,
		queue:  make(chan *job, cfg.QueueDepth),
		byID:   map[string]*job{},
		active: map[string]*job{},
	}

	s.wg.Add(cfg.Workers)
	for i := 0; i < cfg.Workers; i++ {
		go s.worker()
	}
	return s, nil
}

// Request enqueues a download and returns the job that will produce it.
//
// Returns immediately. Three outcomes share one shape: an already-cached file
// comes back as a job that is already ready, a request for something already
// downloading returns the job that is doing it, and anything else is queued. The
// caller polls the same way in all three cases, which is what keeps the client
// from having to know which one happened.
func (s *Service) Request(ctx context.Context, req Request) (Job, error) {
	format := normaliseFormat(req.Format, s.cfg.Format)
	if !ytdlp.SupportedFormats[format] {
		return Job{}, fmt.Errorf("%w: %q", ErrUnsupportedFormat, req.Format)
	}
	quality := strings.TrimSpace(req.Quality)
	if quality == "" {
		quality = s.cfg.Quality
	}

	// Confirm the song exists before doing anything else. Queueing a job for a
	// song that is not in the index means the caller finds out about their typo
	// a minute later, in a job status, instead of now.
	if _, err := s.cfg.Store.GetSong(ctx, req.SongID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Job{}, fmt.Errorf("%w: %d", ErrUnknownSong, req.SongID)
		}
		return Job{}, fmt.Errorf("downloader: reading song %d: %w", req.SongID, err)
	}

	key := cache.Key{SongID: req.SongID, Format: format, Quality: quality}
	s.sweep()

	id, err := newID()
	if err != nil {
		return Job{}, err
	}

	// The cache hit, before taking the lock for anything else: this is the common
	// case on a shared instance and it should not queue behind job bookkeeping.
	if path, ok := s.cfg.Cache.Get(key); ok {
		j := newJob(id, req, format, quality)
		j.succeed(path)

		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return Job{}, ErrClosed
		}
		s.byID[id] = j
		s.mu.Unlock()
		return j.snapshot(), nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return Job{}, ErrClosed
	}
	// Already downloading. The second caller joins the first rather than starting
	// a duplicate — same job ID, same progress, one yt-dlp process.
	if existing, ok := s.active[key.Name()]; ok {
		return existing.snapshot(), nil
	}

	j := newJob(id, req, format, quality)
	select {
	case s.queue <- j:
	default:
		// Full. Refused rather than queued, because every entry is a promise to
		// spawn a process and an unbounded queue turns a burst into an hour of
		// downloads nobody is waiting for any more.
		return Job{}, ErrBusy
	}

	s.byID[id] = j
	s.active[key.Name()] = j
	return j.snapshot(), nil
}

// Get returns a job by ID.
func (s *Service) Get(id string) (Job, error) {
	s.mu.Lock()
	j, ok := s.byID[id]
	s.mu.Unlock()

	if !ok {
		return Job{}, fmt.Errorf("%w: %s", ErrUnknownJob, id)
	}
	return j.snapshot(), nil
}

// Cancel stops a job. Cancelling a finished one is not an error.
func (s *Service) Cancel(id string) error {
	s.mu.Lock()
	j, ok := s.byID[id]
	s.mu.Unlock()

	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownJob, id)
	}
	j.markCancelled()
	return nil
}

// Jobs returns every job the service still remembers, newest first.
func (s *Service) Jobs() []Job {
	s.mu.Lock()
	jobs := make([]*job, 0, len(s.byID))
	for _, j := range s.byID {
		jobs = append(jobs, j)
	}
	s.mu.Unlock()

	out := make([]Job, len(jobs))
	for i, j := range jobs {
		out[i] = j.snapshot()
	}
	// Newest first, then by ID so the order is stable across calls when two jobs
	// were created inside the same clock tick.
	for i := 1; i < len(out); i++ {
		for k := i; k > 0; k-- {
			if out[k].CreatedAt.After(out[k-1].CreatedAt) ||
				(out[k].CreatedAt.Equal(out[k-1].CreatedAt) && out[k].ID < out[k-1].ID) {
				out[k], out[k-1] = out[k-1], out[k]
				continue
			}
			break
		}
	}
	return out
}

// Close stops the workers and waits for in-flight downloads to unwind.
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.queue)
	s.mu.Unlock()

	// Cancel after closing the queue, so workers drain what is queued as
	// cancelled rather than blocking on a channel that will never deliver.
	s.cancel()
	s.wg.Wait()
	return nil
}

// sweep forgets jobs that finished long enough ago that nobody is coming back
// for them.
func (s *Service) sweep() {
	cutoff := time.Now().Add(-s.cfg.JobTTL)

	s.mu.Lock()
	defer s.mu.Unlock()
	for id, j := range s.byID {
		j.mu.Lock()
		stale := j.state.Terminal() && j.updatedAt.Before(cutoff)
		j.mu.Unlock()
		if stale {
			delete(s.byID, id)
		}
	}
}

func (s *Service) worker() {
	defer s.wg.Done()
	for j := range s.queue {
		s.run(j)
	}
}

// run takes one job from queued to a terminal state.
func (s *Service) run(j *job) {
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()

	// The requester's context deliberately does not reach here. A client that
	// closes its tab should not kill a download a second client is already
	// waiting on; only Cancel and shutdown stop a job.
	if !j.setCancel(cancel) {
		s.finish(j)
		return
	}
	if err := s.ctx.Err(); err != nil {
		j.fail(ErrCancelled)
		s.finish(j)
		return
	}

	if err := s.execute(ctx, j); err != nil {
		j.fail(err)
		s.log.Warn("download failed",
			"job", j.id, "song", j.songID, "error", err, "attempts", j.attempts)
	}
	s.finish(j)
}

// finish drops the job from the active index so a later request retries rather
// than joining a job that is already over.
func (s *Service) finish(j *job) {
	key := cache.Key{SongID: j.songID, Format: j.format, Quality: j.quality}

	s.mu.Lock()
	if s.active[key.Name()] == j {
		delete(s.active, key.Name())
	}
	s.mu.Unlock()
}

func (s *Service) execute(ctx context.Context, j *job) error {
	song, err := s.cfg.Store.GetSong(ctx, j.songID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: %d", ErrUnknownSong, j.songID)
		}
		return fmt.Errorf("downloader: reading song %d: %w", j.songID, err)
	}

	j.setState(StateResolving)
	options, err := s.sources(ctx, song)
	if err != nil {
		return err
	}
	if len(options) == 0 {
		return ErrNoCandidate
	}
	j.setSources(options)

	attempts := min(len(options), s.cfg.MaxAttempts)
	var last error

	for i := 0; i < attempts; i++ {
		if err := ctx.Err(); err != nil {
			return ErrCancelled
		}
		j.startAttempt(i)

		path, err := s.attempt(ctx, j, options[i])
		if err == nil {
			j.succeed(path)
			return nil
		}
		last = err

		if errors.Is(err, ErrCancelled) || errors.Is(ctx.Err(), context.Canceled) {
			return ErrCancelled
		}
		if !Retryable(err) {
			return err
		}
		s.log.Info("candidate rejected, trying the next source",
			"job", j.id, "song", j.songID, "candidate", options[i].Candidate.ID, "reason", err)
	}

	if last == nil {
		last = ErrNoCandidate
	}
	return last
}

// attempt downloads and verifies one candidate.
func (s *Service) attempt(ctx context.Context, j *job, opt resolve.Option) (string, error) {
	// A directory per attempt, so a rejected download cannot be mistaken for the
	// next one's output — yt-dlp names files by video ID, but a partial file from
	// an interrupted run has no such guarantee.
	tmp, err := os.MkdirTemp(s.cfg.TempDir, "shazamdl-")
	if err != nil {
		return "", fmt.Errorf("downloader: preparing a working directory: %w", err)
	}
	defer os.RemoveAll(tmp)

	j.setState(StateDownloading)
	res, err := s.cfg.Fetcher.Download(ctx, ytdlp.Options{
		URL:           opt.Candidate.URL,
		OutputDir:     tmp,
		Format:        j.format,
		Quality:       j.quality,
		Timeout:       s.cfg.DownloadTimeout,
		EmbedMetadata: s.cfg.EmbedMetadata,
	}, j.setProgress)
	if err != nil {
		// The raw output goes to the log and no further. Everything above this
		// line sees a typed error.
		if res.Stderr != "" {
			s.log.Debug("yt-dlp output", "job", j.id, "stderr", res.Stderr)
		}
		return "", translate(err, res.Stderr)
	}

	if s.cfg.Verifier != nil {
		j.setState(StateVerifying)
		if err := s.cfg.Verifier.Verify(ctx, res.Path, j.songID); err != nil {
			if ctx.Err() != nil {
				return "", ErrCancelled
			}
			return "", err
		}
	}

	key := cache.Key{SongID: j.songID, Format: j.format, Quality: j.quality}
	path, err := s.cfg.Cache.Put(key, res.Path)
	if err != nil {
		return "", fmt.Errorf("downloader: caching the download: %w", err)
	}
	return path, nil
}

// sources builds the candidate list for a song, best first.
//
// The song's own recorded source goes first when there is one: it is the video
// the index was built from, so it is not a guess. Resolution still runs, because
// that source can have been removed since — and because the ranked shortlist is
// what a user sees when they want to pick for themselves.
func (s *Service) sources(ctx context.Context, song models.Song) ([]resolve.Option, error) {
	target := resolve.Target{
		Artist:   song.Artist,
		Title:    song.Title,
		Duration: time.Duration(song.Duration * float64(time.Second)),
	}

	var options []resolve.Option
	indexed := strings.TrimSpace(song.YouTubeID)
	if indexed != "" {
		options = append(options, resolve.Option{
			Candidate: resolve.Candidate{
				ID:       indexed,
				URL:      "https://www.youtube.com/watch?v=" + indexed,
				Title:    song.Title,
				Channel:  song.Artist,
				Duration: target.Duration,
			},
			Recommended: true,
			Why:         "the source this song was indexed from",
		})
	}

	resolved, err := s.cfg.Resolver.Resolve(ctx, target)
	if err != nil {
		if len(options) == 0 {
			return nil, fmt.Errorf("%w: %v", ErrNoCandidate, err)
		}
		// A search failure with a known source in hand is a degraded run, not a
		// failed one. The user loses the picker, not the download.
		s.log.Warn("resolution failed, falling back to the indexed source",
			"song", song.ID, "error", err)
		return options, nil
	}

	for _, o := range resolved {
		if o.Candidate.ID == indexed {
			continue
		}
		if indexed != "" {
			// Only one entry carries the recommendation, and it is the one that
			// was actually indexed.
			o.Recommended = false
		}
		options = append(options, o)
	}
	return options, nil
}
