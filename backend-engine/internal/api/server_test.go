package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/memory"
)

const deployedOrigin = "https://shazam-algorithm.onrender.com"

func testServer(t *testing.T, mutate func(*config.Config)) http.Handler {
	t.Helper()
	cfg := config.Default()
	if mutate != nil {
		mutate(&cfg)
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return srv.Handler()
}

func TestHealthz(t *testing.T) {
	h := testServer(t, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("status = %q, want ok", body["status"])
	}
}

// TestHealthzIgnoresDependencies pins liveness semantics. A liveness probe that
// fails when a dependency is missing makes the orchestrator restart a process
// that was working, turning a brief outage into a crash loop.
func TestHealthzIgnoresDependencies(t *testing.T) {
	h := testServer(t, func(c *config.Config) {
		c.Audio.FFmpegPath = "definitely-not-installed-9f3a"
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200 even with ffmpeg missing", rec.Code)
	}
}

func TestReadyzReportsMissingFFmpeg(t *testing.T) {
	h := testServer(t, func(c *config.Config) {
		c.Audio.FFmpegPath = "definitely-not-installed-9f3a"
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503 when ffmpeg is missing", rec.Code)
	}
	var body struct {
		Ready  bool              `json:"ready"`
		Checks map[string]string `json:"checks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if body.Ready {
		t.Error("ready = true with ffmpeg missing")
	}
	if !strings.Contains(body.Checks["ffmpeg"], "not found") {
		t.Errorf("ffmpeg check = %q, expected it to name the problem", body.Checks["ffmpeg"])
	}
}

func TestStatsShape(t *testing.T) {
	h := testServer(t, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}

	// The keys must match frontend/src/lib/types.ts EngineStats exactly. A rename
	// on either side surfaces as undefined in the UI rather than as an error.
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	for _, key := range []string{"songs", "fingerprints", "ytdlpVersion", "engineVersion"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("stats is missing %q — the frontend reads this field", key)
		}
	}
	if raw["engineVersion"] == "" {
		t.Error("engineVersion is empty")
	}
}

func TestSongRoutes(t *testing.T) {
	cfg := config.Default()
	st := memory.New()
	t.Cleanup(func() { _ = st.Close() })
	id, err := st.RegisterSong(context.Background(), "Test Track", "Test Artist", "abc123")
	if err != nil {
		t.Fatalf("RegisterSong: %v", err)
	}
	srv, err := New(cfg, WithStore(st))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h := srv.Handler()

	t.Run("list", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/songs", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Songs []songDTO `json:"songs"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Songs) != 1 || body.Songs[0].Title != "Test Track" {
			t.Fatalf("songs = %+v", body.Songs)
		}
	})

	t.Run("detail and delete", func(t *testing.T) {
		path := fmt.Sprintf("/api/v1/songs/%d", id)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status %d: %s", rec.Code, rec.Body.String())
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, path, nil))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE status %d: %s", rec.Code, rec.Body.String())
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET after delete status %d, want 404", rec.Code)
		}
	})
}

// TestCORSAllowsDeployedOrigin is the one that decides whether the hosted
// frontend can talk to a tunnelled engine at all.
func TestCORSAllowsDeployedOrigin(t *testing.T) {
	h := testServer(t, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil)
	req.Header.Set("Origin", deployedOrigin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != deployedOrigin {
		t.Errorf("Allow-Origin = %q, want %q", got, deployedOrigin)
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Origin") {
		t.Error("Vary: Origin is missing — a shared cache could leak one origin's headers to another")
	}
}

func TestCORSPreflight(t *testing.T) {
	h := testServer(t, nil)

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/stats", nil)
	req.Header.Set("Origin", deployedOrigin)
	req.Header.Set("Access-Control-Request-Method", "GET")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Errorf("preflight status %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Authorization") {
		t.Errorf("Allow-Headers = %q, must include Authorization for the access key", got)
	}
}

// TestCORSRefusesUnknownOrigin is the security property. The engine is reachable
// from the internet through a tunnel while running on a personal machine.
func TestCORSRefusesUnknownOrigin(t *testing.T) {
	h := testServer(t, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Allow-Origin = %q for an unlisted origin, want empty", got)
	}
}

// TestCORSAbsentOriginIsUnaffected keeps curl, the container healthcheck and
// cloudflared working — none of them send an Origin header.
func TestCORSAbsentOriginIsUnaffected(t *testing.T) {
	h := testServer(t, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Errorf("status %d for a request with no Origin, want 200", rec.Code)
	}
}

func TestRequestIDEchoed(t *testing.T) {
	h := testServer(t, nil)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil))
	if rec.Header().Get("X-Request-ID") == "" {
		t.Error("no X-Request-ID generated")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil)
	req.Header.Set("X-Request-ID", "caller-supplied")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-ID"); got != "caller-supplied" {
		t.Errorf("X-Request-ID = %q, want the caller's value preserved", got)
	}
}

// TestUnknownPathIsJSON matters because the frontend parses every response as
// JSON; Go's default plain-text 404 would surface as an unhelpful generic error.
func TestUnknownPathIsJSON(t *testing.T) {
	h := testServer(t, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("404 body is not JSON: %v", err)
	}
	if body.Error == "" {
		t.Error("404 carries no message")
	}
}

func TestNewRejectsWildcardOrigin(t *testing.T) {
	cfg := config.Default()
	cfg.Server.AllowedOrigins = []string{"*"}

	if _, err := New(cfg); err == nil {
		t.Fatal("New: want an error for a wildcard origin")
	}
}

// freePort asks the OS for an unused port and releases it.
//
// Config validation rejects port 0 — it is almost always a mistake rather than a
// request for an ephemeral port — so the test has to resolve one itself instead
// of passing 0 through. There is a race between closing and rebinding, but it is
// far smaller than the odds of a hardcoded port already being in use.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserving a port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestServerShutsDownOnContextCancel(t *testing.T) {
	cfg := config.Default()
	cfg.Server.Host = "127.0.0.1"
	cfg.Server.Port = freePort(t)

	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()

	// Let the listener actually bind, or cancelling first would test nothing.
	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run returned %v, want a clean shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return within 5s of cancellation")
	}
}
