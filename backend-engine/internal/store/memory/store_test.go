package memory_test

import (
	"context"
	"sync"
	"testing"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/memory"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/storetest"
)

func TestConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Storage {
		s := memory.New()
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

// Run with -race. The matcher will hold one store across concurrent requests,
// and an in-memory map is exactly the thing that looks fine until it does not.
func TestConcurrentAccess(t *testing.T) {
	s := memory.New()
	defer func() { _ = s.Close() }()

	ctx := context.Background()
	const writers, reads = 8, 200

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()

			id, err := s.RegisterSong(ctx, "Track", "Artist "+string(rune('A'+w)), "")
			if err != nil {
				t.Errorf("writer %d RegisterSong: %v", w, err)
				return
			}
			fps := make(map[uint32]models.Couple, 500)
			for i := 0; i < 500; i++ {
				fps[uint32(w*1000+i)] = models.Couple{AnchorTimeMs: uint32(i), SongID: id}
			}
			if err := s.StoreFingerprints(ctx, fps); err != nil {
				t.Errorf("writer %d StoreFingerprints: %v", w, err)
			}
		}(w)
	}

	for r := 0; r < writers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < reads; i++ {
				if _, err := s.GetCouples(ctx, []uint32{uint32(i), uint32(i + 1000)}); err != nil {
					t.Errorf("GetCouples: %v", err)
					return
				}
				if _, err := s.Stats(ctx); err != nil {
					t.Errorf("Stats: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	stats, err := s.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Songs != writers {
		t.Errorf("Songs = %d, want %d", stats.Songs, writers)
	}
	if stats.Fingerprints != int64(writers*500) {
		t.Errorf("Fingerprints = %d, want %d", stats.Fingerprints, writers*500)
	}
}

func TestClosedStoreRefuses(t *testing.T) {
	s := memory.New()
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	ctx := context.Background()
	if _, err := s.GetCouples(ctx, []uint32{1}); err != store.ErrClosed {
		t.Errorf("GetCouples after Close: %v, want ErrClosed", err)
	}
	if _, err := s.RegisterSong(ctx, "a", "b", ""); err != store.ErrClosed {
		t.Errorf("RegisterSong after Close: %v, want ErrClosed", err)
	}
	if _, err := s.Stats(ctx); err != store.ErrClosed {
		t.Errorf("Stats after Close: %v, want ErrClosed", err)
	}
}
