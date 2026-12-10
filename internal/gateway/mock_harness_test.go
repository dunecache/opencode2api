package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
	"opencode2api/internal/telemetry"
)

// recordedRequest is one request the mock upstream received.
type recordedRequest struct {
	Method string
	Path   string
	Header http.Header
	Body   map[string]any
	Raw    []byte
}

// mockUpstream is an in-process upstream whose replies a test scripts. It
// records every request so a test can assert what the gateway actually sent.
type mockUpstream struct {
	server *httptest.Server
	mu     sync.Mutex
	reqs   []recordedRequest
	handle func(w http.ResponseWriter, r *http.Request, body map[string]any)
}

// sharedUpstream is the one mock upstream every harness in this package talks
// to. Rebuilding a listener per harness dominated the package's setup cost, so
// TestMain starts it once and each harness calls reset to start from a clean
// request log and the default handler.
var sharedUpstream = startMockUpstream()

func TestMain(m *testing.M) {
	code := m.Run()
	sharedUpstream.server.Close()
	os.Exit(code)
}

// startMockUpstream serves the replies a test scripts and records every request
// so a test can assert what the gateway actually sent. It needs no testing.T so
// TestMain can own the single shared instance for the whole package.
func startMockUpstream() *mockUpstream {
	m := &mockUpstream{}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		m.mu.Lock()
		m.reqs = append(m.reqs, recordedRequest{
			Method: r.Method,
			Path:   r.URL.Path,
			Header: r.Header.Clone(),
			Body:   body,
			Raw:    raw,
		})
		handle := m.handle
		m.mu.Unlock()
		if handle != nil {
			handle(w, r, body)
			return
		}
		writeDefaultUpstreamResponse(w, r, body)
	}))
	return m
}

func (m *mockUpstream) setHandler(handle func(w http.ResponseWriter, r *http.Request, body map[string]any)) {
	m.mu.Lock()
	m.handle = handle
	m.mu.Unlock()
}

func (m *mockUpstream) requests() []recordedRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]recordedRequest(nil), m.reqs...)
}

func (m *mockUpstream) last() recordedRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.reqs) == 0 {
		return recordedRequest{}
	}
	return m.reqs[len(m.reqs)-1]
}

func (m *mockUpstream) reset() {
	m.mu.Lock()
	m.reqs = nil
	m.handle = nil
	m.mu.Unlock()
}

func writeDefaultUpstreamResponse(w http.ResponseWriter, r *http.Request, body map[string]any) {
	stream, _ := body["stream"].(bool)
	switch upstreamProtocol(r.URL.Path) {
	case "responses":
		if stream {
			writeSSE(w, responsesSSE("ok"))
			return
		}
		writeJSON(w, http.StatusOK, responsesJSON("ok"))
	case "anthropic":
		if stream {
			writeSSE(w, anthropicSSE("ok"))
			return
		}
		writeJSON(w, http.StatusOK, anthropicJSON("ok"))
	default:
		if stream {
			writeSSE(w, chatSSE("ok"))
			return
		}
		writeJSON(w, http.StatusOK, chatJSON("ok"))
	}
}

func upstreamProtocol(path string) string {
	switch {
	case strings.HasSuffix(path, "/responses"):
		return "responses"
	case strings.HasSuffix(path, "/messages"):
		return "anthropic"
	default:
		return "chat"
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	encoded, _ := json.Marshal(payload)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}

func writeSSE(w http.ResponseWriter, frames string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, frames)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func chatJSON(text string) map[string]any {
	return map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion", "created": 0, "model": "mock",
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": text},
			"finish_reason": "stop",
		}},
		"usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5},
	}
}

func chatJSONWithTool(name, arguments string) map[string]any {
	return map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion", "created": 0, "model": "mock",
		"choices": []any{map[string]any{
			"index": 0,
			"message": map[string]any{
				"role":    "assistant",
				"content": nil,
				"tool_calls": []any{map[string]any{
					"id": "call_1", "type": "function",
					"function": map[string]any{"name": name, "arguments": arguments},
				}},
			},
			"finish_reason": "tool_calls",
		}},
		"usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5},
	}
}

func responsesJSON(text string) map[string]any {
	return map[string]any{
		"id": "resp_mock", "object": "response", "created_at": 0, "model": "mock",
		"status": "completed",
		"output": []any{map[string]any{
			"type": "message", "id": "msg_mock", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
		}},
		"usage": map[string]any{
			"input_tokens": 3, "output_tokens": 2, "total_tokens": 5,
			"input_tokens_details":  map[string]any{"cached_tokens": 0},
			"output_tokens_details": map[string]any{"reasoning_tokens": 0},
		},
	}
}

func anthropicJSON(text string) map[string]any {
	return map[string]any{
		"id": "msg_mock", "type": "message", "role": "assistant", "model": "mock",
		"content":     []any{map[string]any{"type": "text", "text": text}},
		"stop_reason": "end_turn", "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 3, "output_tokens": 2},
	}
}

func chatSSE(text string) string {
	first, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0, "model": "mock",
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"role": "assistant", "content": text}, "finish_reason": nil,
		}},
	})
	last, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0, "model": "mock",
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5},
	})
	return "data: " + string(first) + "\n\ndata: " + string(last) + "\n\ndata: [DONE]\n\n"
}

func chatToolSSE(name, arguments string) string {
	start, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0, "model": "mock",
		"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
				"index": 0, "id": "call_1", "type": "function",
				"function": map[string]any{"name": name, "arguments": ""},
			}}},
			"finish_reason": nil,
		}},
	})
	args, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0, "model": "mock",
		"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "function": map[string]any{"arguments": arguments},
			}}},
			"finish_reason": nil,
		}},
	})
	last, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0, "model": "mock",
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
		"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5},
	})
	return "data: " + string(start) + "\n\ndata: " + string(args) + "\n\ndata: " + string(last) + "\n\ndata: [DONE]\n\n"
}

func responsesSSE(text string) string {
	created, _ := json.Marshal(map[string]any{
		"type": "response.output_text.delta", "item_id": "msg_mock", "output_index": 0,
		"content_index": 0, "delta": text,
	})
	completed, _ := json.Marshal(map[string]any{
		"type":     "response.completed",
		"response": responsesJSON(text),
	})
	return "event: response.output_text.delta\ndata: " + string(created) + "\n\n" +
		"event: response.completed\ndata: " + string(completed) + "\n\n"
}

func anthropicSSE(text string) string {
	start, _ := json.Marshal(map[string]any{
		"type": "message_start", "message": anthropicJSON(""),
	})
	delta, _ := json.Marshal(map[string]any{
		"type": "content_block_delta", "index": 0,
		"delta": map[string]any{"type": "text_delta", "text": text},
	})
	stop, _ := json.Marshal(map[string]any{"type": "message_stop"})
	return "event: message_start\ndata: " + string(start) + "\n\n" +
		"event: content_block_delta\ndata: " + string(delta) + "\n\n" +
		"event: message_stop\ndata: " + string(stop) + "\n\n"
}

// harnessConfig selects the shape of the gateway a test needs.
type harnessConfig struct {
	providerStyle   config.ProviderAPIStyle
	providerModels  []string
	providerPrefix  string
	providerHeaders map[string]string
	providerKeys    []string
	zenModels       []string
	goModels        []string
	reasoning       config.ReasoningConfig
	zenKeys         []string
	goKeys          []string
	anonymous       bool
	prefer          config.Tier
}

// harness is a Gateway behind an httptest server talking to a mock upstream.
type harness struct {
	t       *testing.T
	mock    *mockUpstream
	gateway *Gateway
	server  *httptest.Server
	cfg     config.Config
}

func newHarness(t *testing.T, opts harnessConfig) *harness {
	t.Helper()
	mock := sharedUpstream
	mock.reset()

	anonymous := opts.anonymous
	if !anonymous && len(opts.zenKeys) == 0 && len(opts.goKeys) == 0 {
		anonymous = true
	}
	cfg := config.Config{
		Listen:     "127.0.0.1:0",
		ServerKeys: []string{"sk-test-local"},
		Anonymous:  anonymous,
		ZenKeys:    opts.zenKeys,
		GoKeys:     opts.goKeys,
		Prefer:     opts.prefer,
		Upstream: config.UpstreamConfig{
			Zen:       mock.server.URL + "/zen",
			Go:        mock.server.URL + "/go",
			Anonymous: mock.server.URL + "/inference",
		},
		Reasoning: opts.reasoning,
		Retry:     config.RetryConfig{MaxAttempts: 3, TimeoutSeconds: 30},
		Models:    config.ModelsConfig{RefreshSeconds: 300, Protocols: map[string]string{}},
		Performance: config.PerformanceConfig{
			MaxIdleConns: 8, MaxIdleConnsPerHost: 8, IdleConnTimeoutSeconds: 30,
			ConnectTimeoutSeconds: 5, FailureCooldownSeconds: 15,
		},
		Logging: config.LoggingConfig{Level: "error", RingSize: 100},
		WebUI:   config.WebUIConfig{},
	}
	if cfg.Prefer == "" {
		cfg.Prefer = config.TierGo
	}
	if len(opts.providerModels) > 0 {
		style := opts.providerStyle
		if style == "" {
			style = config.ProviderAPIStyleOpenAI
		}
		prefix := opts.providerPrefix
		if prefix == "" {
			prefix = "mock"
		}
		keys := opts.providerKeys
		if len(keys) == 0 {
			keys = []string{"sk-mock-upstream"}
		}
		cfg.Providers = []config.ProviderConfig{{
			ID:          "mock",
			Kind:        config.ProviderKindOpenAICompatible,
			BaseURL:     mock.server.URL + "/v1",
			APIStyle:    style,
			Keys:        keys,
			Models:      opts.providerModels,
			ModelPrefix: prefix,
			Headers:     opts.providerHeaders,
		}}
	}
	normalized, err := config.Normalize("", cfg)
	if err != nil {
		t.Fatalf("normalize config: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gateway, err := New(normalized, logger, telemetry.Monitor(), nil)
	if err != nil {
		t.Fatalf("new gateway: %v", err)
	}
	if len(opts.zenModels) > 0 || len(opts.goModels) > 0 {
		native := map[config.Tier]map[string]wire.Protocol{}
		if len(opts.zenModels) > 0 {
			protocols := make(map[string]wire.Protocol, len(opts.zenModels))
			for _, model := range opts.zenModels {
				protocols[model] = wire.Chat
			}
			native[config.TierZen] = protocols
		}
		if len(opts.goModels) > 0 {
			protocols := make(map[string]wire.Protocol, len(opts.goModels))
			for _, model := range opts.goModels {
				protocols[model] = wire.Chat
			}
			native[config.TierGo] = protocols
		}
		gateway.catalog.ReplaceWithCapabilities(opts.zenModels, opts.goModels, native, nil, nil)
	}

	server := httptest.NewServer(gateway.Handler())
	t.Cleanup(server.Close)

	return &harness{t: t, mock: mock, gateway: gateway, server: server, cfg: normalized}
}

// httpResponse is a decoded gateway reply.
type httpResponse struct {
	Status int
	Header http.Header
	Body   []byte
	JSON   map[string]any
}

func (h *harness) do(method, path string, body any, headers map[string]string) httpResponse {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			h.t.Fatalf("marshal request: %v", err)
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
	req.Header.Set("Authorization", "Bearer sk-test-local")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := httpResponse{Status: resp.StatusCode, Header: resp.Header.Clone(), Body: raw}
	if json.Unmarshal(raw, &out.JSON) != nil {
		out.JSON = nil
	}
	return out
}

func (h *harness) post(path string, body any) httpResponse {
	return h.do(http.MethodPost, path, body, nil)
}

func (h *harness) get(path string) httpResponse {
	return h.do(http.MethodGet, path, nil, nil)
}

func (h *harness) postChat(body map[string]any) httpResponse {
	return h.post("/v1/chat/completions", body)
}

func (h *harness) postResponses(body map[string]any) httpResponse {
	return h.post("/v1/responses", body)
}

func (h *harness) postAnthropic(body map[string]any) httpResponse {
	return h.post("/v1/messages", body)
}

func (h *harness) requireStatus(resp httpResponse, want int) {
	h.t.Helper()
	if resp.Status != want {
		h.t.Fatalf("status = %d, want %d; body: %s", resp.Status, want, resp.Body)
	}
}

func (h *harness) models() map[string]map[string]any {
	h.t.Helper()
	resp := h.get("/v1/models")
	h.requireStatus(resp, http.StatusOK)
	data, _ := resp.JSON["data"].([]any)
	out := make(map[string]map[string]any, len(data))
	for _, entry := range data {
		model, _ := entry.(map[string]any)
		id, _ := model["id"].(string)
		if id != "" {
			out[id] = model
		}
	}
	return out
}

// providerModelConfig is a custom openai-compatible or anthropic provider
// pointed at the mock upstream.
func providerModelConfig(baseURL string, style config.ProviderAPIStyle, models ...string) config.ProviderConfig {
	return config.ProviderConfig{
		ID:          "mock",
		Kind:        config.ProviderKindOpenAICompatible,
		BaseURL:     baseURL + "/v1",
		APIStyle:    style,
		Keys:        []string{"sk-mock-upstream"},
		Models:      models,
		ModelPrefix: "mock",
	}
}

func stringAt(value map[string]any, path ...string) string {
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

func boolAt(value map[string]any, path ...string) bool {
	var current any = value
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return false
		}
		current = object[key]
	}
	result, _ := current.(bool)
	return result
}

func describe(value any) string {
	return fmt.Sprintf("%v", value)
}
