package downloader

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// The name a file is *served* under, which is not the name it is *stored* under.
//
// On disk everything is a hash: opaque, fixed length, guaranteed safe. That is
// deliberate — a filename derived from a title reaches the filesystem, and the
// title comes from a tag written by a stranger. Only at the moment of handing the
// file to a browser does the display name matter, and by then it is a header
// value rather than a path, which is a much smaller blast radius.
//
// It still has to be right. A user who downloads a track gets this name on their
// own machine, and "safe" there means safe on all three of Windows, macOS and
// Linux, whose rules are a union rather than a superset of each other.

// MaxStemBytes bounds the "{artist} - {title}" part of a download filename.
//
// Bytes, not characters, and that distinction is the whole reason for the
// constant. Filesystems cap a single path component at 255 *bytes*; a CJK title
// character costs three and an emoji four, so a 90-character Japanese title is
// already over a limit that a rune count would report as comfortable.
//
// 180 leaves room for the extension and for the " (1)" a browser appends on a
// collision. No real song title needs more, and the ones that appear to are
// almost always a full tracklist pasted into a tag.
const MaxStemBytes = 180

// illegal matches every character that some target filesystem rejects.
//
// The union of three sets of rules: Windows forbids <>:"/\|?* outright, the
// forward slash is a separator on Unix, and control characters are either
// rejected or — worse — silently accepted and then truncate the name at the NUL
// when it reaches a C API.
var illegal = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f\x7f]`)

// windowsReserved are device names that cannot be a filename on Windows.
//
// Reserved with an extension too: CON.mp3 is as unusable as CON, which is the
// part that catches people out, because the sanitiser that only checks the whole
// name passes it.
var windowsReserved = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com0": true, "com1": true, "com2": true, "com3": true, "com4": true,
	"com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt0": true, "lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true,
	"lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// fallbackName is used when sanitising leaves nothing at all. A song whose title
// is entirely emoji, or entirely slashes, still has to download as something.
const fallbackName = "download"

// SafeFilename builds the name a downloaded track is offered to the user as.
//
// Always a bare filename: no directory component survives, because the pieces
// that could form one are removed rather than escaped. That is the property worth
// stating plainly — a title of "../../etc/passwd" cannot produce a path, since by
// the time the traversal would be interpreted there are no separators left in the
// string for it to be made of.
func SafeFilename(artist, title, ext string) string {
	// Each part is cleaned before they are joined, not after. Joining first means
	// an artist that sanitises away to nothing still contributes its separator,
	// and the file arrives called " - Kashmir.mp3".
	a, t := cleanText(artist), cleanText(title)

	stem := t
	switch {
	case a != "" && t != "":
		stem = a + " - " + t
	case t == "":
		stem = a
	}
	if stem == "" {
		stem = fallbackName
	}
	stem = truncateBytes(stem, MaxStemBytes)

	// The reserved-name check applies to the assembled stem, since that is what
	// reaches the filesystem, and to the part before the first dot, since that is
	// where Windows applies it.
	if head, _, _ := strings.Cut(stem, "."); windowsReserved[strings.ToLower(head)] {
		stem = "_" + stem
	}

	// Trailing dots and spaces again, because truncation can expose a new one.
	// Windows strips them when creating the file and then cannot find the file it
	// was asked for under the name it was given.
	stem = strings.TrimRight(stem, ". ")
	if stem == "" {
		stem = fallbackName
	}

	if ext = cleanText(strings.ToLower(ext)); ext == "" {
		return stem
	}
	return stem + "." + strings.TrimPrefix(ext, ".")
}

// cleanText reduces one piece of text to characters that are safe on every
// target filesystem, without changing what it says any more than it has to.
func cleanText(s string) string {
	// Invalid UTF-8 first. A tag can carry bytes that are not a valid encoding at
	// all, and every rule below is expressed in runes — running them over
	// undecodable bytes gives results that depend on where the invalid sequence
	// happened to fall.
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}

	s = illegal.ReplaceAllString(s, " ")

	// Separators are now spaces, which turns "../../etc/passwd" into the words
	// ".. .. etc passwd". The traversal is already dead — there is nothing left
	// for it to be made of — but the ".." tokens are meaningless residue, and a
	// file called ".. .. etc passwd.mp3" looks like a bug rather than a defence.
	fields := strings.Fields(s)
	kept := fields[:0]
	for _, f := range fields {
		if strings.Trim(f, ".") == "" {
			continue
		}
		kept = append(kept, f)
	}
	s = strings.Join(kept, " ")

	// Leading dots hide the file on Unix; trailing dots and spaces are silently
	// stripped by Windows, which then cannot find the file under the name it was
	// given.
	return strings.TrimRight(strings.TrimLeft(s, "."), ". ")
}

// truncateBytes cuts a string to a byte budget without splitting a rune.
//
// Splitting one would leave a partial encoding at the end — which is invalid
// UTF-8, and therefore something that some filesystem, some HTTP client or some
// terminal along the way will reject or mangle.
func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	// Back up to a rune boundary. utf8.DecodeLastRune on the truncated prefix
	// reports RuneError with size 1 exactly when the tail is a partial sequence.
	cut := s[:max]
	for len(cut) > 0 {
		r, size := utf8.DecodeLastRuneInString(cut)
		if r != utf8.RuneError || size > 1 {
			break
		}
		cut = cut[:len(cut)-1]
	}
	return strings.TrimRight(cut, ". ")
}
