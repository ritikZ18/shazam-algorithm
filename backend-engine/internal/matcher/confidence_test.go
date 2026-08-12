package matcher_test

import (
	"context"
	"fmt"
	"math"
	"sort"
	"testing"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/matcher"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/memory"
)

// The question this answers: is there a number that separates "this is the song"
// from "this is not in the index"?
//
// A raw aligned-hash count cannot do it — 173 aligned hashes is a confident match
// for a three-second query and noise for a thirty-second one. The plan proposes
// three candidates and this measures all of them against genuine matches (clean
// and noisy) and against queries whose audio was never indexed at all.
//
// The output is the evidence behind the defaults in Options.
func TestConfidenceSeparatesMatchFromStranger(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	cfg := testDSP()
	rate := float64(cfg.DecodeSampleRate())

	s := memory.New()
	defer func() { _ = s.Close() }()

	const catalogue = 30
	ids := make([]uint32, catalogue)
	tracks := make([][]float64, catalogue)
	for i := 0; i < catalogue; i++ {
		tracks[i] = song(40, rate, int64(i+1))
		ids[i] = index(t, s, cfg, fmt.Sprintf("Track %02d", i), tracks[i])
	}

	type sample struct {
		ratio      float64
		separation float64
		aligned    int
		// coherence is aligned over matched: of the hashes this song shared with
		// the query at all, the fraction that agreed on one offset. Neither the
		// plan nor the first measurement considered it, and it is the quantity the
		// histogram actually exists to measure — chance collisions scatter their
		// offsets, a real match concentrates them, and this is that ratio directly
		// rather than normalised by something unrelated to it.
		coherence float64
	}
	var genuine, noisy, stranger []sample

	ctx := context.Background()
	collect := func(q []float64, wantID uint32, into *[]sample) {
		matches, err := matcher.FindMatchesOpts(ctx, wrap(q, cfg), s, cfg,
			// Floors off: this measurement exists to choose them, so applying
			// them here would hide exactly the data it needs.
			matcher.Options{MinAlignedHashes: 1, MinMatchedPairs: 1, MinMatchRatio: -1})
		if err != nil || len(matches) == 0 {
			return
		}
		top := matches[0]
		if wantID != 0 && top.SongID != wantID {
			return // a misidentification, counted by the accuracy test not this one
		}
		sep := top.Separation
		if math.IsInf(sep, 1) {
			sep = 999
		}
		coherence := 0.0
		if top.MatchedHashes > 0 {
			coherence = float64(top.AlignedHashes) / float64(top.MatchedHashes)
		}
		*into = append(*into, sample{top.MatchRatio, sep, top.AlignedHashes, coherence})
	}

	// Swept across clip position and query length, not one of each.
	//
	// An earlier version of this measurement used a single 10-second clip from
	// 12 seconds in, concluded the two populations were cleanly separated, and
	// set a default floor from that. The suite immediately produced a genuine
	// match at ratio 0.111 from a different position — below the floor and below
	// the best stranger. The narrow sample had not found the truth, it had found
	// one corner of it.
	positions := []float64{2, 12, 25, 33}
	lengths := []float64{3, 10, 20}

	for i := 0; i < catalogue; i++ {
		for _, from := range positions {
			for _, length := range lengths {
				if from+length > 40 {
					continue
				}
				q := clip(tracks[i], cfg, from, length)
				collect(q, ids[i], &genuine)
				collect(addNoiseAtSNR(q, 0, int64(i)), ids[i], &noisy)
			}
		}
	}
	// Queries whose audio is not in the index at all, swept the same way so the
	// two populations are compared over the same conditions.
	for i := 0; i < catalogue; i++ {
		other := song(40, rate, int64(1000+i))
		for _, from := range positions {
			for _, length := range lengths {
				if from+length > 40 {
					continue
				}
				collect(clip(other, cfg, from, length), 0, &stranger)
			}
		}
	}

	report := func(name string, xs []sample) {
		if len(xs) == 0 {
			t.Logf("%-22s no samples", name)
			return
		}
		ratios := make([]float64, len(xs))
		seps := make([]float64, len(xs))
		cohs := make([]float64, len(xs))
		for i, x := range xs {
			ratios[i], seps[i], cohs[i] = x.ratio, x.separation, x.coherence
		}
		t.Logf("%-22s n=%3d  ratio %s  separation %s  coherence %s",
			name, len(xs), quantiles(ratios), quantiles(seps), quantiles(cohs))
	}

	t.Log("            (min / median / max)")
	report("genuine, clean", genuine)
	report("genuine, 0 dB SNR", noisy)
	report("never indexed", stranger)

	// The decisive comparison: the worst genuine match against the best stranger.
	worstGenuine := math.Inf(1)
	for _, x := range append(append([]sample{}, genuine...), noisy...) {
		worstGenuine = math.Min(worstGenuine, x.ratio)
	}
	bestStranger := 0.0
	for _, x := range stranger {
		bestStranger = math.Max(bestStranger, x.ratio)
	}
	t.Logf("worst genuine ratio %.4f vs best stranger ratio %.4f", worstGenuine, bestStranger)

	// Do the populations overlap at all? If they do, no single ratio threshold
	// can both keep every real match and reject every stranger, and the honest
	// thing is to say so rather than to pick a number that hides it.
	overlap := bestStranger >= worstGenuine
	if overlap {
		t.Logf("POPULATIONS OVERLAP: worst genuine %.4f is at or below the best "+
			"stranger %.4f — no ratio threshold separates them cleanly",
			worstGenuine, bestStranger)
	}

	// Whatever the default is, it must not reject a genuine match. Admitting the
	// occasional stranger costs a wrong answer the user can dismiss; rejecting a
	// real match means the song is in the index and the system denies it, which
	// no amount of retrying fixes.
	if matcher.SuggestedMinMatchRatio > 0 && worstGenuine < matcher.SuggestedMinMatchRatio {
		t.Errorf("the default floor %.2f rejects a genuine match scoring %.4f — "+
			"the index contains that song and the system would deny it",
			matcher.SuggestedMinMatchRatio, worstGenuine)
	}
	t.Logf("default floor %.2f, worst genuine %.4f, best stranger %.4f",
		matcher.SuggestedMinMatchRatio, worstGenuine, bestStranger)

	// How well does each candidate signal actually discriminate? A min/max
	// comparison is dominated by one outlier on each side; what matters for a
	// threshold is how much of each population a given cut keeps and rejects.
	all := append(append([]sample{}, genuine...), noisy...)
	t.Log("")
	t.Log("  signal        cut     genuine kept   strangers rejected")
	for _, c := range []struct {
		name string
		get  func(sample) float64
		cuts []float64
	}{
		{"ratio", func(s sample) float64 { return s.ratio }, []float64{0.10, 0.15, 0.20, 0.25}},
		{"separation", func(s sample) float64 { return s.separation }, []float64{1.2, 1.5, 2.0, 3.0}},
		{"coherence", func(s sample) float64 { return s.coherence }, []float64{0.3, 0.4, 0.5, 0.6}},
	} {
		for _, cut := range c.cuts {
			kept := 0
			for _, x := range all {
				if c.get(x) >= cut {
					kept++
				}
			}
			rejected := 0
			for _, x := range stranger {
				if c.get(x) < cut {
					rejected++
				}
			}
			t.Logf("  %-12s %5.2f   %5.1f%% (%3d/%3d)   %5.1f%% (%3d/%3d)",
				c.name, cut,
				100*float64(kept)/float64(len(all)), kept, len(all),
				100*float64(rejected)/float64(len(stranger)), rejected, len(stranger))
		}
	}
}

// The ratio has to be comparable across query lengths — that is the entire
// reason for preferring it to a raw count. If it drifts with duration then a
// single threshold cannot serve both a three-second and a thirty-second query.
func TestMatchRatioIsStableAcrossQueryLength(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	cfg := testDSP()
	rate := float64(cfg.DecodeSampleRate())

	s := memory.New()
	defer func() { _ = s.Close() }()

	const catalogue = 10
	ids := make([]uint32, catalogue)
	tracks := make([][]float64, catalogue)
	for i := 0; i < catalogue; i++ {
		tracks[i] = song(60, rate, int64(i+1))
		ids[i] = index(t, s, cfg, fmt.Sprintf("Track %02d", i), tracks[i])
	}

	ctx := context.Background()
	for _, length := range []float64{3, 5, 10, 20, 30} {
		var ratios []float64
		var correct int
		for i := 0; i < catalogue; i++ {
			q := clip(tracks[i], cfg, 15, length)
			matches, err := matcher.FindMatches(ctx, wrap(q, cfg), s, cfg)
			if err != nil || len(matches) == 0 {
				continue
			}
			if matches[0].SongID != ids[i] {
				continue
			}
			correct++
			ratios = append(ratios, matches[0].MatchRatio)
		}
		if len(ratios) == 0 {
			t.Errorf("%.0fs queries: nothing matched at all", length)
			continue
		}
		sort.Float64s(ratios)
		t.Logf("%4.0fs query: %2d/%d correct, ratio %s",
			length, correct, catalogue, quantiles(ratios))

		if correct < catalogue {
			t.Errorf("%.0fs queries: only %d/%d identified", length, correct, catalogue)
		}
	}
}

func quantiles(xs []float64) string {
	sorted := append([]float64{}, xs...)
	sort.Float64s(sorted)
	return fmt.Sprintf("%7.3f/%7.3f/%7.3f",
		sorted[0], sorted[len(sorted)/2], sorted[len(sorted)-1])
}

var _ models.Match
var _ config.DSP
