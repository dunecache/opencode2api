package gateway

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
)

func installSystemOneModel(h *harness, model string) {
	h.t.Helper()
	h.gateway.catalog.ReplaceWithCapabilities(
		nil,
		[]string{model},
		map[config.Tier]map[string]wire.Protocol{config.TierGo: {model: wire.SystemOne}},
		nil,
		nil,
	)
}

func TestP2RotationAliasServedByGoModel(t *testing.T) {
	h := newHarness(t, harnessConfig{
		goKeys:   []string{"sk-go-mock"},
		goModels: []string{"glm-5.3"},
		prefer:   config.TierGo,
	})

	resp := h.postChat(map[string]any{
		"model":    "sota",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusOK)

	if got := resp.Header.Get("X-Resolved-Model"); got != "glm-5.3" {
		t.Fatalf("X-Resolved-Model = %q, want glm-5.3", got)
	}
	if got := stringAt(resp.JSON, "model"); got != "sota" {
		t.Fatalf("reply model = %q, want the alias sota", got)
	}
	last := h.mock.last()
	if got := stringAt(last.Body, "model"); got != "glm-5.3" {
		t.Fatalf("upstream model = %q, want glm-5.3", got)
	}

	models := h.models()
	if _, ok := models["sota"]; !ok {
		t.Fatalf("/v1/models does not advertise the rotation alias: %v", models)
	}
	if models["sota"]["owned_by"] != "opencode-go-rotation" {
		t.Fatalf("alias owned_by = %v", models["sota"]["owned_by"])
	}
}

func TestP2RotationQuotaFailoverToNextModel(t *testing.T) {
	h := newHarness(t, harnessConfig{
		goKeys:   []string{"sk-go-1", "sk-go-2"},
		goModels: []string{"deepseek-v4.1-flash", "glm-5.3"},
		prefer:   config.TierGo,
	})
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		if stringAt(body, "model") == "deepseek-v4.1-flash" {
			w.Header().Set("Retry-After", "0")
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error": map[string]any{"type": "rate_limit", "message": "slow down"},
			})
			return
		}
		writeJSON(w, http.StatusOK, chatJSON("ok"))
	})

	resp := h.postChat(map[string]any{
		"model":    "sota",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusOK)
	if got := resp.Header.Get("X-Resolved-Model"); got != "glm-5.3" {
		t.Fatalf("X-Resolved-Model = %q, want the failover model glm-5.3", got)
	}
	reqs := h.mock.requests()
	if len(reqs) != 2 {
		t.Fatalf("upstream attempts = %d, want 2", len(reqs))
	}
	if got := stringAt(reqs[0].Body, "model"); got != "deepseek-v4.1-flash" {
		t.Fatalf("first attempt model = %q", got)
	}
	if got := stringAt(reqs[1].Body, "model"); got != "glm-5.3" {
		t.Fatalf("second attempt model = %q", got)
	}
}

func TestP2RotationExhaustedReturns503(t *testing.T) {
	h := newHarness(t, harnessConfig{
		goKeys:   []string{"sk-go-1", "sk-go-2", "sk-go-3"},
		goModels: []string{"glm-5.3"},
		prefer:   config.TierGo,
	})
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": map[string]any{"type": "server_error", "message": "boom"},
		})
	})

	resp := h.postChat(map[string]any{
		"model":    "sota",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusServiceUnavailable)
	if !strings.Contains(string(resp.Body), "rotation_unavailable") {
		t.Fatalf("body does not name the rotation failure: %s", resp.Body)
	}
	if got := len(h.mock.requests()); got != 3 {
		t.Fatalf("upstream attempts = %d, want 3", got)
	}
}

func TestP2SystemOneValidation(t *testing.T) {
	h := newZenHarness(t)

	resp := h.post("/v1/systemone", map[string]any{})
	h.requireStatus(resp, http.StatusBadRequest)
	if !strings.Contains(string(resp.Body), "model") {
		t.Fatalf("missing-model error does not mention model: %s", resp.Body)
	}

	resp = h.post("/v1/systemone", map[string]any{"model": "does-not-exist"})
	h.requireStatus(resp, http.StatusNotFound)
	if !strings.Contains(string(resp.Body), "model_not_found") {
		t.Fatalf("unknown-model error = %s", resp.Body)
	}

	resp = h.post("/v1/systemone", map[string]any{"model": "test-free"})
	h.requireStatus(resp, http.StatusBadRequest)
	if !strings.Contains(string(resp.Body), "does not use the systemone protocol") {
		t.Fatalf("wrong-protocol error = %s", resp.Body)
	}

	resp = h.post("/v1/systemone", "not-an-object")
	h.requireStatus(resp, http.StatusBadRequest)
	if !strings.Contains(string(resp.Body), "JSON object") {
		t.Fatalf("non-object error = %s", resp.Body)
	}
}

// TestP2SystemOneForwardedVerbatim covers the native System One endpoint and
// the chat-completions route to the same model. Both halves use the identical
// gateway and mock handler, so they share one harness.
func TestP2SystemOneForwardedVerbatim(t *testing.T) {
	h := newHarness(t, harnessConfig{
		goKeys: []string{"sk-go-mock"},
		prefer: config.TierGo,
	})
	installSystemOneModel(h, "sysone-free")
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, map[string]any{
			"answer": map[string]any{"arithmetic": true},
		})
	})

	t.Run("systemone endpoint relays state and questions verbatim", func(t *testing.T) {
		questions := map[string]any{
			"arithmetic": map[string]any{"type": "noul", "instructions": "Is 1 + 1 equal to 2?"},
		}
		resp := h.post("/v1/systemone", map[string]any{
			"model":     "sysone-free",
			"state":     "1 + 1 = 2",
			"questions": questions,
		})
		h.requireStatus(resp, http.StatusOK)
		answer, _ := resp.JSON["answer"].(map[string]any)
		if answer["arithmetic"] != true {
			t.Fatalf("typed answer was not relayed unchanged: %s", resp.Body)
		}

		last := h.mock.last()
		if last.Path != "/go/v1/systemone" {
			t.Fatalf("upstream path = %q, want /go/v1/systemone", last.Path)
		}
		if got := stringAt(last.Body, "model"); got != "sysone-free" {
			t.Fatalf("upstream model = %q", got)
		}
		if last.Body["state"] != "1 + 1 = 2" {
			t.Fatalf("upstream state was not relayed verbatim: %v", last.Body["state"])
		}
		if _, ok := last.Body["questions"].(map[string]any); !ok {
			t.Fatalf("upstream questions were not relayed: %v", last.Body["questions"])
		}
	})

	t.Run("chat endpoint explains the System One requirement and relays the payload", func(t *testing.T) {
		resp := h.postChat(map[string]any{
			"model":    "sysone-free",
			"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		})
		h.requireStatus(resp, http.StatusBadRequest)
		if !strings.Contains(string(resp.Body), "System One") {
			t.Fatalf("chat endpoint did not explain the System One requirement: %s", resp.Body)
		}

		resp = h.postChat(map[string]any{
			"model":     "sysone-free",
			"state":     "1 + 1 = 2",
			"questions": map[string]any{"arithmetic": map[string]any{"type": "noul"}},
		})
		h.requireStatus(resp, http.StatusOK)
		answer, _ := resp.JSON["answer"].(map[string]any)
		if answer["arithmetic"] != true {
			t.Fatalf("System One answer via chat endpoint = %s", resp.Body)
		}
	})
}

func TestP2QuotaError(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"429 always quota", http.StatusTooManyRequests, "", true},
		{"server error", http.StatusInternalServerError, "boom", false},
		{"insufficient quota", http.StatusBadRequest, `{"error":{"type":"insufficient_quota"}}`, true},
		{"rate limit marker", http.StatusBadRequest, "rate_limit exceeded", true},
		{"chinese quota marker", http.StatusForbidden, "额度不足", true},
		{"plain bad request", http.StatusBadRequest, "invalid request", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := quotaError(test.status, test.body); got != test.want {
				t.Fatalf("quotaError(%d, %q) = %v, want %v", test.status, test.body, got, test.want)
			}
		})
	}
}

func TestP2NetworkAbuseBlock(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"abusive traffic", http.StatusForbidden, "detected abusive traffic from this IP", true},
		{"abuse traffic", http.StatusForbidden, "Forbidden, OpenCode Free Model Gateway Detect Abuse Traffic", true},
		{"network wording", http.StatusForbidden, "free models aren't available from your current network", true},
		{"shape gate", http.StatusForbidden, "free tier can only be used from within OpenCode", false},
		{"wrong status", http.StatusBadRequest, "abusive traffic", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isNetworkAbuseBlock(test.status, []byte(test.body)); got != test.want {
				t.Fatalf("isNetworkAbuseBlock(%d, %q) = %v, want %v", test.status, test.body, got, test.want)
			}
		})
	}
}

func TestP2DeterministicClientResponse(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"invalid request", http.StatusBadRequest, `{"error":{"type":"invalid_request_error"}}`, true},
		{"context length", http.StatusUnprocessableEntity, "maximum context length exceeded", true},
		{"unauthorized", http.StatusUnauthorized, "invalid_request_error", false},
		{"plain 400", http.StatusBadRequest, "nope", false},
		{"server error", http.StatusInternalServerError, "invalid_request_error", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isDeterministicClientResponse(test.status, []byte(test.body)); got != test.want {
				t.Fatalf("isDeterministicClientResponse(%d, %q) = %v, want %v", test.status, test.body, got, test.want)
			}
		})
	}
}

func TestP2ParseRetryAfter(t *testing.T) {
	if got := parseRetryAfter("5"); got != 5*time.Second {
		t.Fatalf("parseRetryAfter(5) = %v", got)
	}
	if got := parseRetryAfter("0"); got != 0 {
		t.Fatalf("parseRetryAfter(0) = %v", got)
	}
	if got := parseRetryAfter(""); got != 0 {
		t.Fatalf("parseRetryAfter(empty) = %v", got)
	}
	future := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(future); got <= 0 || got > 31*time.Second {
		t.Fatalf("parseRetryAfter(future) = %v", got)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(past); got != 0 {
		t.Fatalf("parseRetryAfter(past) = %v", got)
	}
}

func TestP2TitleDetectionAndSynthesis(t *testing.T) {
	title := map[string]any{
		"messages": []any{map[string]any{
			"role":    "user",
			"content": "generate a title for this conversation\nHow do I sort a slice in Go?",
		}},
	}
	if !isTitleGenerationRequest(title) {
		t.Fatal("v1 title prompt was not detected")
	}
	if got := synthesizeTitle(title); got != "How do I sort a slice" {
		t.Fatalf("synthesizeTitle() = %q", got)
	}

	v2 := map[string]any{
		"messages": []any{
			map[string]any{"role": "system", "content": "You generate a descriptive title for this conversation"},
			map[string]any{"role": "user", "content": "Explain goroutines and channels in depth please"},
		},
	}
	if !isTitleGenerationRequest(v2) {
		t.Fatal("v2 title prompt was not detected")
	}
	if got := synthesizeTitle(v2); got != "Explain goroutines and channels in depth" {
		t.Fatalf("synthesizeTitle(v2) = %q", got)
	}

	if isTitleGenerationRequest(map[string]any{
		"tools":    []any{map[string]any{"type": "function"}},
		"messages": []any{map[string]any{"role": "user", "content": titlePromptV1}},
	}) {
		t.Fatal("agent traffic with tools was misdetected as a title request")
	}
	if got := synthesizeTitle(map[string]any{"messages": []any{map[string]any{"role": "user", "content": "   "}}}); got != defaultTitle {
		t.Fatalf("empty title = %q, want %q", got, defaultTitle)
	}
}

func TestP2AttemptDeadlineAndFreeTierTTL(t *testing.T) {
	if got := attemptDeadline(config.Config{}); got != 0 {
		t.Fatalf("attemptDeadline(zero) = %v, want 0", got)
	}
	cfg := config.Config{
		Retry:       config.RetryConfig{TimeoutSeconds: 30},
		Performance: config.PerformanceConfig{AttemptTimeoutSeconds: 5},
	}
	if got := attemptDeadline(cfg); got <= 0 || got > 30*time.Second {
		t.Fatalf("attemptDeadline() = %v", got)
	}
	if got := (*Gateway)(nil).freeTierBlockTTL(); got != freeTierBlockTTL {
		t.Fatalf("nil gateway freeTierBlockTTL() = %v", got)
	}
	g := &Gateway{freeTierBlock: time.Minute}
	if got := g.freeTierBlockTTL(); got != time.Minute {
		t.Fatalf("configured freeTierBlockTTL() = %v", got)
	}
}
