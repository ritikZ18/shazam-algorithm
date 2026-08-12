package resolve_test

import (
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/resolve"
)

// Most music is not on a Topic or VEVO channel.
//
// Independent releases, small labels, older catalogue, anything uploaded by the
// artist themselves — none of it carries the auto-generated markers, and a
// resolver that needed them would fail on the majority of a real library. The
// channel signal is a bonus, not a requirement: it is worth at most 30 of a
// possible 95, so duration and title agreement can carry a candidate on their own.
func TestUnofficialChannelStillResolves(t *testing.T) {
	tgt := resolve.Target{
		Artist:   "Some Independent Band",
		Title:    "A Quiet Song",
		Duration: 3*time.Minute + 42*time.Second,
	}

	candidates := []resolve.Candidate{
		{ID: "personal", Title: "Some Independent Band - A Quiet Song",
			Channel: "bandcamp uploads", Duration: 3*time.Minute + 42*time.Second, Views: 4_200},
		{ID: "wrongsong", Title: "Some Independent Band - A Loud Song",
			Channel: "bandcamp uploads", Duration: 3*time.Minute + 41*time.Second, Views: 9_000},
	}

	best, score, ok := resolve.Best(candidates, tgt, resolve.DefaultWeights())
	if !ok {
		t.Fatal("no candidate resolved for a song with no official upload — the " +
			"channel signal is being treated as a requirement")
	}
	if best.ID != "personal" {
		t.Fatalf("picked %q, want the matching title", best.ID)
	}
	if score.Channel != 0 {
		t.Errorf("an unrelated channel scored %.1f on the channel axis", score.Channel)
	}
	t.Logf("resolved with no channel signal at all: duration %.1f similarity %.1f "+
		"views %.1f = %.1f", score.Duration, score.Similarity, score.Views, score.Total)

	// The point: this must be a usable score, not a technicality that squeaks
	// past zero.
	if score.Total < 50 {
		t.Errorf("total %.1f is too low to survive alongside an official upload of "+
			"a different song", score.Total)
	}
}

// The failure mode the user is actually worried about: an official upload of the
// *wrong* recording out-ranking an unofficial upload of the right one.
func TestRightRecordingBeatsOfficialWrongOne(t *testing.T) {
	tgt := resolve.Target{Artist: "Artist", Title: "Deep Cut", Duration: 5 * time.Minute}

	candidates := []resolve.Candidate{
		// Official, popular, and three minutes adrift — a different recording.
		{ID: "official-other", Title: "Artist - Deep Cut", Channel: "Artist - Topic",
			Duration: 2 * time.Minute, Views: 10_000_000},
		// A stranger's upload of the actual recording.
		{ID: "unofficial-right", Title: "Artist - Deep Cut", Channel: "old vinyl rips",
			Duration: 5 * time.Minute, Views: 800},
	}

	best, _, ok := resolve.Best(candidates, tgt, resolve.DefaultWeights())
	if !ok {
		t.Fatal("nothing resolved")
	}
	if best.ID != "unofficial-right" {
		t.Fatalf("picked %q — an official upload of the wrong length beat the "+
			"right recording. Duration has to outrank the channel", best.ID)
	}
}

// And the honest limit: when every candidate is a different recording, there is
// no answer. Ranked returns nothing rather than the least-bad cover.
func TestNothingUsableReturnsNothing(t *testing.T) {
	tgt := resolve.Target{Artist: "Artist", Title: "Song", Duration: 4 * time.Minute}
	candidates := []resolve.Candidate{
		{ID: "a", Title: "Song (Live)", Channel: "Artist - Topic", Duration: 4 * time.Minute},
		{ID: "b", Title: "Song - Cover", Channel: "Someone", Duration: 4 * time.Minute},
	}
	if got := resolve.Ranked(candidates, tgt, resolve.DefaultWeights()); len(got) != 0 {
		t.Fatalf("kept %d candidates, all of which are different recordings", len(got))
	}
}
