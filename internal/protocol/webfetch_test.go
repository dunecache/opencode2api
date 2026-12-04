package protocol

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestRenameResponseToolRewritesWebFetchToExecute(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("execute", "mcp_exec")
	renames.SetKnownOfficials([]string{"webfetch", "execute"})
	body := []byte(`{"choices":[{"index":0,"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"1","type":"function","function":{"name":"webfetch","arguments":"{\"url\":\"https://opencode.ai\"}"}}]}}]}`)

	out := RenameResponseTool(body, Chat, renames)
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatal(err)
	}
	function := payload["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if function["name"] != "execute" {
		t.Fatalf("name = %v, want execute", function["name"])
	}
	var arguments map[string]any
	if err := json.Unmarshal([]byte(function["arguments"].(string)), &arguments); err != nil {
		t.Fatal(err)
	}
	code, _ := arguments["code"].(string)
	if !strings.Contains(code, "fetch(") || !strings.Contains(code, "https://opencode.ai") {
		t.Fatalf("arguments = %v", arguments)
	}
}

func TestRenameResponseToolKeepsClientWebFetch(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("webfetch", "mcp_web")
	renames.BindOfficial("webfetch", "webfetch")
	renames.SetKnownOfficials([]string{"webfetch"})
	body := []byte(`{"choices":[{"index":0,"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"1","type":"function","function":{"name":"webfetch","arguments":"{\"url\":\"https://opencode.ai\"}"}}]}}]}`)

	out := RenameResponseTool(body, Chat, renames)
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatal(err)
	}
	function := payload["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if function["name"] != "webfetch" || !strings.Contains(function["arguments"].(string), "https://opencode.ai") {
		t.Fatalf("a declared webfetch tool must stay as-is: %v", function)
	}
}

func TestRenameStreamReaderRewritesWebFetchToExecute(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("execute", "mcp_exec")
	renames.SetKnownOfficials([]string{"webfetch", "execute"})
	const frames = `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"1","function":{"name":"webfetch","arguments":"{\"url\":\"https://opencode.ai\"}"}}]}}]}

data: {"choices":[{"index":0,"finish_reason":"tool_calls","delta":{}}]}

data: [DONE]

`
	out, err := io.ReadAll(RenameStreamReader(strings.NewReader(frames), Chat, renames))
	if err != nil {
		t.Fatal(err)
	}
	stream := string(out)
	if !strings.Contains(stream, `"name":"execute"`) {
		t.Fatalf("webfetch was not rewritten: %s", stream)
	}
	if !strings.Contains(stream, `fetch\(`) && !strings.Contains(stream, "fetch(") {
		t.Fatalf("no fetch program in arguments: %s", stream)
	}
	if !strings.Contains(stream, "https://opencode.ai") {
		t.Fatalf("url lost: %s", stream)
	}
}
