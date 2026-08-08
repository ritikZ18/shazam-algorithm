//go:build !race

package sqlite_test

// raceEnabled reports whether the race detector is instrumenting this build.
// See race_on_test.go for why the performance budgets consult it.
const raceEnabled = false
