package resolve_test

import (
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/resolve"
)

func target() resolve.Target {
	return resolve.Target{Artist: "Led Zeppelin", Title: "Kashmir", Duration: 8*time.Minute + 32*time.Second}
}

// The studio upload has to beat everything a real search returns alongside it.
func TestStudioUploadWins(t *testing.T) {
	candidates := []resolve.Candidate{
		{ID: "live", Title: "Kashmir (Live at Knebworth 1979)", Channel: "Led Zeppelin",
			Duration: 9*time.Minute + 10*time.Second, Views: 20_000_000},
		{ID: "cover", Title: "Kashmir - Cover by Some Band", Channel: "Some Band",
			Duration: 8*time.Minute + 30*time.Second, Views: 500_000},
		{ID: "sped", Title: "Kashmir (Sped Up)", Channel: "Speed Music",
			Duration: 7*time.Minute + 10*time.Second, Views: 3_000_000},
		{ID: "8d", Title: "Kashmir | 8D AUDIO", Channel: "8D Tunes",
			Duration: 8*time.Minute + 32*time.Second, Views: 1_000_000},
		{ID: "reaction", Title: "FIRST TIME HEARING Kashmir REACTION", Channel: "Reactor",
			Duration: 15 * time.Minute, Views: 2_000_000},
		{ID: "studio", Title: "Kashmir (Remaster)", Channel: "Led Zeppelin - Topic",
			Duration: 8*time.Minute + 33*time.Second, Views: 8_000_000},
		{ID: "video", Title: "Led Zeppelin - Kashmir (Official Video)", Channel: "LedZeppelinVEVO",
			Duration: 8*time.Minute + 35*time.Second, Views: 50_000_000},
	}

	best, score, ok := resolve.Best(candidates, target(), resolve.DefaultWeights())
	if !ok {
		t.Fatal("everything was rejected")
	}
	if best.ID != "studio" {
		t.Fatalf("picked %q (score %.1f), want the Topic upload", best.ID, score.Total)
	}
	t.Logf("winner %q: duration %.1f channel %.1f similarity %.1f views %.1f = %.1f",
		best.ID, score.Duration, score.Channel, score.Similarity, score.Views, score.Total)

	// Every wrong-recording candidate must be rejected outright, not merely
	// out-scored — otherwise it wins whenever the studio upload is absent.
	ranked := resolve.Ranked(candidates, target(), resolve.DefaultWeights())
	for _, c := range ranked {
		switch c.ID {
		case "live", "cover", "sped", "8d", "reaction":
			t.Errorf("%q survived ranking; it is a different recording", c.ID)
		}
	}
	if len(ranked) != 2 {
		t.Errorf("ranked kept %d candidates, want the studio and the video", len(ranked))
	}
}

// Being wrong is worse than being empty. A cover is not a worse copy of the song,
// it is a different recording, and it will not match the fingerprint.
func TestRejectsRatherThanSettles(t *testing.T) {
	candidates := []resolve.Candidate{
		{ID: "cover", Title: "Kashmir (Cover)", Channel: "Someone", Duration: 8*time.Minute + 32*time.Second},
		{ID: "live", Title: "Kashmir Live 1975", Channel: "Bootlegs", Duration: 8*time.Minute + 32*time.Second},
		{ID: "karaoke", Title: "Kashmir Karaoke Version", Channel: "Karaoke Co", Duration: 8*time.Minute + 32*time.Second},
	}
	if _, _, ok := resolve.Best(candidates, target(), resolve.DefaultWeights()); ok {
		t.Fatal("settled for a different recording when there was no right one")
	}
}

// A song whose own name contains a marker word must not disqualify itself.
func TestMarkerWordsInTheSongsOwnName(t *testing.T) {
	cases := []struct {
		artist, title string
		candidate     string
	}{
		{"Wings", "Live and Let Die", "Wings - Live and Let Die"},
		{"Talking Heads", "Remix This", "Talking Heads - Remix This"},
		{"AC/DC", "Live Wire", "AC/DC - Live Wire (Official Audio)"},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			tgt := resolve.Target{Artist: c.artist, Title: c.title, Duration: 3 * time.Minute}
			got := resolve.ScoreCandidate(resolve.Candidate{
				Title: c.candidate, Channel: c.artist + " - Topic", Duration: 3 * time.Minute,
			}, tgt, resolve.DefaultWeights())

			if got.Reject {
				t.Fatalf("rejected the song for containing its own name: %s", got.Reason)
			}
		})
	}
}

func TestDurationIsDecisive(t *testing.T) {
	w := resolve.DefaultWeights()
	tgt := resolve.Target{Artist: "A", Title: "B", Duration: 4 * time.Minute}

	cases := []struct {
		name     string
		duration time.Duration
		reject   bool
	}{
		{"exact", 4 * time.Minute, false},
		{"within tolerance", 4*time.Minute + 2*time.Second, false},
		{"just outside tolerance", 4*time.Minute + 10*time.Second, false},
		{"radio edit", 3*time.Minute + 20*time.Second, true},
		{"extended mix", 7 * time.Minute, true},
	}

	var prev float64 = -1
	for _, c := range cases {
		got := resolve.ScoreCandidate(resolve.Candidate{
			Title: "A B", Channel: "A - Topic", Duration: c.duration,
		}, tgt, w)

		if got.Reject != c.reject {
			t.Errorf("%s: reject = %v (%s), want %v", c.name, got.Reject, got.Reason, c.reject)
			continue
		}
		if !c.reject {
			t.Logf("%-24s duration score %.1f", c.name, got.Duration)
			if prev >= 0 && got.Duration > prev {
				t.Errorf("%s scored higher than a closer duration", c.name)
			}
			prev = got.Duration
		}
	}
}

// The resolver is at its weakest with no duration to compare, which is exactly
// why verification downstream is not optional. It must still function.
func TestUnknownDurationDoesNotReject(t *testing.T) {
	tgt := resolve.Target{Artist: "A", Title: "B"} // no duration
	got := resolve.ScoreCandidate(resolve.Candidate{
		Title: "A - B", Channel: "A - Topic", Duration: 3 * time.Minute,
	}, tgt, resolve.DefaultWeights())

	if got.Reject {
		t.Fatalf("rejected for an unknown duration: %s", got.Reason)
	}
	if got.Duration != 0 {
		t.Errorf("duration scored %.1f with nothing to compare against", got.Duration)
	}
	if got.Total <= 0 {
		t.Error("a candidate with a matching title and an official channel scored nothing")
	}
}

func TestChannelRanking(t *testing.T) {
	tgt := resolve.Target{Artist: "Led Zeppelin", Title: "Kashmir", Duration: 3 * time.Minute}
	w := resolve.DefaultWeights()

	score := func(channel string) float64 {
		return resolve.ScoreCandidate(resolve.Candidate{
			Title: "Kashmir", Channel: channel, Duration: 3 * time.Minute,
		}, tgt, w).Channel
	}

	topic := score("Led Zeppelin - Topic")
	vevo := score("LedZeppelinVEVO")
	official := score("Led Zeppelin Official")
	own := score("Led Zeppelin")
	random := score("Music Uploads 4U")

	t.Logf("topic %.1f  vevo %.1f  official %.1f  own %.1f  random %.1f",
		topic, vevo, official, own, random)

	// Topic channels are auto-generated from the distributor's delivery, which
	// makes them the closest thing to the catalogue recording a search returns.
	if topic <= vevo || vevo <= official || official <= random {
		t.Error("channel ranking is not ordered as intended")
	}
	if random != 0 {
		t.Errorf("an unrelated channel scored %.1f", random)
	}
	if own <= random {
		t.Error("the artist's own channel scored no better than a stranger's")
	}
}

func TestNormalise(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Song (Official Video) [4K]", "song"},
		{"Song (Official Music Video)", "song"},
		{"SONG [HD]", "song"},
		{"Song - Remastered 2009", "song"},
		{"Artist feat. Someone - Song", "artist someone song"},
		{"Song   with   spaces", "song with spaces"},
		{"Sigur Rós — Hoppípolla", "sigur rós hoppípolla"},
		{"", ""},
	}
	for _, c := range cases {
		if got := resolve.Normalise(c.in); got != c.want {
			t.Errorf("Normalise(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestLiveStreamIsAlwaysRejected(t *testing.T) {
	got := resolve.ScoreCandidate(resolve.Candidate{
		Title: "Kashmir", Channel: "Led Zeppelin - Topic",
		Duration: 8*time.Minute + 32*time.Second, IsLive: true,
	}, target(), resolve.DefaultWeights())

	if !got.Reject {
		t.Fatal("a live stream was accepted; it has no complete file to download")
	}
}

func TestRankedIsOrderedAndStable(t *testing.T) {
	candidates := []resolve.Candidate{
		{ID: "weak", Title: "Kashmir", Channel: "Random", Duration: 8*time.Minute + 20*time.Second},
		{ID: "strong", Title: "Led Zeppelin - Kashmir", Channel: "Led Zeppelin - Topic",
			Duration: 8*time.Minute + 32*time.Second, Views: 1_000_000},
		{ID: "middle", Title: "Kashmir", Channel: "LedZeppelinVEVO",
			Duration: 8*time.Minute + 33*time.Second},
	}

	first := resolve.Ranked(candidates, target(), resolve.DefaultWeights())
	if len(first) != 3 {
		t.Fatalf("kept %d, want 3", len(first))
	}
	if first[0].ID != "strong" {
		t.Errorf("best is %q, want strong", first[0].ID)
	}

	for i := 0; i < 10; i++ {
		again := resolve.Ranked(candidates, target(), resolve.DefaultWeights())
		for j := range first {
			if again[j].ID != first[j].ID {
				t.Fatalf("run %d differs at %d: %q vs %q", i, j, again[j].ID, first[j].ID)
			}
		}
	}
}

func TestEmptyCandidateList(t *testing.T) {
	if _, _, ok := resolve.Best(nil, target(), resolve.DefaultWeights()); ok {
		t.Error("Best found something in an empty list")
	}
	if got := resolve.Ranked(nil, target(), resolve.DefaultWeights()); len(got) != 0 {
		t.Errorf("Ranked returned %d from an empty list", len(got))
	}
}
