package cache_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/cache"
)

// write creates a file of n bytes in a temp dir and returns its path.
func write(t *testing.T, dir string, name string, n int) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, make([]byte, n), 0o644); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}
	return path
}

func TestPutAndGet(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()
	c, err := cache.Open(dir, 1<<20)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	k := cache.Key{SongID: 7, Format: "mp3", Quality: "0"}
	if _, ok := c.Get(k); ok {
		t.Fatal("empty cache reported a hit")
	}

	src := write(t, staging, "download.mp3", 1024)
	path, err := c.Put(k, src)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	// Put takes ownership: leaving the source behind doubles the disk cost of
	// every download.
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Errorf("the source file is still at %s", src)
	}

	got, ok := c.Get(k)
	if !ok {
		t.Fatal("no hit after Put")
	}
	if got != path {
		t.Errorf("Get returned %q, Put returned %q", got, path)
	}
	if used, _ := c.Size(); used != 1024 {
		t.Errorf("size is %d, want 1024", used)
	}
}

// Format and quality are part of the identity. A cache that ignored them would
// serve whichever was fetched first.
func TestKeyDistinguishesFormatAndQuality(t *testing.T) {
	keys := []cache.Key{
		{SongID: 1, Format: "mp3", Quality: "0"},
		{SongID: 1, Format: "mp3", Quality: "5"},
		{SongID: 1, Format: "opus", Quality: "0"},
		{SongID: 2, Format: "mp3", Quality: "0"},
	}

	seen := map[string]cache.Key{}
	for _, k := range keys {
		name := k.Name()
		if other, clash := seen[name]; clash {
			t.Errorf("%+v and %+v both hash to %q", k, other, name)
		}
		seen[name] = k
	}

	// Case in the format must not split the identity.
	if a, b := (cache.Key{SongID: 1, Format: "MP3"}).Name(), (cache.Key{SongID: 1, Format: "mp3"}).Name(); a != b {
		t.Errorf("MP3 hashes to %q and mp3 to %q", a, b)
	}
}

func TestEvictionRespectsTheCap(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()
	c, err := cache.Open(dir, 3000)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Four 1000-byte files into a 3000-byte cache.
	var keys []cache.Key
	for i := 1; i <= 4; i++ {
		k := cache.Key{SongID: uint32(i), Format: "mp3"}
		keys = append(keys, k)
		if _, err := c.Put(k, write(t, staging, k.Name(), 1000)); err != nil {
			t.Fatalf("Put %d: %v", i, err)
		}
		// Separate the recency stamps, which are what the LRU orders on.
		time.Sleep(2 * time.Millisecond)
	}

	if used, max := c.Size(); used > max {
		t.Errorf("cache holds %d bytes, cap is %d", used, max)
	}
	if _, ok := c.Get(keys[0]); ok {
		t.Error("the oldest entry survived eviction")
	}
	for _, k := range keys[1:] {
		if _, ok := c.Get(k); !ok {
			t.Errorf("%+v was evicted before the oldest entry", k)
		}
	}

	// The directory has to agree with the bookkeeping — an index that says three
	// files while four are on disk is how a cap silently stops holding.
	items, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Errorf("%d files on disk, index says %d", len(items), c.Len())
	}
}

// LRU means least-recently-*used*, not least-recently-written. A track fetched
// once a year and one played every day are otherwise indistinguishable.
func TestGetRefreshesRecency(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()
	c, err := cache.Open(dir, 3000)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	first := cache.Key{SongID: 1, Format: "mp3"}
	second := cache.Key{SongID: 2, Format: "mp3"}
	third := cache.Key{SongID: 3, Format: "mp3"}

	for _, k := range []cache.Key{first, second, third} {
		if _, err := c.Put(k, write(t, staging, k.Name(), 1000)); err != nil {
			t.Fatalf("Put: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
	}

	// Touch the oldest, then overflow. The one that has not been read since it
	// was written should go instead.
	if _, ok := c.Get(first); !ok {
		t.Fatal("first entry missing before the touch")
	}
	time.Sleep(2 * time.Millisecond)

	fourth := cache.Key{SongID: 4, Format: "mp3"}
	if _, err := c.Put(fourth, write(t, staging, fourth.Name(), 1000)); err != nil {
		t.Fatalf("Put: %v", err)
	}

	if _, ok := c.Get(first); !ok {
		t.Error("the entry that was just read got evicted")
	}
	if _, ok := c.Get(second); ok {
		t.Error("the least recently used entry survived")
	}
}

// The point of a cache that survives a restart is that it survives a restart.
func TestReopenAdoptsExistingFiles(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()
	k := cache.Key{SongID: 42, Format: "mp3", Quality: "0"}

	first, err := cache.Open(dir, 1<<20)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := first.Put(k, write(t, staging, "a.mp3", 2048)); err != nil {
		t.Fatalf("Put: %v", err)
	}

	second, err := cache.Open(dir, 1<<20)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if _, ok := second.Get(k); !ok {
		t.Error("a reopened cache did not find the file it had already downloaded")
	}
	if used, _ := second.Size(); used != 2048 {
		t.Errorf("adopted size is %d, want 2048", used)
	}
}

// A directory that is already over the cap — the operator lowered the limit —
// gets trimmed at startup rather than on the next download.
func TestReopenEvictsOverCap(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()

	generous, err := cache.Open(dir, 1<<20)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for i := 1; i <= 4; i++ {
		k := cache.Key{SongID: uint32(i), Format: "mp3"}
		if _, err := generous.Put(k, write(t, staging, k.Name(), 1000)); err != nil {
			t.Fatalf("Put: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
	}

	tight, err := cache.Open(dir, 2500)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if used, max := tight.Size(); used > max {
		t.Errorf("after reopening with a lower cap, %d bytes against a cap of %d", used, max)
	}
}

// The file can vanish underneath us — an operator clearing space, another
// instance sharing the volume. Reporting a hit on a path that is gone turns a
// cache miss into a download failure.
func TestGetHandlesAFileDeletedUnderneath(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()
	c, err := cache.Open(dir, 1<<20)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	k := cache.Key{SongID: 1, Format: "mp3"}
	path, err := c.Put(k, write(t, staging, "a.mp3", 512))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	if _, ok := c.Get(k); ok {
		t.Error("reported a hit for a file that is not there")
	}
	if used, _ := c.Size(); used != 0 {
		t.Errorf("size is %d after the only file vanished, want 0", used)
	}
}

// Refetching the same track must not inflate the running total, or the cap
// starts evicting a cache that is not full.
func TestPutOverExistingKeyDoesNotDoubleCount(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()
	c, err := cache.Open(dir, 1<<20)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	k := cache.Key{SongID: 1, Format: "mp3"}
	if _, err := c.Put(k, write(t, staging, "a.mp3", 1000)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, err := c.Put(k, write(t, staging, "b.mp3", 1500)); err != nil {
		t.Fatalf("Put again: %v", err)
	}

	if used, _ := c.Size(); used != 1500 {
		t.Errorf("size is %d after replacing a 1000-byte file with a 1500-byte one, want 1500", used)
	}
	if c.Len() != 1 {
		t.Errorf("%d entries for one key", c.Len())
	}
}

// Run with -race. Concurrent readers and writers over one cache is the normal
// case, not an edge one: every HTTP request is a goroutine.
func TestConcurrentAccess(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()
	c, err := cache.Open(dir, 1<<20)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			k := cache.Key{SongID: uint32(i % 4), Format: "mp3"}
			src := filepath.Join(staging, k.Name()+"."+time.Now().Format("150405.000000000"))
			if err := os.WriteFile(src, make([]byte, 256), 0o644); err != nil {
				t.Errorf("fixture: %v", err)
				return
			}
			if _, err := c.Put(k, src); err != nil {
				t.Errorf("Put: %v", err)
			}
			c.Get(k)
			c.Size()
			c.Len()
		}(i)
	}
	wg.Wait()

	if c.Len() != 4 {
		t.Errorf("%d entries for 4 distinct keys", c.Len())
	}
}

func TestDelete(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()
	c, err := cache.Open(dir, 1<<20)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	k := cache.Key{SongID: 1, Format: "mp3"}
	if _, err := c.Put(k, write(t, staging, "a.mp3", 100)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := c.Delete(k); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := c.Get(k); ok {
		t.Error("hit after Delete")
	}
	// Deleting what is not there is not a failure.
	if err := c.Delete(k); err != nil {
		t.Errorf("second Delete: %v", err)
	}
	if used, _ := c.Size(); used != 0 {
		t.Errorf("size is %d after deleting everything", used)
	}
}

func TestOpenRejectsAnEmptyDirectory(t *testing.T) {
	if _, err := cache.Open("", 1<<20); err == nil {
		t.Error("opened a cache with no directory")
	}
}
