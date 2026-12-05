package gateway

import (
	"net/http"
	"testing"

	"opencode2api/internal/config"
)

// rejectEffortBelow returns a mock handler that rejects any reasoning_effort
// other than the given level, the way a model that only accepts one level does.
func rejectEffortBelow(accepted string, acceptedList string) func(w http.ResponseWriter, r *http.Request, body map[string]any) {
	return func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		effort, _ := body["reasoning_effort"].(string)
		if effort != "" && effort != accepted {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
				"message": "reasoning_effort '" + effort + "' is not supported for model 'mock/reasoner'. Supported values: " + acceptedList,
				"type":    "upstream_error",
			}})
			return
		}
		writeDefaultUpstreamResponse(w, r, body)
	}
}

func TestEffortDowngradeRetriesWithAcceptedLevel(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner"},
		reasoning:      config.ReasoningConfig{Effort: "high"},
	})
	h.mock.setHandler(rejectEffortBelow("max", "[max]"))

	resp := h.postChat(map[string]any{
		"model": "mock/reasoner", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusOK)
	reqs := h.mock.requests()
	if len(reqs) != 2 {
		t.Fatalf("upstream attempts = %d, want 2", len(reqs))
	}
	if got := reqs[0].Body["reasoning_effort"]; got != "high" {
		t.Fatalf("first attempt effort = %v, want high", got)
	}
	if got := reqs[1].Body["reasoning_effort"]; got != "max" {
		t.Fatalf("retry effort = %v, want max", got)
	}
}

func TestEffortDowngradePicksNearestBelowRejected(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner"},
		reasoning:      config.ReasoningConfig{Effort: "xhigh"},
	})
	h.mock.setHandler(rejectEffortBelow("medium", "[minimal, low, medium]"))

	resp := h.postChat(map[string]any{
		"model": "mock/reasoner", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusOK)
	reqs := h.mock.requests()
	if len(reqs) != 2 {
		t.Fatalf("upstream attempts = %d, want 2", len(reqs))
	}
	if got := reqs[1].Body["reasoning_effort"]; got != "medium" {
		t.Fatalf("retry effort = %v, want medium", got)
	}
}

func TestEffortDowngradeKeepsOriginalErrorWhenRetryRejected(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner"},
		reasoning:      config.ReasoningConfig{Effort: "high"},
	})
	h.mock.setHandler(func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
			"message": "reasoning_effort is not supported. Supported values: [max]",
			"type":    "upstream_error",
		}})
	})

	resp := h.postChat(map[string]any{
		"model": "mock/reasoner", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.Status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.Status)
	}
	if reqs := h.mock.requests(); len(reqs) != 2 {
		t.Fatalf("upstream attempts = %d, want 2", len(reqs))
	}
}

func TestEffortDowngradeIgnoresUnrelatedBadRequest(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner"},
		reasoning:      config.ReasoningConfig{Effort: "high"},
	})
	h.mock.setHandler(func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
			"message": "max_tokens must be positive", "type": "invalid_request_error",
		}})
	})

	resp := h.postChat(map[string]any{
		"model": "mock/reasoner", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.Status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.Status)
	}
	if reqs := h.mock.requests(); len(reqs) != 1 {
		t.Fatalf("upstream attempts = %d, want 1", len(reqs))
	}
}
