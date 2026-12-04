package gateway

import (
	"net/http"
	"strings"
	"sync"
	"testing"
)

// TestP1ProviderRetriesNextKeyOnServerError verifies a retryable upstream
// failure rotates to the next provider key and the retried attempt succeeds.
func TestP1ProviderRetriesNextKeyOnServerError(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner"},
		providerKeys:   []string{"key-a", "key-b"},
	})

	var mu sync.Mutex
	var auths []string
	h.mock.setHandler(func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		attempt := len(auths)
		mu.Unlock()
		if attempt == 1 {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": map[string]any{"message": "boom"}})
			return
		}
		writeJSON(w, http.StatusOK, chatJSON("ok"))
	})

	resp := h.postChat(map[string]any{
		"model":    "mock/reasoner",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusOK)

	mu.Lock()
	defer mu.Unlock()
	if len(auths) != 2 {
		t.Fatalf("upstream attempts = %d, want 2", len(auths))
	}
	if auths[0] == auths[1] {
		t.Fatalf("retry reused key %q instead of rotating", auths[0])
	}
}

// TestP1ProviderDoesNotRetryClientError verifies a deterministic 4xx is handed
// straight back without spending the other keys.
func TestP1ProviderDoesNotRetryClientError(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner"},
		providerKeys:   []string{"key-a", "key-b"},
	})
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "bad request"}})
	})

	resp := h.postChat(map[string]any{
		"model":    "mock/reasoner",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusBadRequest)
	if got := stringAt(resp.JSON, "error", "message"); got != "bad request" {
		t.Fatalf("error message = %q; body: %s", got, resp.Body)
	}
	if got := stringAt(resp.JSON, "error", "type"); got != "upstream_error" {
		t.Fatalf("error type = %q; body: %s", got, resp.Body)
	}
	if attempts := len(h.mock.requests()); attempts != 1 {
		t.Fatalf("upstream attempts = %d, want 1 for a non-retryable 400", attempts)
	}
}

// TestP1ProviderForwards429AndRetryAfter verifies rate limits keep their status
// and Retry-After so a client can back off instead of retrying immediately.
func TestP1ProviderForwards429AndRetryAfter(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner"},
		providerKeys:   []string{"key-a"},
	})
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		w.Header().Set("Retry-After", "7")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]any{"message": "slow down"}})
	})

	resp := h.postChat(map[string]any{
		"model":    "mock/reasoner",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusTooManyRequests)
	if got := resp.Header.Get("Retry-After"); got != "7" {
		t.Fatalf("Retry-After = %q, want 7", got)
	}
	if got := stringAt(resp.JSON, "error", "message"); got != "slow down" {
		t.Fatalf("error message = %q; body: %s", got, resp.Body)
	}
}

// TestP1ProviderExhaustsKeysOnServerError verifies every configured key is
// tried before a persistent 5xx is relayed to the client.
func TestP1ProviderExhaustsKeysOnServerError(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner"},
		providerKeys:   []string{"key-a", "key-b"},
	})
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]any{"message": "down"}})
	})

	resp := h.postChat(map[string]any{
		"model":    "mock/reasoner",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusServiceUnavailable)
	if attempts := len(h.mock.requests()); attempts != 2 {
		t.Fatalf("upstream attempts = %d, want one per configured key (2)", attempts)
	}
}

// TestP1UpstreamErrorRedactsProviderKey verifies an upstream error that echoes
// the credential is scrubbed before it reaches the client.
func TestP1UpstreamErrorRedactsProviderKey(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner"},
		providerKeys:   []string{"sk-mock-upstream"},
	})
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]any{"message": "invalid key sk-mock-upstream"},
		})
	})

	resp := h.postChat(map[string]any{
		"model":    "mock/reasoner",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusBadRequest)
	text := string(resp.Body)
	if strings.Contains(text, "sk-mock-upstream") {
		t.Fatalf("upstream error leaked the provider key: %s", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("upstream error was not redacted: %s", text)
	}
}
