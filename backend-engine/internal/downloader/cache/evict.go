package cache

// Eviction, and why it is least-recently-used rather than anything cleverer.
//
// The access pattern here is not uniform: a small set of tracks gets fetched
// repeatedly and everything else is fetched once. LRU is exactly right for that
// shape, and every refinement — size-weighted scoring, frequency counting, a
// second-chance queue — buys accuracy in a regime this cache never enters, at the
// cost of behaviour an operator can no longer predict from the directory listing.
//
// The cap is a target, not an invariant. It is enforced after a write rather than
// before, which means the directory can briefly exceed it by the size of one
// track. Enforcing it beforehand would mean either refusing a download the user
// asked for, or evicting files to make room for something that might then fail to
// download — trading a few megabytes of overshoot for a cache that throws away
// good data on a request that never completed.

// selectVictimsLocked chooses what to evict, and removes it from the index.
//
// Returns the entries rather than deleting the files, so the caller can drop the
// lock before touching the disk. Removing a hundred files while holding the mutex
// would stall every concurrent lookup for the duration.
//
// The caller must hold c.mu.
func (c *Cache) selectVictimsLocked(protect string) []*entry {
	if c.total <= c.maxBytes {
		return nil
	}

	candidates := make([]*entry, 0, len(c.entries))
	for name, e := range c.entries {
		// Never the file that was just written. It is the newest, so LRU would not
		// reach it anyway — until the moment it is on its own larger than the whole
		// cap, when LRU would evict everything else and then evict it too, leaving
		// the caller holding a path to a file that no longer exists.
		if name == protect {
			continue
		}
		candidates = append(candidates, e)
	}
	sortByAge(candidates)

	var victims []*entry
	for _, e := range candidates {
		if c.total <= c.maxBytes {
			break
		}
		delete(c.entries, e.name)
		c.total -= e.size
		victims = append(victims, e)
	}
	return victims
}

// Evict brings the cache under its cap without writing anything.
//
// Exists because the cap can change under a running cache — the operator lowers
// SHAZAM_DOWNLOAD_CACHE_MAX and restarts, or a directory that was already over
// the limit is adopted at startup. Without this the excess would sit there until
// the next download happened to trigger eviction, which on an idle instance could
// be days.
func (c *Cache) Evict() {
	c.mu.Lock()
	victims := c.selectVictimsLocked("")
	c.mu.Unlock()
	c.remove(victims)
}
