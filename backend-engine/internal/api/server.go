// Package api exposes the engine over HTTP and WebSocket.
//
// What is here is the subset that does not depend on storage or matching: health,
// readiness and stats. It exists ahead of the rest of Phase 8 because the engine
// is deployed behind a tunnel, and a container that exits immediately is
// indistinguishable from a tunnel that is misconfigured — the frontend cannot
// tell you which, and neither can cloudflared.
//
// Identify, download and the recognition socket land once Phase 5 and 6 provide
// something to serve.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
)

// StatsSource reports index statistics.
//
// An interface so the server can run before Phase 5 exists: until a store is
// wired in, emptyStats answers honestly with zeros rather than the server
// refusing to start.
type StatsSource interface {
	Stats(ctx context.Context) (Stats, error)
}

// Stats is the payload of /api/v1/stats. Field names match the frontend's
// EngineStats in frontend/src/lib/types.ts.
type Stats struct {
	Songs         int    `json:"songs"`
	Fingerprints  int64  `json:"fingerprints"`
	YtdlpVersion  string `json:"ytdlpVersion"`
	EngineVersion string `json:"engineVersion"`
}

// emptyStats is the placeholder until the store lands.
type emptyStats struct{}

func (emptyStats) Stats(context.Context) (Stats, error) { return Stats{}, nil }

// Server owns the HTTP listener and its lifecycle.
type Server struct {
	cfg   config.Config
	log   *slog.Logger
	stats StatsSource
	store store.Storage
	http  *http.Server
}

// Option configures a Server.
type Option func(*Server)

// WithStats supplies the index statistics source. Phase 5 passes the store.
func WithStats(s StatsSource) Option {
	return func(srv *Server) { srv.stats = s }
}

// WithStore enables the index-backed API routes.
func WithStore(st store.Storage) Option {
	return func(srv *Server) { srv.store = st }
}

// WithLogger replaces the default logger.
func WithLogger(l *slog.Logger) Option {
	return func(srv *Server) { srv.log = l }
}

// New builds a server. It does not listen until Run is called.
func New(cfg config.Config, opts ...Option) (*Server, error) {
	if err := cfg.Server.Validate(); err != nil {
		return nil, err
	}

	s := &Server{
		cfg:   cfg,
		log:   slog.Default(),
		stats: emptyStats{},
	}
	for _, opt := range opts {
		opt(s)
	}

	s.http = &http.Server{
		Addr:              cfg.Server.Addr(),
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.Server.ReadTimeout,
		WriteTimeout:      cfg.Server.WriteTimeout,
		IdleTimeout:       cfg.Server.IdleTimeout,
	}
	return s, nil
}

// Handler builds the route table. Exported so tests can exercise it without
// binding a port.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Liveness and readiness are deliberately outside /api and outside CORS:
	// they are for the container runtime and the tunnel, not for browsers.
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleReady)

	mux.HandleFunc("GET /api/v1/stats", s.handleStats)
	mux.HandleFunc("POST /api/v1/identify", s.handleIdentify)
	mux.HandleFunc("GET /api/v1/songs", s.handleListSongs)
	mux.HandleFunc("GET /api/v1/songs/{id}", s.handleGetSong)
	mux.HandleFunc("DELETE /api/v1/songs/{id}", s.handleDeleteSong)

	// Anything unrouted gets JSON too. A browser calling a mistyped path should
	// not get Go's plain-text 404, which the frontend cannot parse and would
	// report as an unhelpful generic failure.
	mux.HandleFunc("/", s.handleNotFound)

	// Order matters. Recovery outermost so a panic in any later layer still
	// produces a response; request ID before logging so the log line can carry
	// it; CORS next so preflights are answered without paying for anything else;
	// auth innermost, *inside* CORS, because a browser sends no Authorization
	// header on a preflight and checking one there would reject every OPTIONS
	// request — surfacing in the frontend as an unexplained network error.
	var h http.Handler = mux
	h = s.withAuth(h)
	h = s.withCORS(h)
	h = s.withLogging(h)
	h = withRequestID(h)
	h = s.withRecovery(h)
	return h
}

// Run listens until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	errc := make(chan error, 1)

	go func() {
		// Whether auth is on belongs in the first line of the log, not in whatever
		// you can infer from a later 401. "Is this engine open?" is the question
		// you ask at the moment you publish it, and the answer should not require
		// reading the environment back out of a running container.
		s.log.Info("engine listening",
			"addr", s.cfg.Server.Addr(),
			"version", config.Version,
			"origins", s.cfg.Server.AllowedOrigins,
			"auth", s.cfg.Server.AuthEnabled(),
		)
		if !s.cfg.Server.AuthEnabled() {
			s.log.Warn("no access key set — every API endpoint is open to anyone " +
				"who can reach this address. Set SHAZAM_ACCESS_KEY before tunnelling.")
		}
		if err := s.http.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
			return
		}
		errc <- nil
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	// Give in-flight requests a bounded chance to finish. An identify request can
	// legitimately be seconds long, and cutting it off mid-decode turns a restart
	// into a user-visible failure.
	s.log.Info("shutting down", "timeout", s.cfg.Server.ShutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), s.cfg.Server.ShutdownTimeout)
	defer cancel()

	if err := s.http.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("api: graceful shutdown failed: %w", err)
	}
	s.log.Info("stopped")
	return nil
}
