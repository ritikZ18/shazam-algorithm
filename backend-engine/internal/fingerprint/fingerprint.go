package fingerprint

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
)

// Fingerprint turns a constellation map into the song's hash table.
//
// Each peak is an anchor paired with the next cfg.TargetZone peaks in time; each
// pair becomes one address. A lone peak carries almost no information — there are
// only 512 of them and any recording contains thousands — but a *pair* is a
// frequency, a second frequency, and the interval between them, which is
// specific enough to be worth indexing and robust enough to survive a phone
// microphone.
//
// The fan-out is the accuracy/cost lever. Every extra target multiplies both the
// index size and the redundancy: at fan-out 5 the loss of any one peak to noise
// costs at most 10 of the pairs it participated in, and the rest still vote.
// Phase 3 measured that a peak which survives noise is placed correctly 96–100%
// of the time and that recall falls purely because peaks stop being *detected* —
// so fan-out is precisely the thing that compensates.
//
// peaks must be in non-decreasing time order, which is what ExtractPeaks
// produces. An empty constellation is not an error: silence legitimately yields
// no peaks, and the caller reports "no match" rather than a failure.
func Fingerprint(peaks []Peak, songID uint32, cfg config.DSP) (map[uint32]models.Couple, error) {
	fps, _, err := FingerprintReport(peaks, songID, cfg)
	return fps, err
}

// FingerprintReport is Fingerprint plus what the map cost.
//
// The map is lossy by construction — see Report.Collapsed — and the whole point
// of returning the numbers is that "we know it is lossy" and "we know how lossy
// it is on this track" are different states of knowledge. Phase 9 needs the
// second one to decide whether to change the type.
func FingerprintReport(peaks []Peak, songID uint32, cfg config.DSP) (map[uint32]models.Couple, Report, error) {
	out := make(map[uint32]models.Couple, len(peaks)*cfg.TargetZone)

	rep, err := eachPair(peaks, cfg, func(addr uint32, anchor Peak) error {
		ms, err := anchorTimeMs(anchor)
		if err != nil {
			return err
		}
		// Last write wins. Deterministic, because the walk order is a slice's,
		// but lossy — see Report.Collapsed.
		out[addr] = models.Couple{AnchorTimeMs: ms, SongID: songID}
		return nil
	})
	if err != nil {
		return nil, rep, err
	}

	rep.Hashes = len(out)
	return out, rep, nil
}

// AddressCounts reports how many pairs landed on each address, before the map
// collapsed the repeats.
//
// This is the input to the collision analysis. Within a single song the stored
// fingerprint is a map, so every address there appears exactly once by
// construction and a histogram of it would be uniformly 1 — which says nothing.
// The interesting distribution is the one *before* deduplication: an address
// that 40 pairs produced is an address that 40 pairs will match, and it is
// carrying 40 times its share of the query cost while identifying no more than
// any other.
func AddressCounts(peaks []Peak, cfg config.DSP) (map[uint32]int, Report, error) {
	counts := make(map[uint32]int, len(peaks)*cfg.TargetZone)

	rep, err := eachPair(peaks, cfg, func(addr uint32, _ Peak) error {
		counts[addr]++
		return nil
	})
	if err != nil {
		return nil, rep, err
	}

	rep.Hashes = len(counts)
	return counts, rep, nil
}

// eachPair is the single definition of "the pairs of a constellation".
//
// Both the fingerprint and the collision histogram walk it, so the two can never
// drift into disagreeing about which pairs exist — which would make the
// diagnostic describe something other than the thing being diagnosed.
func eachPair(peaks []Peak, cfg config.DSP, fn func(addr uint32, anchor Peak) error) (Report, error) {
	rep := Report{Peaks: len(peaks), Seconds: DurationOf(peaks)}

	if err := cfg.Validate(); err != nil {
		return rep, err
	}
	if err := checkAddressable(cfg); err != nil {
		return rep, err
	}
	if len(peaks) == 0 {
		return rep, nil
	}

	fanout := cfg.TargetZone
	for i := range peaks {
		last := min(i+fanout, len(peaks)-1)
		for j := i + 1; j <= last; j++ {
			addr, err := AddressFor(peaks[i], peaks[j])
			if err != nil {
				if errors.Is(err, ErrDeltaRange) {
					// Peaks are in time order, so every remaining target in this
					// anchor's zone is further away still. Stop rather than test
					// them individually, but count them: a track that quietly
					// drops pairs is a track whose recall will disappoint later
					// for no visible reason.
					rep.Skipped += last - j + 1
					break
				}
				return rep, fmt.Errorf("fingerprint: peaks %d→%d: %w", i, j, err)
			}
			rep.Pairs++
			if err := fn(addr, peaks[i]); err != nil {
				return rep, fmt.Errorf("fingerprint: peaks %d→%d: %w", i, j, err)
			}
		}
	}
	return rep, nil
}

// checkAddressable refuses a configuration whose bands reach past the 9-bit
// frequency field.
//
// The band table scales with the window size, so sweeping WindowSize to 2048 in
// Phase 9 puts real peaks at bin 1023. Those cannot be addressed, and the failure
// mode without this check is not a crash — it is every high band silently
// producing errors mid-index, or worse, being masked into the wrong band
// entirely. A wider window needs a wider address format, which is a decision, not
// an accident.
func checkAddressable(cfg config.DSP) error {
	bands, err := BandsFor(cfg)
	if err != nil {
		return err
	}
	if top := bands[len(bands)-1].Hi - 1; top > MaxAddressableBin {
		return fmt.Errorf("%w: window size %d puts peaks at bin %d, past the %d-bit limit of %d",
			ErrBinRange, cfg.WindowSize, top, FreqBits, MaxAddressableBin)
	}
	return nil
}

// anchorTimeMs converts a peak's position to the value field's units.
func anchorTimeMs(p Peak) (uint32, error) {
	ms := p.Time * 1000
	if math.IsNaN(ms) || ms < 0 || ms > math.MaxUint32 {
		return 0, fmt.Errorf("fingerprint: anchor time %v s cannot be stored", p.Time)
	}
	return uint32(math.Round(ms)), nil
}

// Report is what fingerprinting one song cost and dropped.
type Report struct {
	// Peaks is the size of the input constellation.
	Peaks int
	// Pairs is how many anchor/target pairs produced an address.
	Pairs int
	// Hashes is how many distinct addresses came out.
	Hashes int
	// Skipped is how many pairs were dropped because their gap exceeded the
	// 14-bit ceiling. Non-zero means the constellation has a sparse stretch —
	// silence, or a passage the peak picker found nothing in.
	Skipped int
	// Seconds is the span the constellation covers.
	Seconds float64
}

// Collapsed is how many pairs the map discarded by keeping only the last
// occurrence of each address.
//
// This is the known cost of map[uint32]Couple, and it is not merely wasted work:
// a repeated address is a genuinely repeated musical figure — a loop, a sustained
// chord, a repeated riff — occurring at several anchor times, and every one of
// those times is legitimate evidence for the offset histogram. Keeping one throws
// the rest away. The reference does this and works acceptably, so the format
// stays for now; Phase 9 measures whether map[uint32][]Couple improves recall
// enough to justify the index growth.
func (r Report) Collapsed() int { return r.Pairs - r.Hashes }

// HashesPerSecond is the density figure that propagates into index size and
// query cost. Peak density times fan-out, roughly.
func (r Report) HashesPerSecond() float64 {
	if r.Seconds <= 0 {
		return 0
	}
	return float64(r.Hashes) / r.Seconds
}

func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d peaks → %d hashes over %.1fs (%.0f hashes/sec)",
		r.Peaks, r.Hashes, r.Seconds, r.HashesPerSecond())
	if c := r.Collapsed(); c > 0 {
		fmt.Fprintf(&b, "; %d of %d pairs collapsed (%.2f%%)",
			c, r.Pairs, 100*float64(c)/float64(r.Pairs))
	}
	if r.Skipped > 0 {
		fmt.Fprintf(&b, "; %d pairs skipped past %dms", r.Skipped, MaxDeltaMs)
	}
	return b.String()
}

// Distribution summarises how the pairs of one song spread across addresses.
type Distribution struct {
	// Distinct addresses, and Total pairs that produced them.
	Distinct int
	Total    int
	// Busiest is the address the most pairs landed on, with its count and its
	// share of the total.
	Busiest      uint32
	BusiestCount int
	BusiestShare float64
	// Repeats is the tail: how many addresses were produced exactly n times, for
	// each n present, ascending.
	Repeats []Repeat
}

// Repeat is one row of the collision histogram.
type Repeat struct {
	Count     int // pairs landing on the same address
	Addresses int // addresses with exactly that many
}

// Distribute summarises an address→count map.
//
// The DoD for this phase is that no single address covers more than 1% of a
// song's hashes. An address that does is one that any query will match against
// this song, which is indistinguishable from noise in the offset histogram while
// costing exactly as much to look up.
func Distribute(counts map[uint32]int) Distribution {
	d := Distribution{Distinct: len(counts)}

	repeats := make(map[int]int, 8)
	for addr, n := range counts {
		d.Total += n
		repeats[n]++
		// Tie-break on the lower address so the answer does not depend on map
		// iteration order — a summary that changes between runs is one nobody can
		// use to tell whether a change helped.
		if n > d.BusiestCount || (n == d.BusiestCount && addr < d.Busiest) {
			d.Busiest, d.BusiestCount = addr, n
		}
	}
	if d.Total > 0 {
		d.BusiestShare = float64(d.BusiestCount) / float64(d.Total)
	}

	d.Repeats = make([]Repeat, 0, len(repeats))
	for n, addresses := range repeats {
		d.Repeats = append(d.Repeats, Repeat{Count: n, Addresses: addresses})
	}
	sort.Slice(d.Repeats, func(i, j int) bool { return d.Repeats[i].Count < d.Repeats[j].Count })

	return d
}

func (d Distribution) String() string {
	if d.Distinct == 0 {
		return "no addresses"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d pairs → %d distinct addresses (%.2f pairs/address); busiest %#08x ×%d (%.3f%%)",
		d.Total, d.Distinct, float64(d.Total)/float64(d.Distinct),
		d.Busiest, d.BusiestCount, 100*d.BusiestShare)
	return b.String()
}
