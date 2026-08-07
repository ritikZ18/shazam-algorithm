package api

import (
	"log/slog"
	"net/http"
)

// slogLevelFor maps a response status to a log level.
//
// A 4xx is the caller's mistake and belongs at info — logging every mistyped
// path as an error trains people to ignore errors. Only 5xx, which is the
// engine's own fault, is worth waking someone for.
func slogLevelFor(status int) slog.Level {
	switch {
	case status >= http.StatusInternalServerError:
		return slog.LevelError
	case status >= http.StatusBadRequest:
		return slog.LevelInfo
	default:
		return slog.LevelInfo
	}
}
