package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"time"
)

type ctxKey int

const requestIDKey ctxKey = iota

// withCORS answers preflights and marks responses for the browser.
//
// The engine can be published to the internet through a tunnel while running on
// a personal machine, so this allows *exact* origins only. A wildcard would let
// any page anyone visits drive the engine, including the download endpoint that
// spawns a process and writes to local disk.
//
// Two details that are easy to miss and produce failures that look like the
// engine being down:
//
//   - `Vary: Origin` must always be set, even when the origin is refused, or a
//     shared cache can serve one origin's allow header to another.
//   - A browser reports a CORS rejection to JavaScript as a generic network
//     error with no detail. "Works in curl, fails in the app" is nearly always
//     this, which is why refusals are logged.
func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")

		// Same-origin and non-browser callers send no Origin at all. curl, the
		// container healthcheck and cloudflared all land here.
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Add("Vary", "Origin")

		if !s.cfg.Server.AllowsOrigin(origin) {
			s.log.Warn("cors: origin refused",
				"origin", origin,
				"path", r.URL.Path,
				"allowed", s.cfg.Server.AllowedOrigins,
			)
			// Fall through without the allow header. The browser blocks it; the
			// request itself is answered normally so a non-browser client with a
			// stray Origin header is not broken.
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		h.Set("Access-Control-Max-Age", "86400")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// withRequestID attaches an id to every request and echoes it back, so a report
// of "it failed at about four o'clock" can be tied to a specific log line.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = newRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	})
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// An id is for correlation, not security; a fixed fallback beats failing
		// the request.
		return "norand"
	}
	return hex.EncodeToString(b[:])
}

// RequestID returns the id attached to a request, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// statusRecorder captures the status code, which http.ResponseWriter otherwise
// does not expose after the fact.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Health checks run every 30 seconds forever. Logging them buries
		// everything else.
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		level := slogLevelFor(rec.status)
		s.log.Log(r.Context(), level, "request",
			"id", RequestID(r.Context()),
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"bytes", rec.bytes,
			"duration", time.Since(start).Round(time.Millisecond).String(),
		)
	})
}

func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic serving request",
					"id", RequestID(r.Context()),
					"path", r.URL.Path,
					"panic", v,
				)
				// The panic value can carry anything, including internals. The
				// client gets a generic sentence and the id to quote.
				writeError(w, http.StatusInternalServerError,
					"Something went wrong in the engine. Try again.")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
