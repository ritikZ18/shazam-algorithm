// Package cache is a content-addressed cache of already-downloaded audio.
//
// Downloading a track costs ten to sixty seconds, a yt-dlp process, an ffmpeg
// transcode and somebody's bandwidth. Doing it twice for the same song in the
// same format is pure waste, and on a shared instance it is the common case
// rather than the rare one.
//
// Files are stored under a hash of the request, never under a title. Two reasons,
// and the first is not the obvious one: a title-derived name is a filesystem path
// built from a tag written by a stranger, which is a class of bug this project
// avoids by never creating the situation. The second is that the hash *is* the
// lookup key, so a cache hit is a stat call rather than a scan.
package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultMaxBytes caps the cache directory.
//
// Five gigabytes is roughly five hundred tracks at a typical mp3 size — enough
// that a personal library stays resident, small enough that it cannot quietly
// fill the disk the index also lives on. Configured by SHAZAM_DOWNLOAD_CACHE_MAX.
const DefaultMaxBytes int64 = 5 << 30

// Key identifies one cached file.
//
// Format and quality are part of the identity, not decoration: the same song at
// mp3/0 and opus/5 are different files, and a cache that ignored the difference
// would serve whichever was fetched first and silently disregard what the second
// caller asked for.
type Key struct {
	SongID  uint32
	Format  string
	Quality string
}

// Name is the filename this key is stored under.
//
// A hash of the tuple rather than the tuple itself, so the name has a fixed
// length and a fixed alphabet whatever the inputs were. Truncated to 32 hex
// characters — 128 bits, which is far past the point where a collision within one
// directory of a few thousand files is worth reasoning about.
func (k Key) Name() string {
	q := k.Quality
	if q == "" {
		q = "default"
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s", k.SongID, strings.ToLower(k.Format), q)))
	return hex.EncodeToString(sum[:])[:32] + "." + strings.ToLower(k.Format)
}

// Cache is a size-capped directory of downloaded audio.
//
// Safe for concurrent use. The lock covers the bookkeeping, not the file I/O:
// copying a file while holding it would block every lookup for the length of a
// disk write.
type Cache struct {
	dir      string
	maxBytes int64

	mu      sync.Mutex
	entries map[string]*entry
	total   int64
}

type entry struct {
	name     string
	size     int64
	accessed time.Time
}

// Open prepares a cache directory, adopting whatever is already in it.
//
// Adopting rather than clearing, because the point of a cache that survives a
// restart is that it survives a restart — and because the alternative, deleting
// files at startup, is a destructive default in a directory the operator
// configured and may have pointed somewhere surprising.
func Open(dir string, maxBytes int64) (*Cache, error) {
	if dir == "" {
		return nil, errors.New("cache: directory is empty")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("cache: preparing %s: %w", dir, err)
	}

	c := &Cache{dir: dir, maxBytes: maxBytes, entries: map[string]*entry{}}
	if err := c.scan(); err != nil {
		return nil, err
	}
	// An adopted directory can already be over the cap — the operator lowered the
	// limit, or the previous run was killed before it could evict. Trimming now
	// rather than on the next download means an idle instance does not sit over
	// its limit indefinitely.
	c.Evict()
	return c, nil
}

// scan rebuilds the index from what is on disk.
//
// Modification time stands in for access time: most Linux filesystems mount with
// relatime, which updates atime at most once a day, so atime would rank a file
// touched an hour ago the same as one touched at breakfast. Put and Get both
// write mtime deliberately, which makes it an accurate record of use rather than
// an accident of mounting options.
func (c *Cache) scan() error {
	items, err := os.ReadDir(c.dir)
	if err != nil {
		return fmt.Errorf("cache: reading %s: %w", c.dir, err)
	}
	for _, it := range items {
		if it.IsDir() || strings.HasPrefix(it.Name(), ".") {
			continue
		}
		info, err := it.Info()
		if err != nil {
			// Vanished between the listing and the stat. Not an error: another
			// process removing a file from a cache directory is exactly what a
			// cache directory is for.
			continue
		}
		c.entries[it.Name()] = &entry{name: it.Name(), size: info.Size(), accessed: info.ModTime()}
		c.total += info.Size()
	}
	return nil
}

// Dir is the directory this cache manages.
func (c *Cache) Dir() string { return c.dir }

// Get returns the path of a cached file, and whether it was there.
//
// A hit updates the recency record, which is the only thing keeping eviction
// honest: a track played every day and a track fetched once a year are otherwise
// indistinguishable to the LRU.
func (c *Cache) Get(k Key) (string, bool) {
	name := k.Name()
	path := filepath.Join(c.dir, name)

	c.mu.Lock()
	e, ok := c.entries[name]
	if ok {
		e.accessed = time.Now()
	}
	c.mu.Unlock()

	if !ok {
		return "", false
	}

	// Trust the filesystem over the index. The file can be deleted underneath us
	// — by an operator clearing space, by another instance sharing the volume —
	// and returning a path to something that is gone turns a cache miss into a
	// download failure.
	if _, err := os.Stat(path); err != nil {
		c.mu.Lock()
		if e, still := c.entries[name]; still {
			c.total -= e.size
			delete(c.entries, name)
		}
		c.mu.Unlock()
		return "", false
	}

	// Best-effort, and deliberately not checked: the recency record in memory is
	// what this process uses, and the mtime only matters to the next restart.
	now := time.Now()
	_ = os.Chtimes(path, now, now)

	return path, true
}

// Put moves a finished download into the cache and returns its final path.
//
// Takes ownership of src: on success the source is gone, because the alternative
// is a copy that doubles the disk cost of every download and leaves the original
// to be cleaned up by someone. A rename when the temp directory shares a
// filesystem with the cache, a copy when it does not.
func (c *Cache) Put(k Key, src string) (string, error) {
	info, err := os.Stat(src)
	if err != nil {
		return "", fmt.Errorf("cache: reading downloaded file: %w", err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("cache: %s is a directory", src)
	}

	name := k.Name()
	dst := filepath.Join(c.dir, name)

	if err := move(src, dst); err != nil {
		return "", err
	}

	now := time.Now()
	_ = os.Chtimes(dst, now, now)

	c.mu.Lock()
	// Replacing an existing entry: subtract the old size before adding the new,
	// or the running total drifts upward every time a file is refetched and the
	// cap starts evicting a cache that is not actually full.
	if old, ok := c.entries[name]; ok {
		c.total -= old.size
	}
	c.entries[name] = &entry{name: name, size: info.Size(), accessed: now}
	c.total += info.Size()
	victims := c.selectVictimsLocked(name)
	c.mu.Unlock()

	c.remove(victims)
	return dst, nil
}

// move relocates a file, falling back to a copy across filesystems.
//
// The fallback is unconditional rather than gated on EXDEV. Detecting "different
// filesystem" means matching a platform-specific errno through a *LinkError, and
// the list is not the same on Linux, macOS and Windows — a missed case would turn
// a working download into a failure on whichever platform was not tested. Trying
// the copy costs nothing when the rename already succeeded, and when the rename
// failed for a real reason the copy fails too and reports it.
func move(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}

	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("cache: storing download: %w", err)
	}
	defer in.Close()

	// A temporary name first, so a crash mid-copy cannot leave a truncated file
	// sitting at the path a future lookup will treat as a complete cache hit.
	tmp := dst + ".partial"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("cache: storing download: %w", err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return fmt.Errorf("cache: storing download: %w", err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("cache: storing download: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("cache: storing download: %w", err)
	}
	_ = os.Remove(src)
	return nil
}

// Size reports the current total in bytes, and the cap.
func (c *Cache) Size() (used, max int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total, c.maxBytes
}

// Len reports how many files are cached.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Delete removes one entry. Absent entries are not an error.
func (c *Cache) Delete(k Key) error {
	name := k.Name()

	c.mu.Lock()
	e, ok := c.entries[name]
	if ok {
		c.total -= e.size
		delete(c.entries, name)
	}
	c.mu.Unlock()

	if !ok {
		return nil
	}
	if err := os.Remove(filepath.Join(c.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cache: removing %s: %w", name, err)
	}
	return nil
}

// remove deletes evicted files, restoring the bookkeeping for any that survive.
//
// A file that cannot be deleted — held open by a reader on Windows, or on a
// read-only mount — has to go back into the index. Forgetting it would lose track
// of bytes that are still on disk, and the cap would drift further out of touch
// with reality on every eviction.
func (c *Cache) remove(victims []*entry) {
	for _, v := range victims {
		err := os.Remove(filepath.Join(c.dir, v.name))
		if err == nil || errors.Is(err, os.ErrNotExist) {
			continue
		}
		c.mu.Lock()
		if _, replaced := c.entries[v.name]; !replaced {
			c.entries[v.name] = v
			c.total += v.size
		}
		c.mu.Unlock()
	}
}

// sortByAge orders entries oldest first.
func sortByAge(es []*entry) {
	sort.Slice(es, func(i, j int) bool {
		if es[i].accessed.Equal(es[j].accessed) {
			// Deterministic on ties, which matter more here than they look: files
			// adopted at startup all carry whatever mtime they had, and a test
			// that writes several in one millisecond would otherwise evict a
			// different one on every run.
			return es[i].name < es[j].name
		}
		return es[i].accessed.Before(es[j].accessed)
	})
}
