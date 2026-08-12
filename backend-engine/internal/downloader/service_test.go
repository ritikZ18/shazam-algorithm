package downloader_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/cache"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/resolve"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/ytdlp"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/memory"
)

// --- stubs -------------------------------------------------------------------
//
// Everything the service talks to is an interface precisely so this file needs
// no network, no yt-dlp and no ffmpeg. A test suite that needs those runs
// nowhere, which means it runs never.

type stubSearch struct {
	results []resolve.Candidate
	err     error

	mu    sync.Mutex
	calls int
}

func (s *stubSearch) Search(_ context.Context, _ string, _ int) ([]resolve.Candidate, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.results, s.err
}

func (s *stubSearch) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// stubFetch writes a file and reports progress, or fails, per candidate ID.
type stubFetch struct {
	// fail maps a candidate ID onto the error its download returns.
	fail map[string]error
	// stderr maps a candidate ID onto the output that accompanies its failure.
	stderr map[string]string
	// delay makes a download take measurable time, for the concurrency tests.
	delay time.Duration

	mu        sync.Mutex
	requested []string
}

func (f *stubFetch) Download(ctx context.Context, opts ytdlp.Options, onProgress ytdlp.ProgressFunc) (ytdlp.Result, error) {
	id := candidateID(opts.URL)

	f.mu.Lock()
	f.requested = append(f.requested, id)
	f.mu.Unlock()

	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ytdlp.Result{}, ctx.Err()
		}
	}
	if onProgress != nil {
		onProgress(0.5)
	}

	if err, bad := f.fail[id]; bad {
		return ytdlp.Result{Stderr: f.stderr[id]}, err
	}

	path := filepath.Join(opts.OutputDir, id+"."+opts.Format)
	if err := os.WriteFile(path, []byte("audio for "+id), 0o644); err != nil {
		return ytdlp.Result{}, err
	}
	if onProgress != nil {
		onProgress(1)
	}
	return ytdlp.Result{Path: path}, nil
}

func (f *stubFetch) attempts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requested...)
}

func candidateID(url string) string {
	if _, after, found := strings.Cut(url, "v="); found {
		return after
	}
	return url
}

// stubVerify accepts a download only if its contents name an approved candidate.
type stubVerify struct {
	accept map[string]bool
	err    error

	mu    sync.Mutex
	calls int
}

func (v *stubVerify) Verify(_ context.Context, path string, _ uint32) error {
	v.mu.Lock()
	v.calls++
	v.mu.Unlock()

	if v.err != nil {
		return v.err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	id := strings.TrimPrefix(string(body), "audio for ")
	if v.accept != nil && !v.accept[id] {
		return fmt.Errorf("%w: it matched something else", downloader.ErrVerificationFailed)
	}
	return nil
}

// --- harness -----------------------------------------------------------------

type harness struct {
	svc      *downloader.Service
	store    *memory.Store
	search   *stubSearch
	fetch    *stubFetch
	verify   *stubVerify
	cache    *cache.Cache
	songID   uint32
	cacheDir string
}

func newHarness(t *testing.T, tune func(*downloader.Config)) *harness {
	t.Helper()

	st := memory.New()
	songID, err := st.RegisterSong(context.Background(), "Kashmir", "Led Zeppelin", "")
	if err != nil {
		t.Fatalf("registering the song: %v", err)
	}

	search := &stubSearch{results: []resolve.Candidate{
		{ID: "best", URL: "https://youtube.com/watch?v=best", Title: "Kashmir",
			Channel: "Led Zeppelin - Topic", Duration: 8*time.Minute + 32*time.Second, Views: 8_000_000},
		{ID: "second", URL: "https://youtube.com/watch?v=second", Title: "Led Zeppelin - Kashmir",
			Channel: "LedZeppelinVEVO", Duration: 8*time.Minute + 33*time.Second, Views: 50_000_000},
		{ID: "third", URL: "https://youtube.com/watch?v=third", Title: "Kashmir - Led Zeppelin",
			Channel: "music reups", Duration: 8*time.Minute + 31*time.Second, Views: 400_000},
	}}

	cacheDir := t.TempDir()
	c, err := cache.Open(cacheDir, 1<<20)
	if err != nil {
		t.Fatalf("opening the cache: %v", err)
	}

	h := &harness{
		store:    st,
		search:   search,
		fetch:    &stubFetch{fail: map[string]error{}, stderr: map[string]string{}},
		verify:   &stubVerify{},
		cache:    c,
		songID:   songID,
		cacheDir: cacheDir,
	}

	cfg := downloader.Config{
		Store:    st,
		Resolver: resolve.NewResolver(search),
		Fetcher:  h.fetch,
		Cache:    c,
		Verifier: h.verify,
		Format:   "mp3",
		Workers:  2,
		TempDir:  t.TempDir(),
		// Discarded: a failing download logs a warning, and a test that prints one
		// per case buries the failure that matters.
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if tune != nil {
		tune(&cfg)
	}

	svc, err := downloader.New(cfg)
	if err != nil {
		t.Fatalf("starting the service: %v", err)
	}
	t.Cleanup(func() { svc.Close() })

	h.svc = svc
	return h
}

// await polls a job to a terminal state.
func (h *harness) await(t *testing.T, id string) downloader.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, err := h.svc.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if job.State.Terminal() {
			return job
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("job %s never finished", id)
	return downloader.Job{}
}

// --- tests -------------------------------------------------------------------

func TestDownloadSucceeds(t *testing.T) {
	h := newHarness(t, nil)

	job, err := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if job.State != downloader.StateQueued {
		t.Errorf("a new job is %q, want queued", job.State)
	}

	done := h.await(t, job.ID)
	if done.State != downloader.StateReady {
		t.Fatalf("state %q, message %q", done.State, done.Message)
	}
	if done.Path == "" {
		t.Error("a ready job has no path")
	}
	if _, err := os.Stat(done.Path); err != nil {
		t.Errorf("the path a ready job reports does not exist: %v", err)
	}
	if done.Progress != 1 {
		t.Errorf("progress is %v on a finished job", done.Progress)
	}

	// The best-scoring candidate, not merely the first one the search returned.
	if got := h.fetch.attempts(); len(got) != 1 || got[0] != "best" {
		t.Errorf("downloaded %v, want [best]", got)
	}
}

// The shortlist the user's picker is built from. It has to be on the job, best
// first, and populated as soon as resolution finishes.
func TestJobCarriesTheShortlist(t *testing.T) {
	h := newHarness(t, nil)

	job, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	done := h.await(t, job.ID)

	if len(done.Sources) != 3 {
		t.Fatalf("%d sources on the job, want 3", len(done.Sources))
	}
	if !done.Sources[0].Recommended {
		t.Error("the first source is not marked recommended")
	}
	if done.Chosen != 0 {
		t.Errorf("chose index %d, want the recommended one", done.Chosen)
	}
	for i, s := range done.Sources {
		if s.Why == "" {
			t.Errorf("source %d has no explanation", i)
		}
		t.Logf("%d. %-7s %-22s %5.1f  %s", i+1, s.Candidate.ID, s.Candidate.Channel,
			s.Score.Total, s.Why)
	}
}

// The headline behaviour of this phase: the engine catches its own wrong pick
// and recovers from it without anyone being told a lie.
func TestVerificationRejectsWrongRecordingAndFallsThrough(t *testing.T) {
	h := newHarness(t, nil)
	// The top two candidates download fine and are the wrong recording. Only the
	// third is the song.
	h.verify.accept = map[string]bool{"third": true}

	job, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	done := h.await(t, job.ID)

	if done.State != downloader.StateReady {
		t.Fatalf("state %q, message %q", done.State, done.Message)
	}
	if done.Attempts != 3 {
		t.Errorf("%d attempts, want 3", done.Attempts)
	}
	if done.Chosen != 2 {
		t.Errorf("settled on index %d, want the third candidate", done.Chosen)
	}
	if got := h.fetch.attempts(); len(got) != 3 {
		t.Errorf("downloaded %v, want all three tried in order", got)
	}
	if !strings.Contains(string(mustRead(t, done.Path)), "third") {
		t.Error("the cached file is not the candidate that verified")
	}
}

// And the honest ending: when nothing verifies, nothing is handed over.
func TestNothingVerifiesMeansFailure(t *testing.T) {
	h := newHarness(t, nil)
	h.verify.accept = map[string]bool{} // reject everything

	job, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	done := h.await(t, job.ID)

	if done.State != downloader.StateFailed {
		t.Fatalf("state %q, want failed", done.State)
	}
	if !errors.Is(done.Err, downloader.ErrVerificationFailed) {
		t.Errorf("error is %v, want a verification failure", done.Err)
	}
	if done.Path != "" {
		t.Errorf("a failed job is offering a path: %q", done.Path)
	}
	if _, ok := h.cache.Get(cache.Key{SongID: h.songID, Format: "mp3"}); ok {
		t.Error("a file that never verified was cached")
	}
}

// MaxAttempts bounds the damage: each attempt is a full download and somebody's
// bandwidth.
func TestAttemptsAreBounded(t *testing.T) {
	h := newHarness(t, func(c *downloader.Config) { c.MaxAttempts = 2 })
	h.verify.accept = map[string]bool{}

	job, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	done := h.await(t, job.ID)

	if done.Attempts != 2 {
		t.Errorf("%d attempts against a cap of 2", done.Attempts)
	}
	if got := h.fetch.attempts(); len(got) != 2 {
		t.Errorf("%d downloads against a cap of 2: %v", len(got), got)
	}
}

// Two users asking for the same track download it once, and both watch the same
// job. Run under -race.
func TestConcurrentRequestsDownloadOnce(t *testing.T) {
	h := newHarness(t, func(c *downloader.Config) { c.Workers = 4 })
	h.fetch.delay = 40 * time.Millisecond

	const callers = 8
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		ids = map[string]int{}
	)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job, err := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
			if err != nil {
				t.Errorf("Request: %v", err)
				return
			}
			mu.Lock()
			ids[job.ID]++
			mu.Unlock()
		}()
	}
	wg.Wait()

	if len(ids) != 1 {
		t.Errorf("%d distinct jobs for one song, want 1: %v", len(ids), ids)
	}
	for id := range ids {
		if done := h.await(t, id); done.State != downloader.StateReady {
			t.Fatalf("state %q, message %q", done.State, done.Message)
		}
	}
	if got := h.fetch.attempts(); len(got) != 1 {
		t.Errorf("%d downloads for one song: %v", len(got), got)
	}
	if h.search.count() != 1 {
		t.Errorf("%d searches for one song", h.search.count())
	}
}

// A cached file answers immediately, without a search or a process.
func TestCacheHitSkipsTheDownload(t *testing.T) {
	h := newHarness(t, nil)

	first, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	h.await(t, first.ID)

	second, err := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	if err != nil {
		t.Fatalf("second Request: %v", err)
	}
	if second.State != downloader.StateReady {
		t.Errorf("a cached song came back as %q, want ready immediately", second.State)
	}
	if second.ID == first.ID {
		t.Error("the second request reused the finished job rather than answering from the cache")
	}
	if got := h.fetch.attempts(); len(got) != 1 {
		t.Errorf("%d downloads across two requests: %v", len(got), got)
	}
}

// Different formats are different files. A cache that ignored that would serve
// whichever was fetched first.
func TestFormatIsPartOfTheIdentity(t *testing.T) {
	h := newHarness(t, nil)

	mp3, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID, Format: "mp3"})
	h.await(t, mp3.ID)
	flac, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID, Format: "flac"})
	done := h.await(t, flac.ID)

	if done.State != downloader.StateReady {
		t.Fatalf("state %q, message %q", done.State, done.Message)
	}
	if got := h.fetch.attempts(); len(got) != 2 {
		t.Errorf("%d downloads for two formats: %v", len(got), got)
	}
	if !strings.HasSuffix(done.Path, ".flac") {
		t.Errorf("the flac request produced %q", done.Path)
	}
}

// Every failure mode reaches the user as something they can act on, and yt-dlp's
// own output reaches them never.
func TestTypedErrorsNeverLeakRawOutput(t *testing.T) {
	tests := []struct {
		name    string
		stderr  string
		want    error
		retried bool
	}{
		{
			name:    "removed video",
			stderr:  "ERROR: [youtube] abc123: Video unavailable. This video has been removed by the uploader",
			want:    downloader.ErrNotFound,
			retried: true,
		},
		{
			name:    "geo-blocked",
			stderr:  "ERROR: [youtube] abc123: The uploader has not made this video available in your country",
			want:    downloader.ErrGeoBlocked,
			retried: true,
		},
		{
			name:    "age gate",
			stderr:  "ERROR: [youtube] abc123: Sign in to confirm your age. This video may be inappropriate for some users.",
			want:    downloader.ErrAgeRestricted,
			retried: true,
		},
		{
			name:   "rate limited",
			stderr: "ERROR: unable to download video data: HTTP Error 429: Too Many Requests",
			want:   downloader.ErrThrottled,
		},
		{
			name:   "extractor rotted",
			stderr: "ERROR: [youtube] abc123: Unable to extract player response; please report this issue on https://github.com/yt-dlp/yt-dlp/issues",
			want:   downloader.ErrExtractorOutdated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil)
			// Every candidate fails the same way, so the job runs out of sources
			// rather than succeeding on the second one.
			for _, id := range []string{"best", "second", "third"} {
				h.fetch.fail[id] = &ytdlp.ExitError{Err: errors.New("exit status 1"), Stderr: tt.stderr}
				h.fetch.stderr[id] = tt.stderr
			}

			job, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
			done := h.await(t, job.ID)

			if done.State != downloader.StateFailed {
				t.Fatalf("state %q, want failed", done.State)
			}
			if !errors.Is(done.Err, tt.want) {
				t.Errorf("got %v, want %v", done.Err, tt.want)
			}

			// The user-facing message is a sentence, not a stack trace.
			if done.Message == "" {
				t.Error("no message for the user")
			}
			for _, leak := range []string{"ERROR:", "yt-dlp/yt-dlp", "[youtube]", "abc123"} {
				if strings.Contains(done.Message, leak) {
					t.Errorf("the message shown to a user contains %q: %q", leak, done.Message)
				}
			}

			// Retryable failures are properties of the candidate, so the job
			// should have moved on to the next source before giving up.
			if got := len(h.fetch.attempts()); tt.retried && got < 2 {
				t.Errorf("a retryable failure stopped after %d attempt(s)", got)
			} else if !tt.retried && got != 1 {
				t.Errorf("a failure of this machine was retried %d times", got)
			}
			t.Logf("%-18s → %v\n%18s   %q", tt.name, tt.want, "", done.Message)
		})
	}
}

// The source the index was built from is not a guess, so it goes first.
func TestIndexedSourceIsPreferred(t *testing.T) {
	h := newHarness(t, nil)
	known, err := h.store.RegisterSong(context.Background(), "Ramble On", "Led Zeppelin", "knownid")
	if err != nil {
		t.Fatal(err)
	}

	job, _ := h.svc.Request(context.Background(), downloader.Request{SongID: known})
	done := h.await(t, job.ID)

	if done.State != downloader.StateReady {
		t.Fatalf("state %q, message %q", done.State, done.Message)
	}
	if got := h.fetch.attempts(); len(got) != 1 || got[0] != "knownid" {
		t.Errorf("downloaded %v, want the indexed source first", got)
	}
	if len(done.Sources) == 0 || done.Sources[0].Candidate.ID != "knownid" {
		t.Error("the indexed source is not the first option offered")
	}
	// The search still ran: the picker needs alternatives, and the indexed
	// source can have been removed since.
	if h.search.count() != 1 {
		t.Errorf("%d searches — the alternatives were never fetched", h.search.count())
	}
	if len(done.Sources) < 2 {
		t.Errorf("%d options offered; a known source should not remove the choice", len(done.Sources))
	}
}

func TestNoCandidateIsAnHonestFailure(t *testing.T) {
	h := newHarness(t, nil)
	// Everything a search can return is a different recording.
	h.search.results = []resolve.Candidate{
		{ID: "a", URL: "https://youtube.com/watch?v=a", Title: "Kashmir (Live at Knebworth)",
			Channel: "Led Zeppelin - Topic", Duration: 8*time.Minute + 32*time.Second},
		{ID: "b", URL: "https://youtube.com/watch?v=b", Title: "Kashmir Cover",
			Channel: "someone", Duration: 8*time.Minute + 32*time.Second},
	}

	job, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	done := h.await(t, job.ID)

	if done.State != downloader.StateFailed {
		t.Fatalf("state %q, want failed", done.State)
	}
	if !errors.Is(done.Err, downloader.ErrNoCandidate) {
		t.Errorf("error is %v, want no candidate", done.Err)
	}
	if len(h.fetch.attempts()) != 0 {
		t.Error("something was downloaded despite every candidate being a different recording")
	}
}

func TestUnknownSongIsRefusedImmediately(t *testing.T) {
	h := newHarness(t, nil)

	_, err := h.svc.Request(context.Background(), downloader.Request{SongID: 9999})
	if !errors.Is(err, downloader.ErrUnknownSong) {
		t.Errorf("got %v, want ErrUnknownSong at request time", err)
	}
	if len(h.fetch.attempts()) != 0 {
		t.Error("a job was started for a song that is not in the index")
	}
}

func TestUnsupportedFormatIsRefused(t *testing.T) {
	h := newHarness(t, nil)

	_, err := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID, Format: "exe"})
	if !errors.Is(err, downloader.ErrUnsupportedFormat) {
		t.Errorf("got %v, want ErrUnsupportedFormat", err)
	}
}

// The queue refuses rather than growing without limit: every entry is a promise
// to spawn a process.
func TestQueueFullReturnsBusy(t *testing.T) {
	h := newHarness(t, func(c *downloader.Config) {
		c.Workers = 1
		c.QueueDepth = 1
	})
	h.fetch.delay = time.Second

	ctx := context.Background()
	var busy error
	for i := 2; i < 40 && busy == nil; i++ {
		id, err := h.store.RegisterSong(ctx, fmt.Sprintf("Song %d", i), "Artist", "")
		if err != nil {
			t.Fatal(err)
		}
		_, busy = h.svc.Request(ctx, downloader.Request{SongID: id})
	}

	if !errors.Is(busy, downloader.ErrBusy) {
		t.Errorf("got %v, want ErrBusy once the queue filled", busy)
	}
}

func TestCancel(t *testing.T) {
	h := newHarness(t, nil)
	h.fetch.delay = 2 * time.Second

	job, err := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if err := h.svc.Cancel(job.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}

	done := h.await(t, job.ID)
	if done.State != downloader.StateCancelled {
		t.Errorf("state %q, want cancelled", done.State)
	}
	if done.Path != "" {
		t.Errorf("a cancelled job is offering a path: %q", done.Path)
	}

	if err := h.svc.Cancel("nope"); !errors.Is(err, downloader.ErrUnknownJob) {
		t.Errorf("cancelling an unknown job gave %v", err)
	}
}

// A client that closes its tab must not kill a download somebody else is
// waiting on.
func TestRequesterContextDoesNotBoundTheJob(t *testing.T) {
	h := newHarness(t, nil)
	h.fetch.delay = 60 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	job, err := h.svc.Request(ctx, downloader.Request{SongID: h.songID})
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	cancel()

	if done := h.await(t, job.ID); done.State != downloader.StateReady {
		t.Errorf("state %q — the requester leaving killed the download", done.State)
	}
}

func TestProgressReachesTheJob(t *testing.T) {
	h := newHarness(t, nil)
	h.fetch.delay = 80 * time.Millisecond

	job, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})

	var seen []float64
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, err := h.svc.Get(job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Progress > 0 {
			seen = append(seen, got.Progress)
		}
		if got.State.Terminal() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if len(seen) == 0 {
		t.Fatal("progress never moved off zero")
	}
	for i, p := range seen {
		if p < 0 || p > 1 {
			t.Errorf("progress[%d] is %v, outside 0..1", i, p)
		}
	}
}

func TestJobsListAndGet(t *testing.T) {
	h := newHarness(t, nil)

	job, _ := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID})
	h.await(t, job.ID)

	if _, err := h.svc.Get("missing"); !errors.Is(err, downloader.ErrUnknownJob) {
		t.Errorf("Get on an unknown ID gave %v", err)
	}
	jobs := h.svc.Jobs()
	if len(jobs) != 1 || jobs[0].ID != job.ID {
		t.Errorf("Jobs returned %d entries", len(jobs))
	}
}

func TestClosedServiceRefusesWork(t *testing.T) {
	h := newHarness(t, nil)
	if err := h.svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Idempotent: shutdown paths get called twice more often than anyone expects.
	if err := h.svc.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, err := h.svc.Request(context.Background(), downloader.Request{SongID: h.songID}); !errors.Is(err, downloader.ErrClosed) {
		t.Errorf("got %v, want ErrClosed", err)
	}
}

func TestNewValidatesItsWiring(t *testing.T) {
	base := func() downloader.Config {
		c, _ := cache.Open(t.TempDir(), 1<<20)
		return downloader.Config{
			Store:    memory.New(),
			Resolver: resolve.NewResolver(&stubSearch{}),
			Fetcher:  &stubFetch{},
			Cache:    c,
		}
	}

	tests := map[string]func(*downloader.Config){
		"no store":    func(c *downloader.Config) { c.Store = nil },
		"no resolver": func(c *downloader.Config) { c.Resolver = nil },
		"no fetcher":  func(c *downloader.Config) { c.Fetcher = nil },
		"no cache":    func(c *downloader.Config) { c.Cache = nil },
		"bad format":  func(c *downloader.Config) { c.Format = "docx" },
	}
	for name, break_ := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := base()
			break_(&cfg)
			svc, err := downloader.New(cfg)
			if err == nil {
				svc.Close()
				t.Error("started with an incomplete configuration")
			}
		})
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return b
}
