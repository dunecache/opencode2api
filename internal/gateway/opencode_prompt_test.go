package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
)

func TestPromptDropsGuidanceForUnavailableTools(t *testing.T) {
	const withWebfetch = `{"model":"free","stream":true,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"webfetch","description":"fetch","parameters":{"type":"object","properties":{"url":{"type":"string"}}}}}]}`
	const withoutWebfetch = `{"model":"free","stream":true,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"shell","description":"shell","parameters":{"type":"object","properties":{"command":{"type":"string"}}}}}]}`

	for _, test := range []struct {
		name          string
		body          string
		v1            bool
		wantReference string
	}{
		{"v1 with webfetch", withWebfetch, true, "WebFetch tool"},
		{"v1 without webfetch", withoutWebfetch, true, ""},
		{"v2 with webfetch", withWebfetch, false, "webfetch tool"},
		{"v2 without webfetch", withoutWebfetch, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			shaped, _ := prepareAnonymousBody([]byte(test.body), wire.Chat, test.v1, &config.PromptEnvironmentConfig{Platform: "linux"})
			var payload map[string]any
			if err := json.Unmarshal(shaped, &payload); err != nil {
				t.Fatal(err)
			}
			prompt, _ := payload["messages"].([]any)[0].(map[string]any)["content"].(string)
			if !strings.Contains(prompt, opencodePromptMarker) {
				t.Fatal("official prompt was not injected")
			}
			if test.wantReference == "" {
				if strings.Contains(prompt, "WebFetch tool") || strings.Contains(prompt, "webfetch tool") {
					t.Fatalf("prompt still directs the model to an unavailable webfetch tool")
				}
			} else if !strings.Contains(prompt, test.wantReference) {
				t.Fatalf("prompt lost its %q guidance", test.wantReference)
			}
		})
	}
}
