-- Initial schema: songs, their fingerprints, and the index metadata.

CREATE TABLE IF NOT EXISTS songs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    title       TEXT    NOT NULL,
    artist      TEXT    NOT NULL,
    ytid        TEXT,
    key         TEXT    UNIQUE NOT NULL,   -- normalised "artist---title"
    duration    REAL,
    created_at  TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

-- WITHOUT ROWID stores rows directly in the primary-key B-tree instead of
-- keeping a separate rowid table plus an index into it. On a table that is
-- almost entirely key -- three integers and nothing else -- that removes a level
-- of indirection and a duplicate copy of every column. At 30k rows per song it
-- is the difference between a workable index and one that is mostly overhead.
CREATE TABLE IF NOT EXISTS fingerprints (
    address        INTEGER NOT NULL,
    anchor_time_ms INTEGER NOT NULL,
    song_id        INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    PRIMARY KEY (address, anchor_time_ms, song_id)
) WITHOUT ROWID;

-- The address index is the query path: every lookup is "give me every couple
-- for these addresses". The primary key already leads with address, so this is
-- partly redundant -- kept because the planner uses it for the covering scan and
-- the cost at insert time is small next to what it saves per query.
CREATE INDEX IF NOT EXISTS idx_fp_address ON fingerprints(address);

-- The song index exists for deletion. Without it, ON DELETE CASCADE has to scan
-- the whole fingerprints table to find one song's rows, which turns removing a
-- single track from a large index into minutes.
CREATE INDEX IF NOT EXISTS idx_fp_song ON fingerprints(song_id);

-- Index-wide facts that must survive a restart. Currently the DSP signature:
-- fingerprints are only comparable to queries built with identical parameters,
-- and a mismatched index does not fail loudly -- it silently matches nothing.
CREATE TABLE IF NOT EXISTS meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
