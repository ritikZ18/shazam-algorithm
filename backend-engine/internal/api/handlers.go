package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		// The status line is already sent, so there is nothing to do but record
		// it — the connection is most likely gone.
		slog.Default().Error("writing response body", "error", err)
	}
}

// errorBody is the single error shape. The frontend renders `error` verbatim, so
// every string here has to read as a sentence to a person, not a developer.
type errorBody struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorBody{Error: message})
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "No such endpoint: "+r.URL.Path)
}

// handleHealth is liveness: the process is running and can answer.
//
// Deliberately checks nothing else. A liveness probe that fails when a
// dependency is unavailable causes the orchestrator to restart a process that
// was working, which is how a brief outage becomes a crash loop.
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": config.Version,
	})
}

// handleReady is readiness: the engine can actually do its job.
//
// ffmpeg is the one dependency that is required for every non-WAV input and is
// easy to lose — a rebuilt image without it decodes nothing, and the failure
// otherwise appears much later as "every mp3 fails".
func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	checks := map[string]string{}
	ready := true

	if err := audio.CheckFFmpeg(s.cfg.Audio); err != nil {
		checks["ffmpeg"] = err.Error()
		ready = false
	} else {
		checks["ffmpeg"] = "ok"
	}

	// Storage arrives in Phase 5. Reported as pending rather than omitted, so
	// readiness does not silently look complete while half the engine is missing.
	checks["storage"] = "pending — Phase 5"

	status := http.StatusOK
	if !ready {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]any{
		"ready":  ready,
		"checks": checks,
	})
	_ = r
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.stats.Stats(r.Context())
	if err != nil {
		s.log.Error("reading stats", "id", RequestID(r.Context()), "error", err)
		writeError(w, http.StatusInternalServerError, "Couldn't read the index statistics.")
		return
	}

	stats.EngineVersion = config.Version
	stats.YtdlpVersion = ytdlpVersion(r.Context())
	writeJSON(w, http.StatusOK, stats)
}

// ytdlpVersion reports the bundled downloader's version, cached.
//
// Cached because /stats is polled every 30 seconds by every open tab, and
// exec-ing a binary on each of those to read a string that changes only when the
// image is rebuilt is pure waste.
var (
	ytdlpOnce   sync.Once
	ytdlpCached string
)

func ytdlpVersion(ctx context.Context) string {
	ytdlpOnce.Do(func() {
		ytdlpCached = "unavailable"

		path, err := exec.LookPath("yt-dlp")
		if err != nil {
			return
		}
		// Bounded: a hung subprocess must not hold a request open.
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		out, err := exec.CommandContext(cctx, path, "--version").Output()
		if err != nil {
			return
		}
		if v := strings.TrimSpace(string(out)); v != "" {
			ytdlpCached = v
		}
	})
	return ytdlpCached
}
