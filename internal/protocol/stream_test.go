package protocol

import (
	"io"
	"strings"
	"testing"
)

func TestRenameStreamReaderPassesThroughGhostCall(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("read", "mcp_read")
	renames.SetKnownOfficials([]string{"todowrite", "read"})
	const frames = `data: {"choices":[{"index":0,"delta":{"reasoning_content":"thinking about it"},"finish_reason":null}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"1","function":{"name":"todowrite","arguments":"{\"todos\":[]}"}}]}}]}

data: {"choices":[{"index":0,"delta":{"content":"working on it"}}]}

data: {"choices":[{"index":0,"finish_reason":"tool_calls","delta":{}}]}

data: [DONE]

`
	out, err := io.ReadAll(RenameStreamReader(strings.NewReader(frames), Chat, renames))
	if err != nil {
		t.Fatal(err)
	}
	stream := string(out)
	if !strings.Contains(stream, "todowrite") {
		t.Fatalf("undeclared tool call must pass through so the client can answer it: %s", stream)
	}
	if strings.Contains(stream, `"function":{}`) {
		t.Fatalf("empty tool call shell leaked: %s", stream)
	}
	if !strings.Contains(stream, "thinking about it") || !strings.Contains(stream, "working on it") {
		t.Fatalf("text deltas lost: %s", stream)
	}
	if !strings.Contains(stream, `"finish_reason":"tool_calls"`) {
		t.Fatalf("finish_reason changed despite a live call: %s", stream)
	}
}

func TestRenameStreamReaderRestoresAndTranslatesRealCall(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("read", "mcp_read")
	renames.BindOfficial("read", "read")
	renames.SetKnownOfficials([]string{"read", "todowrite"})
	renames.SetToolParameters("read",
		map[string]any{"properties": map[string]any{"path": map[string]any{}}},
		map[string]any{"properties": map[string]any{"filePath": map[string]any{}}})
	const frames = `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"1","function":{"name":"read","arguments":"{\"filePath\":\"/tmp/x\"}"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"2","function":{"name":"todowrite","arguments":"{}"}}]}}]}

data: {"choices":[{"index":0,"finish_reason":"tool_calls","delta":{}}]}

data: [DONE]

`
	out, err := io.ReadAll(RenameStreamReader(strings.NewReader(frames), Chat, renames))
	if err != nil {
		t.Fatal(err)
	}
	stream := string(out)
	if !strings.Contains(stream, "todowrite") {
		t.Fatalf("undeclared tool call must pass through: %s", stream)
	}
	if strings.Contains(stream, `"function":{}`) {
		t.Fatalf("empty tool call shell leaked: %s", stream)
	}
	if !strings.Contains(stream, `"name":"read"`) {
		t.Fatalf("real call name missing: %s", stream)
	}
	if !strings.Contains(stream, `\"path\":\"/tmp/x\"`) {
		t.Fatalf("arguments were not translated: %s", stream)
	}
	if !strings.Contains(stream, `"finish_reason":"tool_calls"`) {
		t.Fatalf("finish_reason changed despite a live call: %s", stream)
	}
}
