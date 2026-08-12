package matcher

import "sort"

// timePair is one hash that the query and a candidate song both produced: where
// it sits in the song, and where it sits in the query.
type timePair struct {
	dbTime    uint32 // ms into the indexed track
	queryTime uint32 // ms into the query
}

// alignment is the outcome of scoring one song's pairs.
type alignment struct {
	// Aligned is how many pairs agreed on the same offset.
	Aligned int
	// Timestamp is where in the track the query starts, in milliseconds.
	Timestamp uint32
}

// scoreOffsets is the whole trick.
//
// Two songs sharing 200 hashes says almost nothing — across a large catalogue,
// chance collisions are abundant. But if 180 of those 200 agree that the query
// begins at the same point in the track, that is not chance. Random collisions
// scatter their offsets uniformly across the track's duration; a genuine match
// piles them into one place. This converts "how many hashes matched", which is
// weak evidence, into "how many matched coherently", which is decisive.
//
//	true match                       false match
//	count                            count
//	  │       ▐                        │
//	  │       ▐                        │  ▖   ▖ ▖    ▖  ▖   ▖
//	  │  ▖ ▖  ▐  ▖  ▖                  │▖ ▖ ▖▖ ▖▖  ▖▖ ▖▖ ▖ ▖
//	  └────────────────── offset       └────────────────── offset
//	      sharp spike                      flat noise floor
func scoreOffsets(pairs []timePair, bucketMs uint32) alignment {
	if len(pairs) == 0 || bucketMs == 0 {
		return alignment{}
	}

	counts := make(map[uint32]int, len(pairs))
	// Summed separately so the reported timestamp can be the mean of the real
	// offsets rather than the bucket's lower edge, which would be biased low by
	// half a bucket — 50 ms of free error against a 200 ms accuracy target.
	sums := make(map[uint32]uint64, len(pairs))

	for _, p := range pairs {
		// A hash that occurs earlier in the reference than in the query cannot
		// come from a genuine clip: the clip is a window onto the track, so the
		// track is always at or ahead of it. These are pure noise and dropping
		// them cleans the histogram for free.
		//
		// The comparison also has to happen before the subtraction. Both are
		// uint32, so dbTime - queryTime on a negative offset does not go negative,
		// it wraps to something near four billion — which lands in its own bucket
		// and looks exactly like a vote.
		if p.dbTime < p.queryTime {
			continue
		}
		offset := p.dbTime - p.queryTime
		bucket := offset / bucketMs
		counts[bucket]++
		sums[bucket] += uint64(offset)
	}
	if len(counts) == 0 {
		return alignment{}
	}

	// A two-bucket window, not a single bucket.
	//
	// A true match's offsets are spread by frame quantisation (±46 ms, one hop)
	// and by the query starting somewhere inside a frame. Where that spread
	// happens to straddle a bucket boundary, a single-bucket count sees half the
	// votes — so a song whose true offset sits near a boundary systematically
	// loses to one whose does not, purely on where its offset fell. The window
	// recovers the whole spike. False matches gain too, but only linearly with
	// window width, while the spike is recovered in full.
	buckets := make([]uint32, 0, len(counts))
	for b := range counts {
		buckets = append(buckets, b)
	}
	// Sorted so the scan is deterministic and ties resolve to the earliest
	// offset. Map order is not an order, and a match whose timestamp changes
	// between runs is one nobody can debug.
	sort.Slice(buckets, func(i, j int) bool { return buckets[i] < buckets[j] })

	var best alignment
	for _, b := range buckets {
		total := counts[b] + counts[b+1]
		if total <= best.Aligned {
			continue
		}
		sum := sums[b] + sums[b+1]
		best = alignment{
			Aligned:   total,
			Timestamp: uint32(sum / uint64(total)),
		}
	}
	return best
}
