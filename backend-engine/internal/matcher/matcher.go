// Package matcher turns a query recording into a ranked list of candidate songs.
//
// This is where the system becomes useful. Everything before it produces
// evidence; this decides what the evidence means.
package matcher

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/dsp"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/fingerprint"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
)

// queryFingerprintSongID is the song ID stamped on a query's own fingerprint.
//
// Zero, and never a real ID: RegisterSong starts at 1 precisely so this value
// stays available to mean "not a song". A query is fingerprinted through the
// identical code path as an indexed track — that is what makes the hashes
// comparable at all — so it needs some ID, and it must not be one that could
// collide with something in the index.
const queryFingerprintSongID = 0

// ErrNoQueryHashes means the recording produced no fingerprint at all: silence,
// or something too short to frame. Distinguished from "no match" because the
// answer to the user is different — "I heard nothing" rather than "I don't know
// that one".
var ErrNoQueryHashes = errors.New("matcher: the recording produced no hashes")

// Options tunes ranking. The zero value is the default set, so callers with no
// opinion pass Options{}.
type Options struct {
	// Limit caps how many matches come back. Zero means the default of 20.
	Limit int

	// MinAlignedHashes is the absolute floor. A song whose best offset bucket
	// holds fewer than this many votes is not reported at all, whatever its
	// ratios say — with a handful of hashes, a good ratio is an accident.
	// Zero means the default of 5.
	MinAlignedHashes int

	// MinMatchedPairs drops a song before it is scored at all. Zero means
	// cfg.TargetZone, which is the smallest number of pairs a single surviving
	// peak can contribute; below that there is no structure to align.
	MinMatchedPairs int

	// MinMatchRatio is the confidence threshold: the fraction of the query's
	// hashes that must align on one offset for a match to be reported at all.
	//
	// Zero — the default — disables it, and that is deliberate. See
	// SuggestedMinMatchRatio for the measurement behind that decision and for the
	// value to use when a threshold is wanted.
	MinMatchRatio float64
}

const (
	defaultLimit            = 20
	defaultMinAlignedHashes = 5

	// SuggestedMinMatchRatio is a confidence floor for callers that must decide
	// whether to show an answer. It is not applied unless asked for.
	//
	// There is no threshold that cleanly separates a real match from a stranger.
	// Measured over ~270 samples per population — 30 synthetic tracks, four clip
	// positions, three query lengths, clean and at 0 dB SNR, against clips of
	// audio never indexed:
	//
	//	population          ratio min / median / max
	//	genuine, clean       0.131 / 0.297 / 0.696
	//	genuine, 0 dB SNR    0.105 / 0.285 / 0.649
	//	never indexed        0.027 / 0.102 / 0.517
	//
	// The medians are far apart and the tails overlap heavily. What exists is a
	// trade-off curve, not a separating value:
	//
	//	cut    genuine kept   strangers rejected
	//	0.10      100.0%            48.9%
	//	0.15       97.9%            74.1%
	//	0.20       93.8%            87.8%
	//	0.25       80.4%            91.9%
	//
	// 0.10 is the point that costs no recall on this data. Raising it buys
	// rejection at a price in true positives that the operator, not this package,
	// should choose.
	//
	// Two things this contradicts. The plan proposed separation — top over second
	// — as "the real confidence signal"; measured, it is strictly worse than the
	// ratio at every operating point (at 91% rejection it keeps 78.5% of genuine
	// matches where the ratio keeps 93.8%). Coherence — aligned over matched,
	// which is arguably the quantity the histogram exists to measure — is worse
	// again. Both are still reported, because they are useful to show a person.
	//
	// And an earlier version of this constant was 0.15, set from a 30-sample
	// measurement at a single clip position that appeared to separate the
	// populations cleanly. It did not; the sample was one corner of the
	// distribution, and the value silently rejected a genuine match in this
	// repository's own test suite. Widening the sweep is what revealed the
	// overlap. Treat any number here as provisional until it has been measured
	// against a real corpus, which this repository still does not have.
	SuggestedMinMatchRatio = 0.10
)

func (o Options) withDefaults(cfg config.DSP) Options {
	if o.Limit <= 0 {
		o.Limit = defaultLimit
	}
	if o.MinAlignedHashes <= 0 {
		o.MinAlignedHashes = defaultMinAlignedHashes
	}
	if o.MinMatchedPairs <= 0 {
		o.MinMatchedPairs = cfg.TargetZone
	}
	// MinMatchRatio has no magic default: zero means off, and a caller that wants
	// a confidence floor asks for one. A library that silently discards true
	// positives against a threshold calibrated on synthetic audio is worse than
	// one that reports the evidence and lets the application decide.
	if o.MinMatchRatio < 0 {
		o.MinMatchRatio = 0
	}
	return o
}

// FindMatches identifies a recording against the index.
func FindMatches(ctx context.Context, a *audio.AudioData, s store.Storage, cfg config.DSP) ([]models.Match, error) {
	return FindMatchesOpts(ctx, a, s, cfg, Options{})
}

// FindMatchesOpts is FindMatches with the ranking parameters exposed, which is
// what Phase 9 sweeps.
func FindMatchesOpts(ctx context.Context, a *audio.AudioData, s store.Storage, cfg config.DSP, opts Options) ([]models.Match, error) {
	fp, err := Fingerprint(a, cfg)
	if err != nil {
		return nil, err
	}
	return Match(ctx, fp, s, cfg, opts)
}

// Fingerprint runs the query through the same conditioning, transform and
// hashing an indexed track goes through.
//
// Exported because it is the half of the pipeline that does not touch storage:
// Phase 8's recognition socket fingerprints a growing buffer and re-queries,
// and repeating the DSP inside the matcher would hide that cost from the caller
// deciding how often to do it.
//
// "The identical path" is load-bearing rather than tidy. Any difference between
// how the index and the query are built — a different window, a different
// decimation, a timestamp derived a different way — produces hashes that cannot
// match, and the failure is silent: no error, just nothing found.
func Fingerprint(a *audio.AudioData, cfg config.DSP) (map[uint32]models.Couple, error) {
	spec, err := dsp.Spectrogram(a, cfg)
	if err != nil {
		return nil, err
	}
	peaks, err := fingerprint.ExtractPeaks(spec, cfg)
	if err != nil {
		return nil, err
	}
	fp, err := fingerprint.Fingerprint(peaks, queryFingerprintSongID, cfg)
	if err != nil {
		return nil, err
	}
	if len(fp) == 0 {
		return nil, ErrNoQueryHashes
	}
	return fp, nil
}

// Match ranks an already-computed query fingerprint against the index.
func Match(ctx context.Context, query map[uint32]models.Couple, s store.Storage, cfg config.DSP, opts Options) ([]models.Match, error) {
	if len(query) == 0 {
		return nil, ErrNoQueryHashes
	}
	opts = opts.withDefaults(cfg)

	addresses := make([]uint32, 0, len(query))
	for addr := range query {
		addresses = append(addresses, addr)
	}

	couples, err := s.GetCouples(ctx, addresses)
	if err != nil {
		return nil, fmt.Errorf("matcher: looking up %d addresses: %w", len(addresses), err)
	}

	// Grouped by song, because alignment is a per-song question: the same hash
	// appearing in forty tracks is forty independent pieces of weak evidence, not
	// one strong one.
	bySong := make(map[uint32][]timePair)
	for addr, found := range couples {
		queryAnchor := query[addr].AnchorTimeMs
		for _, c := range found {
			bySong[c.SongID] = append(bySong[c.SongID], timePair{
				dbTime:    c.AnchorTimeMs,
				queryTime: queryAnchor,
			})
		}
	}

	matches := make([]models.Match, 0, len(bySong))
	for songID, pairs := range bySong {
		// The cheap filter first. Scoring builds two maps per song, and across a
		// large catalogue most candidates share a handful of hashes by chance and
		// will never survive — paying the histogram for them is the difference
		// between a query that scales and one that does not.
		if len(pairs) < opts.MinMatchedPairs {
			continue
		}

		got := scoreOffsets(pairs, uint32(cfg.OffsetBucket))
		if got.Aligned < opts.MinAlignedHashes {
			continue
		}

		matches = append(matches, models.Match{
			SongID:        songID,
			Timestamp:     got.Timestamp,
			Score:         float64(got.Aligned),
			AlignedHashes: got.Aligned,
			MatchedHashes: len(pairs),
			QueryHashes:   len(query),
			MatchRatio:    float64(got.Aligned) / float64(len(query)),
		})
	}
	if len(matches) == 0 {
		return nil, nil
	}

	// Score descending, then song ID ascending. The tie-break is not cosmetic:
	// map iteration decides nothing here, so two songs with identical evidence
	// rank the same way on every run, and a test that fails is reproducible.
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		return matches[i].SongID < matches[j].SongID
	})

	// Separation is computed over the whole scored field, before any confidence
	// filtering or truncation. "How much better than the next best" is a question
	// about everything that was considered; measuring it among survivors only
	// would inflate it by exactly the candidates the filter just removed.
	for i := range matches {
		if i+1 < len(matches) && matches[i+1].Score > 0 {
			matches[i].Separation = matches[i].Score / matches[i+1].Score
		} else {
			matches[i].Separation = math.Inf(1)
		}
	}

	// The confidence floor, last. Everything above survives with its evidence
	// intact; everything below is not reported at all, because a confidently
	// wrong answer is worse than an admission of ignorance — the user acts on the
	// first and retries on the second.
	if opts.MinMatchRatio > 0 {
		kept := matches[:0]
		for _, m := range matches {
			if m.MatchRatio >= opts.MinMatchRatio {
				kept = append(kept, m)
			}
		}
		matches = kept
	}
	if len(matches) == 0 {
		return nil, nil
	}

	if len(matches) > opts.Limit {
		matches = matches[:opts.Limit]
	}

	// Metadata last, and only for what survived. A catalogue query can touch
	// thousands of songs; fetching titles for all of them to print twenty is
	// work nobody asked for.
	if err := annotate(ctx, s, matches); err != nil {
		return nil, err
	}
	return matches, nil
}

// annotate fills in the song metadata on each match.
//
// A song that has vanished between the lookup and here — deleted by a concurrent
// erase — is left with empty fields rather than failing the whole query. The
// alignment evidence is still true, and returning nothing because a title could
// not be read would be a worse answer than returning the match without one.
func annotate(ctx context.Context, s store.Storage, matches []models.Match) error {
	for i := range matches {
		song, err := s.GetSong(ctx, matches[i].SongID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("matcher: reading song %d: %w", matches[i].SongID, err)
		}
		matches[i].SongTitle = song.Title
		matches[i].SongArtist = song.Artist
		matches[i].YouTubeID = song.YouTubeID
	}
	return nil
}
