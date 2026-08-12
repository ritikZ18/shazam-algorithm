module github.com/ritikZ18/shazam-algorithm/backend-engine

go 1.25.0

// Third-party dependencies, by phase:
//   Phase 5  modernc.org/sqlite        pure-Go SQLite driver (no CGO)   [added]
//   Phase 8  github.com/gorilla/websocket
//   Phase 10 github.com/jackc/pgx/v5   Postgres backend
//
// modernc.org/sqlite rather than mattn/go-sqlite3: the latter needs CGO, which
// complicates cross-compilation, slows builds and makes a static binary awkward.
// The pure-Go driver is slower on write-heavy loads. If Phase 10 profiling shows
// insertion is the bottleneck, that is the moment to reconsider — not before.
//
// It also pulls the go directive to 1.25, which is why Dockerfile's builder image
// is pinned to 1.25 rather than the 1.22 it started on.

require (
	github.com/dhowden/tag v0.0.0-20240417053706-3d75831295e8
	modernc.org/sqlite v1.56.0
)

require (
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.0.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/sys v0.47.0 // indirect
	modernc.org/libc v1.74.4 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.11.0 // indirect
)
