package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/matcher"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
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
	if s.store == nil {
		checks["storage"] = "not configured"
		ready = false
	} else if _, err := s.store.Stats(r.Context()); err != nil {
		checks["storage"] = err.Error()
		ready = false
	} else {
		checks["storage"] = "ok"
	}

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

type matchDTO struct {
	SongID     uint32  `json:"songId"`
	SongTitle  string  `json:"songTitle"`
	SongArtist string  `json:"songArtist"`
	YouTubeID  string  `json:"youtubeId"`
	Timestamp  uint32  `json:"timestamp"`
	Score      float64 `json:"score"`
}

type confidenceDTO struct {
	MatchRatio  float64 `json:"matchRatio"`
	Separation  float64 `json:"separation"`
	Aligned     int     `json:"aligned"`
	TotalHashes int     `json:"totalHashes"`
}

type identifyResponse struct {
	Matches    []matchDTO    `json:"matches"`
	Confidence confidenceDTO `json:"confidence"`
}

func toMatchDTO(m models.Match) matchDTO {
	return matchDTO{
		SongID: m.SongID, SongTitle: m.SongTitle, SongArtist: m.SongArtist,
		YouTubeID: m.YouTubeID, Timestamp: m.Timestamp, Score: m.Score,
	}
}

func (s *Server) handleIdentify(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeError(w, http.StatusServiceUnavailable, "The recognition index is not ready.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.Server.MaxUploadBytes)
	if err := r.ParseMultipartForm(s.cfg.Server.MaxUploadBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "That recording is too large.")
			return
		}
		writeError(w, http.StatusBadRequest, "Upload the recording as the multipart field “audio”.")
		return
	}
	defer func() {
		if err := r.MultipartForm.RemoveAll(); err != nil {
			s.log.Warn("removing multipart temporary files", "error", err)
		}
	}()
	file, _, err := r.FormFile("audio")
	if err != nil {
		writeError(w, http.StatusBadRequest, "Upload the recording as the multipart field “audio”.")
		return
	}
	defer file.Close()

	decoded, err := audio.Decode(r.Context(), io.LimitReader(file, s.cfg.Server.MaxUploadBytes), s.cfg.Audio)
	if err != nil {
		s.log.Info("identify decode rejected", "id", RequestID(r.Context()), "error", err)
		writeError(w, http.StatusUnprocessableEntity, "That recording couldn't be decoded or was too short.")
		return
	}
	matches, err := matcher.FindMatchesOpts(r.Context(), decoded, s.store, s.cfg.DSP, matcher.Options{
		Limit: 5, MinMatchRatio: matcher.SuggestedMinMatchRatio,
	})
	if errors.Is(err, matcher.ErrNoQueryHashes) {
		writeError(w, http.StatusUnprocessableEntity, "The recording contains too little usable audio.")
		return
	}
	if err != nil {
		s.log.Error("identify failed", "id", RequestID(r.Context()), "error", err)
		writeError(w, http.StatusInternalServerError, "The engine couldn't analyze that recording.")
		return
	}

	out := identifyResponse{Matches: make([]matchDTO, 0, len(matches))}
	for _, m := range matches {
		out.Matches = append(out.Matches, toMatchDTO(m))
	}
	if len(matches) > 0 {
		top := matches[0]
		separation := top.Separation
		if math.IsInf(separation, 1) {
			// JSON has no Infinity literal. A very large finite ratio preserves
			// the meaning for clients without making encoding fail.
			separation = 1_000_000
		}
		out.Confidence = confidenceDTO{
			MatchRatio: top.MatchRatio, Separation: separation,
			Aligned: top.AlignedHashes, TotalHashes: top.QueryHashes,
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type songDTO struct {
	ID           uint32  `json:"id"`
	Title        string  `json:"title"`
	Artist       string  `json:"artist"`
	YouTubeID    string  `json:"youtubeId"`
	Duration     float64 `json:"duration"`
	Fingerprints int64   `json:"fingerprints,omitempty"`
}

func toSongDTO(song models.Song) songDTO {
	return songDTO{ID: song.ID, Title: song.Title, Artist: song.Artist, YouTubeID: song.YouTubeID, Duration: song.Duration}
}

func (s *Server) requireStore(w http.ResponseWriter) bool {
	if s.store != nil {
		return true
	}
	writeError(w, http.StatusServiceUnavailable, "The recognition index is not ready.")
	return false
}

func (s *Server) handleListSongs(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	limit, err := positiveQueryInt(r, "limit", 50, 200)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	offset, err := positiveQueryInt(r, "offset", 0, 1_000_000)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	songs, err := s.store.ListSongs(r.Context(), limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't read the song index.")
		return
	}
	out := make([]songDTO, 0, len(songs))
	for _, song := range songs {
		out = append(out, toSongDTO(song))
	}
	writeJSON(w, http.StatusOK, map[string]any{"songs": out, "limit": limit, "offset": offset})
}

func (s *Server) handleGetSong(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	id, ok := pathSongID(w, r)
	if !ok {
		return
	}
	song, err := s.store.GetSong(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That song is not in the index.")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't read that song.")
		return
	}
	out := toSongDTO(song)
	out.Fingerprints, _ = s.store.CountFingerprints(r.Context(), id)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteSong(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	id, ok := pathSongID(w, r)
	if !ok {
		return
	}
	err := s.store.DeleteSong(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That song is not in the index.")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't remove that song.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func pathSongID(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	n, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil || n == 0 {
		writeError(w, http.StatusBadRequest, "The song ID must be a positive integer.")
		return 0, false
	}
	return uint32(n), true
}

func positiveQueryInt(r *http.Request, name string, fallback, max int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > max {
		return 0, fmt.Errorf("%s must be between 0 and %d", name, max)
	}
	return n, nil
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
