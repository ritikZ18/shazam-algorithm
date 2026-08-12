//go:build race

package sqlite_test

// raceEnabled reports whether the race detector is instrumenting this build.
//
// It exists so the performance budgets can step aside. The detector adds roughly
// an order of magnitude to every memory access, so a budget measured under it
// measures the detector — 30k inserts go from ~330ms to ~6.5s. Asserting anyway
// would leave `go test -race ./...` permanently red, and a suite that is
// expected to fail is a suite nobody reads.
const raceEnabled = true
