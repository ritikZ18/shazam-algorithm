package models

// Couple is the value half of a fingerprint entry: where, and in what, an
// address occurred.
//
// The address (the map key) describes only the *shape* of a peak pair — two
// frequencies and the gap between them — and deliberately says nothing about
// position, so the same pair hashes identically wherever in a track it happens.
// That is what lets a clip recorded from the middle of a song match an index
// built from the whole thing. The position has to live somewhere, though, or
// there would be no way to say *when* the match occurred: it lives here.
//
// Phase 6 subtracts the query's anchor time from AnchorTimeMs to get a candidate
// offset, and a genuine match is the song whose offsets all agree.
type Couple struct {
	// AnchorTimeMs is the anchor peak's position in the song, milliseconds from
	// the start.
	AnchorTimeMs uint32

	// SongID identifies the recording this pair came from.
	SongID uint32
}
