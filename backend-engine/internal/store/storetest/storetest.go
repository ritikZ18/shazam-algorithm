// Package storetest is the conformance suite every Storage implementation must
// pass.
//
// One test body, run against every backend. The point is substitutability: the
// matcher tests in Phase 6 run against the in-memory store for speed, and that is
// only sound if the in-memory store behaves identically to the one that ships. A
// difference the suite does not cover is a difference that will be discovered in
// production instead.
//
// Behaviour that is genuinely backend-specific — file paths, migrations, the
// SQLite variable limit — is tested next to that backend, not here.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
)

// Open returns a fresh, empty store. Called once per subtest, so no test can be
// affected by another's leftovers.
type Open func(t *testing.T) store.Storage

// Run executes the whole suite.
func Run(t *testing.T, open Open) {
	t.Helper()

	tests := []struct {
		name string
		fn   func(*testing.T, store.Storage)
	}{
		{"RegisterAndGetSong", testRegisterAndGetSong},
		{"DuplicateSongIsRejected", testDuplicateSongIsRejected},
		{"SongKeyNormalisation", testSongKeyNormalisation},
		{"MissingSongIsNotFound", testMissingSongIsNotFound},
		{"ListSongsIsOrderedAndPages", testListSongsIsOrderedAndPages},
		{"FingerprintRoundTrip", testFingerprintRoundTrip},
		{"StoringIsIdempotent", testStoringIsIdempotent},
		{"AddressesCollectAcrossSongs", testAddressesCollectAcrossSongs},
		{"UnknownAddressesAreAbsent", testUnknownAddressesAreAbsent},
		{"RepeatedQueryAddressesAreNotDoubleCounted", testRepeatedQueryAddresses},
		{"LargeBatchRoundTrip", testLargeBatchRoundTrip},
		{"BatchLookupBeyondTheVariableLimit", testBatchLookupBeyondVariableLimit},
		{"DeleteSongCascades", testDeleteSongCascades},
		{"DeleteMissingSongIsNotFound", testDeleteMissingSongIsNotFound},
		{"Stats", testStats},
		{"CountFingerprints", testCountFingerprints},
		{"ResultsAreNotAliased", testResultsAreNotAliased},
		{"ContextCancellationIsHonoured", testContextCancellation},
		{"CloseIsIdempotent", testCloseIsIdempotent},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := open(t)
			tc.fn(t, s)
		})
	}
}

func testRegisterAndGetSong(t *testing.T, s store.Storage) {
	ctx := context.Background()

	id, err := s.RegisterSong(ctx, "Kashmir", "Led Zeppelin", "GkF3Cj0iBcM")
	if err != nil {
		t.Fatalf("RegisterSong: %v", err)
	}
	if id == 0 {
		t.Fatal("got song id 0 — zero has to stay available as 'no song'")
	}

	got, err := s.GetSong(ctx, id)
	if err != nil {
		t.Fatalf("GetSong: %v", err)
	}
	if got.ID != id || got.Title != "Kashmir" || got.Artist != "Led Zeppelin" {
		t.Fatalf("round trip gave %+v", got)
	}
	if got.YouTubeID != "GkF3Cj0iBcM" {
		t.Errorf("YouTubeID = %q, want GkF3Cj0iBcM — Phase 7B needs it to fetch the original", got.YouTubeID)
	}
	if got.Key != models.SongKey("Led Zeppelin", "Kashmir") {
		t.Errorf("Key = %q, want the normalised form", got.Key)
	}
	if got.CreatedAt.IsZero() {
		t.Error("CreatedAt is zero")
	}

	byKey, err := s.GetSongByKey(ctx, got.Key)
	if err != nil {
		t.Fatalf("GetSongByKey: %v", err)
	}
	if byKey.ID != id {
		t.Fatalf("GetSongByKey returned id %d, want %d", byKey.ID, id)
	}
}

func testDuplicateSongIsRejected(t *testing.T, s store.Storage) {
	ctx := context.Background()

	if _, err := s.RegisterSong(ctx, "Kashmir", "Led Zeppelin", ""); err != nil {
		t.Fatalf("first RegisterSong: %v", err)
	}
	_, err := s.RegisterSong(ctx, "Kashmir", "Led Zeppelin", "")
	if !errors.Is(err, store.ErrDuplicateSong) {
		t.Fatalf("second RegisterSong: %v, want ErrDuplicateSong", err)
	}
}

// Indexing the same recording twice does not corrupt anything — it splits that
// track's evidence across two IDs, so both score half as well, and it is the top
// scorer that decides the answer.
func testSongKeyNormalisation(t *testing.T, s store.Storage) {
	ctx := context.Background()

	if _, err := s.RegisterSong(ctx, "Kashmir", "Led Zeppelin", ""); err != nil {
		t.Fatalf("RegisterSong: %v", err)
	}

	for _, v := range []struct{ title, artist string }{
		{"kashmir", "led zeppelin"},
		{"  Kashmir  ", "Led Zeppelin"},
		{"Kashmir", "Led  Zeppelin"}, // doubled space, as scraped tags produce
		{"KASHMIR", "LED ZEPPELIN"},
		{"Kashmir\t", "Led\nZeppelin"},
	} {
		_, err := s.RegisterSong(ctx, v.title, v.artist, "")
		if !errors.Is(err, store.ErrDuplicateSong) {
			t.Errorf("(%q, %q) was accepted as a new song; it is the same recording",
				v.artist, v.title)
		}
	}
}

func testMissingSongIsNotFound(t *testing.T, s store.Storage) {
	ctx := context.Background()

	if _, err := s.GetSong(ctx, 9999); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetSong: %v, want ErrNotFound", err)
	}
	if _, err := s.GetSongByKey(ctx, "nobody---nothing"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetSongByKey: %v, want ErrNotFound", err)
	}
}

func testListSongsIsOrderedAndPages(t *testing.T, s store.Storage) {
	ctx := context.Background()

	var ids []uint32
	for i := 0; i < 10; i++ {
		id, err := s.RegisterSong(ctx, fmt.Sprintf("Track %02d", i), "Artist", "")
		if err != nil {
			t.Fatalf("RegisterSong %d: %v", i, err)
		}
		ids = append(ids, id)
	}

	all, err := s.ListSongs(ctx, 0, 0)
	if err != nil {
		t.Fatalf("ListSongs: %v", err)
	}
	if len(all) != 10 {
		t.Fatalf("got %d songs, want 10 — limit 0 must mean no limit", len(all))
	}
	for i := 1; i < len(all); i++ {
		if all[i].ID <= all[i-1].ID {
			t.Fatalf("not ordered by id: %d then %d", all[i-1].ID, all[i].ID)
		}
	}

	// Paging must partition, with nothing seen twice and nothing missed.
	seen := map[uint32]int{}
	for offset := 0; offset < 10; offset += 3 {
		page, err := s.ListSongs(ctx, 3, offset)
		if err != nil {
			t.Fatalf("ListSongs(3, %d): %v", offset, err)
		}
		for _, song := range page {
			seen[song.ID]++
		}
	}
	if len(seen) != 10 {
		t.Fatalf("paging covered %d songs, want 10", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("song %d appeared %d times across pages", id, n)
		}
	}

	if page, err := s.ListSongs(ctx, 5, 100); err != nil || len(page) != 0 {
		t.Errorf("offset past the end gave %d songs, err %v", len(page), err)
	}
}

func testFingerprintRoundTrip(t *testing.T, s store.Storage) {
	ctx := context.Background()
	songID := mustRegister(t, s, "Track", "Artist")

	fps := map[uint32]models.Couple{
		0x0000_0001: {AnchorTimeMs: 100, SongID: songID},
		0x1234_5678: {AnchorTimeMs: 25_000, SongID: songID},
		0xFFFF_FFFF: {AnchorTimeMs: 4_294_967_295, SongID: songID},
	}
	if err := s.StoreFingerprints(ctx, fps); err != nil {
		t.Fatalf("StoreFingerprints: %v", err)
	}

	addresses := make([]uint32, 0, len(fps))
	for addr := range fps {
		addresses = append(addresses, addr)
	}
	got, err := s.GetCouples(ctx, addresses)
	if err != nil {
		t.Fatalf("GetCouples: %v", err)
	}
	if len(got) != len(fps) {
		t.Fatalf("got %d addresses back, stored %d", len(got), len(fps))
	}
	for addr, want := range fps {
		couples := got[addr]
		if len(couples) != 1 {
			t.Fatalf("address %#08x came back %d times, want 1", addr, len(couples))
		}
		if couples[0] != want {
			t.Errorf("address %#08x: got %+v, want %+v", addr, couples[0], want)
		}
	}
}

// Re-indexing a song after an interrupted run is a normal thing to do, and it
// must not double every one of its votes.
func testStoringIsIdempotent(t *testing.T, s store.Storage) {
	ctx := context.Background()
	songID := mustRegister(t, s, "Track", "Artist")

	fps := map[uint32]models.Couple{
		0xAAAA: {AnchorTimeMs: 500, SongID: songID},
		0xBBBB: {AnchorTimeMs: 900, SongID: songID},
	}
	for i := 0; i < 3; i++ {
		if err := s.StoreFingerprints(ctx, fps); err != nil {
			t.Fatalf("StoreFingerprints %d: %v", i, err)
		}
	}

	got, err := s.GetCouples(ctx, []uint32{0xAAAA, 0xBBBB})
	if err != nil {
		t.Fatalf("GetCouples: %v", err)
	}
	for addr, couples := range got {
		if len(couples) != 1 {
			t.Errorf("address %#08x stored three times gave %d couples, want 1", addr, len(couples))
		}
	}

	stats, err := s.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Fingerprints != 2 {
		t.Errorf("Fingerprints = %d, want 2", stats.Fingerprints)
	}
}

// The same address from different songs is the normal case — those competing
// candidates are exactly what Phase 6 scores against each other.
func testAddressesCollectAcrossSongs(t *testing.T, s store.Storage) {
	ctx := context.Background()
	const shared uint32 = 0x00C0FFEE

	var ids []uint32
	for i := 0; i < 3; i++ {
		id := mustRegister(t, s, fmt.Sprintf("Track %d", i), "Artist")
		ids = append(ids, id)
		if err := s.StoreFingerprints(ctx, map[uint32]models.Couple{
			shared: {AnchorTimeMs: uint32(1000 * (i + 1)), SongID: id},
		}); err != nil {
			t.Fatalf("StoreFingerprints %d: %v", i, err)
		}
	}

	got, err := s.GetCouples(ctx, []uint32{shared})
	if err != nil {
		t.Fatalf("GetCouples: %v", err)
	}
	if len(got[shared]) != 3 {
		t.Fatalf("shared address returned %d couples, want 3 — one per song", len(got[shared]))
	}

	bySong := map[uint32]uint32{}
	for _, c := range got[shared] {
		bySong[c.SongID] = c.AnchorTimeMs
	}
	for i, id := range ids {
		if bySong[id] != uint32(1000*(i+1)) {
			t.Errorf("song %d anchor = %d, want %d", id, bySong[id], 1000*(i+1))
		}
	}
}

func testUnknownAddressesAreAbsent(t *testing.T, s store.Storage) {
	ctx := context.Background()
	songID := mustRegister(t, s, "Track", "Artist")

	if err := s.StoreFingerprints(ctx, map[uint32]models.Couple{
		0x1111: {AnchorTimeMs: 1, SongID: songID},
	}); err != nil {
		t.Fatalf("StoreFingerprints: %v", err)
	}

	got, err := s.GetCouples(ctx, []uint32{0x1111, 0x2222, 0x3333})
	if err != nil {
		t.Fatalf("GetCouples: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d addresses, want 1 — misses must be absent, not empty", len(got))
	}
	if _, present := got[0x2222]; present {
		t.Error("an unmatched address came back with an empty slice; Phase 6 would " +
			"iterate it as though it were a candidate")
	}
}

// A query constellation routinely produces the same address more than once.
// Returning its rows once per repeat would inflate every candidate's vote count
// by however many times the query happened to repeat itself.
func testRepeatedQueryAddresses(t *testing.T, s store.Storage) {
	ctx := context.Background()
	songID := mustRegister(t, s, "Track", "Artist")

	if err := s.StoreFingerprints(ctx, map[uint32]models.Couple{
		0x4242: {AnchorTimeMs: 7, SongID: songID},
	}); err != nil {
		t.Fatalf("StoreFingerprints: %v", err)
	}

	got, err := s.GetCouples(ctx, []uint32{0x4242, 0x4242, 0x4242, 0x4242})
	if err != nil {
		t.Fatalf("GetCouples: %v", err)
	}
	if n := len(got[0x4242]); n != 1 {
		t.Fatalf("an address asked for four times returned %d couples, want 1", n)
	}
}

func testLargeBatchRoundTrip(t *testing.T, s store.Storage) {
	ctx := context.Background()
	songID := mustRegister(t, s, "Track", "Artist")

	// 30k is what a three-minute track produces.
	const n = 30_000
	fps := make(map[uint32]models.Couple, n)
	for i := 0; i < n; i++ {
		fps[uint32(i)*7+1] = models.Couple{AnchorTimeMs: uint32(i) * 46, SongID: songID}
	}

	if err := s.StoreFingerprints(ctx, fps); err != nil {
		t.Fatalf("StoreFingerprints: %v", err)
	}

	stats, err := s.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Fingerprints != n {
		t.Fatalf("Fingerprints = %d, want %d", stats.Fingerprints, n)
	}

	addresses := make([]uint32, 0, len(fps))
	for addr := range fps {
		addresses = append(addresses, addr)
	}
	got, err := s.GetCouples(ctx, addresses)
	if err != nil {
		t.Fatalf("GetCouples: %v", err)
	}
	if len(got) != n {
		t.Fatalf("got %d addresses back, stored %d", len(got), n)
	}
	for addr, want := range fps {
		if len(got[addr]) != 1 || got[addr][0] != want {
			t.Fatalf("address %#08x: got %+v, want [%+v]", addr, got[addr], want)
		}
	}
}

// SQLite's compiled-in variable limit was 999 for years. Exceeding it is not a
// slow query, it is a runtime error — and it only appears once the index is big
// enough for a real query, which is exactly when the system first looks like it
// is working.
func testBatchLookupBeyondVariableLimit(t *testing.T, s store.Storage) {
	ctx := context.Background()
	songID := mustRegister(t, s, "Track", "Artist")

	const n = 5000
	fps := make(map[uint32]models.Couple, n)
	addresses := make([]uint32, 0, n)
	for i := 0; i < n; i++ {
		addr := uint32(i) + 1
		fps[addr] = models.Couple{AnchorTimeMs: uint32(i), SongID: songID}
		addresses = append(addresses, addr)
	}
	if err := s.StoreFingerprints(ctx, fps); err != nil {
		t.Fatalf("StoreFingerprints: %v", err)
	}

	got, err := s.GetCouples(ctx, addresses)
	if err != nil {
		t.Fatalf("GetCouples with %d addresses: %v", n, err)
	}
	if len(got) != n {
		t.Fatalf("got %d addresses back, asked for %d", len(got), n)
	}
}

func testDeleteSongCascades(t *testing.T, s store.Storage) {
	ctx := context.Background()

	keep := mustRegister(t, s, "Keep", "Artist")
	drop := mustRegister(t, s, "Drop", "Artist")

	const shared uint32 = 0x5150
	if err := s.StoreFingerprints(ctx, map[uint32]models.Couple{
		shared: {AnchorTimeMs: 1, SongID: keep},
		0x0001: {AnchorTimeMs: 2, SongID: keep},
	}); err != nil {
		t.Fatalf("StoreFingerprints keep: %v", err)
	}
	if err := s.StoreFingerprints(ctx, map[uint32]models.Couple{
		shared: {AnchorTimeMs: 3, SongID: drop},
		0x0002: {AnchorTimeMs: 4, SongID: drop},
	}); err != nil {
		t.Fatalf("StoreFingerprints drop: %v", err)
	}

	if err := s.DeleteSong(ctx, drop); err != nil {
		t.Fatalf("DeleteSong: %v", err)
	}

	if _, err := s.GetSong(ctx, drop); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleted song still resolves: %v", err)
	}

	got, err := s.GetCouples(ctx, []uint32{shared, 0x0001, 0x0002})
	if err != nil {
		t.Fatalf("GetCouples: %v", err)
	}
	// An orphaned fingerprint keeps winning matches and points at an ID that no
	// longer resolves, which surfaces as a match with no song attached.
	for addr, couples := range got {
		for _, c := range couples {
			if c.SongID == drop {
				t.Errorf("address %#08x still carries the deleted song", addr)
			}
		}
	}
	if len(got[shared]) != 1 {
		t.Errorf("shared address has %d couples, want 1 — the surviving song's", len(got[shared]))
	}
	if _, present := got[0x0002]; present {
		t.Error("the deleted song's exclusive address survived")
	}
	if len(got[0x0001]) != 1 {
		t.Error("deleting one song removed another song's fingerprints")
	}

	stats, err := s.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Songs != 1 || stats.Fingerprints != 2 {
		t.Errorf("after delete: %+v, want 1 song and 2 fingerprints", stats)
	}
}

func testDeleteMissingSongIsNotFound(t *testing.T, s store.Storage) {
	if err := s.DeleteSong(context.Background(), 4242); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("DeleteSong on a missing id: %v, want ErrNotFound", err)
	}
}

func testStats(t *testing.T, s store.Storage) {
	ctx := context.Background()

	stats, err := s.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats on an empty store: %v", err)
	}
	if stats.Songs != 0 || stats.Fingerprints != 0 {
		t.Fatalf("empty store reports %+v", stats)
	}

	id := mustRegister(t, s, "Track", "Artist")
	if err := s.StoreFingerprints(ctx, map[uint32]models.Couple{
		1: {AnchorTimeMs: 1, SongID: id},
		2: {AnchorTimeMs: 2, SongID: id},
		3: {AnchorTimeMs: 3, SongID: id},
	}); err != nil {
		t.Fatalf("StoreFingerprints: %v", err)
	}

	stats, err = s.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Songs != 1 || stats.Fingerprints != 3 {
		t.Errorf("got %+v, want 1 song and 3 fingerprints", stats)
	}
}

// Zero is the signal that a song was registered but its fingerprints never
// landed — an ingest run killed between the two operations. Without this, dedupe
// would see the key on the next run, skip the file, and leave that song in the
// index matching nothing, forever.
func testCountFingerprints(t *testing.T, s store.Storage) {
	ctx := context.Background()

	registered := mustRegister(t, s, "Registered Only", "Artist")
	if n, err := s.CountFingerprints(ctx, registered); err != nil || n != 0 {
		t.Fatalf("a song with no fingerprints reports %d (err %v), want 0", n, err)
	}

	full := mustRegister(t, s, "Fully Indexed", "Artist")
	if err := s.StoreFingerprints(ctx, map[uint32]models.Couple{
		1: {AnchorTimeMs: 1, SongID: full},
		2: {AnchorTimeMs: 2, SongID: full},
		3: {AnchorTimeMs: 3, SongID: full},
	}); err != nil {
		t.Fatalf("StoreFingerprints: %v", err)
	}

	if n, err := s.CountFingerprints(ctx, full); err != nil || n != 3 {
		t.Fatalf("got %d fingerprints (err %v), want 3", n, err)
	}
	// The count is per song, not global.
	if n, err := s.CountFingerprints(ctx, registered); err != nil || n != 0 {
		t.Fatalf("the empty song now reports %d, want 0 — the count is not scoped", n)
	}
	// A song that does not exist has none. Not an error: the caller is asking
	// "is there anything here", and "no" is a complete answer.
	if n, err := s.CountFingerprints(ctx, 9999); err != nil || n != 0 {
		t.Fatalf("a missing song reports %d (err %v), want 0", n, err)
	}
}

// A caller sorting its own results must not reorder the index. That bug shows up
// as intermittently wrong matches a long way from its cause.
func testResultsAreNotAliased(t *testing.T, s store.Storage) {
	ctx := context.Background()
	const addr uint32 = 0x7777

	for i := 0; i < 3; i++ {
		id := mustRegister(t, s, fmt.Sprintf("Track %d", i), "Artist")
		if err := s.StoreFingerprints(ctx, map[uint32]models.Couple{
			addr: {AnchorTimeMs: uint32(100 * (i + 1)), SongID: id},
		}); err != nil {
			t.Fatalf("StoreFingerprints: %v", err)
		}
	}

	first, err := s.GetCouples(ctx, []uint32{addr})
	if err != nil {
		t.Fatalf("GetCouples: %v", err)
	}
	for i := range first[addr] {
		first[addr][i] = models.Couple{AnchorTimeMs: 0, SongID: 0}
	}

	second, err := s.GetCouples(ctx, []uint32{addr})
	if err != nil {
		t.Fatalf("GetCouples again: %v", err)
	}
	if len(second[addr]) != 3 {
		t.Fatalf("second lookup returned %d couples, want 3", len(second[addr]))
	}
	for _, c := range second[addr] {
		if c.SongID == 0 {
			t.Fatal("mutating the returned slice corrupted the index")
		}
	}
}

func testContextCancellation(t *testing.T, s store.Storage) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := s.GetCouples(ctx, []uint32{1, 2, 3}); !errors.Is(err, context.Canceled) {
		t.Errorf("GetCouples on a cancelled context: %v, want context.Canceled", err)
	}
	if _, err := s.ListSongs(ctx, 10, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("ListSongs on a cancelled context: %v, want context.Canceled", err)
	}
}

func testCloseIsIdempotent(t *testing.T, s store.Storage) {
	if err := s.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("second Close: %v — Close must tolerate being called twice, "+
			"because a defer and an explicit call routinely both happen", err)
	}
}

func mustRegister(t *testing.T, s store.Storage, title, artist string) uint32 {
	t.Helper()
	id, err := s.RegisterSong(context.Background(), title, artist, "")
	if err != nil {
		t.Fatalf("RegisterSong(%q, %q): %v", artist, title, err)
	}
	return id
}
