package gateway

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
	"opencode2api/internal/provider"
)

func TestProviderModelsEndpoint(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		path    string
		want    string
	}{
		{name: "base without version", baseURL: "https://api.example.test", path: "/models", want: "https://api.example.test/v1/models"},
		{name: "base with version", baseURL: "https://api.example.test/v1", path: "/models", want: "https://api.example.test/v1/models"},
		{name: "base with version and path", baseURL: "https://api.example.test/api/v1/", path: "models", want: "https://api.example.test/api/v1/models"},
		{name: "path already versioned", baseURL: "https://api.example.test", path: "/v1/models", want: "https://api.example.test/v1/models"},
		{name: "path already versioned with base version", baseURL: "https://api.example.test/v1", path: "/v1/models", want: "https://api.example.test/v1/models"},
		{name: "absolute path", baseURL: "https://api.example.test", path: "https://other.example.test/models", want: "https://other.example.test/models"},
		{name: "preserves query", baseURL: "https://api.example.test/v1?api-version=1", path: "/models", want: "https://api.example.test/v1/models?api-version=1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := providerModelsEndpoint(test.baseURL, test.path)
			if err != nil {
				t.Fatalf("providerModelsEndpoint() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("providerModelsEndpoint() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestFetchProviderModelsUsesProviderAuthAndHeaders(t *testing.T) {
	var gotPath, gotAuth, gotHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotHeader = r.Header.Get("X-Test")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": "alpha"}, {"id": "beta"}},
		})
	}))
	defer server.Close()

	item := config.ProviderConfig{
		ID:        "custom",
		Kind:      config.ProviderKindOpenAICompatible,
		BaseURL:   server.URL,
		APIStyle:  config.ProviderAPIStyleOpenAI,
		Headers:   map[string]string{"X-Test": "value"},
		Discovery: &config.ProviderDiscoveryConfig{Mode: "openai", Path: "/models"},
	}
	ids, status, err := fetchProviderModels(context.Background(), server.Client(), item, "sk-test")
	if err != nil {
		t.Fatalf("fetchProviderModels() error = %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("fetchProviderModels() status = %d, want %d", status, http.StatusOK)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("request path = %q, want /v1/models", gotPath)
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("Authorization = %q, want Bearer sk-test", gotAuth)
	}
	if gotHeader != "value" {
		t.Fatalf("X-Test = %q, want value", gotHeader)
	}
	if len(ids) != 2 || ids[0] != "alpha" || ids[1] != "beta" {
		t.Fatalf("fetchProviderModels() ids = %v, want [alpha beta]", ids)
	}
}

func TestProviderModelSetAppliesPrefixAndDiscovery(t *testing.T) {
	cfg := config.Config{Providers: []config.ProviderConfig{{
		ID:          "custom",
		Kind:        config.ProviderKindOpenAICompatible,
		BaseURL:     "https://api.example.test",
		APIStyle:    config.ProviderAPIStyleOpenAI,
		ModelPrefix: "custom/",
		Models:      []string{"static"},
		Discovery:   &config.ProviderDiscoveryConfig{Mode: "openai"},
	}}}
	gateway := &Gateway{
		providers:          provider.New(cfg),
		providerDiscovered: map[string][]string{"custom": {"discovered"}},
	}
	set := gateway.providerModelSet()
	for _, id := range []string{"custom/static", "custom/discovered"} {
		item, ok := set[id]
		if !ok {
			t.Fatalf("providerModelSet() missing %q: %v", id, set)
		}
		if item.ProviderID != "custom" || item.Protocol != wire.Chat {
			t.Fatalf("providerModelSet()[%q] = %+v", id, item)
		}
	}
	if _, ok := set["static"]; ok {
		t.Fatalf("providerModelSet() exposed unprefixed model: %v", set)
	}
}

func TestProviderUpstreamModel(t *testing.T) {
	item := config.ProviderConfig{ModelPrefix: "custom/"}
	if got := providerUpstreamModel(item, "custom/gpt-4o"); got != "gpt-4o" {
		t.Fatalf("providerUpstreamModel() = %q, want gpt-4o", got)
	}
	if got := providerUpstreamModel(item, "other/gpt-4o"); got != "other/gpt-4o" {
		t.Fatalf("providerUpstreamModel() = %q, want other/gpt-4o", got)
	}
	if got := providerUpstreamModel(config.ProviderConfig{}, "gpt-4o"); got != "gpt-4o" {
		t.Fatalf("providerUpstreamModel() = %q, want gpt-4o", got)
	}
}

func TestRefreshProviderModelsKeepsLastKnownOnFailure(t *testing.T) {
	var failing atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": "alpha"}},
		})
	}))
	defer server.Close()

	cfg := config.Config{
		Retry: config.RetryConfig{MaxAttempts: 1},
		Providers: []config.ProviderConfig{{
			ID:        "custom",
			Kind:      config.ProviderKindOpenAICompatible,
			BaseURL:   server.URL,
			APIStyle:  config.ProviderAPIStyleOpenAI,
			Discovery: &config.ProviderDiscoveryConfig{Mode: "openai"},
		}},
	}
	proxy := &proxyTransport{name: "direct", client: server.Client()}
	proxy.healthy.Store(true)
	gateway := &Gateway{
		cfg:                cfg,
		providers:          provider.New(cfg),
		transports:         &proxyTransports{items: []*proxyTransport{proxy}},
		logger:             slog.Default(),
		providerDiscovered: map[string][]string{},
	}

	gateway.refreshProviderModels(context.Background())
	if got := gateway.providerDiscovered["custom"]; len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("discovered = %v, want [alpha]", got)
	}
	if _, ok := gateway.providerModelSet()["alpha"]; !ok {
		t.Fatalf("providerModelSet() missing discovered model: %v", gateway.providerModelSet())
	}

	failing.Store(true)
	gateway.refreshProviderModels(context.Background())
	if got := gateway.providerDiscovered["custom"]; len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("discovered after failure = %v, want [alpha]", got)
	}
}
