package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"opencode2api/internal/config"
)

func TestP2DecodeClientEnvironment(t *testing.T) {
	environment, err := decodeClientEnvironment(map[string]any{
		"working_directory": "/repo",
		"workspace_root":    "/repo",
		"platform":          "linux",
		"is_git_repo":       true,
	})
	if err != nil {
		t.Fatalf("decodeClientEnvironment() error = %v", err)
	}
	if environment.WorkingDirectory != "/repo" || environment.Platform != "linux" {
		t.Fatalf("decoded environment = %+v", environment)
	}
	if environment.IsGitRepo == nil || !*environment.IsGitRepo {
		t.Fatalf("is_git_repo not decoded: %+v", environment.IsGitRepo)
	}

	invalid := []struct {
		name  string
		value any
		want  string
	}{
		{"not an object", "nope", "must be an object"},
		{"wrong string type", map[string]any{"platform": 1}, "must be a string"},
		{"wrong bool type", map[string]any{"is_git_repo": "yes"}, "must be a boolean"},
		{"unknown field", map[string]any{"unknown": "x"}, "unsupported field"},
		{"angle bracket", map[string]any{"platform": "<script>"}, "angle brackets"},
		{"control character", map[string]any{"platform": "a\nb"}, "control characters"},
		{"too long", map[string]any{"platform": strings.Repeat("a", maxClientEnvironmentValueLength+1)}, "4096"},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			_, err := decodeClientEnvironment(test.value)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want it to mention %q", err, test.want)
			}
		})
	}
}

func TestP2CopyPromptEnvironmentDeepCopiesGitFlag(t *testing.T) {
	flag := true
	original := &config.PromptEnvironmentConfig{
		WorkingDirectory: "/repo",
		IsGitRepo:        &flag,
	}
	copied := copyPromptEnvironment(original)
	if copied.WorkingDirectory != original.WorkingDirectory || copied.IsGitRepo == original.IsGitRepo {
		t.Fatalf("copyPromptEnvironment() did not deep-copy: %+v", copied)
	}
	*copied.IsGitRepo = false
	if !*original.IsGitRepo {
		t.Fatal("mutating the copy changed the original git flag")
	}
	if got := copyPromptEnvironment(nil); got.WorkingDirectory != "" {
		t.Fatalf("copyPromptEnvironment(nil) = %+v", got)
	}
}

func TestP2TimeoutStatus(t *testing.T) {
	status, _, code := timeoutStatus(&phasedError{err: context.DeadlineExceeded, phase: "write"}, true)
	if status != http.StatusRequestEntityTooLarge || code != "payload_too_large" {
		t.Fatalf("write-phase status = %d/%s", status, code)
	}
	status, _, code = timeoutStatus(&phasedError{err: errors.New("header failed"), phase: "header"}, true)
	if status != http.StatusGatewayTimeout || code != "upstream_timeout" {
		t.Fatalf("header-phase status = %d/%s", status, code)
	}
	status, _, _ = timeoutStatus(&phasedError{err: errors.New("write failed"), phase: "write"}, false)
	if status != http.StatusGatewayTimeout {
		t.Fatalf("dead-budget write status = %d, want 504", status)
	}
	status, _, _ = timeoutStatus(nil, true)
	if status != http.StatusGatewayTimeout {
		t.Fatalf("nil error status = %d, want 504", status)
	}
}

func TestP2HealthReadiness(t *testing.T) {
	h := newZenHarness(t)
	resp := h.get("/healthz")
	h.requireStatus(resp, http.StatusOK)
	if ready, _ := resp.JSON["ready"].(bool); !ready {
		t.Fatalf("ready healthz = %s", resp.Body)
	}
	if status := stringAt(resp.JSON, "status"); status != "ok" {
		t.Fatalf("health status = %q, body: %s", status, resp.Body)
	}

	empty := newHarness(t, harnessConfig{})
	resp = empty.get("/healthz")
	empty.requireStatus(resp, http.StatusServiceUnavailable)
	if status := stringAt(resp.JSON, "status"); status != "starting" {
		t.Fatalf("empty catalog health status = %q, body: %s", status, resp.Body)
	}
	if ready, _ := resp.JSON["ready"].(bool); ready {
		t.Fatalf("empty catalog reported ready: %s", resp.Body)
	}
}
