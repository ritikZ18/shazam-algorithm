package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// testKey is 32 hex characters, the shape `openssl rand -hex 16` produces.
const testKey = "b7f3c1a95e2d48069af1c3be7d205e84"

func authServer(t *testing.T) http.Handler {
	t.Helper()
	return testServer(t, func(c *config.Config) { c.Server.AccessKey = testKey })
}

func TestAuthDisabledByDefault(t *testing.T) {
	h := testServer(t, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 — a local engine with no key set must not "+
			"demand one", rec.Code)
	}
}

func TestAuthAcceptsTheKey(t *testing.T) {
	h := authServer(t)
	for _, header := range []string{
		"Bearer " + testKey,
		"bearer " + testKey, // RFC 7235: the scheme is case-insensitive
		"BEARER " + testKey,
		"Bearer   " + testKey + "  ", // stray whitespace from a copy-paste
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/songs/999999", nil)
		req.Header.Set("Authorization", header)
		h.ServeHTTP(rec, req)

		if rec.Code == http.StatusUnauthorized {
			t.Errorf("Authorization %q was rejected", header)
		}
	}
}

func TestAuthRefusesEverythingElse(t *testing.T) {
	cases := []struct {
		name   string
		header string
	}{
		{"no header at all", ""},
		{"wrong key", "Bearer 0000000000000000000000000000000000"},
		{"empty bearer", "Bearer "},
		{"scheme only", "Bearer"},
		{"wrong scheme", "Basic " + testKey},
		{"raw key, no scheme", testKey},
		// One character short, and one character long. Both must fail, and the
		// hashed comparison is what makes them fail identically.
		{"truncated key", "Bearer " + testKey[:len(testKey)-1]},
		{"extended key", "Bearer " + testKey + "x"},
	}

	h := authServer(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodDelete, "/api/v1/songs/999999", nil)
			if c.header != "" {
				req.Header.Set("Authorization", c.header)
			}
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status %d, want 401", rec.Code)
			}
			if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, "Bearer") {
				t.Errorf("WWW-Authenticate = %q, want a Bearer challenge", got)
			}

			// The body must be JSON the frontend can parse. A plain-text 401
			// surfaces as "something went wrong" instead of the copy that tells
			// the user their key is wrong.
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("401 body is not JSON: %v (%q)", err, rec.Body.String())
			}
			if body["error"] == "" {
				t.Errorf("401 body has no error message: %q", rec.Body.String())
			}
			// And it must not quote back what was presented.
			if strings.Contains(rec.Body.String(), testKey[:8]) {
				t.Errorf("the 401 body echoes key material: %q", rec.Body.String())
			}
		})
	}
}

// Probes have no key and no way to be given one. If auth covered them the
// container healthcheck would fail, Docker would restart the engine forever, and
// it would look like a crash loop rather than a rejected probe.
func TestAuthLeavesProbesOpen(t *testing.T) {
	h := authServer(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if rec.Code == http.StatusUnauthorized {
			t.Errorf("%s returned 401 — the container healthcheck cannot carry a key", path)
		}
	}
}

// Recognition and catalogue reads form the public portfolio demo. Only
// destructive administration is keyed.
func TestRecognitionSurfaceIsPublic(t *testing.T) {
	h := authServer(t)
	for _, path := range []string{
		"/api/v1/stats",
		"/api/v1/songs",
		"/api/v1/songs/1",
		"/api/v1/identify",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if rec.Code == http.StatusUnauthorized {
			t.Errorf("%s returned 401 — public demo routes must not require a key", path)
		}
	}
}

func TestDeleteRequiresAdministrativeKey(t *testing.T) {
	h := authServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/songs/1", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", rec.Code)
	}
}

// The ordering bug this guards against is invisible until a real browser is
// involved: browsers send no Authorization header on a preflight, so an auth
// check in front of CORS rejects every OPTIONS request. The frontend then reports
// a generic network error with no clue that a key is even involved.
func TestPreflightSurvivesAuth(t *testing.T) {
	h := authServer(t)
	rec := httptest.NewRecorder()

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/songs/1", nil)
	req.Header.Set("Origin", deployedOrigin)
	req.Header.Set("Access-Control-Request-Method", "DELETE")
	req.Header.Set("Access-Control-Request-Headers", "authorization")
	h.ServeHTTP(rec, req)

	if rec.Code == http.StatusUnauthorized {
		t.Fatal("the preflight was rejected for having no credentials, which no " +
			"browser will ever send on an OPTIONS request")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != deployedOrigin {
		t.Errorf("Allow-Origin = %q, want %q", got, deployedOrigin)
	}
	// Without Authorization advertised here the browser blocks the real request
	// before sending it, and the key never gets a chance to be wrong.
	if got := rec.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(
		strings.ToLower(got), "authorization") {
		t.Errorf("Allow-Headers = %q, must include Authorization", got)
	}
}

// A rejected request must still be a CORS-legal response, or the browser hides
// the 401 behind a generic network error and the user is told to check their
// connection when the real problem is their key.
func TestRejectionIsStillCORSVisible(t *testing.T) {
	h := authServer(t)
	rec := httptest.NewRecorder()

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/songs/1", nil)
	req.Header.Set("Origin", deployedOrigin)
	req.Header.Set("Authorization", "Bearer wrong-key-entirely-but-long-enough")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != deployedOrigin {
		t.Fatalf("Allow-Origin = %q on a 401 — the browser will not let the page "+
			"read this response, so the user sees a network error instead of "+
			"'wrong key'", got)
	}
}

func TestAccessKeyLengthIsEnforced(t *testing.T) {
	cases := []struct {
		name string
		key  string
		ok   bool
	}{
		{"empty disables auth", "", true},
		{"obviously guessable", "letmein", false},
		{"one short", strings.Repeat("a", config.MinAccessKeyLength-1), false},
		{"exactly the minimum", strings.Repeat("a", config.MinAccessKeyLength), true},
		{"openssl rand -hex 16", testKey, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Server.AccessKey = c.key

			err := cfg.Server.Validate()
			if c.ok && err != nil {
				t.Fatalf("rejected a usable key: %v", err)
			}
			if !c.ok {
				if err == nil {
					t.Fatal("accepted a key too short to survive being scanned")
				}
				// The error has to say how to fix it. This one gets read by
				// someone with a tunnel already open.
				if !strings.Contains(err.Error(), "openssl rand") {
					t.Errorf("error does not say how to generate a key: %v", err)
				}
			}
		})
	}
}

func TestAuthEnabledReflectsTheKey(t *testing.T) {
	cfg := config.Default()
	if cfg.Server.AuthEnabled() {
		t.Error("auth reports enabled with no key set")
	}
	cfg.Server.AccessKey = testKey
	if !cfg.Server.AuthEnabled() {
		t.Error("auth reports disabled with a key set")
	}
}
