package sqlite_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/sqlite"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/storetest"
)

func open(t *testing.T, opts sqlite.Options) *sqlite.Store {
	t.Helper()
	if opts.Path == "" {
		opts.Path = filepath.Join(t.TempDir(), "index.db")
	}
	s, err := sqlite.Open(context.Background(), opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Storage {
		return open(t, sqlite.Options{})
	})
}

// A fresh database and one that has already been migrated must end up the same,
// and the second run must not re-execute anything.
func TestMigrationsAreIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "index.db")

	first, err := sqlite.Open(ctx, sqlite.Options{Path: path})
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	id, err := first.RegisterSong(ctx, "Track", "Artist", "")
	if err != nil {
		t.Fatalf("RegisterSong: %v", err)
	}
	if err := first.StoreFingerprints(ctx, map[uint32]models.Couple{
		42: {AnchorTimeMs: 7, SongID: id},
	}); err != nil {
		t.Fatalf("StoreFingerprints: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	for i := 0; i < 3; i++ {
		again, err := sqlite.Open(ctx, sqlite.Options{Path: path})
		if err != nil {
			t.Fatalf("reopen %d: %v", i, err)
		}
		stats, err := again.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		// Re-running a migration that dropped or recreated a table would show up
		// here as data loss rather than as an error.
		if stats.Songs != 1 || stats.Fingerprints != 1 {
			t.Fatalf("reopen %d: %+v, want 1 song and 1 fingerprint", i, stats)
		}
		if err := again.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
}

// Fingerprints are only comparable to queries built with identical DSP
// parameters. A mismatched index does not fail loudly — it silently matches
// nothing, and the settings are the last place anyone looks.
func TestDSPSignatureMismatchRefusesToOpen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "index.db")

	first, err := sqlite.Open(ctx, sqlite.Options{Path: path, DSPSignature: "aaaaaaaa"})
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// The same settings reopen fine.
	same, err := sqlite.Open(ctx, sqlite.Options{Path: path, DSPSignature: "aaaaaaaa"})
	if err != nil {
		t.Fatalf("reopen with matching signature: %v", err)
	}
	if err := same.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	_, err = sqlite.Open(ctx, sqlite.Options{Path: path, DSPSignature: "bbbbbbbb"})
	if !errors.Is(err, store.ErrSignatureMismatch) {
		t.Fatalf("reopen with different settings: %v, want ErrSignatureMismatch", err)
	}
	// The message has to say what to do; this is read by someone whose queries
	// have just started returning nothing.
	if !contains(err.Error(), "re-index") {
		t.Errorf("error does not say how to recover: %v", err)
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) &&
		(haystack == needle || len(needle) == 0 ||
			indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}

// ON DELETE CASCADE only fires when foreign_keys is on, and that PRAGMA is
// per-connection and off by default. database/sql pools connections, so setting
// it once after Open would apply to one connection and silently not the rest —
// the cascade would then work or not depending on which connection served the
// delete. This forces several connections to be in play.
func TestCascadeWorksOnEveryPooledConnection(t *testing.T) {
	ctx := context.Background()
	s := open(t, sqlite.Options{})

	for i := 0; i < 12; i++ {
		id, err := s.RegisterSong(ctx, fmt.Sprintf("Track %d", i), "Artist", "")
		if err != nil {
			t.Fatalf("RegisterSong: %v", err)
		}
		if err := s.StoreFingerprints(ctx, map[uint32]models.Couple{
			uint32(i) + 1: {AnchorTimeMs: uint32(i), SongID: id},
		}); err != nil {
			t.Fatalf("StoreFingerprints: %v", err)
		}
		if err := s.DeleteSong(ctx, id); err != nil {
			t.Fatalf("DeleteSong: %v", err)
		}

		stats, err := s.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if stats.Fingerprints != 0 {
			t.Fatalf("iteration %d: %d fingerprints survived the cascade — "+
				"foreign_keys is not set on every pooled connection",
				i, stats.Fingerprints)
		}
	}
}

func TestOpenRejectsEmptyPath(t *testing.T) {
	if _, err := sqlite.Open(context.Background(), sqlite.Options{}); err == nil {
		t.Fatal("opened a store with no path")
	}
}

// The two numbers the plan puts a budget on.
func TestPerformanceBudgets(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping performance budgets in -short")
	}
	if raceEnabled {
		// Measured under -race these read 6.5s and 180ms — the detector, not the
		// storage layer. Correctness still runs; only the stopwatch steps aside.
		t.Skip("skipping performance budgets under -race")
	}
	ctx := context.Background()
	s := open(t, sqlite.Options{})

	id, err := s.RegisterSong(ctx, "Track", "Artist", "")
	if err != nil {
		t.Fatalf("RegisterSong: %v", err)
	}

	const n = 30_000
	fps := make(map[uint32]models.Couple, n)
	for i := 0; i < n; i++ {
		fps[uint32(i)*7+1] = models.Couple{AnchorTimeMs: uint32(i) * 46, SongID: id}
	}

	start := time.Now()
	if err := s.StoreFingerprints(ctx, fps); err != nil {
		t.Fatalf("StoreFingerprints: %v", err)
	}
	insert := time.Since(start)

	addresses := make([]uint32, 0, 2000)
	for addr := range fps {
		addresses = append(addresses, addr)
		if len(addresses) == 2000 {
			break
		}
	}

	start = time.Now()
	got, err := s.GetCouples(ctx, addresses)
	if err != nil {
		t.Fatalf("GetCouples: %v", err)
	}
	lookup := time.Since(start)

	t.Logf("insert %d fingerprints: %v (budget 2s)", n, insert)
	t.Logf("look up %d addresses: %v (budget 100ms)", len(addresses), lookup)

	if len(got) != len(addresses) {
		t.Fatalf("got %d addresses back, asked for %d", len(got), len(addresses))
	}
	if insert > 2*time.Second {
		t.Errorf("inserting %d fingerprints took %v, budget is 2s", n, insert)
	}
	if lookup > 100*time.Millisecond {
		t.Errorf("looking up %d addresses took %v, budget is 100ms", len(addresses), lookup)
	}
}

func BenchmarkStoreFingerprints(b *testing.B) {
	ctx := context.Background()
	const n = 30_000

	for i := 0; i < b.N; i++ {
		b.StopTimer()
		dir := b.TempDir()
		s, err := sqlite.Open(ctx, sqlite.Options{Path: filepath.Join(dir, "index.db")})
		if err != nil {
			b.Fatal(err)
		}
		id, err := s.RegisterSong(ctx, "Track", "Artist", "")
		if err != nil {
			b.Fatal(err)
		}
		fps := make(map[uint32]models.Couple, n)
		for j := 0; j < n; j++ {
			fps[uint32(j)*7+1] = models.Couple{AnchorTimeMs: uint32(j) * 46, SongID: id}
		}
		b.StartTimer()

		if err := s.StoreFingerprints(ctx, fps); err != nil {
			b.Fatal(err)
		}

		b.StopTimer()
		_ = s.Close()
		b.StartTimer()
	}
}

func BenchmarkGetCouples(b *testing.B) {
	ctx := context.Background()
	s, err := sqlite.Open(ctx, sqlite.Options{Path: filepath.Join(b.TempDir(), "index.db")})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	id, err := s.RegisterSong(ctx, "Track", "Artist", "")
	if err != nil {
		b.Fatal(err)
	}
	const n = 30_000
	fps := make(map[uint32]models.Couple, n)
	addresses := make([]uint32, 0, 2000)
	for i := 0; i < n; i++ {
		addr := uint32(i)*7 + 1
		fps[addr] = models.Couple{AnchorTimeMs: uint32(i) * 46, SongID: id}
		if len(addresses) < 2000 {
			addresses = append(addresses, addr)
		}
	}
	if err := s.StoreFingerprints(ctx, fps); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.GetCouples(ctx, addresses); err != nil {
			b.Fatal(err)
		}
	}
}
