package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"opencode2api/internal/config"
	"opencode2api/internal/gateway"
	"opencode2api/internal/telemetry"
)

const (
	adminTestUser     = "admin"
	adminTestPassword = "test-password"
	// adminTestPasswordHash is an argon2id hash of adminTestPassword produced
	// by config.HashPassword. Every login re-derives the key, so the harness
	// reuses one fixture instead of paying a 64 MiB derivation per test.
	adminTestPasswordHash = "$argon2id$v=19$m=65536,t=3,p=2$jJ/OPC6OQXF42k7EWbJChA$xWl8mp36fHwG3sFELGAzJ+a0JwZreOgIdF0+EVx5KAA"
	// deadProxyEntry keeps every upstream call, including the gateway's proxy
	// health checks, inside the process: connecting to a closed local port
	// fails at once, while the default "direct" route would otherwise probe
	// the public OpenCode origin over the real network.
	deadProxyEntry = "http://127.0.0.1:1"
)

// adminHarness runs the real management server against a RuntimeController
// whose background loops are already canceled, so no request leaves the
// process and no external upstream is contacted.
type adminHarness struct {
	t       *testing.T
	server  *httptest.Server
	client  *http.Client
	manager *gateway.RuntimeController
	csrf    string
}

type adminResponse struct {
	Status int
	Header http.Header
	Body   []byte
	JSON   map[string]any
}

func newAdminHarness(t *testing.T) *adminHarness {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	cfg := config.Config{
		Listen:     "127.0.0.1:0",
		ServerKeys: []string{"sk-test-local"},
		Anonymous:  false,
		Prefer:     config.TierGo,
		Proxies:    []string{deadProxyEntry},
		GoKeys:     []string{"sk-go-test"},
		Upstream: config.UpstreamConfig{
			Zen:       "http://127.0.0.1:1/zen",
			Go:        "http://127.0.0.1:1/go",
			Anonymous: "http://127.0.0.1:1/inference",
		},
		Retry: config.RetryConfig{MaxAttempts: 1, TimeoutSeconds: 5},
		Models: config.ModelsConfig{
			RefreshSeconds: 300,
			Protocols:      map[string]string{},
			ActiveProbes:   false,
		},
		Performance: config.PerformanceConfig{
			MaxIdleConns: 8, MaxIdleConnsPerHost: 8, IdleConnTimeoutSeconds: 30,
			ConnectTimeoutSeconds: 5, FailureCooldownSeconds: 15,
		},
		Logging: config.LoggingConfig{Level: "error", RingSize: 100},
		WebUI: config.WebUIConfig{
				Enabled: true, Listen: "127.0.0.1:0",
				Username: adminTestUser, PasswordHash: adminTestPasswordHash, SessionTTLMinutes: 60,
			},
		Providers: []config.ProviderConfig{{
			ID:          "local",
			Kind:        config.ProviderKindOpenAICompatible,
			BaseURL:     "http://127.0.0.1:1/v1",
			APIStyle:    config.ProviderAPIStyleOpenAI,
			Keys:        []string{"sk-local-provider-key"},
			Models:      []string{"local-model"},
			ModelPrefix: "local",
		}},
	}
	normalized, err := config.Normalize(configPath, cfg)
	if err != nil {
		t.Fatalf("normalize config: %v", err)
	}

	root, cancel := context.WithCancel(context.Background())
	cancel()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	monitor := telemetry.Monitor()
	hub := telemetry.LogHub(100)
	manager, err := gateway.RuntimeManager(root, configPath, normalized, logger, monitor, hub, config.SecretRedactor(), new(slog.LevelVar))
	if err != nil {
		t.Fatalf("runtime manager: %v", err)
	}
	server := httptest.NewServer(New(manager, monitor, hub, logger).Handler())
	t.Cleanup(func() {
		server.Close()
		manager.Shutdown()
	})
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	return &adminHarness{t: t, server: server, client: &http.Client{Jar: jar}, manager: manager}
}

func (h *adminHarness) do(method, path string, body any, headers map[string]string) adminResponse {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			h.t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, h.server.URL+path, reader)
	if err != nil {
		h.t.Fatalf("build request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := adminResponse{Status: resp.StatusCode, Header: resp.Header.Clone(), Body: raw}
	if json.Unmarshal(raw, &out.JSON) != nil {
		out.JSON = nil
	}
	return out
}

func (h *adminHarness) login() {
	h.t.Helper()
	resp := h.do(http.MethodPost, "/api/auth/login", map[string]any{
		"username": adminTestUser, "password": adminTestPassword,
	}, nil)
	h.requireStatus(resp, http.StatusOK)
	csrf, _ := resp.JSON["csrf_token"].(string)
	if csrf == "" {
		h.t.Fatalf("login response carried no CSRF token: %s", resp.Body)
	}
	h.csrf = csrf
}

func (h *adminHarness) requireStatus(resp adminResponse, want int) {
	h.t.Helper()
	if resp.Status != want {
		h.t.Fatalf("status = %d, want %d; body: %s", resp.Status, want, resp.Body)
	}
}

func adminStringAt(value map[string]any, path ...string) string {
	var current any = value
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = object[key]
	}
	text, _ := current.(string)
	return text
}

// TestP1AdminAuthBoundary covers the session boundary, the config view's
// secret redaction, the CSRF/origin guards and the static-file security
// headers. The read-only checks share one harness and one login because every
// login re-derives the argon2id hash and every harness builds a full runtime.
func TestP1AdminAuthBoundary(t *testing.T) {
	h := newAdminHarness(t)

	t.Run("unauthenticated request is rejected", func(t *testing.T) {
		unauthenticated := h.do(http.MethodGet, "/api/config", nil, nil)
		h.requireStatus(unauthenticated, http.StatusUnauthorized)
		if code := adminStringAt(unauthenticated.JSON, "error", "code"); code != "authentication_required" {
			t.Fatalf("unauthenticated code = %q; body: %s", code, unauthenticated.Body)
		}
	})

	t.Run("wrong password is rejected", func(t *testing.T) {
		wrong := h.do(http.MethodPost, "/api/auth/login", map[string]any{
			"username": adminTestUser, "password": "wrong",
		}, nil)
		h.requireStatus(wrong, http.StatusUnauthorized)
		if code := adminStringAt(wrong.JSON, "error", "code"); code != "invalid_credentials" {
			t.Fatalf("wrong-password code = %q; body: %s", code, wrong.Body)
		}
	})

	h.login()

	t.Run("session is authenticated and redacts secrets", func(t *testing.T) {
		session := h.do(http.MethodGet, "/api/auth/session", nil, nil)
		h.requireStatus(session, http.StatusOK)
		if authenticated, _ := session.JSON["authenticated"].(bool); !authenticated {
			t.Fatalf("session not authenticated: %s", session.Body)
		}

		cfg := h.do(http.MethodGet, "/api/config", nil, nil)
		h.requireStatus(cfg, http.StatusOK)
		if strings.Contains(string(cfg.Body), "sk-test-local") {
			t.Fatalf("config view leaked a server key: %s", cfg.Body)
		}
		if strings.Contains(string(cfg.Body), adminTestPassword) {
			t.Fatalf("config view leaked the password: %s", cfg.Body)
		}
	})

	t.Run("mutating request needs a matching CSRF token and origin", func(t *testing.T) {
		noCSRF := h.do(http.MethodPut, "/api/config", map[string]any{}, nil)
		h.requireStatus(noCSRF, http.StatusForbidden)
		if code := adminStringAt(noCSRF.JSON, "error", "code"); code != "csrf_failed" {
			t.Fatalf("no-CSRF code = %q; body: %s", code, noCSRF.Body)
		}

		badOrigin := h.do(http.MethodPut, "/api/config", map[string]any{}, map[string]string{
			"X-CSRF-Token": h.csrf,
			"Origin":       "https://evil.example",
		})
		h.requireStatus(badOrigin, http.StatusForbidden)
		if code := adminStringAt(badOrigin.JSON, "error", "code"); code != "origin_failed" {
			t.Fatalf("bad-origin code = %q; body: %s", code, badOrigin.Body)
		}
	})

	t.Run("unknown API path and static file carry their own guards", func(t *testing.T) {
		unknown := h.do(http.MethodGet, "/api/does-not-exist", nil, nil)
		h.requireStatus(unknown, http.StatusNotFound)
		if code := adminStringAt(unknown.JSON, "error", "code"); code != "not_found" {
			t.Fatalf("unknown API code = %q; body: %s", code, unknown.Body)
		}

		index := h.do(http.MethodGet, "/", nil, nil)
		h.requireStatus(index, http.StatusOK)
		if csp := index.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
			t.Fatalf("missing CSP header: %q", csp)
		}
		if index.Header.Get("X-Frame-Options") != "DENY" {
			t.Fatalf("missing X-Frame-Options: %q", index.Header.Get("X-Frame-Options"))
		}
	})
}

func TestP1AdminProvidersRoundTrip(t *testing.T) {
	h := newAdminHarness(t)
	h.login()

	before := h.do(http.MethodGet, "/api/providers", nil, nil)
	h.requireStatus(before, http.StatusOK)
	if strings.Contains(string(before.Body), "sk-local-provider-key") {
		t.Fatalf("provider listing leaked a key: %s", before.Body)
	}
	providers, _ := before.JSON["providers"].([]any)
	if len(providers) == 0 {
		t.Fatalf("provider listing was empty: %s", before.Body)
	}

	update := map[string]any{"providers": []any{
		map[string]any{
			"id": "local", "kind": "openai-compatible",
			"base_url": "http://127.0.0.1:1/v1", "api_style": "openai",
			"keys":         []any{map[string]any{"value": "sk-updated-provider-key"}},
			"models":       []any{"local-model", "second-model"},
			"model_prefix": "local",
		},
	}}
	put := h.do(http.MethodPut, "/api/providers", update, map[string]string{"X-CSRF-Token": h.csrf})
	h.requireStatus(put, http.StatusOK)
	if strings.Contains(string(put.Body), "sk-updated-provider-key") {
		t.Fatalf("provider update leaked the new key: %s", put.Body)
	}

	after := h.do(http.MethodGet, "/api/providers", nil, nil)
	h.requireStatus(after, http.StatusOK)
	if strings.Contains(string(after.Body), "sk-updated-provider-key") {
		t.Fatalf("provider listing leaked the stored key: %s", after.Body)
	}
	if !strings.Contains(string(after.Body), "second-model") {
		t.Fatalf("provider update was not persisted: %s", after.Body)
	}
}
