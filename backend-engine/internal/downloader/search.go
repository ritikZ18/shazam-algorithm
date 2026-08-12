package downloader

import (
	"context"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/resolve"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/ytdlp"
)

// Searcher is the search half of a fetcher, kept separate so tests can stub one
// without the other.
type Searcher interface {
	Search(ctx context.Context, query string, n int) ([]ytdlp.SearchResult, error)
}

// NewSearcher adapts a yt-dlp runner to what the resolver expects.
//
// The adapter exists so resolve/ never imports ytdlp/. That direction of
// dependency would make the scoring logic — the part with real judgement in it,
// and the part most worth testing — reachable only through a package that needs
// a binary on PATH.
func NewSearcher(s Searcher) resolve.Searcher { return &searchAdapter{s: s} }

type searchAdapter struct{ s Searcher }

func (a *searchAdapter) Search(ctx context.Context, query string, n int) ([]resolve.Candidate, error) {
	found, err := a.s.Search(ctx, query, n)
	if err != nil {
		return nil, err
	}

	out := make([]resolve.Candidate, 0, len(found))
	for _, r := range found {
		channel := r.Channel
		if channel == "" {
			// Flat playlist entries frequently carry uploader and not channel.
			// Falling back matters more than it looks: an empty channel loses the
			// Topic and VEVO signals entirely, which is 30 of the ~95 points a
			// candidate can score.
			channel = r.Uploader
		}
		out = append(out, resolve.Candidate{
			ID:       r.ID,
			URL:      r.URL,
			Title:    r.Title,
			Channel:  channel,
			Duration: time.Duration(r.Duration * float64(time.Second)),
			Views:    r.Views,
			IsLive:   r.IsLive,
		})
	}
	return out, nil
}
