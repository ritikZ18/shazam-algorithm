package matcher

import (
	"math/rand"
	"testing"
)

// A clean spike: every pair agrees on one offset.
func TestScoreOffsetsFindsTheSpike(t *testing.T) {
	const offset = 30_000
	var pairs []timePair
	for i := 0; i < 50; i++ {
		q := uint32(i * 46)
		pairs = append(pairs, timePair{dbTime: offset + q, queryTime: q})
	}

	got := scoreOffsets(pairs, 100)
	if got.Aligned != 50 {
		t.Fatalf("Aligned = %d, want 50", got.Aligned)
	}
	if diff := absDiff(got.Timestamp, offset); diff > 200 {
		t.Fatalf("Timestamp = %d, want %d ± 200", got.Timestamp, offset)
	}
}

// Random collisions scatter uniformly across the track; a genuine match piles
// into one place. The spike has to win even when the noise outnumbers it.
func TestScoreOffsetsBeatsTheNoiseFloor(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	const offset = 90_000
	const trackMs = 200_000

	var pairs []timePair
	for i := 0; i < 40; i++ {
		q := uint32(i * 46)
		pairs = append(pairs, timePair{dbTime: offset + q, queryTime: q})
	}
	// Three times as many chance collisions as real ones.
	for i := 0; i < 120; i++ {
		q := uint32(r.Intn(10_000))
		pairs = append(pairs, timePair{dbTime: q + uint32(r.Intn(trackMs)), queryTime: q})
	}

	got := scoreOffsets(pairs, 100)
	if got.Aligned < 40 {
		t.Fatalf("Aligned = %d, want at least the 40 real votes", got.Aligned)
	}
	if diff := absDiff(got.Timestamp, offset); diff > 200 {
		t.Fatalf("Timestamp = %d, want %d ± 200 — the noise won", got.Timestamp, offset)
	}
}

// The uint32 trap. dbTime - queryTime on a negative offset does not go negative,
// it wraps to near four billion — which lands in its own bucket and looks exactly
// like a vote. If the guard is ever moved after the subtraction, this fails.
func TestScoreOffsetsDropsNegativeOffsets(t *testing.T) {
	pairs := []timePair{
		{dbTime: 1000, queryTime: 5000},
		{dbTime: 1001, queryTime: 5001},
		{dbTime: 1002, queryTime: 5002},
		{dbTime: 0, queryTime: 4_000_000},
	}
	got := scoreOffsets(pairs, 100)
	if got.Aligned != 0 {
		t.Fatalf("Aligned = %d from nothing but impossible offsets, want 0", got.Aligned)
	}
	if got.Timestamp != 0 {
		t.Fatalf("Timestamp = %d, want 0", got.Timestamp)
	}
}

// A true match's offsets are spread by frame quantisation and by the query
// starting inside a frame. Where that spread straddles a bucket boundary, a
// single-bucket count sees half the votes — so a song whose offset happens to sit
// near a boundary would systematically lose to one whose does not.
func TestScoreOffsetsSurvivesABucketBoundary(t *testing.T) {
	// Sweep the true offset across a whole bucket. The score must not depend on
	// where in the bucket it lands.
	var scores []int
	for base := uint32(0); base < 100; base += 10 {
		offset := 50_000 + base
		var pairs []timePair
		for i := 0; i < 40; i++ {
			q := uint32(i * 46)
			// ±46 ms of jitter, the one-hop quantisation.
			jitter := uint32(i%3) * 23
			pairs = append(pairs, timePair{dbTime: offset + q + jitter, queryTime: q})
		}
		got := scoreOffsets(pairs, 100)
		scores = append(scores, got.Aligned)

		if diff := absDiff(got.Timestamp, offset); diff > 200 {
			t.Errorf("offset %d: timestamp %d, off by %d", offset, got.Timestamp, diff)
		}
	}

	lo, hi := scores[0], scores[0]
	for _, s := range scores {
		lo = min(lo, s)
		hi = max(hi, s)
	}
	t.Logf("scores across a bucket sweep: %v", scores)
	if lo < 40 {
		t.Errorf("a spike lost votes to a bucket boundary: scores ranged %d-%d, "+
			"all 40 pairs are genuine", lo, hi)
	}
}

// Two recordings of the same performance, or a track that samples another, land
// close together. That is a real answer — "I am not sure" — and the scorer must
// not manufacture a winner.
func TestScoreOffsetsIsDeterministic(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	var pairs []timePair
	for i := 0; i < 200; i++ {
		q := uint32(r.Intn(10_000))
		pairs = append(pairs, timePair{dbTime: q + uint32(r.Intn(50_000)), queryTime: q})
	}

	first := scoreOffsets(pairs, 100)
	for i := 0; i < 20; i++ {
		if got := scoreOffsets(pairs, 100); got != first {
			t.Fatalf("run %d gave %+v, first run gave %+v — map iteration is "+
				"leaking into the result", i, got, first)
		}
	}
}

func TestScoreOffsetsEdgeCases(t *testing.T) {
	if got := scoreOffsets(nil, 100); got.Aligned != 0 {
		t.Errorf("nil pairs: %+v", got)
	}
	if got := scoreOffsets([]timePair{}, 100); got.Aligned != 0 {
		t.Errorf("no pairs: %+v", got)
	}
	// A zero bucket width would divide by zero. Config validation forbids it, but
	// the scorer is called with a raw int and should not panic on the way to
	// finding that out.
	if got := scoreOffsets([]timePair{{dbTime: 10, queryTime: 0}}, 0); got.Aligned != 0 {
		t.Errorf("zero bucket width: %+v", got)
	}
	// A query that starts exactly at the track's start.
	got := scoreOffsets([]timePair{
		{dbTime: 0, queryTime: 0},
		{dbTime: 46, queryTime: 46},
		{dbTime: 92, queryTime: 92},
	}, 100)
	if got.Aligned != 3 || got.Timestamp != 0 {
		t.Errorf("zero offset: %+v, want 3 aligned at 0", got)
	}
}

// Timestamp accuracy is a definition-of-done item at ±200 ms. Taking the bucket's
// lower edge would be biased low by half a bucket — 50 ms of free error against
// that budget — so the reported value is the mean of the offsets that voted.
func TestTimestampAccuracy(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	var worst uint32

	for trial := 0; trial < 200; trial++ {
		offset := uint32(r.Intn(240_000))
		var pairs []timePair
		for i := 0; i < 60; i++ {
			q := uint32(i * 46)
			jitter := uint32(r.Intn(47))
			pairs = append(pairs, timePair{dbTime: offset + q + jitter, queryTime: q})
		}
		got := scoreOffsets(pairs, 100)
		worst = max(worst, absDiff(got.Timestamp, offset))
	}

	t.Logf("worst timestamp error over 200 trials: %d ms (budget 200)", worst)
	if worst > 200 {
		t.Fatalf("worst timestamp error %d ms exceeds the 200 ms budget", worst)
	}
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

func BenchmarkScoreOffsets(b *testing.B) {
	r := rand.New(rand.NewSource(1))
	pairs := make([]timePair, 0, 2000)
	for i := 0; i < 500; i++ {
		q := uint32(i * 46)
		pairs = append(pairs, timePair{dbTime: 60_000 + q, queryTime: q})
	}
	for i := 0; i < 1500; i++ {
		q := uint32(r.Intn(20_000))
		pairs = append(pairs, timePair{dbTime: q + uint32(r.Intn(200_000)), queryTime: q})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = scoreOffsets(pairs, 100)
	}
}

// Documents the bucket-width trade the plan defers to Phase 9: narrow enough and
// a true spike splits, wide enough and false matches accumulate alongside it.
func TestBucketWidthTradeoff(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	const offset = 77_777

	var pairs []timePair
	for i := 0; i < 50; i++ {
		q := uint32(i * 46)
		pairs = append(pairs, timePair{dbTime: offset + q + uint32(r.Intn(47)), queryTime: q})
	}
	noiseStart := len(pairs)
	for i := 0; i < 400; i++ {
		q := uint32(r.Intn(10_000))
		pairs = append(pairs, timePair{dbTime: q + uint32(r.Intn(200_000)), queryTime: q})
	}
	_ = noiseStart

	for _, width := range []uint32{10, 25, 50, 100, 200, 500, 1000} {
		got := scoreOffsets(pairs, width)
		t.Logf("bucket %4d ms: aligned %3d, timestamp %6d (error %d)",
			width, got.Aligned, got.Timestamp, absDiff(got.Timestamp, offset))
	}

	// At the configured default all 50 genuine votes have to survive.
	got := scoreOffsets(pairs, 100)
	if got.Aligned < 50 {
		t.Errorf("at 100 ms buckets only %d of 50 genuine votes aligned", got.Aligned)
	}
}

func TestScoreOffsetsHandlesHugeOffsets(t *testing.T) {
	// A 15-minute track is the configured maximum; the arithmetic has to hold for
	// offsets that large without overflowing the sum used for the mean.
	const offset = 15 * 60 * 1000
	var pairs []timePair
	for i := 0; i < 1000; i++ {
		q := uint32(i * 46)
		pairs = append(pairs, timePair{dbTime: offset + q, queryTime: q})
	}
	got := scoreOffsets(pairs, 100)
	if got.Aligned != 1000 {
		t.Fatalf("Aligned = %d, want 1000", got.Aligned)
	}
	if diff := absDiff(got.Timestamp, offset); diff > 200 {
		t.Fatalf("Timestamp = %d, want %d ± 200", got.Timestamp, offset)
	}
}
