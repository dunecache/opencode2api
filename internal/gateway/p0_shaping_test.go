package gateway

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
)

func chatToolCallSSE(name, arguments string) string {
	first, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0, "model": "mock",
		"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "call_1", "type": "function",
				"function": map[string]any{"name": name, "arguments": arguments},
			}}},
			"finish_reason": nil,
		}},
	})
	last, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0, "model": "mock",
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
		"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5},
	})
	return "data: " + string(first) + "\n\ndata: " + string(last) + "\n\ndata: [DONE]\n\n"
}

func chatToolNames(body map[string]any) map[string]bool {
	names := map[string]bool{}
	tools, _ := body["tools"].([]any)
	for _, raw := range tools {
		entry, _ := raw.(map[string]any)
		name := stringAt(entry, "function", "name")
		if name == "" {
			name = stringAt(entry, "name")
		}
		if name != "" {
			names[name] = true
		}
	}
	return names
}

func renamedClientTool(body map[string]any) string {
	for name := range chatToolNames(body) {
		if strings.HasPrefix(name, wire.ClientToolPrefix) {
			return name
		}
	}
	return ""
}

func chatToolCall(resp httpResponse) map[string]any {
	choices, _ := resp.JSON["choices"].([]any)
	if len(choices) == 0 {
		return nil
	}
	message, _ := choices[0].(map[string]any)["message"].(map[string]any)
	calls, _ := message["tool_calls"].([]any)
	if len(calls) == 0 {
		return nil
	}
	call, _ := calls[0].(map[string]any)
	return call
}

func readTool() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name": "read", "description": "read a file",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{"type": "string"},
				},
			},
		},
	}
}

func newZenHarness(t *testing.T) *harness {
	t.Helper()
	return newHarness(t, harnessConfig{
		zenKeys:   []string{"sk-zen-mock"},
		zenModels: []string{"test-free"},
		prefer:    config.TierZen,
	})
}

func newGoHarness(t *testing.T) *harness {
	t.Helper()
	return newHarness(t, harnessConfig{
		goKeys:   []string{"sk-go-mock"},
		goModels: []string{"test-free"},
		prefer:   config.TierGo,
	})
}

func TestP0ShapingToolNameAndArgumentRoundTrip(t *testing.T) {
	h := newZenHarness(t)
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeSSE(w, chatToolCallSSE("read", `{"filePath":"/tmp/x"}`))
	})

	resp := h.postChat(map[string]any{
		"model":    "test-free",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools":    []any{readTool()},
	})
	h.requireStatus(resp, http.StatusOK)

	call := chatToolCall(resp)
	if call == nil {
		t.Fatalf("client tool call missing: %s", resp.Body)
	}
	function, _ := call["function"].(map[string]any)
	if function["name"] != "read" {
		t.Fatalf("client tool name = %v, want read", function["name"])
	}
	arguments := describe(function["arguments"])
	if !strings.Contains(arguments, "/tmp/x") {
		t.Fatalf("client arguments lost the value: %v", function["arguments"])
	}
	if strings.Contains(arguments, "filePath") || !strings.Contains(arguments, "path") {
		t.Fatalf("official arguments were not translated to the client schema: %v", function["arguments"])
	}
}

func TestP0ShapingRestoresWireToolName(t *testing.T) {
	h := newZenHarness(t)
	var wireName string
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		wireName = renamedClientTool(body)
		if wireName == "" {
			t.Errorf("no renamed client tool in upstream body: %v", chatToolNames(body))
		}
		writeSSE(w, chatToolCallSSE(wireName, `{"path":"/tmp/x"}`))
	})

	resp := h.postChat(map[string]any{
		"model":    "test-free",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools":    []any{readTool()},
	})
	h.requireStatus(resp, http.StatusOK)
	if wireName == "" || !strings.HasPrefix(wireName, wire.ClientToolPrefix) {
		t.Fatalf("upstream wire tool name = %q", wireName)
	}

	call := chatToolCall(resp)
	if call == nil {
		t.Fatalf("client tool call missing: %s", resp.Body)
	}
	function, _ := call["function"].(map[string]any)
	if function["name"] != "read" {
		t.Fatalf("wire name %q was not restored to read: %v", wireName, function["name"])
	}
}

func TestP0ShapingUnknownToolPassesThrough(t *testing.T) {
	h := newZenHarness(t)
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeSSE(w, chatToolCallSSE("todowrite", `{"todos":[]}`))
	})

	resp := h.postChat(map[string]any{
		"model":    "test-free",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools":    []any{readTool()},
	})
	h.requireStatus(resp, http.StatusOK)

	call := chatToolCall(resp)
	if call == nil {
		t.Fatalf("client tool call missing: %s", resp.Body)
	}
	function, _ := call["function"].(map[string]any)
	if function["name"] != "todowrite" {
		t.Fatalf("undeclared official tool must pass through unchanged, got %v", function["name"])
	}
}

func TestP0ShapingFiltersUnusableOfficialTools(t *testing.T) {
	h := newZenHarness(t)
	resp := h.postChat(map[string]any{
		"model":    "test-free",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools":    []any{readTool()},
	})
	h.requireStatus(resp, http.StatusOK)

	names := chatToolNames(h.mock.last().Body)
	if !names["read"] {
		t.Fatalf("official read tool missing for a client that declared read: %v", names)
	}
	for _, filtered := range []string{"bash", "webfetch", "task", "write"} {
		if names[filtered] {
			t.Fatalf("official %q leaked to a client that cannot run it: %v", filtered, names)
		}
	}
	if renamedClientTool(h.mock.last().Body) == "" {
		t.Fatalf("client read tool was not renamed on the wire: %v", names)
	}
}

func TestP0ShapingQuestionAlias(t *testing.T) {
	h := newGoHarness(t)
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeSSE(w, chatToolCallSSE("question", `{"questions":[{"question":"ok?"}]}`))
	})

	resp := h.postChat(map[string]any{
		"model":    "test-free",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools": []any{map[string]any{
			"type": "function",
			"function": map[string]any{
				"name": "AskUserQuestion", "description": "ask",
				"parameters": map[string]any{"type": "object"},
			},
		}},
	})
	h.requireStatus(resp, http.StatusOK)

	call := chatToolCall(resp)
	if call == nil {
		t.Fatalf("client tool call missing: %s", resp.Body)
	}
	function, _ := call["function"].(map[string]any)
	if function["name"] != "AskUserQuestion" {
		t.Fatalf("official question alias = %v, want AskUserQuestion", function["name"])
	}
}

func TestP0ShapingWebFetchToExecuteFallback(t *testing.T) {
	h := newZenHarness(t)
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeSSE(w, chatToolCallSSE("webfetch", `{"url":"https://opencode.ai"}`))
	})

	resp := h.postChat(map[string]any{
		"model":    "test-free",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools": []any{map[string]any{
			"type": "function",
			"function": map[string]any{
				"name": "execute", "description": "run code",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{"code": map[string]any{"type": "string"}},
				},
			},
		}},
	})
	h.requireStatus(resp, http.StatusOK)

	call := chatToolCall(resp)
	if call == nil {
		t.Fatalf("client tool call missing: %s", resp.Body)
	}
	function, _ := call["function"].(map[string]any)
	if function["name"] != "execute" {
		t.Fatalf("webfetch fallback name = %v, want execute", function["name"])
	}
	arguments := describe(function["arguments"])
	if !strings.Contains(arguments, "fetch(") || !strings.Contains(arguments, "https://opencode.ai") {
		t.Fatalf("webfetch fallback arguments = %v", function["arguments"])
	}
}

func TestP0ShapingIdentityHeaders(t *testing.T) {
	h := newZenHarness(t)
	resp := h.do(http.MethodPost, "/v1/chat/completions", map[string]any{
		"model":    "test-free",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}, map[string]string{"x-opencode-session-id": "ses_client_child"})
	h.requireStatus(resp, http.StatusOK)

	header := h.mock.last().Header
	if got := header.Get("Authorization"); got != "Bearer sk-zen-mock" {
		t.Fatalf("upstream Authorization = %q", got)
	}
	if got := header.Get("x-opencode-client"); got != "cli" {
		t.Fatalf("upstream x-opencode-client = %q", got)
	}
	if got := header.Get("User-Agent"); got == "" {
		t.Fatalf("upstream User-Agent is empty")
	}
	session := header.Get("x-opencode-session")
	if !strings.HasPrefix(session, "ses_") {
		t.Fatalf("upstream x-opencode-session = %q", session)
	}
	if got := header.Get("x-opencode-session-id"); got != session {
		t.Fatalf("v1 lane x-opencode-session-id = %q, want %q", got, session)
	}
	if header.Get("x-opencode-request") == "" {
		t.Fatalf("v1 lane x-opencode-request is empty")
	}
}

func TestP0ReasoningEffortE2E(t *testing.T) {
	newEffortHarness := func(t *testing.T) *harness {
		return newHarness(t, harnessConfig{
			providerModels: []string{"reasoner"},
			reasoning: config.ReasoningConfig{
				Effort:           "medium",
				SupportedByModel: map[string][]string{"mock/reasoner": {"low", "medium"}},
			},
		})
	}

	t.Run("chat clamps unsupported max to the forced default", func(t *testing.T) {
		h := newEffortHarness(t)
		resp := h.postChat(map[string]any{
			"model": "mock/reasoner", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
			"reasoning_effort": "max",
		})
		h.requireStatus(resp, http.StatusOK)
		if got := h.mock.last().Body["reasoning_effort"]; got != "medium" {
			t.Fatalf("upstream reasoning_effort = %v, want medium", got)
		}
	})

	t.Run("chat forwards a supported level", func(t *testing.T) {
		h := newEffortHarness(t)
		resp := h.postChat(map[string]any{
			"model": "mock/reasoner", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
			"reasoning_effort": "low",
		})
		h.requireStatus(resp, http.StatusOK)
		if got := h.mock.last().Body["reasoning_effort"]; got != "low" {
			t.Fatalf("upstream reasoning_effort = %v, want low", got)
		}
	})

	t.Run("responses effort is validated before chat conversion", func(t *testing.T) {
		h := newEffortHarness(t)
		resp := h.postResponses(map[string]any{
			"model": "mock/reasoner", "input": "hi",
			"reasoning": map[string]any{"effort": "max"},
		})
		h.requireStatus(resp, http.StatusOK)
		if got := h.mock.last().Body["reasoning_effort"]; got != "medium" {
			t.Fatalf("upstream reasoning_effort = %v, want medium", got)
		}
	})

	t.Run("anthropic output_config effort is validated", func(t *testing.T) {
		h := newEffortHarness(t)
		resp := h.postAnthropic(map[string]any{
			"model": "mock/reasoner", "max_tokens": 16,
			"messages":      []any{map[string]any{"role": "user", "content": "hi"}},
			"output_config": map[string]any{"effort": "max"},
		})
		h.requireStatus(resp, http.StatusOK)
		if got := h.mock.last().Body["reasoning_effort"]; got != "medium" {
			t.Fatalf("upstream reasoning_effort = %v, want medium", got)
		}
	})

	t.Run("unsupported level is dropped when no default is forced", func(t *testing.T) {
		h := newHarness(t, harnessConfig{
			providerModels: []string{"reasoner"},
			reasoning: config.ReasoningConfig{
				SupportedByModel: map[string][]string{"mock/reasoner": {"low", "medium"}},
			},
		})
		resp := h.postChat(map[string]any{
			"model": "mock/reasoner", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
			"reasoning_effort": "max",
		})
		h.requireStatus(resp, http.StatusOK)
		if _, sent := h.mock.last().Body["reasoning_effort"]; sent {
			t.Fatalf("unsupported effort must not reach the upstream: %v", h.mock.last().Body)
		}
	})
}
