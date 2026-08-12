// Package ingest fills the index from a directory of audio.
//
// The shape is dictated by where the time goes. Fingerprinting is CPU-bound and
// parallelises cleanly; database writes serialise whatever you do. So this runs N
// fingerprint workers feeding a channel and exactly one writer draining it. Every
// worker opening its own transaction would be slower, not faster — SQLite would
// serialise them anyway and add lock contention on top.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/matcher"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
)

// Status is what happened to one file.
type Status string

const (
	// StatusIndexed means the file was fingerprinted and stored.
	StatusIndexed Status = "indexed"
	// StatusSkipped means the song was already fully indexed.
	StatusSkipped Status = "skipped"
	// StatusRepaired means a song existed with no fingerprints — an earlier run
	// killed between registering it and storing them — and was redone.
	StatusRepaired Status = "repaired"
	// StatusReplaced means -force removed an existing entry and rebuilt it.
	StatusReplaced Status = "replaced"
	// StatusFailed means the file could not be indexed. The run continues.
	StatusFailed Status = "failed"
	// StatusInterrupted means the run was cancelled while this file was in
	// flight. Nothing was written, so a later run picks it up normally.
	//
	// Distinct from StatusFailed on purpose. Counting an interruption as a
	// failure puts "1 failed: context canceled" in the summary of every ctrl-c,
	// which trains the reader to ignore the failure count — the one number that
	// has to keep meaning something.
	StatusInterrupted Status = "interrupted"
)

// Event reports one file's outcome, as it happens.
//
// Delivered from the single writer goroutine, so a callback needs no locking of
// its own and events arrive in a stable order.
type Event struct {
	Path   string
	Name   TrackName
	Status Status
	Hashes int
	Err    error

	// Index is 1-based and counts files reached, not files succeeded.
	Index, Total int
	Elapsed      time.Duration
}

// Failure is one file that could not be indexed.
type Failure struct {
	Path string
	Err  error
}

// Result summarises a run.
type Result struct {
	Total    int
	Indexed  int
	Skipped  int
	Repaired int
	Replaced int
	Failed   int
	// Interrupted counts files in flight when the run was cancelled. Nothing was
	// written for them and a later run indexes them normally.
	Interrupted int

	// Hashes is the total stored across every file in this run.
	Hashes int64
	// FromFilenames counts files whose artist and title were guessed from the
	// filename because tags were missing or blank. High numbers mean the index's
	// metadata is largely invented, which matters once matches are shown to
	// people.
	FromFilenames int

	Elapsed  time.Duration
	Failures []Failure
}

// SongsPerMinute is the throughput figure the plan puts a floor under.
func (r Result) SongsPerMinute() float64 {
	if r.Elapsed <= 0 {
		return 0
	}
	return float64(r.Indexed+r.Repaired+r.Replaced) / r.Elapsed.Minutes()
}

// Options tunes a run. The zero value is a sensible run.
type Options struct {
	// Workers is the number of concurrent fingerprinters. Zero means NumCPU.
	Workers int

	// Force rebuilds songs that are already indexed.
	Force bool

	// Progress is called once per file, from a single goroutine. May be nil.
	Progress func(Event)
}

func (o Options) workers() int {
	if o.Workers > 0 {
		return o.Workers
	}
	// Fingerprinting is CPU-bound, so one per core. Not more: the extra
	// goroutines would contend for the same cores while each holding a decoded
	// recording in memory.
	return runtime.NumCPU()
}

// Service indexes audio into a store.
type Service struct {
	store store.Storage
	cfg   config.Config
}

// New builds a Service.
func New(s store.Storage, cfg config.Config) *Service {
	return &Service{store: s, cfg: cfg}
}

// Directory indexes every audio file under root.
//
// One unreadable file does not end the run. A directory of music reliably
// contains something that is not music, something truncated, and something whose
// extension lies — collecting those and reporting them at the end is the
// difference between a usable tool and one that has to be babysat.
//
// Cancelling the context stops the run and returns what completed. Nothing is
// left half-written: a song is registered and fingerprinted inside one writer
// step, and if the second part fails the first is rolled back.
func (s *Service) Directory(ctx context.Context, root string, opts Options) (Result, error) {
	start := time.Now()

	paths, err := FindAudio(ctx, root)
	if err != nil {
		return Result{}, err
	}
	result := Result{Total: len(paths), Elapsed: time.Since(start)}
	if len(paths) == 0 {
		return result, nil
	}

	tasks := make(chan string)
	outcomes := make(chan outcome, opts.workers())

	// Feed the workers. Stops early on cancellation so a ctrl-c does not have to
	// wait for the whole list to be queued.
	go func() {
		defer close(tasks)
		for _, p := range paths {
			select {
			case tasks <- p:
			case <-ctx.Done():
				return
			}
		}
	}()

	var wg sync.WaitGroup
	for i := 0; i < opts.workers(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for path := range tasks {
				if ctx.Err() != nil {
					return
				}
				select {
				case outcomes <- s.prepare(ctx, path, opts):
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(outcomes)
	}()

	// One writer. Everything that touches the store past this point is
	// single-threaded, which is also what makes the progress callback safe to
	// call without locking.
	index := 0
	for o := range outcomes {
		index++
		ev := s.commit(ctx, o, index, len(paths))
		result.apply(ev)
		if opts.Progress != nil {
			opts.Progress(ev)
		}
	}

	result.Elapsed = time.Since(start)
	// Cancellation is reported, but the Result is still complete for the files
	// that finished — a resumed run picks up from there.
	return result, ctx.Err()
}

func (r *Result) apply(ev Event) {
	switch ev.Status {
	case StatusIndexed:
		r.Indexed++
	case StatusSkipped:
		r.Skipped++
	case StatusRepaired:
		r.Repaired++
	case StatusReplaced:
		r.Replaced++
	case StatusInterrupted:
		r.Interrupted++
	case StatusFailed:
		r.Failed++
		r.Failures = append(r.Failures, Failure{Path: ev.Path, Err: ev.Err})
	}
	r.Hashes += int64(ev.Hashes)

	// Only files that actually landed in the index contribute to this. A skip
	// was counted on the run that indexed it, and a failure or an interruption
	// put nothing in the index to have a guessed name.
	switch ev.Status {
	case StatusIndexed, StatusRepaired, StatusReplaced:
		if !ev.Name.FromTags {
			r.FromFilenames++
		}
	}
}

// classify separates a file that cannot be indexed from a run that was stopped.
//
// Both arrive as an error from the same call sites, and conflating them puts
// "1 failed: context canceled" in the summary of every ctrl-c — which teaches the
// reader to ignore the failure count.
func classify(err error) Status {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return StatusInterrupted
	}
	return StatusFailed
}

// outcome is one file after the expensive part, before anything is written.
type outcome struct {
	path    string
	name    TrackName
	fp      map[uint32]models.Couple
	status  Status
	replace uint32 // song to delete first, for repair and -force
	err     error
	elapsed time.Duration
}

// prepare does everything that can happen concurrently: reading tags, deciding
// whether the file is already indexed, decoding, and fingerprinting.
//
// The dedupe check happens here rather than in the writer specifically so that a
// file already in the index costs one indexed lookup instead of a decode and a
// full FFT pass. On a re-run over a large library that is the whole difference.
func (s *Service) prepare(ctx context.Context, path string, opts Options) outcome {
	start := time.Now()
	name := readTrackName(path)
	out := outcome{path: path, name: name, status: StatusIndexed}

	key := models.SongKey(name.Artist, name.Title)
	existing, err := s.store.GetSongByKey(ctx, key)
	switch {
	case err == nil:
		count, cerr := s.store.CountFingerprints(ctx, existing.ID)
		if cerr != nil {
			out.status, out.err, out.elapsed = classify(cerr), cerr, time.Since(start)
			return out
		}
		switch {
		case count == 0:
			// Registered but never fingerprinted: a previous run died between the
			// two writes. Left alone, dedupe would skip this file on every future
			// run and the song would sit in the index matching nothing.
			out.status, out.replace = StatusRepaired, existing.ID
		case opts.Force:
			out.status, out.replace = StatusReplaced, existing.ID
		default:
			out.status, out.elapsed = StatusSkipped, time.Since(start)
			return out
		}
	case errors.Is(err, store.ErrNotFound):
		// Not indexed yet.
	default:
		out.status, out.err, out.elapsed = classify(err), err, time.Since(start)
		return out
	}

	decoded, err := audio.DecodeFile(ctx, path, s.cfg.Audio)
	if err != nil {
		out.status, out.err, out.elapsed = classify(err), err, time.Since(start)
		return out
	}

	// The identical path a query takes. Any divergence here produces hashes that
	// cannot match, and the failure is silent — no error, just nothing found.
	fp, err := matcher.Fingerprint(decoded, s.cfg.DSP)
	if err != nil {
		out.status, out.err, out.elapsed = classify(err), err, time.Since(start)
		return out
	}

	out.fp = fp
	out.elapsed = time.Since(start)
	return out
}

// commit writes one prepared file. Runs on a single goroutine.
func (s *Service) commit(ctx context.Context, o outcome, index, total int) Event {
	ev := Event{
		Path: o.path, Name: o.name, Status: o.status, Err: o.err,
		Index: index, Total: total, Elapsed: o.elapsed,
	}
	switch o.status {
	case StatusFailed, StatusSkipped, StatusInterrupted:
		return ev
	}

	if o.replace != 0 {
		if err := s.store.DeleteSong(ctx, o.replace); err != nil && !errors.Is(err, store.ErrNotFound) {
			ev.Status, ev.Err = classify(err), fmt.Errorf("replacing existing entry: %w", err)
			return ev
		}
	}

	songID, err := s.store.RegisterSong(ctx, o.name.Title, o.name.Artist, "")
	if err != nil {
		// Two files in one run can carry the same tags — a duplicate on disk, or
		// the same track in two formats. Both were prepared before either was
		// written, so the second arrives here and loses. That is a skip, not a
		// failure.
		if errors.Is(err, store.ErrDuplicateSong) {
			ev.Status = StatusSkipped
			return ev
		}
		ev.Status, ev.Err = classify(err), err
		return ev
	}

	// The song ID is only known now, so it is stamped here rather than during
	// fingerprinting.
	stamped := make(map[uint32]models.Couple, len(o.fp))
	for addr, c := range o.fp {
		c.SongID = songID
		stamped[addr] = c
	}

	if err := s.store.StoreFingerprints(ctx, stamped); err != nil {
		// Roll back the registration. Leaving it behind creates exactly the
		// zero-fingerprint song that dedupe would skip forever — the case
		// StatusRepaired exists to clean up, and there is no reason to create one
		// deliberately when the error is right here.
		if delErr := s.store.DeleteSong(context.WithoutCancel(ctx), songID); delErr != nil {
			// The rollback failing is worse than the write failing: it leaves the
			// zero-fingerprint song behind. Report it as a failure whatever caused
			// the original error, because someone has to know.
			ev.Status, ev.Err = StatusFailed, fmt.Errorf("%w (and rolling back song %d failed: %v)",
				err, songID, delErr)
			return ev
		}
		ev.Status, ev.Err = classify(err), err
		return ev
	}

	ev.Hashes = len(stamped)
	return ev
}
