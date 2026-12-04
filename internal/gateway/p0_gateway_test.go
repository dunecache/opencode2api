package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"opencode2api/internal/config"
)

func TestP0AuthAndHealth(t *testing.T) {
	h := newHarness(t, harnessConfig{providerModels: []string{"reasoner"}, zenModels: []string{"big-pickle"}})

	health := h.get("/healthz")
	h.requireStatus(health, http.StatusOK)

	noAuth := func(path, body string) httpResponse {
		req, err := http.NewRequest(http.MethodPost, h.server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		out := httpResponse{Status: resp.StatusCode, Header: resp.Header.Clone(), Body: raw}
		_ = json.Unmarshal(out.Body, &out.JSON)
		return out
	}

	chat := noAuth("/v1/chat/completions", `{"model":"mock/reasoner","messages":[]}`)
	if chat.Status != http.StatusUnauthorized {
		t.Fatalf("chat without key status = %d, want 401", chat.Status)
	}
	if stringAt(chat.JSON, "error", "type") != "authentication_error" {
		t.Fatalf("chat 401 envelope = %v", chat.JSON)
	}

	anthropic := noAuth("/v1/messages", `{"model":"mock/reasoner","max_tokens":8,"messages":[]}`)
	if anthropic.Status != http.StatusUnauthorized {
		t.Fatalf("anthropic without key status = %d, want 401", anthropic.Status)
	}
	if stringAt(anthropic.JSON, "type") != "error" {
		t.Fatalf("anthropic 401 must use the Anthropic envelope: %v", anthropic.JSON)
	}
	if stringAt(anthropic.JSON, "error", "type") != "authentication_error" {
		t.Fatalf("anthropic 401 error type = %v", anthropic.JSON)
	}

	wrong := h.do(http.MethodPost, "/v1/chat/completions",
		map[string]any{"model": "mock/reasoner", "messages": []any{}},
		map[string]string{"Authorization": "Bearer wrong-key"})
	if wrong.Status != http.StatusUnauthorized {
		t.Fatalf("wrong key status = %d, want 401", wrong.Status)
	}
}

func TestP0ModelErrors(t *testing.T) {
	h := newHarness(t, harnessConfig{providerModels: []string{"reasoner"}, zenModels: []string{"big-pickle"}})

	missing := h.postChat(map[string]any{"messages": []any{}})
	if missing.Status != http.StatusBadRequest {
		t.Fatalf("missing model status = %d, want 400; body: %s", missing.Status, missing.Body)
	}
	if !strings.Contains(string(missing.Body), "model is required") {
		t.Fatalf("missing model body = %s", missing.Body)
	}

	unknown := h.postChat(map[string]any{"model": "does-not-exist", "messages": []any{}})
	if unknown.Status != http.StatusNotFound {
		t.Fatalf("unknown model status = %d, want 404; body: %s", unknown.Status, unknown.Body)
	}
	if stringAt(unknown.JSON, "error", "type") != "model_not_found" {
		t.Fatalf("unknown model envelope = %v", unknown.JSON)
	}
}

func TestP0ModelsListingCustomProvider(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerModels: []string{"reasoner", "coder"},
		providerPrefix: "mock",
		reasoning: config.ReasoningConfig{
			Effort:           "medium",
			SupportedByModel: map[string][]string{"mock/reasoner": {"low", "medium"}},
		},
	})
	models := h.models()

	reasoner, ok := models["mock/reasoner"]
	if !ok {
		t.Fatalf("mock/reasoner missing from listing: %v", models)
	}
	if reasoner["owned_by"] != "mock" || reasoner["provider"] != "mock" {
		t.Fatalf("provider ownership = %v", reasoner)
	}
	if reasoner["native_protocol"] != "chat" {
		t.Fatalf("native_protocol = %v", reasoner["native_protocol"])
	}
	if reasoner["reasoning"] != true || reasoner["supports_reasoning"] != true {
		t.Fatalf("reasoning flags = %v", reasoner)
	}
	efforts, _ := reasoner["reasoning_efforts"].([]any)
	if len(efforts) != 2 || efforts[0] != "low" || efforts[1] != "medium" {
		t.Fatalf("reasoning_efforts = %v", reasoner["reasoning_efforts"])
	}
	if reasoner["default_reasoning_effort"] != "medium" {
		t.Fatalf("default_reasoning_effort = %v", reasoner["default_reasoning_effort"])
	}
	compat, _ := reasoner["compat"].(map[string]any)
	if compat["supportsReasoningEffort"] != true {
		t.Fatalf("compat = %v", reasoner["compat"])
	}
	endpoints, _ := reasoner["supported_endpoints"].([]any)
	if len(endpoints) != 3 {
		t.Fatalf("supported_endpoints = %v", reasoner["supported_endpoints"])
	}

	coder, ok := models["mock/coder"]
	if !ok {
		t.Fatalf("mock/coder missing from listing")
	}
	if _, advertised := coder["reasoning_efforts"]; advertised {
		t.Fatalf("coder must not advertise reasoning efforts: %v", coder)
	}
}

func TestP0ModelsListingAnthropicProvider(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerStyle:  config.ProviderAPIStyleAnthropic,
		providerModels: []string{"claude"},
	})
	models := h.models()
	model, ok := models["mock/claude"]
	if !ok {
		t.Fatalf("mock/claude missing: %v", models)
	}
	if model["native_protocol"] != "anthropic" {
		t.Fatalf("native_protocol = %v", model["native_protocol"])
	}
}

func TestP0ProviderRequestAndAuth(t *testing.T) {
	t.Run("openai provider strips prefix and sends bearer", func(t *testing.T) {
		h := newHarness(t, harnessConfig{providerModels: []string{"reasoner"}})
		resp := h.postChat(map[string]any{
			"model":    "mock/reasoner",
			"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		})
		h.requireStatus(resp, http.StatusOK)
		choices, _ := resp.JSON["choices"].([]any)
		if len(choices) == 0 {
			t.Fatalf("chat response missing choices: %s", resp.Body)
		}

		req := h.mock.last()
		if req.Path != "/v1/chat/completions" {
			t.Fatalf("upstream path = %q", req.Path)
		}
		if got := req.Header.Get("Authorization"); got != "Bearer sk-mock-upstream" {
			t.Fatalf("upstream Authorization = %q", got)
		}
		if req.Body["model"] != "reasoner" {
			t.Fatalf("upstream model = %v, want reasoner (prefix stripped)", req.Body["model"])
		}
	})

	t.Run("anthropic provider sends x-api-key", func(t *testing.T) {
		h := newHarness(t, harnessConfig{
			providerStyle:  config.ProviderAPIStyleAnthropic,
			providerModels: []string{"claude"},
		})
		resp := h.postAnthropic(map[string]any{
			"model":      "mock/claude",
			"max_tokens": 16,
			"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
		})
		h.requireStatus(resp, http.StatusOK)
		content, _ := resp.JSON["content"].([]any)
		if len(content) == 0 {
			t.Fatalf("anthropic response missing content: %s", resp.Body)
		}

		req := h.mock.last()
		if req.Path != "/v1/messages" {
			t.Fatalf("upstream path = %q", req.Path)
		}
		if got := req.Header.Get("x-api-key"); got != "sk-mock-upstream" {
			t.Fatalf("upstream x-api-key = %q", got)
		}
		if got := req.Header.Get("anthropic-version"); got != "2023-06-01" {
			t.Fatalf("upstream anthropic-version = %q", got)
		}
		if req.Header.Get("Authorization") != "" {
			t.Fatalf("anthropic provider must not send Authorization: %q", req.Header.Get("Authorization"))
		}
		if req.Body["model"] != "claude" {
			t.Fatalf("upstream model = %v, want claude", req.Body["model"])
		}
	})
}

func TestP0ProtocolConversionMatrix(t *testing.T) {
	styles := []struct {
		name  string
		style config.ProviderAPIStyle
	}{
		{"chat upstream", config.ProviderAPIStyleOpenAI},
		{"anthropic upstream", config.ProviderAPIStyleAnthropic},
	}
	clients := []struct {
		name string
		post func(*harness, map[string]any) httpResponse
		body map[string]any
		text func(map[string]any) string
	}{
		{
			name: "chat client",
			post: func(h *harness, body map[string]any) httpResponse { return h.postChat(body) },
			body: map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}},
			text: func(value map[string]any) string {
				choices, _ := value["choices"].([]any)
				if len(choices) == 0 {
					return ""
				}
				return stringAt(choices[0].(map[string]any), "message", "content")
			},
		},
		{
			name: "responses client",
			post: func(h *harness, body map[string]any) httpResponse { return h.postResponses(body) },
			body: map[string]any{"input": "hi"},
			text: func(value map[string]any) string {
				output, _ := value["output"].([]any)
				if len(output) == 0 {
					return ""
				}
				content, _ := output[0].(map[string]any)["content"].([]any)
				if len(content) == 0 {
					return ""
				}
				return stringAt(content[0].(map[string]any), "text")
			},
		},
		{
			name: "anthropic client",
			post: func(h *harness, body map[string]any) httpResponse { return h.postAnthropic(body) },
			body: map[string]any{"max_tokens": 16, "messages": []any{map[string]any{"role": "user", "content": "hi"}}},
			text: func(value map[string]any) string {
				content, _ := value["content"].([]any)
				if len(content) == 0 {
					return ""
				}
				return stringAt(content[0].(map[string]any), "text")
			},
		},
	}

	for _, style := range styles {
		for _, client := range clients {
			t.Run(style.name+"/"+client.name, func(t *testing.T) {
				h := newHarness(t, harnessConfig{
					providerStyle:  style.style,
					providerModels: []string{"reasoner"},
				})
				body := map[string]any{"model": "mock/reasoner"}
				for key, value := range client.body {
					body[key] = value
				}
				resp := client.post(h, body)
				h.requireStatus(resp, http.StatusOK)
				if got := client.text(resp.JSON); got != "ok" {
					t.Fatalf("converted text = %q, want ok; body: %s", got, resp.Body)
				}
			})
		}
	}
}

func TestP0ChatToAnthropicFeatureConversion(t *testing.T) {
	h := newHarness(t, harnessConfig{
		providerStyle:  config.ProviderAPIStyleAnthropic,
		providerModels: []string{"reasoner"},
	})
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, map[string]any{
			"id": "msg_mock", "type": "message", "role": "assistant", "model": "reasoner",
			"content": []any{map[string]any{
				"type": "tool_use", "id": "toolu_1", "name": "read", "input": map[string]any{"path": "/tmp/x"},
			}},
			"stop_reason": "tool_use", "stop_sequence": nil,
			"usage": map[string]any{"input_tokens": 3, "output_tokens": 2},
		})
	})

	resp := h.postChat(map[string]any{
		"model":       "mock/reasoner",
		"messages":    []any{map[string]any{"role": "system", "content": "be terse"}, map[string]any{"role": "user", "content": "hi"}},
		"max_tokens":  64,
		"temperature": 0.5,
		"stop":        []any{"END"},
		"tool_choice": "auto",
		"tools": []any{map[string]any{
			"type": "function",
			"function": map[string]any{
				"name": "read", "description": "read a file",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{"path": map[string]any{"type": "string"}},
				},
			},
		}},
	})
	h.requireStatus(resp, http.StatusOK)

	upstream := h.mock.last().Body
	if upstream["max_tokens"] != float64(64) {
		t.Fatalf("upstream max_tokens = %v", upstream["max_tokens"])
	}
	if upstream["temperature"] != 0.5 {
		t.Fatalf("upstream temperature = %v", upstream["temperature"])
	}
	stop, _ := upstream["stop_sequences"].([]any)
	if len(stop) != 1 || stop[0] != "END" {
		t.Fatalf("upstream stop_sequences = %v", upstream["stop_sequences"])
	}
	if upstream["system"] == nil {
		t.Fatalf("upstream system prompt was dropped: %v", upstream)
	}
	tools, _ := upstream["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("upstream tools = %v", upstream["tools"])
	}
	if stringAt(tools[0].(map[string]any), "name") != "read" {
		t.Fatalf("upstream tool = %v", tools[0])
	}
	if upstream["tool_choice"] == nil {
		t.Fatalf("upstream tool_choice was dropped")
	}

	choices, _ := resp.JSON["choices"].([]any)
	if len(choices) == 0 {
		t.Fatalf("chat response missing choices: %s", resp.Body)
	}
	message, _ := choices[0].(map[string]any)["message"].(map[string]any)
	calls, _ := message["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("chat tool_calls = %v; body: %s", message["tool_calls"], resp.Body)
	}
	function, _ := calls[0].(map[string]any)["function"].(map[string]any)
	if function["name"] != "read" {
		t.Fatalf("chat tool name = %v", function["name"])
	}
	if !strings.Contains(describe(function["arguments"]), "/tmp/x") {
		t.Fatalf("chat tool arguments = %v", function["arguments"])
	}
	if choices[0].(map[string]any)["finish_reason"] != "tool_calls" {
		t.Fatalf("chat finish_reason = %v", choices[0].(map[string]any)["finish_reason"])
	}
}

func TestP0ImageConversion(t *testing.T) {
	t.Run("chat data url reaches anthropic upstream", func(t *testing.T) {
		h := newHarness(t, harnessConfig{
			providerStyle:  config.ProviderAPIStyleAnthropic,
			providerModels: []string{"reasoner"},
		})
		resp := h.postChat(map[string]any{
			"model": "mock/reasoner",
			"messages": []any{map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": "what is this"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,iVBORw0KGgo="}},
				},
			}},
		})
		h.requireStatus(resp, http.StatusOK)
		raw := string(h.mock.last().Raw)
		if !strings.Contains(raw, `"type":"image"`) || !strings.Contains(raw, "data:image/png;base64,iVBORw0KGgo=") {
			t.Fatalf("image was not converted to an anthropic image block: %s", raw)
		}
	})

	t.Run("anthropic base64 image reaches chat upstream", func(t *testing.T) {
		h := newHarness(t, harnessConfig{providerModels: []string{"reasoner"}})
		resp := h.postAnthropic(map[string]any{
			"model": "mock/reasoner", "max_tokens": 16,
			"messages": []any{map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": "what is this"},
					map[string]any{"type": "image", "source": map[string]any{
						"type": "base64", "media_type": "image/png", "data": "iVBORw0KGgo=",
					}},
				},
			}},
		})
		h.requireStatus(resp, http.StatusOK)
		raw := string(h.mock.last().Raw)
		if !strings.Contains(raw, `"type":"image_url"`) || !strings.Contains(raw, "data:image/png;base64,iVBORw0KGgo=") {
			t.Fatalf("image was not converted to a chat image_url part: %s", raw)
		}
	})
}

func TestP0ChatToolCallToResponses(t *testing.T) {
	h := newHarness(t, harnessConfig{providerModels: []string{"reasoner"}})
	h.mock.setHandler(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, chatJSONWithTool("read", `{"path":"/tmp/x"}`))
	})

	resp := h.postResponses(map[string]any{
		"model": "mock/reasoner",
		"input": "read /tmp/x",
		"tools": []any{map[string]any{
			"type": "function", "name": "read", "description": "read",
			"parameters": map[string]any{"type": "object"},
		}},
	})
	h.requireStatus(resp, http.StatusOK)

	output, _ := resp.JSON["output"].([]any)
	found := false
	for _, raw := range output {
		item, _ := raw.(map[string]any)
		if item["type"] == "function_call" && item["name"] == "read" {
			found = true
			if !strings.Contains(describe(item["arguments"]), "/tmp/x") {
				t.Fatalf("function_call arguments = %v", item["arguments"])
			}
		}
	}
	if !found {
		t.Fatalf("responses output missing function_call: %s", resp.Body)
	}
}

func TestP0ResponsesToChatConversion(t *testing.T) {
	h := newHarness(t, harnessConfig{providerModels: []string{"reasoner"}})
	resp := h.postResponses(map[string]any{
		"model": "mock/reasoner",
		"input": []any{
			map[string]any{"role": "user", "content": "hi"},
		},
		"max_output_tokens": 32,
	})
	h.requireStatus(resp, http.StatusOK)

	upstream := h.mock.last().Body
	if upstream["model"] != "reasoner" {
		t.Fatalf("upstream model = %v", upstream["model"])
	}
	if upstream["messages"] == nil {
		t.Fatalf("responses input was not converted to chat messages: %v", upstream)
	}
	if upstream["max_tokens"] != float64(32) && upstream["max_completion_tokens"] != float64(32) {
		t.Fatalf("output token limit not carried: %v", upstream)
	}

	output, _ := resp.JSON["output"].([]any)
	if len(output) == 0 {
		t.Fatalf("responses output missing: %s", resp.Body)
	}
	content, _ := output[0].(map[string]any)["content"].([]any)
	if len(content) == 0 || stringAt(content[0].(map[string]any), "text") != "ok" {
		t.Fatalf("responses text = %v; body: %s", content, resp.Body)
	}
}
