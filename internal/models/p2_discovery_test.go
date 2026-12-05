package models

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func p2HTTPResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestP2FetchCapabilities(t *testing.T) {
	catalogJSON := `{
		"opencode-zen": {
			"id": "opencode-zen",
			"api": "https://opencode.ai/zen",
			"npm": "@ai-sdk/openai",
			"models": {
				"m1": {"id":"m1","reasoning":true,"tool_call":true,"structured_output":true,"limit":{"context":1000,"input":500,"output":100},"modalities":{"input":["text","image"],"output":["text"]}},
				"m2": {"id":"m2"},
				"m3": {"id":"m3","provider":{"npm":"unknown-sdk"}}
			}
		},
		"opencode-go": {
			"id": "opencode-go",
			"api": "https://opencode.ai/go",
			"npm": "@ai-sdk/anthropic",
			"models": {
				"g1": {"id":"g1","provider":{"npm":"@ai-sdk/openai-compatible"}}
			}
		},
		"random": {
			"id": "random",
			"api": "https://example.com",
			"models": {"ignored": {"id":"ignored"}}
		}
	}`
	zenDocs := "| Model | ID | Endpoint |\n| --- | --- | --- |\n| m2 | `m2` | `https://opencode.ai/zen/v1/messages` |\n"
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case CapabilitiesURL:
			return p2HTTPResponse(200, catalogJSON), nil
		case ZenDocsURL:
			return p2HTTPResponse(200, zenDocs), nil
		case GoDocsURL:
			return p2HTTPResponse(404, "not found"), nil
		default:
			return nil, fmt.Errorf("unexpected request %s", req.URL)
		}
	})}

	caps, err := FetchCapabilities(context.Background(), client, CapabilitiesURL)
	if err != nil {
		t.Fatalf("FetchCapabilities: %v", err)
	}
	if got := caps.Protocols[config.TierZen]["m1"]; got != wire.Responses {
		t.Fatalf("m1 protocol = %q, want responses", got)
	}
	if got := caps.Protocols[config.TierZen]["m2"]; got != wire.Anthropic {
		t.Fatalf("m2 protocol = %q, want anthropic from docs", got)
	}
	if !caps.Unsupported[config.TierZen]["m3"] {
		t.Fatal("m3 should be unsupported")
	}
	if got := caps.Protocols[config.TierGo]["g1"]; got != wire.Chat {
		t.Fatalf("g1 protocol = %q, want chat", got)
	}
	if _, ok := caps.Protocols[config.TierZen]["ignored"]; ok {
		t.Fatal("non-OpenCode provider leaked into capabilities")
	}
	md := caps.Metadata[config.TierZen]["m1"]
	if md.ContextWindow != 1000 || md.MaxInput != 500 || md.MaxOutput != 100 || !md.Reasoning || !md.ToolCall || !md.StructuredOutput {
		t.Fatalf("m1 metadata = %+v", md)
	}
	if len(md.InputModalities) != 2 || len(md.OutputModalities) != 1 {
		t.Fatalf("m1 modalities = %+v", md)
	}
}

func TestP2FetchCapabilitiesNoModels(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case CapabilitiesURL:
			return p2HTTPResponse(200, `{"random":{"id":"random","models":{"x":{"id":"x"}}}}`), nil
		default:
			return p2HTTPResponse(404, "nope"), nil
		}
	})}
	if _, err := FetchCapabilities(context.Background(), client, CapabilitiesURL); err == nil {
		t.Fatal("FetchCapabilities should fail without Zen or Go models")
	}
}

func TestP2FetchCapabilitiesHTTPError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return p2HTTPResponse(503, "down"), nil
	})}
	if _, err := FetchCapabilities(context.Background(), client, CapabilitiesURL); err == nil {
		t.Fatal("FetchCapabilities should fail on a non-2xx response")
	}
}

func TestP2FetchProtocolDocs(t *testing.T) {
	body := strings.Join([]string{
		"| Model | ID | Endpoint |",
		"| --- | --- | --- |",
		"| Alpha | `alpha` | `https://x/v1/chat/completions` |",
		"| Beta | `beta` | `https://x/v1/responses` |",
		"| Gamma | `gamma` | `https://x/v1/messages` |",
		"| Delta | `delta` | `https://x/v1/systemone` |",
		"| Bad | `bad id` | `https://x/v1/chat/completions` |",
	}, "\n")
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return p2HTTPResponse(200, body), nil
	})}
	protocols, err := FetchProtocolDocs(context.Background(), client, "http://docs.test/page")
	if err != nil {
		t.Fatalf("FetchProtocolDocs: %v", err)
	}
	want := map[string]wire.Protocol{
		"alpha": wire.Chat,
		"beta":  wire.Responses,
		"gamma": wire.Anthropic,
		"delta": wire.SystemOne,
	}
	if len(protocols) != len(want) {
		t.Fatalf("protocols = %v", protocols)
	}
	for model, protocol := range want {
		if protocols[model] != protocol {
			t.Errorf("protocols[%q] = %q, want %q", model, protocols[model], protocol)
		}
	}
}

func TestP2FetchProtocolDocsErrors(t *testing.T) {
	noRows := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return p2HTTPResponse(200, "no table here"), nil
	})}
	if _, err := FetchProtocolDocs(context.Background(), noRows, "http://docs.test"); err == nil {
		t.Fatal("FetchProtocolDocs should fail without rows")
	}

	failing := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return p2HTTPResponse(500, "boom"), nil
	})}
	if _, err := FetchProtocolDocs(context.Background(), failing, "http://docs.test"); err == nil {
		t.Fatal("FetchProtocolDocs should fail on a non-2xx response")
	}
}

func TestP2FetchModels(t *testing.T) {
	var gotAuth, gotUA string
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotAuth = req.Header.Get("Authorization")
		gotUA = req.Header.Get("User-Agent")
		if req.URL.Path != "/zen/v1/models" {
			t.Errorf("path = %q", req.URL.Path)
		}
		return p2HTTPResponse(200, `{"data":[{"id":"a"},{"id":"b"},{"id":""}]}`), nil
	})}

	models, status, err := FetchModels(context.Background(), client, "https://opencode.ai/zen/", "sk-test")
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	if len(models) != 2 || models[0] != "a" || models[1] != "b" {
		t.Fatalf("models = %v", models)
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotUA == "" {
		t.Fatal("User-Agent not set")
	}
}

func TestP2FetchModelsErrors(t *testing.T) {
	empty := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return p2HTTPResponse(200, `{"data":[]}`), nil
	})}
	if _, status, err := FetchModels(context.Background(), empty, "https://x", "sk-test"); err == nil || status != 200 {
		t.Fatalf("empty list = status %d, err %v", status, err)
	}

	failing := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return p2HTTPResponse(500, "boom"), nil
	})}
	if _, status, err := FetchModels(context.Background(), failing, "https://x", "sk-test"); err == nil || status != 500 {
		t.Fatalf("http error = status %d, err %v", status, err)
	}

	badJSON := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return p2HTTPResponse(200, "not json"), nil
	})}
	if _, _, err := FetchModels(context.Background(), badJSON, "https://x", "sk-test"); err == nil {
		t.Fatal("invalid JSON should fail")
	}
}

func TestP2IsV1Upstream(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{V1Base, true},
		{V1Base + "/", true},
		{"HTTPS://OPENCODE.AI/ZEN/", true},
		{"https://opencode.ai/zen/go", false},
		{"https://opencode.ai/inference", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsV1Upstream(tc.input); got != tc.want {
			t.Errorf("IsV1Upstream(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestP2CapabilityTier(t *testing.T) {
	cases := []struct {
		id, api string
		tier    config.Tier
		ok      bool
	}{
		{"opencode-go", "", config.TierGo, true},
		{"x", "https://opencode.ai/go/v1", config.TierGo, true},
		{"opencode-zen", "", config.TierZen, true},
		{"x", "https://opencode.ai/zen/v1", config.TierZen, true},
		{"random", "https://example.com", "", false},
	}
	for _, tc := range cases {
		tier, ok := capabilityTier(tc.id, tc.api)
		if tier != tc.tier || ok != tc.ok {
			t.Errorf("capabilityTier(%q, %q) = %q, %v", tc.id, tc.api, tier, ok)
		}
	}
}

func TestP2ProtocolForSDK(t *testing.T) {
	cases := []struct {
		npm      string
		protocol wire.Protocol
		ok       bool
	}{
		{"@ai-sdk/anthropic", wire.Anthropic, true},
		{"@ai-sdk/openai", wire.Responses, true},
		{"foo/openai", wire.Responses, true},
		{"@ai-sdk/openai-compatible", wire.Chat, true},
		{"something-else", "", false},
	}
	for _, tc := range cases {
		protocol, ok := protocolForSDK(tc.npm)
		if protocol != tc.protocol || ok != tc.ok {
			t.Errorf("protocolForSDK(%q) = %q, %v", tc.npm, protocol, ok)
		}
	}
}
