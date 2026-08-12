package models

// Match is one candidate answer to "what is this recording".
type Match struct {
	SongID     uint32
	SongTitle  string
	SongArtist string
	YouTubeID  string

	// Timestamp is where in the track the query starts, in milliseconds.
	Timestamp uint32

	// Score is the number of hashes that agreed on that timestamp. It is the
	// ranking key, and on its own it means very little — see MatchRatio and
	// Separation.
	Score float64

	// AlignedHashes is Score as an integer: hashes that landed in the winning
	// offset bucket. This is the count that has to clear the absolute floor.
	AlignedHashes int

	// MatchedHashes is how many of this song's hashes matched the query at all,
	// at any offset. The gap between this and AlignedHashes is the incoherent
	// remainder — chance collisions, which a large catalogue produces in
	// abundance and which mean nothing.
	MatchedHashes int

	// QueryHashes is the size of the query fingerprint. Carried on every match
	// because every ratio below is meaningless without it.
	QueryHashes int

	// MatchRatio is AlignedHashes over QueryHashes: the fraction of the query
	// that agreed. Comparable across query lengths in a way the raw count is not
	// — 40 aligned hashes is excellent for a 3-second query and mediocre for 30.
	MatchRatio float64

	// Separation is this match's score divided by the next-ranked score, or +Inf
	// when there is no next.
	//
	// On the top match this is the real confidence signal, and the one to build a
	// threshold on. It is naturally scale-free — it does not care how long the
	// query was or how large the catalogue is — and it degrades gracefully:
	// two songs that genuinely share a sample land near 1.0 and say so, where an
	// absolute threshold would confidently pick one.
	Separation float64
}
