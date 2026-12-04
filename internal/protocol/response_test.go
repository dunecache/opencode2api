package protocol

import (
	"encoding/json"
	"testing"
)

func TestRenameResponseToolDropsGhostAndKeepsText(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("read", "mcp_read")
	renames.BindOfficial("read", "read")
	renames.SetKnownOfficials([]string{"todowrite", "read"})
	body := []byte(`{"choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"working on it","tool_calls":[{"id":"1","type":"function","function":{"name":"todowrite","arguments":"{\"todos\":[]}"}}]}}]}`)

	out := RenameResponseTool(body, Chat, renames)
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("invalid response: %s", out)
	}
	choice := payload["choices"].([]any)[0].(map[string]any)
	if choice["finish_reason"] != "tool_calls" {
		t.Errorf("finish_reason = %v, want tool_calls", choice["finish_reason"])
	}
	message := choice["message"].(map[string]any)
	if message["content"] != "working on it" {
		t.Errorf("text content lost: %v", message["content"])
	}
	calls := message["tool_calls"].([]any)
	if len(calls) != 1 || calls[0].(map[string]any)["function"].(map[string]any)["name"] != "todowrite" {
		t.Errorf("undeclared tool call must pass through so the client can answer it: %s", out)
	}
}

func TestRenameResponseToolTranslatesOfficialArguments(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("read", "mcp_read")
	renames.BindOfficial("read", "read")
	renames.SetKnownOfficials([]string{"read"})
	renames.SetToolParameters("read",
		map[string]any{"properties": map[string]any{"path": map[string]any{}}},
		map[string]any{"properties": map[string]any{"filePath": map[string]any{}}})
	body := []byte(`{"choices":[{"index":0,"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"1","type":"function","function":{"name":"read","arguments":"{\"filePath\":\"/tmp/x\"}"}}]}}]}`)

	out := RenameResponseTool(body, Chat, renames)
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("invalid response: %s", out)
	}
	call := payload["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)
	function := call["function"].(map[string]any)
	if function["name"] != "read" {
		t.Errorf("name = %v", function["name"])
	}
	var arguments map[string]any
	if err := json.Unmarshal([]byte(function["arguments"].(string)), &arguments); err != nil {
		t.Fatal(err)
	}
	if arguments["path"] != "/tmp/x" || arguments["filePath"] != nil {
		t.Errorf("arguments = %v", arguments)
	}
}

func TestRenameResponseToolLeavesMalformedArgumentsAlone(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("read", "mcp_read")
	renames.SetToolParameters("read",
		map[string]any{"properties": map[string]any{"path": map[string]any{}}},
		map[string]any{"properties": map[string]any{"filePath": map[string]any{}}})
	body := []byte(`{"choices":[{"index":0,"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"1","type":"function","function":{"name":"mcp_read","arguments":"not json"}}]}}]}`)
	out := RenameResponseTool(body, Chat, renames)
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("invalid response: %s", out)
	}
	function := payload["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if function["arguments"] != "not json" {
		t.Errorf("malformed arguments changed: %v", function["arguments"])
	}
}
