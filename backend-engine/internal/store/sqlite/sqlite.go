// Package sqlite is the persistent Storage backend.
//
// Pure Go, via modernc.org/sqlite, so there is no CGO and the engine still
// cross-compiles to a static binary. See go.mod for why that was chosen over the
// faster CGO driver.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// metaDSPSignature keys the DSP parameter digest in the meta table.
const metaDSPSignature = "dsp_signature"

// maxLookupParams bounds one IN (...) clause.
//
// SQLite's compiled-in variable limit was 999 until 3.32 raised the default to
// 32766, and the version behind any given driver build is not something to
// assume. Exceeding it is not a slow query, it is a runtime error — and it only
// appears once the index is big enough for a real query, which is exactly when
// the system first looks like it is working.
//
// 900 leaves room under the old limit for the handful of other parameters a
// statement might carry.
const maxLookupParams = 900

// Options configures a store.
type Options struct {
	// Path to the database file. ":memory:" is accepted for tests.
	Path string

	// DSPSignature is config.DSP.Signature(). When set, it is written to a fresh
	// index and checked against an existing one; a mismatch refuses to open.
	// Empty skips the check entirely, which is for tests, not for the engine.
	DSPSignature string
}

// Store is a SQLite-backed Storage.
type Store struct {
	db *sql.DB

	closeOnce sync.Once
	closeErr  error
}

var _ store.Storage = (*Store)(nil)

// Open connects, applies migrations and verifies the DSP signature.
func Open(ctx context.Context, opts Options) (*Store, error) {
	if opts.Path == "" {
		return nil, errors.New("sqlite: path is empty")
	}
	if opts.Path != ":memory:" {
		abs, err := filepath.Abs(opts.Path)
		if err != nil {
			return nil, fmt.Errorf("sqlite: resolving %q: %w", opts.Path, err)
		}
		opts.Path = abs
	}

	db, err := sql.Open("sqlite", dsn(opts.Path))
	if err != nil {
		return nil, fmt.Errorf("sqlite: open %q: %w", opts.Path, err)
	}

	// SQLite takes one writer at a time. More connections than that does not buy
	// write throughput; it buys SQLITE_BUSY, and busy_timeout in the DSN turns
	// that into latency instead of an error. Reads still run concurrently under
	// WAL, which is where the concurrency that matters actually is.
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(time.Hour)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: connecting to %q: %w", opts.Path, err)
	}

	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.checkSignature(ctx, opts.DSPSignature); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// dsn builds the connection string.
//
// The PRAGMAs go here rather than being executed after connecting, and that is
// not a style choice: database/sql pools connections and opens new ones on
// demand, so a PRAGMA run once after Open applies to one connection and silently
// not to the others. foreign_keys is the one that bites — it is per-connection
// and off by default, so ON DELETE CASCADE would work or not work depending on
// which pooled connection served the delete.
func dsn(path string) string {
	pragmas := []string{
		// WAL lets readers run during a write, which is the whole point when a
		// long ingest is in progress and someone queries the index.
		"journal_mode(WAL)",
		// NORMAL fsyncs at checkpoints rather than every commit. The exposure is
		// losing recent transactions on power loss, which for a rebuildable
		// fingerprint index is an acceptable trade for the write throughput.
		"synchronous(NORMAL)",
		// Required for ON DELETE CASCADE. Off by default, per connection.
		"foreign_keys(1)",
		// Wait rather than fail when another connection holds the write lock.
		"busy_timeout(5000)",
		// 64 MB. Negative means kibibytes rather than pages.
		"cache_size(-64000)",
		"temp_store(MEMORY)",
	}

	q := make([]string, 0, len(pragmas))
	for _, p := range pragmas {
		q = append(q, "_pragma="+url.QueryEscape(p))
	}
	return "file:" + path + "?" + strings.Join(q, "&")
}

// migrate applies every embedded migration that has not run yet.
//
// Versioned and recorded rather than "run the schema and hope CREATE TABLE IF
// NOT EXISTS covers it": the second migration will alter something, and at that
// point idempotence has to come from knowing what has already run.
func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)`); err != nil {
		return fmt.Errorf("sqlite: creating migration table: %w", err)
	}

	applied := map[int]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("sqlite: reading applied migrations: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			_ = rows.Close()
			return fmt.Errorf("sqlite: reading applied migrations: %w", err)
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sqlite: reading applied migrations: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("sqlite: reading applied migrations: %w", err)
	}

	files, err := migrationFiles()
	if err != nil {
		return err
	}

	for _, f := range files {
		if applied[f.version] {
			continue
		}
		body, err := migrationsFS.ReadFile("migrations/" + f.name)
		if err != nil {
			return fmt.Errorf("sqlite: reading migration %s: %w", f.name, err)
		}

		// One transaction per migration, so a failure half way through leaves the
		// database on the previous version rather than in a state no version
		// describes.
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("sqlite: migration %s: %w", f.name, err)
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("sqlite: migration %s: %w", f.name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations (version) VALUES (?)`, f.version); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("sqlite: recording migration %s: %w", f.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("sqlite: committing migration %s: %w", f.name, err)
		}
	}
	return nil
}

type migration struct {
	version int
	name    string
}

// migrationFiles lists the embedded migrations in version order.
func migrationFiles() ([]migration, error) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("sqlite: reading embedded migrations: %w", err)
	}

	out := make([]migration, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		var v int
		if _, err := fmt.Sscanf(e.Name(), "%04d_", &v); err != nil {
			return nil, fmt.Errorf("sqlite: migration %q does not start with a 4-digit version", e.Name())
		}
		out = append(out, migration{version: v, name: e.Name()})
	}
	// Sorted by version, not by name, so 0010 cannot sort before 0002.
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })

	for i := 1; i < len(out); i++ {
		if out[i].version == out[i-1].version {
			return nil, fmt.Errorf("sqlite: duplicate migration version %d", out[i].version)
		}
	}
	return out, nil
}

// checkSignature records the DSP parameters on a fresh index, and refuses to open
// one built with different ones.
func (s *Store) checkSignature(ctx context.Context, want string) error {
	if want == "" {
		return nil
	}

	var got string
	err := s.db.QueryRowContext(ctx,
		`SELECT value FROM meta WHERE key = ?`, metaDSPSignature).Scan(&got)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// A fresh index, or one predating this check. Adopt the current settings.
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO meta (key, value) VALUES (?, ?)`, metaDSPSignature, want)
		if err != nil {
			return fmt.Errorf("sqlite: recording dsp signature: %w", err)
		}
		return nil
	case err != nil:
		return fmt.Errorf("sqlite: reading dsp signature: %w", err)
	case got != want:
		return fmt.Errorf("%w: index has %s, this engine produces %s — re-index, "+
			"or point SHAZAM_DB_PATH at a different file", store.ErrSignatureMismatch, got, want)
	}
	return nil
}

func (s *Store) StoreFingerprints(ctx context.Context, fps map[uint32]models.Couple) error {
	if len(fps) == 0 {
		return nil
	}

	// One transaction for the whole song. A three-minute track is ~30k rows, and
	// per-row autocommit means 30k fsyncs — two orders of magnitude slower, and
	// it leaves a partially indexed song behind if the run is interrupted, which
	// is worse than useless: the song then matches weakly instead of not at all.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Prepared once, executed 30k times. Re-parsing the same INSERT per row is
	// most of the remaining cost after the transaction.
	//
	// OR IGNORE rather than a duplicate-key error: re-indexing a song after an
	// interrupted run is a normal thing to do, and the primary key already
	// guarantees one row per (address, anchor time, song).
	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO fingerprints (address, anchor_time_ms, song_id)
		VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("sqlite: prepare insert: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	n := 0
	for addr, c := range fps {
		// Checked periodically rather than per row: ctx.Err() on every one of 30k
		// iterations costs more than the insert it guards.
		if n%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		n++

		if _, err := stmt.ExecContext(ctx, int64(addr), int64(c.AnchorTimeMs), int64(c.SongID)); err != nil {
			return fmt.Errorf("sqlite: inserting fingerprint %#08x: %w", addr, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: commit: %w", err)
	}
	return nil
}

func (s *Store) GetCouples(ctx context.Context, addresses []uint32) (map[uint32][]models.Couple, error) {
	out := make(map[uint32][]models.Couple, len(addresses))
	if len(addresses) == 0 {
		return out, nil
	}

	// Deduplicated first. A query constellation routinely produces the same
	// address more than once, and without this the same rows are fetched and
	// appended repeatedly — inflating every candidate's vote count by however
	// many times the query happened to repeat itself.
	unique := make([]uint32, 0, len(addresses))
	seen := make(map[uint32]struct{}, len(addresses))
	for _, a := range addresses {
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		unique = append(unique, a)
	}

	for start := 0; start < len(unique); start += maxLookupParams {
		end := min(start+maxLookupParams, len(unique))
		if err := s.getCouplesChunk(ctx, unique[start:end], out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) getCouplesChunk(ctx context.Context, chunk []uint32, out map[uint32][]models.Couple) error {
	query := `SELECT address, anchor_time_ms, song_id FROM fingerprints WHERE address IN (?` +
		strings.Repeat(",?", len(chunk)-1) + `)`

	args := make([]any, len(chunk))
	for i, a := range chunk {
		args[i] = int64(a)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("sqlite: looking up %d addresses: %w", len(chunk), err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var address, anchor, songID int64
		if err := rows.Scan(&address, &anchor, &songID); err != nil {
			return fmt.Errorf("sqlite: scanning couple: %w", err)
		}
		out[uint32(address)] = append(out[uint32(address)], models.Couple{
			AnchorTimeMs: uint32(anchor),
			SongID:       uint32(songID),
		})
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sqlite: reading couples: %w", err)
	}
	return nil
}

func (s *Store) RegisterSong(ctx context.Context, title, artist, ytID string) (uint32, error) {
	key := models.SongKey(artist, title)

	res, err := s.db.ExecContext(ctx,
		`INSERT INTO songs (title, artist, ytid, key) VALUES (?, ?, ?, ?)`,
		title, artist, nullable(ytID), key)
	if err != nil {
		// The UNIQUE constraint on key is the dedupe. Matched on the message
		// because the driver does not expose a typed constraint error, and the
		// alternative — SELECT then INSERT — races with a concurrent ingest
		// worker and would let the duplicate through anyway.
		if strings.Contains(strings.ToLower(err.Error()), "unique constraint") {
			return 0, fmt.Errorf("%w: %s", store.ErrDuplicateSong, key)
		}
		return 0, fmt.Errorf("sqlite: registering song: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("sqlite: reading new song id: %w", err)
	}
	return uint32(id), nil
}

func (s *Store) GetSong(ctx context.Context, id uint32) (models.Song, error) {
	return s.scanSong(s.db.QueryRowContext(ctx, selectSong+` WHERE id = ?`, int64(id)))
}

func (s *Store) GetSongByKey(ctx context.Context, key string) (models.Song, error) {
	return s.scanSong(s.db.QueryRowContext(ctx, selectSong+` WHERE key = ?`, key))
}

const selectSong = `SELECT id, title, artist, COALESCE(ytid, ''), key,
	COALESCE(duration, 0), created_at FROM songs`

func (s *Store) scanSong(row *sql.Row) (models.Song, error) {
	var (
		song models.Song
		id   int64
	)
	err := row.Scan(&id, &song.Title, &song.Artist, &song.YouTubeID,
		&song.Key, &song.Duration, &song.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Song{}, store.ErrNotFound
	}
	if err != nil {
		return models.Song{}, fmt.Errorf("sqlite: reading song: %w", err)
	}
	song.ID = uint32(id)
	return song, nil
}

func (s *Store) ListSongs(ctx context.Context, limit, offset int) ([]models.Song, error) {
	if offset < 0 {
		offset = 0
	}
	// SQLite requires a LIMIT before it will accept an OFFSET. -1 means unbounded,
	// which is how "no limit" is expressed without building a second query.
	if limit <= 0 {
		limit = -1
	}

	rows, err := s.db.QueryContext(ctx,
		selectSong+` ORDER BY id LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("sqlite: listing songs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := []models.Song{}
	for rows.Next() {
		var (
			song models.Song
			id   int64
		)
		if err := rows.Scan(&id, &song.Title, &song.Artist, &song.YouTubeID,
			&song.Key, &song.Duration, &song.CreatedAt); err != nil {
			return nil, fmt.Errorf("sqlite: scanning song: %w", err)
		}
		song.ID = uint32(id)
		out = append(out, song)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: reading songs: %w", err)
	}
	return out, nil
}

func (s *Store) DeleteSong(ctx context.Context, id uint32) error {
	// The fingerprints go with it through ON DELETE CASCADE, which only fires
	// because foreign_keys is set in the DSN on every pooled connection.
	res, err := s.db.ExecContext(ctx, `DELETE FROM songs WHERE id = ?`, int64(id))
	if err != nil {
		return fmt.Errorf("sqlite: deleting song %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite: deleting song %d: %w", id, err)
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) CountFingerprints(ctx context.Context, songID uint32) (int64, error) {
	// idx_fp_song makes this a lookup rather than a scan of the whole table.
	var n int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM fingerprints WHERE song_id = ?`, int64(songID)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sqlite: counting fingerprints for song %d: %w", songID, err)
	}
	return n, nil
}

func (s *Store) Stats(ctx context.Context) (models.Stats, error) {
	var st models.Stats
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM songs`).Scan(&st.Songs); err != nil {
		return models.Stats{}, fmt.Errorf("sqlite: counting songs: %w", err)
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM fingerprints`).Scan(&st.Fingerprints); err != nil {
		return models.Stats{}, fmt.Errorf("sqlite: counting fingerprints: %w", err)
	}
	return st, nil
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.db.Close() })
	return s.closeErr
}

// nullable stores an empty string as NULL, so "no YouTube ID" is one value in
// the database rather than two that behave differently in a UNIQUE index.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
