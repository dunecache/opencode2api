package gateway

import (
	"context"
	"net/http"
	"testing"

	"opencode2api/internal/config"
	"opencode2api/internal/identity"
	wire "opencode2api/internal/protocol"
)

func TestProviderEndpoint(t *testing.T) {
	tests := []struct {
		name     string
		baseURL  string
		style    config.ProviderAPIStyle
		protocol wire.Protocol
		want     string
	}{
		{
			name:     "openai base without version",
			baseURL:  "https://api.openai.com",
			style:    config.ProviderAPIStyleOpenAI,
			protocol: wire.Chat,
			want:     "https://api.openai.com/v1/chat/completions",
		},
		{
			name:     "openai base with version",
			baseURL:  "https://api.openai.com/v1",
			style:    config.ProviderAPIStyleOpenAI,
			protocol: wire.Chat,
			want:     "https://api.openai.com/v1/chat/completions",
		},
		{
			name:     "openai base with trailing slash",
			baseURL:  "https://example.test/openai/v1/",
			style:    config.ProviderAPIStyleOpenAI,
			protocol: wire.Responses,
			want:     "https://example.test/openai/v1/responses",
		},
		{
			name:     "openai preserves query and userinfo",
			baseURL:  "https://user:pass@example.test/v1?api-version=2024",
			style:    config.ProviderAPIStyleOpenAI,
			protocol: wire.Chat,
			want:     "https://user:pass@example.test/v1/chat/completions?api-version=2024",
		},
		{
			name:     "anthropic base without version",
			baseURL:  "https://api.anthropic.com",
			style:    config.ProviderAPIStyleAnthropic,
			protocol: wire.Anthropic,
			want:     "https://api.anthropic.com/v1/messages",
		},
		{
			name:     "anthropic base with version",
			baseURL:  "https://api.anthropic.com/v1",
			style:    config.ProviderAPIStyleAnthropic,
			protocol: wire.Anthropic,
			want:     "https://api.anthropic.com/v1/messages",
		},
		{
			name:     "anthropic ignores non-messages protocol path",
			baseURL:  "https://api.anthropic.com/v1/",
			style:    config.ProviderAPIStyleAnthropic,
			protocol: wire.Chat,
			want:     "https://api.anthropic.com/v1/messages",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := providerEndpoint(test.baseURL, test.style, test.protocol)
			if err != nil {
				t.Fatalf("providerEndpoint: %v", err)
			}
			if got != test.want {
				t.Fatalf("providerEndpoint = %q, want %q", got, test.want)
			}
		})
	}
}

func TestProviderEndpointRejectsInvalidURL(t *testing.T) {
	for _, base := range []string{"", "not-a-url", "ftp://example.test"} {
		if _, err := providerEndpoint(base, config.ProviderAPIStyleOpenAI, wire.Chat); err == nil {
			t.Fatalf("providerEndpoint(%q) succeeded, want error", base)
		}
	}
}

func TestApplyProviderAuth(t *testing.T) {
	t.Run("openai key becomes bearer", func(t *testing.T) {
		header := http.Header{}
		applyProviderAuth(header, config.ProviderAPIStyleOpenAI, "sk-test")
		if got := header.Get("Authorization"); got != "Bearer sk-test" {
			t.Fatalf("Authorization = %q", got)
		}
	})
	t.Run("custom authorization wins", func(t *testing.T) {
		header := http.Header{}
		header.Set("Authorization", "Bearer custom")
		applyProviderAuth(header, config.ProviderAPIStyleOpenAI, "sk-test")
		if got := header.Get("Authorization"); got != "Bearer custom" {
			t.Fatalf("Authorization = %q", got)
		}
	})
	t.Run("anthropic key becomes x-api-key", func(t *testing.T) {
		header := http.Header{}
		applyProviderAuth(header, config.ProviderAPIStyleAnthropic, "sk-ant")
		if got := header.Get("x-api-key"); got != "sk-ant" {
			t.Fatalf("x-api-key = %q", got)
		}
		if got := header.Get("anthropic-version"); got != "2023-06-01" {
			t.Fatalf("anthropic-version = %q", got)
		}
		if got := header.Get("Authorization"); got != "" {
			t.Fatalf("Authorization = %q, want empty", got)
		}
	})
	t.Run("anthropic custom headers win", func(t *testing.T) {
		header := http.Header{}
		header.Set("x-api-key", "custom")
		header.Set("anthropic-version", "2024-01-01")
		applyProviderAuth(header, config.ProviderAPIStyleAnthropic, "sk-ant")
		if got := header.Get("x-api-key"); got != "custom" {
			t.Fatalf("x-api-key = %q", got)
		}
		if got := header.Get("anthropic-version"); got != "2024-01-01" {
			t.Fatalf("anthropic-version = %q", got)
		}
	})
}

func TestProviderRequestHeaders(t *testing.T) {
	item := config.ProviderConfig{
		BaseURL:  "https://api.example.test/v1",
		APIStyle: config.ProviderAPIStyleOpenAI,
		Headers:  map[string]string{"X-Custom": "custom-value"},
	}
	ids := identity.RequestIDs{Request: "req-1", Session: "session-1"}
	req, err := providerRequest(context.Background(), item, wire.Chat, []byte(`{"model":"m"}`), ids, "sk-test")
	if err != nil {
		t.Fatalf("providerRequest: %v", err)
	}
	if got := req.URL.String(); got != "https://api.example.test/v1/chat/completions" {
		t.Fatalf("URL = %q", got)
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer sk-test" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := req.Header.Get("X-Custom"); got != "custom-value" {
		t.Fatalf("X-Custom = %q", got)
	}
	if got := req.Header.Get("x-request-id"); got != "req-1" {
		t.Fatalf("x-request-id = %q", got)
	}

	// A configured Authorization header wins over the provider key on the way
	// out, which is the only part of providerRequest this case adds over
	// applyProviderAuth's own table.
	custom := item
	custom.Headers = map[string]string{"Authorization": "Bearer custom"}
	req, err = providerRequest(context.Background(), custom, wire.Chat, []byte(`{}`), identity.RequestIDs{}, "sk-test")
	if err != nil {
		t.Fatalf("providerRequest with custom authorization: %v", err)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer custom" {
		t.Fatalf("Authorization = %q, want the configured header", got)
	}
}

func TestProviderKeyStart(t *testing.T) {
	if got := providerKeyStart("session", 0); got != 0 {
		t.Fatalf("providerKeyStart with no keys = %d", got)
	}
	if got := providerKeyStart("session", 1); got != 0 {
		t.Fatalf("providerKeyStart with one key = %d", got)
	}
	first := providerKeyStart("session-a", 4)
	if first < 0 || first >= 4 {
		t.Fatalf("providerKeyStart out of range: %d", first)
	}
	if again := providerKeyStart("session-a", 4); again != first {
		t.Fatalf("providerKeyStart is not deterministic: %d != %d", again, first)
	}
}
