package ingest

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/dhowden/tag"
)

// TrackName is what a file claims to be.
type TrackName struct {
	Artist string
	Title  string

	// FromTags is false when the name was guessed from the filename, which is a
	// far weaker claim — it is reported so a summary can say how much of a run
	// was guesswork.
	FromTags bool
}

// readTrackName extracts artist and title, preferring embedded tags.
//
// Tags first because they are what the file says about itself, and a filename is
// whatever survived being downloaded, renamed and copied between machines. But
// tags are missing often enough — and wrong often enough — that the filename has
// to be a real fallback rather than an error path.
//
// Both feed models.SongKey, so a track tagged "The Beatles" and a file named
// "the beatles - hey jude.mp3" still collapse to one entry.
func readTrackName(path string) TrackName {
	if t, ok := readTags(path); ok {
		return t
	}
	artist, title := splitFilename(path)
	return TrackName{Artist: artist, Title: title, FromTags: false}
}

// readTags reads ID3v1/v2, MP4 atoms, Vorbis comments and FLAC metadata.
//
// A file that cannot be parsed, or whose tags are blank, is not an error — most
// of a real music directory is tagged and some of it is not, and the caller has a
// filename to fall back on either way.
func readTags(path string) (TrackName, bool) {
	f, err := os.Open(path)
	if err != nil {
		return TrackName{}, false
	}
	defer func() { _ = f.Close() }()

	m, err := tag.ReadFrom(f)
	if err != nil {
		return TrackName{}, false
	}

	artist := strings.TrimSpace(m.Artist())
	title := strings.TrimSpace(m.Title())

	// Both are required. A title with no artist collapses every untagged track by
	// one artist into a single key, which silently merges distinct songs — worse
	// than falling back to the filename.
	if artist == "" || title == "" {
		return TrackName{}, false
	}
	return TrackName{Artist: artist, Title: title, FromTags: true}, true
}

// splitFilename guesses artist and title from a filename.
//
// " - " with spaces, never a bare hyphen: real titles contain hyphens, so
// splitting on one turns "Blue Monday - 2016 Remaster" into an artist called
// "Blue Monday". The first separator wins, so "A - B - C" is artist "A".
func splitFilename(path string) (artist, title string) {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))

	// A leading track number is near-universal and belongs to neither field:
	// "03 - Kashmir.mp3" is not by an artist called "03".
	base = strings.TrimSpace(trimTrackNumber(base))

	if before, after, found := strings.Cut(base, " - "); found {
		a, t := strings.TrimSpace(before), strings.TrimSpace(after)
		if a != "" && t != "" {
			return a, t
		}
	}
	if base == "" {
		base = filepath.Base(path)
	}
	return unknownArtist, base
}

const unknownArtist = "Unknown Artist"

// trimTrackNumber removes a leading "03 ", "03. " or "03-" prefix.
//
// Only when what follows still has content, so a file genuinely named "03" keeps
// its name rather than becoming empty.
func trimTrackNumber(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	// Two or three digits is a track number; one could be part of a title, and
	// four is more likely a year.
	if i < 2 || i > 3 {
		return s
	}
	rest := strings.TrimLeft(s[i:], " .-_")
	if rest == "" {
		return s
	}
	return rest
}
