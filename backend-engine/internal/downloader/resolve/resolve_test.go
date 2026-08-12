package resolve_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/resolve"
)

// stubSearch returns a fixed list, so resolution is testable without a network.
type stubSearch struct {
	results []resolve.Candidate
	err     error
	gotN    int
	gotQ    string
}

func (s *stubSearch) Search(_ context.Context, query string, n int) ([]resolve.Candidate, error) {
	s.gotQ, s.gotN = query, n
	return s.results, s.err
}

func TestResolveReturnsAShortlistBestFirst(t *testing.T) {
	stub := &stubSearch{results: []resolve.Candidate{
		{ID: "cover", Title: "Kashmir (Cover)", Channel: "Someone", Duration: 8*time.Minute + 32*time.Second},
		{ID: "vevo", Title: "Led Zeppelin - Kashmir (Official Video)", Channel: "LedZeppelinVEVO",
			Duration: 8*time.Minute + 35*time.Second, Views: 50_000_000},
		{ID: "topic", Title: "Kashmir (Remaster)", Channel: "Led Zeppelin - Topic",
			Duration: 8*time.Minute + 33*time.Second, Views: 8_000_000},
		{ID: "live", Title: "Kashmir (Live 1979)", Channel: "Led Zeppelin", Duration: 9 * time.Minute},
		{ID: "rip", Title: "Led Zeppelin Kashmir", Channel: "vinyl archive",
			Duration: 8*time.Minute + 30*time.Second, Views: 12_000},
		{ID: "reup", Title: "Kashmir - Led Zeppelin HQ", Channel: "music reups",
			Duration: 8*time.Minute + 34*time.Second, Views: 400_000},
		{ID: "eightd", Title: "Kashmir 8D AUDIO", Channel: "8D", Duration: 8*time.Minute + 32*time.Second},
	}}

	r := resolve.NewResolver(stub)
	options, err := r.Resolve(context.Background(), target())
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// Searched deeper than the shortlist, because rejection is aggressive.
	if stub.gotN != resolve.SearchDepth {
		t.Errorf("searched for %d results, want %d", stub.gotN, resolve.SearchDepth)
	}
	if !strings.Contains(stub.gotQ, "Kashmir") || !strings.Contains(stub.gotQ, "Led Zeppelin") {
		t.Errorf("query was %q, want artist and title", stub.gotQ)
	}

	if len(options) != resolve.DefaultShortlist {
		t.Fatalf("got %d options, want %d", len(options), resolve.DefaultShortlist)
	}
	if options[0].Candidate.ID != "topic" {
		t.Errorf("first option is %q, want the Topic upload", options[0].Candidate.ID)
	}
	if !options[0].Recommended {
		t.Error("the first option is not marked as recommended")
	}
	for i, o := range options[1:] {
		if o.Recommended {
			t.Errorf("option %d is also marked recommended", i+1)
		}
	}

	// Ordered by score, descending.
	for i := 1; i < len(options); i++ {
		if options[i].Score.Total > options[i-1].Score.Total {
			t.Errorf("option %d scores higher than %d", i, i-1)
		}
	}

	// Nothing that is a different recording survives into the list a user sees.
	for _, o := range options {
		switch o.Candidate.ID {
		case "cover", "live", "eightd":
			t.Errorf("%q was offered; it is a different recording", o.Candidate.ID)
		}
	}

	for i, o := range options {
		t.Logf("%d. %-8s %-22s %5.1f  %s", i+1, o.Candidate.ID, o.Candidate.Channel,
			o.Score.Total, o.Why)
	}
}

// Every option has to carry a reason a person can act on. Four near-identical
// titles with four identical descriptions is not a choice.
func TestEveryOptionExplainsItself(t *testing.T) {
	stub := &stubSearch{results: []resolve.Candidate{
		{ID: "topic", Title: "Kashmir", Channel: "Led Zeppelin - Topic",
			Duration: 8*time.Minute + 32*time.Second},
		{ID: "vevo", Title: "Led Zeppelin - Kashmir", Channel: "LedZeppelinVEVO",
			Duration: 8*time.Minute + 34*time.Second},
		{ID: "rip", Title: "Kashmir", Channel: "some uploader",
			Duration: 8*time.Minute + 40*time.Second},
	}}

	options, err := resolve.NewResolver(stub).Resolve(context.Background(), target())
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	seen := map[string]bool{}
	for _, o := range options {
		if o.Why == "" {
			t.Errorf("%q has no explanation", o.Candidate.ID)
		}
		seen[o.Why] = true
		t.Logf("%-8s %s", o.Candidate.ID, o.Why)
	}
	if len(seen) < 2 {
		t.Error("every option gave the same reason, which is not a choice")
	}
}

// The weakest case for the resolver, and the one where the user's judgement is
// worth most: it has to say so rather than pretend.
func TestUnknownDurationIsDisclosed(t *testing.T) {
	stub := &stubSearch{results: []resolve.Candidate{
		{ID: "a", Title: "Song", Channel: "Artist - Topic", Duration: 3 * time.Minute},
	}}
	options, err := resolve.NewResolver(stub).Resolve(context.Background(),
		resolve.Target{Artist: "Artist", Title: "Song"}) // no duration
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(options) != 1 {
		t.Fatalf("got %d options", len(options))
	}
	if !strings.Contains(options[0].Why, "length unknown") {
		t.Errorf("explanation %q hides that the strongest signal was unavailable", options[0].Why)
	}
}

func TestResolveWhenEverythingIsRejected(t *testing.T) {
	stub := &stubSearch{results: []resolve.Candidate{
		{ID: "a", Title: "Kashmir (Live)", Channel: "x", Duration: 8*time.Minute + 32*time.Second},
		{ID: "b", Title: "Kashmir Cover", Channel: "y", Duration: 8*time.Minute + 32*time.Second},
	}}
	options, err := resolve.NewResolver(stub).Resolve(context.Background(), target())
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(options) != 0 {
		t.Fatalf("offered %d options, all of which are different recordings", len(options))
	}
}

func TestResolveEmptyAndFailedSearch(t *testing.T) {
	empty, err := resolve.NewResolver(&stubSearch{}).Resolve(context.Background(), target())
	if err != nil {
		t.Fatalf("empty search: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("got %d options from an empty search", len(empty))
	}

	boom := errors.New("network down")
	if _, err := resolve.NewResolver(&stubSearch{err: boom}).Resolve(context.Background(), target()); !errors.Is(err, boom) {
		t.Errorf("search failure gave %v, want it wrapped", err)
	}
}

// A song with fewer sources than the shortlist offers what exists, not padding.
func TestShortlistIsACapNotAQuota(t *testing.T) {
	stub := &stubSearch{results: []resolve.Candidate{
		{ID: "only", Title: "A Quiet Song", Channel: "bandcamp uploads", Duration: 3 * time.Minute},
	}}
	options, err := resolve.NewResolver(stub).Resolve(context.Background(),
		resolve.Target{Artist: "Some Independent Band", Title: "A Quiet Song", Duration: 3 * time.Minute})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(options) != 1 {
		t.Fatalf("got %d options from one candidate", len(options))
	}
	if !options[0].Recommended {
		t.Error("the only option is not marked recommended")
	}
}
