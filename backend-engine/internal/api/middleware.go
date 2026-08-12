package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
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

// publicPaths bypass authentication.
//
// Liveness and readiness are for the container runtime and the tunnel, neither of
// which has a key or any way to be given one — the Docker healthcheck would fail,
// the container would be restarted forever, and the diagnosis would be "the
// engine is crash-looping" rather than "the probe is being rejected".
//
// Neither leaks anything: /healthz checks nothing beyond the process being alive,
// and /readyz reports whether ffmpeg resolves. Everything that touches audio, the
// index or the disk sits behind /api and is covered.
var publicPaths = map[string]bool{
	"/healthz": true,
	"/readyz":  true,
}

// withAuth requires a shared access key on every API request.
//
// This is the whole of the engine's authentication. It is not a session system,
// there are no users, and it does not pretend to be Phase 8 — it is the one
// control that stands between a tunnel URL and an endpoint that spawns yt-dlp and
// writes to this machine's disk. CORS does not do that job: it constrains
// browsers, and an attacker with the hostname is not using a browser.
//
// Disabled when no key is configured, which is the default for localhost.
//
// Ordering matters and is not obvious: this runs *inside* withCORS, so a preflight
// is answered and returned before it ever arrives here. Browsers do not put
// Authorization on an OPTIONS request, so an auth check in front of CORS would
// reject every preflight and the frontend would report an unexplained network
// error — the failure mode CORS is already notorious for.
func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.Server.AuthEnabled() || publicPaths[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}

		presented, ok := bearerToken(r.Header.Get("Authorization"))
		if !ok || !secretsMatch(presented, s.cfg.Server.AccessKey) {
			// Log that it happened and nothing about what was presented. A rejected
			// key is very often a correct key for a different engine, or one
			// character off, and either way it does not belong in a log file that
			// gets pasted into a chat window.
			s.log.Warn("auth: request refused",
				"id", RequestID(r.Context()),
				"path", r.URL.Path,
				"had_header", ok,
			)
			w.Header().Set("WWW-Authenticate", `Bearer realm="engine"`)
			writeError(w, http.StatusUnauthorized,
				"This engine needs an access key. Connect again with the right one.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// bearerToken pulls the credential out of an Authorization header. The scheme is
// matched case-insensitively, as RFC 7235 requires.
func bearerToken(header string) (string, bool) {
	const scheme = "bearer "
	if len(header) <= len(scheme) || !strings.EqualFold(header[:len(scheme)], scheme) {
		return "", false
	}
	token := strings.TrimSpace(header[len(scheme):])
	return token, token != ""
}

// secretsMatch compares in constant time.
//
// Hashed first, then compared, for a reason that is easy to skip:
// subtle.ConstantTimeCompare returns early when the lengths differ, so comparing
// the raw strings is constant-time in *content* but not in *length*. Digests are
// always 32 bytes, so the comparison reveals neither.
func secretsMatch(presented, expected string) bool {
	p := sha256.Sum256([]byte(presented))
	e := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(p[:], e[:]) == 1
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
