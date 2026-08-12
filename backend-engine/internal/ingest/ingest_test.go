package ingest_test

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/ingest"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/memory"
)

func testConfig() config.Config {
	cfg := config.Default()
	// Short enough to keep the suite quick, long enough to produce a real
	// constellation.
	cfg.Audio.MinDuration = 500 * time.Millisecond
	return cfg
}

// writeTrack synthesises a WAV file with material distinct per seed.
func writeTrack(t *testing.T, dir, name string, seconds float64, seed int64) string {
	t.Helper()
	cfg := testConfig()
	rate := cfg.DSP.DecodeSampleRate()

	a := &audio.AudioData{
		Samples:    song(seconds, float64(rate), seed),
		SampleRate: rate,
		Channels:   1,
	}
	a.Duration = float64(len(a.Samples)) / float64(rate)

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()

	if err := audio.WriteWAV(f, a); err != nil {
		t.Fatalf("WriteWAV %s: %v", path, err)
	}
	return path
}

func newService(t *testing.T) (*ingest.Service, store.Storage) {
	t.Helper()
	s := memory.New()
	t.Cleanup(func() { _ = s.Close() })
	return ingest.New(s, testConfig()), s
}

func TestIndexesADirectory(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		writeTrack(t, dir, fmt.Sprintf("Artist %d - Track %d.wav", i, i), 6, int64(i+1))
	}

	svc, st := newService(t)
	res, err := svc.Directory(context.Background(), dir, ingest.Options{})
	if err != nil {
		t.Fatalf("Directory: %v", err)
	}

	if res.Total != 5 || res.Indexed != 5 || res.Failed != 0 {
		t.Fatalf("got %+v, want 5 indexed and nothing else", res)
	}
	if res.Hashes == 0 {
		t.Error("indexed 5 files and stored no hashes")
	}

	stats, err := st.Stats(context.Background())
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Songs != 5 {
		t.Errorf("store has %d songs, want 5", stats.Songs)
	}

	// Artist and title come from the filename here, since WriteWAV writes no tags.
	songs, err := st.ListSongs(context.Background(), 0, 0)
	if err != nil {
		t.Fatalf("ListSongs: %v", err)
	}
	for _, s := range songs {
		if !strings.HasPrefix(s.Artist, "Artist ") || !strings.HasPrefix(s.Title, "Track ") {
			t.Errorf("filename was not split into artist and title: %+v", s)
		}
	}
	if res.FromFilenames != 5 {
		t.Errorf("FromFilenames = %d, want 5 — none of these have tags", res.FromFilenames)
	}
}

// One corrupt file must not end a run over a thousand.
func TestFailureIsolation(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 4; i++ {
		writeTrack(t, dir, fmt.Sprintf("Artist %d - Good %d.wav", i, i), 6, int64(i+1))
	}
	// Right extension, contents that are not audio.
	if err := os.WriteFile(filepath.Join(dir, "Broken - Track.wav"),
		[]byte("this is not a wav file, not even slightly"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A zero-byte file, which is a different failure again.
	if err := os.WriteFile(filepath.Join(dir, "Empty - Track.wav"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	svc, _ := newService(t)
	res, err := svc.Directory(context.Background(), dir, ingest.Options{})
	if err != nil {
		t.Fatalf("Directory returned an error for a run that should complete: %v", err)
	}

	if res.Indexed != 4 {
		t.Errorf("indexed %d, want the 4 good files", res.Indexed)
	}
	if res.Failed != 2 {
		t.Errorf("failed %d, want 2", res.Failed)
	}
	if len(res.Failures) != 2 {
		t.Fatalf("Failures has %d entries, want 2", len(res.Failures))
	}
	// Each failure has to name its file and carry a reason. "37 failed" at the
	// end of a long run is not actionable.
	for _, f := range res.Failures {
		if f.Path == "" || f.Err == nil {
			t.Errorf("failure missing path or error: %+v", f)
		}
	}
}

// Re-running must be a no-op, not a second copy of every song.
func TestReRunSkipsAndForceRebuilds(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 3; i++ {
		writeTrack(t, dir, fmt.Sprintf("Artist %d - Track %d.wav", i, i), 6, int64(i+1))
	}
	svc, st := newService(t)
	ctx := context.Background()

	first, err := svc.Directory(ctx, dir, ingest.Options{})
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if first.Indexed != 3 {
		t.Fatalf("first run indexed %d, want 3", first.Indexed)
	}

	second, err := svc.Directory(ctx, dir, ingest.Options{})
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if second.Skipped != 3 || second.Indexed != 0 {
		t.Errorf("second run: %+v, want 3 skipped and 0 indexed", second)
	}

	stats, _ := st.Stats(ctx)
	if stats.Songs != 3 {
		t.Errorf("after two runs the index has %d songs, want 3", stats.Songs)
	}
	firstHashes := stats.Fingerprints

	forced, err := svc.Directory(ctx, dir, ingest.Options{Force: true})
	if err != nil {
		t.Fatalf("forced run: %v", err)
	}
	if forced.Replaced != 3 {
		t.Errorf("forced run replaced %d, want 3", forced.Replaced)
	}
	stats, _ = st.Stats(ctx)
	if stats.Songs != 3 {
		t.Errorf("force left %d songs, want 3 — it must replace, not duplicate", stats.Songs)
	}
	if stats.Fingerprints != firstHashes {
		t.Errorf("force produced %d fingerprints, first run produced %d — the same "+
			"audio must fingerprint identically", stats.Fingerprints, firstHashes)
	}
}

// A song registered with no fingerprints is what a run killed between the two
// writes leaves behind. Dedupe would skip it forever, so the next run has to
// notice and rebuild it.
func TestRepairsAnInterruptedFile(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "Artist - Track.wav", 6, 1)

	svc, st := newService(t)
	ctx := context.Background()

	// Simulate the crash: the song exists, its fingerprints do not.
	orphan, err := st.RegisterSong(ctx, "Track", "Artist", "")
	if err != nil {
		t.Fatalf("RegisterSong: %v", err)
	}
	if n, _ := st.CountFingerprints(ctx, orphan); n != 0 {
		t.Fatalf("precondition: orphan has %d fingerprints", n)
	}

	res, err := svc.Directory(ctx, dir, ingest.Options{})
	if err != nil {
		t.Fatalf("Directory: %v", err)
	}
	if res.Repaired != 1 {
		t.Fatalf("repaired %d, want 1 — the orphan was skipped instead of rebuilt: %+v", res.Repaired, res)
	}
	if res.Skipped != 0 {
		t.Errorf("skipped %d, want 0", res.Skipped)
	}

	stats, _ := st.Stats(ctx)
	if stats.Songs != 1 {
		t.Errorf("repair left %d songs, want 1", stats.Songs)
	}
	if stats.Fingerprints == 0 {
		t.Error("repair produced no fingerprints")
	}
}

// Cancelling mid-run must stop cleanly, leave nothing half-written, and let a
// later run finish the remainder without duplicating anything.
func TestCancelThenResume(t *testing.T) {
	dir := t.TempDir()
	const files = 12
	for i := 0; i < files; i++ {
		writeTrack(t, dir, fmt.Sprintf("Artist %02d - Track %02d.wav", i, i), 6, int64(i+1))
	}

	svc, st := newService(t)
	ctx, cancel := context.WithCancel(context.Background())

	var seen int
	first, _ := svc.Directory(ctx, dir, ingest.Options{
		Workers: 2,
		Progress: func(ev ingest.Event) {
			seen++
			if seen == 3 {
				cancel()
			}
		},
	})
	t.Logf("interrupted after %d files: %+v", seen, first)

	if first.Indexed >= files {
		t.Fatal("the run completed before it could be cancelled; the test proves nothing")
	}
	// A ctrl-c is not a file failure. Counting it as one puts "1 failed: context
	// canceled" in the summary of every interruption, which teaches the reader to
	// ignore the number that has to keep meaning something.
	if first.Failed != 0 {
		t.Errorf("cancellation reported %d failures: %+v", first.Failed, first.Failures)
	}

	// Nothing half-written: every song in the store has fingerprints.
	resumeCtx := context.Background()
	songs, err := st.ListSongs(resumeCtx, 0, 0)
	if err != nil {
		t.Fatalf("ListSongs: %v", err)
	}
	for _, s := range songs {
		n, err := st.CountFingerprints(resumeCtx, s.ID)
		if err != nil {
			t.Fatalf("CountFingerprints: %v", err)
		}
		if n == 0 {
			t.Errorf("song %d (%q) survived cancellation with no fingerprints", s.ID, s.Title)
		}
	}

	second, err := svc.Directory(resumeCtx, dir, ingest.Options{Workers: 2})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	t.Logf("resumed: %+v", second)

	stats, _ := st.Stats(resumeCtx)
	if stats.Songs != files {
		t.Errorf("after resume the index has %d songs, want %d", stats.Songs, files)
	}
	// The decisive check: nothing indexed twice.
	keys := map[string]int{}
	songs, _ = st.ListSongs(resumeCtx, 0, 0)
	for _, s := range songs {
		keys[s.Key]++
	}
	for k, n := range keys {
		if n != 1 {
			t.Errorf("key %q appears %d times after resume", k, n)
		}
	}
}

// Two files, same tags. Both are prepared before either is written, so the second
// reaches the writer after the first has taken the key.
func TestDuplicateWithinOneRun(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "Artist - Track.wav", 6, 1)
	writeTrack(t, filepath.Join(dir, "nested"), "Artist - Track.wav", 6, 1)
	// And a case-and-spacing variant, which normalisation must also collapse.
	writeTrack(t, filepath.Join(dir, "other"), "artist  -  track.wav", 6, 1)

	svc, st := newService(t)
	res, err := svc.Directory(context.Background(), dir, ingest.Options{Workers: 4})
	if err != nil {
		t.Fatalf("Directory: %v", err)
	}

	if res.Indexed != 1 {
		t.Errorf("indexed %d, want 1 — the other two are the same song", res.Indexed)
	}
	if res.Skipped != 2 {
		t.Errorf("skipped %d, want 2", res.Skipped)
	}
	if res.Failed != 0 {
		t.Errorf("a duplicate was reported as a failure: %+v", res.Failures)
	}

	stats, _ := st.Stats(context.Background())
	if stats.Songs != 1 {
		t.Errorf("index has %d songs, want 1", stats.Songs)
	}
}

// The plan's throughput floor, and a -race target for the worker pool.
func TestConcurrencyAndThroughput(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	dir := t.TempDir()
	// The plan's floor is "100+ files unattended", so the test runs 100+ files.
	const files = 120
	for i := 0; i < files; i++ {
		writeTrack(t, dir, fmt.Sprintf("Artist %03d - Track %03d.wav", i, i), 8, int64(i+1))
	}

	svc, st := newService(t)

	// Events arrive from one goroutine, so an unsynchronised counter here is
	// itself a check that the contract holds — -race will find it if it does not.
	var events []ingest.Event
	res, err := svc.Directory(context.Background(), dir, ingest.Options{
		Workers:  4,
		Progress: func(ev ingest.Event) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatalf("Directory: %v", err)
	}

	if res.Indexed != files {
		t.Fatalf("indexed %d of %d", res.Indexed, files)
	}
	if len(events) != files {
		t.Errorf("got %d events for %d files", len(events), files)
	}
	// Every file exactly once.
	seen := map[string]int{}
	for _, ev := range events {
		seen[ev.Path]++
	}
	for p, n := range seen {
		if n != 1 {
			t.Errorf("%s produced %d events", filepath.Base(p), n)
		}
	}
	// Index counts up without gaps or repeats.
	for i, ev := range events {
		if ev.Index != i+1 || ev.Total != files {
			t.Errorf("event %d reports %d/%d", i, ev.Index, ev.Total)
			break
		}
	}

	stats, _ := st.Stats(context.Background())
	t.Logf("%d songs, %d fingerprints, %v, %.1f songs/min",
		stats.Songs, stats.Fingerprints, res.Elapsed.Round(time.Millisecond), res.SongsPerMinute())

	if res.SongsPerMinute() < 10 {
		t.Errorf("throughput %.1f songs/min, floor is 10", res.SongsPerMinute())
	}
}

func TestWorkerCountDoesNotChangeTheResult(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 6; i++ {
		writeTrack(t, dir, fmt.Sprintf("Artist %d - Track %d.wav", i, i), 5, int64(i+1))
	}

	var reference map[string]int64
	for _, workers := range []int{1, 2, 8} {
		s := memory.New()
		svc := ingest.New(s, testConfig())

		res, err := svc.Directory(context.Background(), dir, ingest.Options{Workers: workers})
		if err != nil {
			t.Fatalf("%d workers: %v", workers, err)
		}
		if res.Indexed != 6 {
			t.Fatalf("%d workers: indexed %d, want 6", workers, res.Indexed)
		}

		songs, _ := s.ListSongs(context.Background(), 0, 0)
		got := map[string]int64{}
		for _, song := range songs {
			n, _ := s.CountFingerprints(context.Background(), song.ID)
			got[song.Key] = n
		}
		if reference == nil {
			reference = got
			_ = s.Close()
			continue
		}
		if len(got) != len(reference) {
			t.Fatalf("%d workers produced %d songs, 1 worker produced %d",
				workers, len(got), len(reference))
		}
		for key, want := range reference {
			if got[key] != want {
				t.Errorf("%d workers: %q has %d fingerprints, want %d",
					workers, key, got[key], want)
			}
		}
		_ = s.Close()
	}
}

func TestEmptyAndMissingDirectories(t *testing.T) {
	svc, _ := newService(t)
	ctx := context.Background()

	res, err := svc.Directory(ctx, t.TempDir(), ingest.Options{})
	if err != nil {
		t.Fatalf("empty directory: %v", err)
	}
	if res.Total != 0 || res.Indexed != 0 {
		t.Errorf("empty directory gave %+v", res)
	}

	if _, err := svc.Directory(ctx, filepath.Join(t.TempDir(), "nope"), ingest.Options{}); err == nil {
		t.Error("a missing directory was accepted")
	}
}

// A concurrent map write in the writer would surface here rather than as a
// corrupted index later.
func TestParallelRunsAgainstOneStore(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	for i := 0; i < 6; i++ {
		writeTrack(t, dirA, fmt.Sprintf("A %d - Track %d.wav", i, i), 5, int64(i+1))
		writeTrack(t, dirB, fmt.Sprintf("B %d - Track %d.wav", i, i), 5, int64(i+100))
	}

	s := memory.New()
	defer func() { _ = s.Close() }()
	svc := ingest.New(s, testConfig())

	var wg sync.WaitGroup
	for _, dir := range []string{dirA, dirB} {
		wg.Add(1)
		go func(dir string) {
			defer wg.Done()
			if _, err := svc.Directory(context.Background(), dir, ingest.Options{Workers: 3}); err != nil {
				t.Errorf("%s: %v", dir, err)
			}
		}(dir)
	}
	wg.Wait()

	stats, _ := s.Stats(context.Background())
	if stats.Songs != 12 {
		t.Errorf("two parallel runs produced %d songs, want 12", stats.Songs)
	}
}

var _ = models.SongKey

// song synthesises a track distinct per seed: different chord roots, tempo and
// percussive content, so two seeds are genuinely different material.
func song(seconds, sampleRate float64, seed int64) []float64 {
	r := rand.New(rand.NewSource(seed))
	n := int(seconds * sampleRate)
	out := make([]float64, n)

	roots := make([]float64, 4)
	for i := range roots {
		roots[i] = 110 * math.Pow(2, float64(r.Intn(24))/12)
	}
	beat := 0.35 + r.Float64()*0.5
	bright := 1200 + r.Float64()*2200
	chordEvery := 1.5 + r.Float64()*2

	for i := range out {
		t := float64(i) / sampleRate
		root := roots[int(t/chordEvery)%len(roots)]

		var v float64
		for h := 1; h <= 5; h++ {
			f := root * float64(h)
			f *= 1 + 0.003*math.Sin(2*math.Pi*(0.4+0.11*float64(h))*t)
			v += (0.22 / float64(h)) * math.Sin(2*math.Pi*f*t)
		}
		if ph := math.Mod(t, beat); ph < 0.09 {
			env := math.Exp(-ph * 55)
			v += 0.34 * env * math.Sin(2*math.Pi*bright*t)
			v += 0.22 * env * math.Sin(2*math.Pi*bright*1.9*t)
		}
		out[i] = math.Max(-1, math.Min(1, v))
	}
	return out
}
