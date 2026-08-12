// Package memory is an in-memory Storage, for tests and for debugging the
// matcher without a database in the way.
//
// It is held to the same conformance suite as the SQLite backend, which is what
// makes it trustworthy as a stand-in: a matcher test that passes here and fails
// against SQLite is a storage bug, not a difference of behaviour the caller has
// to know about.
package memory

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
)

// Store keeps everything in maps behind one lock.
type Store struct {
	mu sync.RWMutex

	closed bool
	nextID uint32

	songs   map[uint32]models.Song
	byKey   map[string]uint32
	couples map[uint32][]models.Couple

	// now is injectable so tests can assert on CreatedAt without sleeping.
	now func() time.Time
}

// New returns an empty store.
func New() *Store {
	return &Store{
		nextID:  1,
		songs:   make(map[uint32]models.Song),
		byKey:   make(map[string]uint32),
		couples: make(map[uint32][]models.Couple),
		now:     time.Now,
	}
}

var _ store.Storage = (*Store)(nil)

func (s *Store) StoreFingerprints(ctx context.Context, fps map[uint32]models.Couple) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return store.ErrClosed
	}

	for addr, c := range fps {
		// Match the SQLite primary key exactly: (address, anchor_time_ms,
		// song_id) is unique. Without this the two backends disagree the moment a
		// song is re-indexed after an interrupted run, and the conformance suite
		// would be the only thing that ever noticed.
		if containsCouple(s.couples[addr], c) {
			continue
		}
		s.couples[addr] = append(s.couples[addr], c)
	}
	return nil
}

func containsCouple(existing []models.Couple, c models.Couple) bool {
	for _, e := range existing {
		if e == c {
			return true
		}
	}
	return false
}

func (s *Store) GetCouples(ctx context.Context, addresses []uint32) (map[uint32][]models.Couple, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, store.ErrClosed
	}

	out := make(map[uint32][]models.Couple, len(addresses))
	for _, addr := range addresses {
		found, ok := s.couples[addr]
		if !ok || len(found) == 0 {
			continue
		}
		// Copied, not aliased. Handing out the backing array would let a caller
		// mutate the index by sorting its own results — a bug that would surface
		// as intermittently wrong matches, far from the cause.
		cp := make([]models.Couple, len(found))
		copy(cp, found)
		out[addr] = cp
	}
	return out, nil
}

func (s *Store) RegisterSong(ctx context.Context, title, artist, ytID string) (uint32, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, store.ErrClosed
	}

	key := models.SongKey(artist, title)
	if _, exists := s.byKey[key]; exists {
		return 0, store.ErrDuplicateSong
	}

	id := s.nextID
	s.nextID++
	s.songs[id] = models.Song{
		ID:        id,
		Title:     title,
		Artist:    artist,
		YouTubeID: ytID,
		Key:       key,
		CreatedAt: s.now().UTC(),
	}
	s.byKey[key] = id
	return id, nil
}

func (s *Store) GetSong(ctx context.Context, id uint32) (models.Song, error) {
	if err := ctx.Err(); err != nil {
		return models.Song{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return models.Song{}, store.ErrClosed
	}

	song, ok := s.songs[id]
	if !ok {
		return models.Song{}, store.ErrNotFound
	}
	return song, nil
}

func (s *Store) GetSongByKey(ctx context.Context, key string) (models.Song, error) {
	if err := ctx.Err(); err != nil {
		return models.Song{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return models.Song{}, store.ErrClosed
	}

	id, ok := s.byKey[key]
	if !ok {
		return models.Song{}, store.ErrNotFound
	}
	return s.songs[id], nil
}

func (s *Store) ListSongs(ctx context.Context, limit, offset int) ([]models.Song, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, store.ErrClosed
	}

	ids := make([]uint32, 0, len(s.songs))
	for id := range s.songs {
		ids = append(ids, id)
	}
	// Map order is not an order. Sorted by ID so paging is stable — without this
	// a caller walking offsets would see songs twice and miss others.
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	if offset < 0 {
		offset = 0
	}
	if offset >= len(ids) {
		return []models.Song{}, nil
	}
	ids = ids[offset:]
	if limit > 0 && limit < len(ids) {
		ids = ids[:limit]
	}

	out := make([]models.Song, 0, len(ids))
	for _, id := range ids {
		out = append(out, s.songs[id])
	}
	return out, nil
}

func (s *Store) DeleteSong(ctx context.Context, id uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return store.ErrClosed
	}

	song, ok := s.songs[id]
	if !ok {
		return store.ErrNotFound
	}
	delete(s.songs, id)
	delete(s.byKey, song.Key)

	// The cascade SQLite gets from ON DELETE CASCADE, done by hand. Leaving
	// fingerprints behind would let a deleted song keep winning matches, pointing
	// at an ID that no longer resolves.
	for addr, couples := range s.couples {
		kept := couples[:0]
		for _, c := range couples {
			if c.SongID != id {
				kept = append(kept, c)
			}
		}
		if len(kept) == 0 {
			delete(s.couples, addr)
			continue
		}
		s.couples[addr] = kept
	}
	return nil
}

func (s *Store) CountFingerprints(ctx context.Context, songID uint32) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return 0, store.ErrClosed
	}

	var n int64
	for _, couples := range s.couples {
		for _, c := range couples {
			if c.SongID == songID {
				n++
			}
		}
	}
	return n, nil
}

func (s *Store) Stats(ctx context.Context) (models.Stats, error) {
	if err := ctx.Err(); err != nil {
		return models.Stats{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return models.Stats{}, store.ErrClosed
	}

	var fingerprints int64
	for _, couples := range s.couples {
		fingerprints += int64(len(couples))
	}
	return models.Stats{Songs: len(s.songs), Fingerprints: fingerprints}, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	// Dropped rather than kept, so a leaked reference to a closed store cannot
	// hold a large index alive.
	s.songs = nil
	s.byKey = nil
	s.couples = nil
	return nil
}
