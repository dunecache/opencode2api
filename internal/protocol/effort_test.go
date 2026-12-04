package protocol

import "testing"

func TestClientEffort(t *testing.T) {
	cases := []struct {
		name     string
		protocol Protocol
		body     map[string]any
		want     string
	}{
		{"chat", Chat, map[string]any{"reasoning_effort": " HIGH "}, "high"},
		{"responses", Responses, map[string]any{"reasoning": map[string]any{"effort": "max"}}, "max"},
		{"anthropic output", Anthropic, map[string]any{"output_config": map[string]any{"effort": "low"}}, "low"},
		{"anthropic top", Anthropic, map[string]any{"effort": "medium"}, "medium"},
		{"absent", Chat, map[string]any{}, ""},
		{"non string", Chat, map[string]any{"reasoning_effort": 3}, ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := ClientEffort(test.protocol, test.body); got != test.want {
				t.Fatalf("ClientEffort() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestClearEffortPreservesUnrelatedFields(t *testing.T) {
	chat := map[string]any{"reasoning_effort": "high", "model": "m"}
	ClearEffort(Chat, chat)
	if _, ok := chat["reasoning_effort"]; ok {
		t.Fatal("chat reasoning_effort was not cleared")
	}
	if chat["model"] != "m" {
		t.Fatal("clear effort removed an unrelated field")
	}

	responses := map[string]any{"reasoning": map[string]any{"effort": "max", "summary": "auto"}}
	ClearEffort(Responses, responses)
	reasoning, _ := responses["reasoning"].(map[string]any)
	if _, ok := reasoning["effort"]; ok {
		t.Fatal("responses reasoning.effort was not cleared")
	}
	if reasoning["summary"] != "auto" {
		t.Fatal("responses summary was removed")
	}

	anthropic := map[string]any{
		"output_config": map[string]any{"effort": "high", "format": "json"},
		"thinking":      map[string]any{"type": "enabled"},
	}
	ClearEffort(Anthropic, anthropic)
	outputConfig, _ := anthropic["output_config"].(map[string]any)
	if _, ok := outputConfig["effort"]; ok {
		t.Fatal("anthropic output_config.effort was not cleared")
	}
	if outputConfig["format"] != "json" {
		t.Fatal("anthropic output_config.format was removed")
	}
	if _, ok := anthropic["thinking"]; ok {
		t.Fatal("anthropic thinking block was not cleared")
	}
}

func TestClearEffortDropsEmptyContainers(t *testing.T) {
	responses := map[string]any{"reasoning": map[string]any{"effort": "max"}}
	ClearEffort(Responses, responses)
	if _, ok := responses["reasoning"]; ok {
		t.Fatal("empty reasoning object should be removed")
	}

	anthropic := map[string]any{"output_config": map[string]any{"effort": "high"}}
	ClearEffort(Anthropic, anthropic)
	if _, ok := anthropic["output_config"]; ok {
		t.Fatal("empty output_config object should be removed")
	}
}
