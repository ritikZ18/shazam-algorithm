package ingest

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
)

// Reporter prints per-file progress and a closing summary.
//
// A run over a large library takes real time, and silence for twenty minutes is
// indistinguishable from a hang. What makes it readable is that every line is one
// file with a fixed shape, so the eye can scan the status column and ignore the
// rest.
type Reporter struct {
	w io.Writer

	// Verbose prints skipped files too. Off by default: a re-run over a large
	// library is almost entirely skips, and printing them buries the few lines
	// that matter.
	Verbose bool

	start     time.Time
	lastETA   time.Duration
	haveStart bool
}

// NewReporter writes progress to w.
func NewReporter(w io.Writer) *Reporter { return &Reporter{w: w} }

// Handle is the Options.Progress callback.
func (r *Reporter) Handle(ev Event) {
	if !r.haveStart {
		r.start, r.haveStart = time.Now(), true
	}

	switch ev.Status {
	case StatusSkipped:
		if !r.Verbose {
			return
		}
	case StatusInterrupted:
		// Nothing was written and a later run will pick this up. Printing it as
		// an event during a ctrl-c is noise on top of an action the user just took
		// deliberately.
		return
	case StatusFailed:
		// Failures always print, and they print the reason. A summary count of
		// "37 failed" at the end of a twenty-minute run is not actionable.
		fmt.Fprintf(r.w, "  %s  %-44s %-8s %s\n",
			r.counter(ev), truncate(filepath.Base(ev.Path), 44), "failed", shortError(ev.Err))
		return
	}

	suffix := ""
	if ev.Hashes > 0 {
		suffix = fmt.Sprintf("%7d hashes", ev.Hashes)
	}
	// A name that came from the filename rather than tags is marked, because it
	// is a guess and the index will show it to someone.
	guess := ""
	if !ev.Name.FromTags && ev.Status != StatusSkipped {
		guess = " ~"
	}

	fmt.Fprintf(r.w, "  %s  %-44s %-8s %s%s%s\n",
		r.counter(ev),
		truncate(displayName(ev.Name), 44),
		ev.Status,
		suffix,
		guess,
		r.eta(ev),
	)
}

// counter is the "  12/340" prefix, right-aligned so the column does not move.
func (r *Reporter) counter(ev Event) string {
	width := len(fmt.Sprint(ev.Total))
	return fmt.Sprintf("%*d/%d", width, ev.Index, ev.Total)
}

// eta estimates the remaining time from the whole run so far.
//
// Averaged over everything rather than smoothed over recent files, because
// durations vary by an order of magnitude between a skip and a ten-minute track,
// and a recency-weighted estimate swings wildly enough to be worse than none.
func (r *Reporter) eta(ev Event) string {
	if ev.Index < 5 || ev.Index >= ev.Total {
		return ""
	}
	elapsed := time.Since(r.start)
	perFile := elapsed / time.Duration(ev.Index)
	remaining := perFile * time.Duration(ev.Total-ev.Index)
	if remaining < 5*time.Second {
		return ""
	}
	return fmt.Sprintf("  eta %s", remaining.Round(time.Second))
}

// Summary prints the closing report.
func (r *Reporter) Summary(res Result) {
	fmt.Fprintln(r.w)
	fmt.Fprintf(r.w, "%d files in %v\n", res.Total, res.Elapsed.Round(time.Millisecond))

	line := func(label string, n int) {
		if n > 0 {
			fmt.Fprintf(r.w, "  %-10s %d\n", label, n)
		}
	}
	line("indexed", res.Indexed)
	line("skipped", res.Skipped)
	line("repaired", res.Repaired)
	line("replaced", res.Replaced)
	line("failed", res.Failed)
	line("interrupted", res.Interrupted)

	if done := res.Indexed + res.Repaired + res.Replaced; done > 0 {
		fmt.Fprintf(r.w, "  %-10s %d (%d per song)\n", "hashes", res.Hashes, res.Hashes/int64(done))
		fmt.Fprintf(r.w, "  %-10s %.1f songs/min\n", "throughput", res.SongsPerMinute())
	}
	if res.FromFilenames > 0 {
		// Worth saying plainly. These titles are guesses, and they are what a
		// user sees when a match comes back.
		fmt.Fprintf(r.w, "  %-10s %d had no usable tags — artist and title guessed from the filename\n",
			"note", res.FromFilenames)
	}

	if len(res.Failures) > 0 {
		fmt.Fprintf(r.w, "\nfailures:\n")
		for _, f := range res.Failures {
			fmt.Fprintf(r.w, "  %-44s %s\n", truncate(filepath.Base(f.Path), 44), shortError(f.Err))
		}
	}
	if res.Skipped > 0 {
		fmt.Fprintf(r.w, "\n%d already indexed; -force rebuilds them\n", res.Skipped)
	}
}

// shortError renders an error as one readable line.
//
// A failed decode carries ffmpeg's entire stderr, which is several hundred
// characters of repeated diagnostics wrapped across the terminal. Printed
// verbatim for each of thirty bad files it buries every line that matters,
// including the successes. The full error stays on Result.Failures for anything
// that wants it; this is only for the person watching.
//
// The leading path is dropped too — it is already the first column.
func shortError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()

	// ffmpeg's output arrives as one line with "; " between its own lines, and
	// the first fragment is the one that says what went wrong.
	if before, _, found := strings.Cut(msg, "; "); found {
		msg = before
	}
	if before, _, found := strings.Cut(msg, "\n"); found {
		msg = before
	}
	// "…/Album One/broken.wav: audio: decode failed: ffmpeg: exit status 183: X"
	// carries a path the reader can already see. Drop everything up to the last
	// package prefix that is still informative.
	if i := strings.Index(msg, "audio: "); i > 0 {
		msg = msg[i:]
	}
	return truncate(strings.TrimSpace(msg), 96)
}

func displayName(n TrackName) string {
	if n.Artist == "" || n.Artist == unknownArtist {
		return n.Title
	}
	return n.Artist + " — " + n.Title
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}
