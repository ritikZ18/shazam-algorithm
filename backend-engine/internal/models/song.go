package models

import (
	"strings"
	"time"
	"unicode"
)

// Song is one indexed recording.
type Song struct {
	ID     uint32
	Title  string
	Artist string

	// YouTubeID is the source the original recording can be fetched from, when
	// one is known. Empty for songs ingested from local files.
	YouTubeID string

	// Key is the normalised identity used to detect that a song is already
	// indexed. See SongKey.
	Key string

	// Duration in seconds. Zero when unknown.
	Duration float64

	CreatedAt time.Time
}

// Stats describes the index.
type Stats struct {
	Songs        int
	Fingerprints int64
}

// SongKey normalises an artist and title into the identity used for dedupe.
//
// Ingestion sees the same recording spelled several ways — "The Beatles" and
// "the beatles", trailing spaces, doubled spaces from a scraped tag, a
// non-breaking space out of a web page. Indexing a track twice does not corrupt
// anything, but it splits that track's evidence across two IDs so both score
// half as well, and it is the top scorer that decides the answer.
//
// Deliberately conservative: case, whitespace and surrounding punctuation only.
// It does not strip "(Official Video)", "feat. …", or "- Remastered 2009",
// because those change which recording is meant often enough that folding them
// here would merge genuinely different audio. Phase 7's ingest dedupe is where
// that judgement belongs, with the metadata to make it.
//
// The separator is "---" because a single hyphen appears inside real titles and
// would make "Artist - Title" ambiguous with an artist called "Artist - Title".
func SongKey(artist, title string) string {
	return normaliseField(artist) + "---" + normaliseField(title)
}

func normaliseField(s string) string {
	// Fold every kind of space — tab, non-breaking, en quad — to a single ASCII
	// space, then collapse runs. strings.Fields does both in one pass.
	folded := strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ")
	return strings.ToLower(strings.Trim(folded, " -_.,"))
}
