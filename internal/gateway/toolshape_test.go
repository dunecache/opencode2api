package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
)

const shapedClientTools = `{"model":"free","stream":true,"messages":[{"role":"user","content":"hi"}],"tools":[
{"type":"function","function":{"name":"shell","description":"shell tool","parameters":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}}},
{"type":"function","function":{"name":"read","description":"read tool","parameters":{"type":"object","properties":{"path":{"type":"string"},"offset":{"type":"integer"}},"required":["path"]}}},
{"type":"function","function":{"name":"edit","description":"edit tool","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}},
{"type":"function","function":{"name":"subagent","description":"agent tool","parameters":{"type":"object","properties":{"prompt":{"type":"string"}}}}}
]}`

const mixedToolResponse = `{"choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[
{"id":"1","type":"function","function":{"name":"bash","arguments":"{\"command\":\"ls\"}"}},
{"id":"2","type":"function","function":{"name":"todowrite","arguments":"{\"todos\":[]}"}},
{"id":"3","type":"function","function":{"name":"read","arguments":"{\"filePath\":\"/tmp/x\"}"}}
]}}]}`

func TestOfficialToolsRestoreToDeclaredClientTools(t *testing.T) {
	for _, v1 := range []bool{true, false} {
		shaped, renames := prepareAnonymousBody([]byte(shapedClientTools), wire.Chat, v1, &config.PromptEnvironmentConfig{Platform: "linux"})
		if len(shaped) == 0 || renames == nil {
			t.Fatalf("v1=%v: shaping produced no renames", v1)
		}
		if client, ok := renames.Official("shell"); !ok || client != "shell" {
			if v1 {
				if client, ok = renames.Official("bash"); !ok || client != "shell" {
					t.Fatalf("v1: official bash binding = %q, %v", client, ok)
				}
			} else {
				t.Fatalf("v2: official shell binding = %q, %v", client, ok)
			}
		}
		if official, want := "task", "subagent"; !v1 {
			official, want = "subagent", "subagent"
			if client, ok := renames.Official(official); !ok || client != want {
				t.Fatalf("v2: official %s binding = %q, %v", official, client, ok)
			}
		} else if client, ok := renames.Official(official); !ok || client != want {
			t.Fatalf("v1: official %s binding = %q, %v", official, client, ok)
		}
		if got := renames.Restore("bash"); got != "shell" {
			t.Fatalf("v1=%v: restore bash = %q", v1, got)
		}
		if !renames.IsGhost("todowrite") {
			t.Fatalf("v1=%v: undeclared todowrite should be a ghost", v1)
		}

		out := wire.RenameResponseTool([]byte(mixedToolResponse), wire.Chat, renames)
		var payload map[string]any
		if err := json.Unmarshal(out, &payload); err != nil {
			t.Fatalf("v1=%v: invalid response: %s", v1, out)
		}
		choice := payload["choices"].([]any)[0].(map[string]any)
		calls := choice["message"].(map[string]any)["tool_calls"].([]any)
		if len(calls) != 3 {
			t.Fatalf("v1=%v: expected 3 calls, got %d: %s", v1, len(calls), out)
		}
		first := calls[0].(map[string]any)["function"].(map[string]any)
		middle := calls[1].(map[string]any)["function"].(map[string]any)
		third := calls[2].(map[string]any)["function"].(map[string]any)
		if first["name"] != "shell" || middle["name"] != "todowrite" || third["name"] != "read" {
			t.Fatalf("v1=%v: restored names = %q, %q, %q", v1, first["name"], middle["name"], third["name"])
		}
		if v1 {
			var readArgs map[string]any
			if err := json.Unmarshal([]byte(third["arguments"].(string)), &readArgs); err != nil {
				t.Fatal(err)
			}
			if readArgs["path"] != "/tmp/x" || readArgs["filePath"] != nil {
				t.Fatalf("v1: read arguments not translated: %v", readArgs)
			}
		}
	}
}

func TestPromptGenerationsUseTheirOwnShellName(t *testing.T) {
	if !strings.Contains(opencodePromptV1, "bash command") || !strings.Contains(opencodePromptV1, "multiple bash tool calls") {
		t.Fatal("the 1.x prompt must still name the bash tool")
	}
	if !strings.Contains(opencodePromptV2, "shell command") || strings.Contains(opencodePromptV2, "bash tool calls") {
		t.Fatal("the 2.x prompt must name the shell tool")
	}
}
