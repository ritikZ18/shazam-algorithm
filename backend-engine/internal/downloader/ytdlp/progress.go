package ytdlp

import (
	"math"
	"strconv"
	"strings"
)

// isFinite rejects the two values ParseFloat will happily produce from text and
// no arithmetic here can survive.
func isFinite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// progressPrefix is the marker this package asks yt-dlp to emit, via
// --progress-template. Unique so it cannot collide with a video title, a
// filename, or any of yt-dlp's own chatter.
const progressPrefix = "SHAZAMDL:"

// ParseProgress extracts a 0..1 fraction from one line of yt-dlp output.
//
// Returns ok=false for anything that is not a progress line, which is most of
// them: yt-dlp interleaves format selection, warnings, ffmpeg output and its own
// summary on the same stream. A parser that panics or guesses on those would
// take the download down with it, so every unrecognised line is simply not
// progress.
func ParseProgress(line string) (float64, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, progressPrefix) {
		return 0, false
	}

	// SHAZAMDL:<downloaded>/<total>
	//
	// Bytes rather than the pre-formatted percent string. yt-dlp's
	// _percent_str is padded, sometimes carries ANSI colour, and reads "NA" for
	// a stream of unknown length — three ways for a naive parse to produce a
	// number that is wrong rather than absent.
	rest := strings.TrimSpace(strings.TrimPrefix(line, progressPrefix))
	before, after, found := strings.Cut(rest, "/")
	if !found {
		return 0, false
	}

	downloaded, err := strconv.ParseFloat(strings.TrimSpace(before), 64)
	if err != nil || !isFinite(downloaded) {
		return 0, false
	}
	total, err := strconv.ParseFloat(strings.TrimSpace(after), 64)
	// The finiteness check has to come before the comparison, not after it.
	// ParseFloat accepts "NaN" and "Inf" as valid input, and every comparison
	// against NaN is false — so `total <= 0` waves it through, the division
	// produces NaN, and both clamps below decline to catch it. A NaN then reaches
	// the API, where encoding/json refuses to marshal it and the whole status
	// response fails on a field that was only ever cosmetic.
	if err != nil || !isFinite(total) || total <= 0 {
		// Unknown total — a live stream, or a server that sent no length. There
		// is a download happening but no fraction to report, and inventing one
		// would produce a bar that jumps backwards.
		return 0, false
	}

	fraction := downloaded / total
	// Clamped rather than trusted. yt-dlp's estimate can exceed the total when
	// the server's content-length was a guess, and a progress bar that reads
	// 104% looks like a bug in the wrong place.
	if fraction < 0 {
		return 0, true
	}
	if fraction > 1 {
		return 1, true
	}
	return fraction, true
}

// DestinationOf extracts the output path from yt-dlp's own reporting.
//
// Needed because the final file is not the one yt-dlp downloads: extraction
// re-encodes to the requested format and the extension changes underneath the
// output template. Asking yt-dlp what it wrote is more reliable than predicting
// it — and much more reliable than globbing the directory afterwards, which
// races with concurrent jobs.
func DestinationOf(line string) (string, bool) {
	line = strings.TrimSpace(line)
	for _, prefix := range []string{
		"[ExtractAudio] Destination: ",
		"[download] Destination: ",
		"[Merger] Merging formats into ",
	} {
		if strings.HasPrefix(line, prefix) {
			path := strings.TrimSpace(strings.TrimPrefix(line, prefix))
			// The Merger reports its target in quotes.
			path = strings.Trim(path, `"`)
			if path != "" {
				return path, true
			}
		}
	}
	// "[download] <path> has already been downloaded" — the cache is ours, not
	// yt-dlp's, but this still names a usable file.
	if strings.HasPrefix(line, "[download] ") && strings.HasSuffix(line, " has already been downloaded") {
		path := strings.TrimSuffix(strings.TrimPrefix(line, "[download] "), " has already been downloaded")
		if path = strings.TrimSpace(path); path != "" {
			return path, true
		}
	}
	return "", false
}
