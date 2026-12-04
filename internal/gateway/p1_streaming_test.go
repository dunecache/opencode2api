package gateway

import (
	"net/http"
	"strings"
	"testing"

	"opencode2api/internal/config"
)

// TestP1StreamingMatrix exercises every client protocol against both upstream
// protocol styles while streaming. Same-protocol pairs are relayed, mixed pairs
// are transcoded, and each target must end with its own terminal marker.
func TestP1StreamingMatrix(t *testing.T) {
	styles := []struct {
		name  string
		style config.ProviderAPIStyle
	}{
		{"chat upstream", config.ProviderAPIStyleOpenAI},
		{"anthropic upstream", config.ProviderAPIStyleAnthropic},
	}
	clients := []struct {
		name     string
		path     string
		body     map[string]any
		contains []string
	}{
		{
			name:     "chat client",
			path:     "/v1/chat/completions",
			body:     map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}},
			contains: []string{`"content":"ok"`, "[DONE]"},
		},
		{
			name:     "responses client",
			path:     "/v1/responses",
			body:     map[string]any{"input": "hi"},
			contains: []string{`"delta":"ok"`, "response.completed"},
		},
		{
			name:     "anthropic client",
			path:     "/v1/messages",
			body:     map[string]any{"max_tokens": 16, "messages": []any{map[string]any{"role": "user", "content": "hi"}}},
			contains: []string{`"text":"ok"`, "message_stop"},
		},
	}

	for _, style := range styles {
		for _, client := range clients {
			t.Run(style.name+"/"+client.name, func(t *testing.T) {
				h := newHarness(t, harnessConfig{
					providerStyle:  style.style,
					providerModels: []string{"reasoner"},
				})
				body := map[string]any{"model": "mock/reasoner", "stream": true}
				for key, value := range client.body {
					body[key] = value
				}
				resp := h.post(client.path, body)
				h.requireStatus(resp, http.StatusOK)
				if contentType := resp.Header.Get("Content-Type"); !strings.Contains(contentType, "text/event-stream") {
					t.Fatalf("Content-Type = %q, want an event stream", contentType)
				}
				text := string(resp.Body)
				for _, want := range client.contains {
					if !strings.Contains(text, want) {
						t.Fatalf("stream missing %q; body:\n%s", want, text)
					}
				}
				if strings.Contains(text, `"content":""`) && !strings.Contains(text, `"content":"ok"`) {
					t.Fatalf("stream carried no text delta; body:\n%s", text)
				}
			})
		}
	}
}

// TestP1StreamingToolCallConversion checks that a streamed chat tool call
// becomes an Anthropic tool_use block or a Responses function_call item, and is
// relayed unchanged to a chat client.
func TestP1StreamingToolCallConversion(t *testing.T) {
	t.Run("chat upstream to anthropic client", func(t *testing.T) {
		h := newHarness(t, harnessConfig{
			providerStyle:  config.ProviderAPIStyleOpenAI,
			providerModels: []string{"reasoner"},
		})
		h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			writeSSE(w, chatToolSSE("read", `{"path":"/tmp/x"}`))
		})
		resp := h.postAnthropic(map[string]any{
			"model": "mock/reasoner", "stream": true, "max_tokens": 16,
			"messages": []any{map[string]any{"role": "user", "content": "read /tmp/x"}},
			"tools": []any{map[string]any{
				"name": "read", "description": "read",
				"input_schema": map[string]any{"type": "object"},
			}},
		})
		h.requireStatus(resp, http.StatusOK)
		text := string(resp.Body)
		for _, want := range []string{"tool_use", `"name":"read"`, "input_json_delta", "/tmp/x", "message_stop"} {
			if !strings.Contains(text, want) {
				t.Fatalf("anthropic stream missing %q; body:\n%s", want, text)
			}
		}
	})

	t.Run("chat upstream to responses client", func(t *testing.T) {
		h := newHarness(t, harnessConfig{
			providerStyle:  config.ProviderAPIStyleOpenAI,
			providerModels: []string{"reasoner"},
		})
		h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			writeSSE(w, chatToolSSE("read", `{"path":"/tmp/x"}`))
		})
		resp := h.postResponses(map[string]any{
			"model": "mock/reasoner", "stream": true, "input": "read /tmp/x",
			"tools": []any{map[string]any{
				"type": "function", "name": "read", "description": "read",
				"parameters": map[string]any{"type": "object"},
			}},
		})
		h.requireStatus(resp, http.StatusOK)
		text := string(resp.Body)
		for _, want := range []string{"function_call", `"name":"read"`, "response.function_call_arguments.delta", "/tmp/x", "response.completed"} {
			if !strings.Contains(text, want) {
				t.Fatalf("responses stream missing %q; body:\n%s", want, text)
			}
		}
	})

	t.Run("chat upstream to chat client is relayed", func(t *testing.T) {
		h := newHarness(t, harnessConfig{
			providerStyle:  config.ProviderAPIStyleOpenAI,
			providerModels: []string{"reasoner"},
		})
		h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			writeSSE(w, chatToolSSE("read", `{"path":"/tmp/x"}`))
		})
		resp := h.postChat(map[string]any{
			"model": "mock/reasoner", "stream": true,
			"messages": []any{map[string]any{"role": "user", "content": "read /tmp/x"}},
		})
		h.requireStatus(resp, http.StatusOK)
		text := string(resp.Body)
		for _, want := range []string{`"tool_calls"`, `"name":"read"`, "/tmp/x", "[DONE]"} {
			if !strings.Contains(text, want) {
				t.Fatalf("chat stream missing %q; body:\n%s", want, text)
			}
		}
	})
}

// TestP1StreamingUpstreamFailure checks that a stream cut off before its
// terminal event surfaces an in-band error instead of a silent truncation.
func TestP1StreamingUpstreamFailure(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerStyle:  config.ProviderAPIStyleOpenAI,
		providerModels: []string{"reasoner"},
	})
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeSSE(w, "data: {\"id\":\"chatcmpl-mock\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"partial\"},\"finish_reason\":null}]}\n\n")
	})

	resp := h.postAnthropic(map[string]any{
		"model": "mock/reasoner", "stream": true, "max_tokens": 16,
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	h.requireStatus(resp, http.StatusOK)
	text := string(resp.Body)
	if !strings.Contains(text, `"type":"error"`) || !strings.Contains(text, "upstream") {
		t.Fatalf("truncated stream did not report an error; body:\n%s", text)
	}
}
