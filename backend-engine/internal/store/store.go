// Package store defines the persistence boundary for songs and fingerprints.
//
// Everything downstream depends on the Storage interface here and never on a
// concrete backend. That is what makes swapping SQLite for Postgres in Phase 10
// a configuration change rather than a rewrite, and it is what lets the matcher
// tests in Phase 6 run against the in-memory implementation instead of paying
// for a database on every run.
//
// Implementations:
//
//	store/sqlite  the real one, pure Go, no CGO
//	store/memory  for tests, and for the matcher to be debugged without a file
//
// Both are held to the identical conformance suite in store/storetest. An
// implementation that passes it is substitutable; one that does not is a bug in
// the implementation, not a difference in behaviour to be worked around.
package store

import (
	"context"
	"errors"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
)

var (
	// ErrNotFound means the song does not exist. Distinguished from an empty
	// result because "no song with that id" and "a song with no fingerprints"
	// call for different responses.
	ErrNotFound = errors.New("store: not found")

	// ErrDuplicateSong means a song with the same normalised key is already
	// indexed. Returned rather than silently reusing the existing row: the caller
	// asked to register something new, and quietly handing back an old ID makes
	// an ingest run report successes that did not happen.
	ErrDuplicateSong = errors.New("store: song already registered")

	// ErrClosed means the store has been closed.
	ErrClosed = errors.New("store: closed")

	// ErrSignatureMismatch means the index was built with different DSP settings.
	//
	// Fingerprints are only comparable to queries produced with identical
	// parameters. Serving a query against a mismatched index does not fail — it
	// returns nothing, or worse, returns something wrong, with no indication that
	// the settings are the reason. Refusing to open is the only failure mode that
	// points at the cause.
	ErrSignatureMismatch = errors.New("store: index was built with different DSP settings")
)

// Storage persists songs and their fingerprints.
//
// Every method takes a context. Indexing a large directory and querying a large
// index are both long enough to be worth cancelling, and a store that ignores
// cancellation makes ctrl-c feel broken.
type Storage interface {
	// StoreFingerprints writes one song's hash table. The song ID travels inside
	// each Couple, so a single call can carry more than one song's worth if a
	// caller ever needs it.
	//
	// Idempotent: storing the same (address, anchor time, song) twice leaves one
	// row. Re-indexing a song after an interrupted run is therefore safe, which
	// matters because that is precisely when it happens.
	StoreFingerprints(ctx context.Context, fps map[uint32]models.Couple) error

	// GetCouples looks up every occurrence of each address, across all songs.
	//
	// The value is a slice where StoreFingerprints took a single Couple, and the
	// asymmetry is the point: one song contributes at most one couple per address
	// (Phase 4's map collapses the rest), but the whole index contributes one per
	// song that produced it. Those competing candidates are exactly what Phase 6
	// scores.
	//
	// Addresses absent from the index are absent from the result rather than
	// present with an empty slice.
	GetCouples(ctx context.Context, addresses []uint32) (map[uint32][]models.Couple, error)

	// RegisterSong records a song and returns its new ID.
	// Returns ErrDuplicateSong if the normalised key is already present.
	RegisterSong(ctx context.Context, title, artist, ytID string) (uint32, error)

	// GetSong returns a song by ID, or ErrNotFound.
	GetSong(ctx context.Context, id uint32) (models.Song, error)

	// GetSongByKey returns a song by its normalised key, or ErrNotFound.
	// See models.SongKey.
	GetSongByKey(ctx context.Context, key string) (models.Song, error)

	// ListSongs returns songs ordered by ID. A limit of zero or less means no
	// limit; callers paging a large index should always set one.
	ListSongs(ctx context.Context, limit, offset int) ([]models.Song, error)

	// DeleteSong removes a song and every fingerprint belonging to it.
	// Returns ErrNotFound if there was no such song.
	DeleteSong(ctx context.Context, id uint32) error

	// CountFingerprints reports how many fingerprints belong to one song.
	//
	// Exists for resume. Registering a song and storing its fingerprints are two
	// operations, so a run killed between them leaves a song with none — and
	// because dedupe works on the song key, every later run would see the key,
	// skip the file, and leave that song permanently in the index matching
	// nothing. Zero here is how an interrupted file is recognised.
	CountFingerprints(ctx context.Context, songID uint32) (int64, error)

	// Stats describes the index.
	Stats(ctx context.Context) (models.Stats, error)

	// Close releases the backend. Safe to call more than once.
	Close() error
}
