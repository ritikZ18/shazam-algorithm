package matcher_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/fingerprint"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/matcher"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/memory"
)

func testDSP() config.DSP { return config.DefaultDSP() }

// wrap presents raw samples as decoded audio at the rate the DSP expects.
func wrap(samples []float64, cfg config.DSP) *audio.AudioData {
	rate := cfg.DecodeSampleRate()
	return &audio.AudioData{
		Samples:    samples,
		SampleRate: rate,
		Duration:   float64(len(samples)) / float64(rate),
		Channels:   1,
	}
}

// index fingerprints a recording and stores it, returning the song ID. This is
// the whole of Phase 7A that Phase 6 needs.
func index(t *testing.T, s store.Storage, cfg config.DSP, title string, samples []float64) uint32 {
	t.Helper()
	ctx := context.Background()

	id, err := s.RegisterSong(ctx, title, "Test Artist", "")
	if err != nil {
		t.Fatalf("RegisterSong(%q): %v", title, err)
	}
	fp, err := matcher.Fingerprint(wrap(samples, cfg), cfg)
	if err != nil {
		t.Fatalf("fingerprinting %q: %v", title, err)
	}
	// Restamp with the real song ID: Fingerprint marks everything as the query.
	stamped := make(map[uint32]models.Couple, len(fp))
	for addr, c := range fp {
		c.SongID = id
		stamped[addr] = c
	}
	if err := s.StoreFingerprints(ctx, stamped); err != nil {
		t.Fatalf("StoreFingerprints(%q): %v", title, err)
	}
	return id
}

// clip cuts seconds [from, from+length) out of a recording, the way a phone
// recording of a track already in progress would.
func clip(samples []float64, cfg config.DSP, from, length float64) []float64 {
	rate := float64(cfg.DecodeSampleRate())
	start := int(from * rate)
	end := min(start+int(length*rate), len(samples))
	if start >= end {
		return nil
	}
	out := make([]float64, end-start)
	copy(out, samples[start:end])
	return out
}

// Indexing a track and querying with the whole of it. If this does not work,
// nothing else can.
func TestSelfMatch(t *testing.T) {
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	samples := song(60, float64(cfg.DecodeSampleRate()), 1)
	id := index(t, s, cfg, "Track One", samples)

	matches, err := matcher.FindMatches(context.Background(), wrap(samples, cfg), s, cfg)
	if err != nil {
		t.Fatalf("FindMatches: %v", err)
	}
	if len(matches) == 0 {
		t.Fatal("a track did not match itself")
	}

	top := matches[0]
	t.Logf("top: song %d %q score %.0f ratio %.3f separation %.2f timestamp %d ms",
		top.SongID, top.SongTitle, top.Score, top.MatchRatio, top.Separation, top.Timestamp)

	if top.SongID != id {
		t.Fatalf("matched song %d, want %d", top.SongID, id)
	}
	if top.SongTitle != "Track One" || top.SongArtist != "Test Artist" {
		t.Errorf("metadata not attached: %+v", top)
	}
	if top.Timestamp > 200 {
		t.Errorf("timestamp %d ms, want ~0 — the query is the whole track", top.Timestamp)
	}
	if top.MatchRatio < 0.5 {
		t.Errorf("match ratio %.3f on a self-match, want most of the query to align", top.MatchRatio)
	}
}

// The real case: ten seconds from the middle of a track. Timestamp accuracy is a
// definition-of-done item at ±200 ms.
func TestClipMatchesWithTimestamp(t *testing.T) {
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	samples := song(120, float64(cfg.DecodeSampleRate()), 1)
	id := index(t, s, cfg, "Track One", samples)

	for _, from := range []float64{0, 10, 30, 55, 90} {
		t.Run(fmt.Sprintf("from_%.0fs", from), func(t *testing.T) {
			q := clip(samples, cfg, from, 10)

			matches, err := matcher.FindMatches(context.Background(), wrap(q, cfg), s, cfg)
			if err != nil {
				t.Fatalf("FindMatches: %v", err)
			}
			if len(matches) == 0 {
				t.Fatal("a clip of an indexed track did not match it")
			}
			top := matches[0]
			if top.SongID != id {
				t.Fatalf("matched song %d, want %d", top.SongID, id)
			}

			want := uint32(from * 1000)
			errMs := absDiff(top.Timestamp, want)
			t.Logf("timestamp %d ms, want %d, error %d ms (score %.0f, ratio %.3f)",
				top.Timestamp, want, errMs, top.Score, top.MatchRatio)
			if errMs > 200 {
				t.Errorf("timestamp error %d ms exceeds the 200 ms budget", errMs)
			}
		})
	}
}

// Audio that was never indexed must not be reported once a confidence floor is
// applied.
//
// The floor is passed explicitly, because the matcher does not apply one by
// default — the two populations overlap and the choice belongs to whoever knows
// what a wrong answer costs. This checks one point on that curve;
// TestConfidenceSeparatesMatchFromStranger measures the whole of it.
func TestUnindexedAudioDoesNotMatch(t *testing.T) {
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	index(t, s, cfg, "Track One", song(60, float64(cfg.DecodeSampleRate()), 1))

	stranger := song(30, float64(cfg.DecodeSampleRate()), 99)
	matches, err := matcher.FindMatchesOpts(context.Background(), wrap(stranger, cfg), s, cfg,
		matcher.Options{MinMatchRatio: matcher.SuggestedMinMatchRatio})
	if err != nil {
		t.Fatalf("FindMatchesOpts: %v", err)
	}
	if len(matches) > 0 {
		t.Fatalf("unindexed audio matched %d songs above the %.2f floor: top score "+
			"%.0f, ratio %.4f — a false positive is worse than an admission of ignorance",
			len(matches), matcher.SuggestedMinMatchRatio, matches[0].Score, matches[0].MatchRatio)
	}

	// Without a floor it may still appear, but only weakly. A stranger scoring
	// inside the genuine range is a discrimination failure, not a threshold
	// choice, and no threshold would fix it.
	unfiltered, err := matcher.FindMatches(context.Background(), wrap(stranger, cfg), s, cfg)
	if err != nil {
		t.Fatalf("FindMatches: %v", err)
	}
	if len(unfiltered) > 0 && unfiltered[0].MatchRatio >= 0.20 {
		t.Errorf("a stranger scored %.4f, inside the genuine range", unfiltered[0].MatchRatio)
	}
}

// Top-1 accuracy against distractors is the number the phase is judged on.
func TestTopOneAccuracyAgainstDistractors(t *testing.T) {
	if testing.Short() {
		t.Skip("indexing a catalogue is slow")
	}
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	const catalogue = 50
	rate := float64(cfg.DecodeSampleRate())

	ids := make([]uint32, catalogue)
	tracks := make([][]float64, catalogue)
	for i := 0; i < catalogue; i++ {
		tracks[i] = song(45, rate, int64(i+1))
		ids[i] = index(t, s, cfg, fmt.Sprintf("Track %02d", i), tracks[i])
	}

	stats, err := s.Stats(context.Background())
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	t.Logf("indexed %d songs, %d fingerprints", stats.Songs, stats.Fingerprints)

	var correct, timestampOK int
	var worstSeparation = math.Inf(1)
	start := time.Now()

	for i := 0; i < catalogue; i++ {
		const from = 20.0
		q := clip(tracks[i], cfg, from, 10)

		matches, err := matcher.FindMatches(context.Background(), wrap(q, cfg), s, cfg)
		if err != nil {
			t.Fatalf("track %d: %v", i, err)
		}
		if len(matches) == 0 {
			t.Errorf("track %d: no match at all", i)
			continue
		}
		if matches[0].SongID != ids[i] {
			t.Errorf("track %d: matched song %d (%q), want %d — score %.0f vs runner-up %.0f",
				i, matches[0].SongID, matches[0].SongTitle, ids[i],
				matches[0].Score, runnerUp(matches))
			continue
		}
		correct++
		if absDiff(matches[0].Timestamp, uint32(from*1000)) <= 200 {
			timestampOK++
		}
		worstSeparation = math.Min(worstSeparation, matches[0].Separation)
	}
	elapsed := time.Since(start)

	accuracy := 100 * float64(correct) / catalogue
	t.Logf("top-1 accuracy %.0f%% (%d/%d)", accuracy, correct, catalogue)
	t.Logf("timestamp within 200 ms: %d/%d", timestampOK, catalogue)
	t.Logf("worst separation on a correct match: %.2f", worstSeparation)
	t.Logf("mean query latency: %v", elapsed/catalogue)

	if accuracy < 95 {
		t.Errorf("top-1 accuracy %.0f%%, want at least 95%%", accuracy)
	}
	if timestampOK < catalogue*95/100 {
		t.Errorf("only %d/%d timestamps within 200 ms", timestampOK, catalogue)
	}
}

// Noise is the condition the whole design exists for: the query arrives from a
// phone microphone in a room.
func TestMatchesUnderNoise(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	rate := float64(cfg.DecodeSampleRate())
	const catalogue = 10

	ids := make([]uint32, catalogue)
	tracks := make([][]float64, catalogue)
	for i := 0; i < catalogue; i++ {
		tracks[i] = song(45, rate, int64(i+1))
		ids[i] = index(t, s, cfg, fmt.Sprintf("Track %02d", i), tracks[i])
	}

	for _, snr := range []float64{20, 10, 0, -5, -10} {
		t.Run(fmt.Sprintf("snr_%+.0fdB", snr), func(t *testing.T) {
			var correct int
			for i := 0; i < catalogue; i++ {
				q := addNoiseAtSNR(clip(tracks[i], cfg, 15, 10), snr, int64(i))

				matches, err := matcher.FindMatches(context.Background(), wrap(q, cfg), s, cfg)
				if err != nil || len(matches) == 0 {
					continue
				}
				if matches[0].SongID == ids[i] {
					correct++
				}
			}
			t.Logf("SNR %+.0f dB: %d/%d correct", snr, correct, catalogue)

			// The plan asks for correct matching down to at least -10 dB. Phase 3
			// measured that peak *placement* stays reliable to -10 dB while peak
			// *count* collapses, so this is the fan-out doing the compensating.
			if snr >= -10 && correct < catalogue {
				t.Errorf("SNR %+.0f dB: %d/%d — expected all of them", snr, correct, catalogue)
			}
		})
	}
}

func TestEmptyAndTinyQueries(t *testing.T) {
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()
	index(t, s, cfg, "Track One", song(30, float64(cfg.DecodeSampleRate()), 1))

	ctx := context.Background()
	rate := float64(cfg.DecodeSampleRate())

	t.Run("silence", func(t *testing.T) {
		_, err := matcher.FindMatches(ctx, wrap(make([]float64, int(5*rate)), cfg), s, cfg)
		// Silence produces no peaks and therefore no hashes. That is a different
		// answer from "no match" and should say so.
		if err != nil && !errors.Is(err, matcher.ErrNoQueryHashes) {
			t.Fatalf("silence: %v, want ErrNoQueryHashes or a clean miss", err)
		}
	})

	t.Run("shorter than one frame", func(t *testing.T) {
		_, err := matcher.FindMatches(ctx, wrap(make([]float64, 100), cfg), s, cfg)
		if err == nil {
			t.Error("a 100-sample query was accepted; it cannot fill one window")
		}
	})

	t.Run("empty fingerprint", func(t *testing.T) {
		_, err := matcher.Match(ctx, map[uint32]models.Couple{}, s, cfg, matcher.Options{})
		if !errors.Is(err, matcher.ErrNoQueryHashes) {
			t.Errorf("empty fingerprint: %v, want ErrNoQueryHashes", err)
		}
	})
}

func TestEmptyIndexMatchesNothing(t *testing.T) {
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	matches, err := matcher.FindMatches(context.Background(),
		wrap(song(20, float64(cfg.DecodeSampleRate()), 1), cfg), s, cfg)
	if err != nil {
		t.Fatalf("querying an empty index: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("an empty index returned %d matches", len(matches))
	}
}

func TestRankingIsDeterministic(t *testing.T) {
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	rate := float64(cfg.DecodeSampleRate())
	for i := 0; i < 8; i++ {
		index(t, s, cfg, fmt.Sprintf("Track %d", i), song(30, rate, int64(i+1)))
	}
	q := clip(song(30, rate, 3), cfg, 5, 8)

	first, err := matcher.FindMatches(context.Background(), wrap(q, cfg), s, cfg)
	if err != nil {
		t.Fatalf("FindMatches: %v", err)
	}
	for run := 0; run < 10; run++ {
		again, err := matcher.FindMatches(context.Background(), wrap(q, cfg), s, cfg)
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		if len(again) != len(first) {
			t.Fatalf("run %d returned %d matches, first returned %d", run, len(again), len(first))
		}
		for i := range first {
			if again[i] != first[i] {
				t.Fatalf("run %d rank %d: %+v, first run gave %+v", run, i, again[i], first[i])
			}
		}
	}
}

// Deleting a song must remove it from results, not leave a match pointing at an
// ID that no longer resolves.
func TestDeletedSongStopsMatching(t *testing.T) {
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	samples := song(30, float64(cfg.DecodeSampleRate()), 1)
	id := index(t, s, cfg, "Track One", samples)

	ctx := context.Background()
	if matches, err := matcher.FindMatches(ctx, wrap(samples, cfg), s, cfg); err != nil || len(matches) == 0 {
		t.Fatalf("precondition: %d matches, err %v", len(matches), err)
	}
	if err := s.DeleteSong(ctx, id); err != nil {
		t.Fatalf("DeleteSong: %v", err)
	}
	matches, err := matcher.FindMatches(ctx, wrap(samples, cfg), s, cfg)
	if err != nil {
		t.Fatalf("FindMatches: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("a deleted song still matched: %+v", matches[0])
	}
}

func TestOptionsAreRespected(t *testing.T) {
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	rate := float64(cfg.DecodeSampleRate())
	for i := 0; i < 6; i++ {
		index(t, s, cfg, fmt.Sprintf("Track %d", i), song(20, rate, int64(i+1)))
	}
	q := song(20, rate, 2)

	ctx := context.Background()
	limited, err := matcher.Match(ctx, mustFingerprint(t, wrap(q, cfg), cfg), s, cfg,
		matcher.Options{Limit: 1})
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if len(limited) > 1 {
		t.Errorf("Limit 1 returned %d matches", len(limited))
	}

	// An unreachable floor must eliminate everything rather than being ignored.
	none, err := matcher.Match(ctx, mustFingerprint(t, wrap(q, cfg), cfg), s, cfg,
		matcher.Options{MinAlignedHashes: 1 << 30})
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if len(none) != 0 {
		t.Errorf("an impossible floor still returned %d matches", len(none))
	}
}

func TestQueryLatency(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	cfg := testDSP()
	s := memory.New()
	defer func() { _ = s.Close() }()

	rate := float64(cfg.DecodeSampleRate())
	const catalogue = 100
	for i := 0; i < catalogue; i++ {
		index(t, s, cfg, fmt.Sprintf("Track %03d", i), song(30, rate, int64(i+1)))
	}

	q := clip(song(30, rate, 42), cfg, 8, 10)
	fp := mustFingerprint(t, wrap(q, cfg), cfg)

	ctx := context.Background()
	start := time.Now()
	const runs = 20
	for i := 0; i < runs; i++ {
		if _, err := matcher.Match(ctx, fp, s, cfg, matcher.Options{}); err != nil {
			t.Fatalf("Match: %v", err)
		}
	}
	perQuery := time.Since(start) / runs

	t.Logf("ranking against a %d-song index: %v per query (budget 500 ms)", catalogue, perQuery)
	if perQuery > 500*time.Millisecond {
		t.Errorf("query took %v, budget is 500 ms", perQuery)
	}
}

func mustFingerprint(t *testing.T, a *audio.AudioData, cfg config.DSP) map[uint32]models.Couple {
	t.Helper()
	fp, err := matcher.Fingerprint(a, cfg)
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	return fp
}

func runnerUp(matches []models.Match) float64 {
	if len(matches) < 2 {
		return 0
	}
	return matches[1].Score
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

// song synthesises a track distinct enough to be told apart from its siblings.
//
// The seed drives the chord roots, the tempo and the percussive content, so two
// seeds produce genuinely different spectra rather than the same material at a
// different offset — which would make the distractor test measure nothing.
func song(seconds, sampleRate float64, seed int64) []float64 {
	r := rand.New(rand.NewSource(seed))
	n := int(seconds * sampleRate)
	out := make([]float64, n)

	roots := make([]float64, 4)
	for i := range roots {
		// Semitone steps from a random starting note, so each track sits in its
		// own register rather than all of them sharing partials.
		roots[i] = 110 * math.Pow(2, float64(r.Intn(24))/12)
	}
	beat := 0.35 + r.Float64()*0.5
	bright := 1200 + r.Float64()*2200
	chordEvery := 1.5 + r.Float64()*2

	for i := range out {
		t := float64(i) / sampleRate
		root := roots[int(t/chordEvery)%len(roots)]

		var v float64
		for h := 1; h <= 5; h++ {
			f := root * float64(h)
			f *= 1 + 0.003*math.Sin(2*math.Pi*(0.4+0.11*float64(h))*t)
			v += (0.22 / float64(h)) * math.Sin(2*math.Pi*f*t)
		}
		if ph := math.Mod(t, beat); ph < 0.09 {
			env := math.Exp(-ph * 55)
			v += 0.34 * env * math.Sin(2*math.Pi*bright*t)
			v += 0.22 * env * math.Sin(2*math.Pi*bright*1.9*t)
		}
		out[i] = math.Max(-1, math.Min(1, v))
	}
	return out
}

func addNoiseAtSNR(signal []float64, snrDB float64, seed int64) []float64 {
	if len(signal) == 0 {
		return signal
	}
	var sumSquares float64
	for _, s := range signal {
		sumSquares += s * s
	}
	signalRMS := math.Sqrt(sumSquares / float64(len(signal)))
	noiseRMS := signalRMS / math.Pow(10, snrDB/20)

	r := rand.New(rand.NewSource(seed))
	out := make([]float64, len(signal))
	for i := range signal {
		out[i] = signal[i] + r.NormFloat64()*noiseRMS
	}
	return out
}

var _ = fingerprint.MaxDeltaMs // the matcher must stay in step with the hash format
