package gateway

import (
	"encoding/json"
	"testing"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
)

func TestUnusableOfficialToolsAreNotAdvertised(t *testing.T) {
	for _, v1 := range []bool{true, false} {
		shaped, _ := prepareAnonymousBody([]byte(shapedClientTools), wire.Chat, v1, &config.PromptEnvironmentConfig{Platform: "linux"})
		counts := toolNameCounts(t, shaped)
		if v1 {
			if counts["todowrite"] != 0 {
				t.Fatalf("v1: undeclared todowrite was advertised: %v", counts)
			}
			for _, name := range []string{"bash", "read", "task"} {
				if counts[name] != 1 {
					t.Fatalf("v1: usable official %q count = %d", name, counts[name])
				}
			}
		} else {
			for _, name := range []string{"question", "execute", "patch"} {
				if counts[name] != 0 {
					t.Fatalf("v2: undeclared %q was advertised: %v", name, counts)
				}
			}
			if counts["shell"] != 1 {
				t.Fatalf("v2: usable official shell count = %d", counts["shell"])
			}
		}
	}

	body := []byte(`{"model":"free","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	shaped, _ := prepareAnonymousBody(body, wire.Chat, true, &config.PromptEnvironmentConfig{Platform: "linux"})
	if counts := toolNameCounts(t, shaped); counts["todowrite"] != 1 {
		t.Fatalf("a client with no tools must keep the full official set: %v", counts)
	}
}

func toolNameCounts(t *testing.T, body []byte) map[string]int {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, raw := range payload["tools"].([]any) {
		entry, _ := raw.(map[string]any)
		function, _ := entry["function"].(map[string]any)
		if name, ok := function["name"].(string); ok {
			counts[name]++
		}
	}
	return counts
}
