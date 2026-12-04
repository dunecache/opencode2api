package gateway

import (
	"reflect"
	"testing"

	"opencode2api/internal/config"
	modelcatalog "opencode2api/internal/models"
	wire "opencode2api/internal/protocol"
)

func TestApplyEffortClampsUnsupportedLevel(t *testing.T) {
	g := &Gateway{cfg: config.Config{Reasoning: config.ReasoningConfig{
		SupportedByModel: map[string][]string{"m": {"low", "medium"}},
	}}}
	body := map[string]any{"reasoning_effort": "max"}
	g.applyEffort(wire.Chat, body, "m", config.TierZen)
	if _, ok := body["reasoning_effort"]; ok {
		t.Fatalf("unsupported effort should be cleared, got %v", body["reasoning_effort"])
	}
}

func TestApplyEffortKeepsSupportedLevel(t *testing.T) {
	g := &Gateway{cfg: config.Config{Reasoning: config.ReasoningConfig{
		SupportedByModel: map[string][]string{"m": {"low", "medium"}},
	}}}
	body := map[string]any{"reasoning_effort": "medium"}
	g.applyEffort(wire.Chat, body, "m", config.TierZen)
	if body["reasoning_effort"] != "medium" {
		t.Fatalf("supported effort changed to %v", body["reasoning_effort"])
	}
}

func TestApplyEffortFailsOpenForUnknownModel(t *testing.T) {
	g := &Gateway{}
	body := map[string]any{"reasoning_effort": "max"}
	g.applyEffort(wire.Chat, body, "unknown", config.TierZen)
	if body["reasoning_effort"] != "max" {
		t.Fatalf("unknown model should keep the client effort, got %v", body["reasoning_effort"])
	}
}

func TestApplyEffortUsesForcedFallback(t *testing.T) {
	g := &Gateway{cfg: config.Config{Reasoning: config.ReasoningConfig{
		SupportedByModel: map[string][]string{"m": {"low", "medium"}},
		EffortByModel:    map[string]string{"m": "low"},
	}}}
	body := map[string]any{"reasoning_effort": "max"}
	g.applyEffort(wire.Chat, body, "m", config.TierZen)
	if body["reasoning_effort"] != "low" {
		t.Fatalf("fallback effort = %v, want low", body["reasoning_effort"])
	}
}

func TestApplyEffortClearsResponsesAndAnthropic(t *testing.T) {
	cfg := config.Config{Reasoning: config.ReasoningConfig{
		SupportedByModel: map[string][]string{"m": {"low"}},
	}}
	g := &Gateway{cfg: cfg}

	responses := map[string]any{"reasoning": map[string]any{"effort": "max", "summary": "auto"}}
	g.applyEffort(wire.Responses, responses, "m", config.TierZen)
	reasoning, _ := responses["reasoning"].(map[string]any)
	if _, ok := reasoning["effort"]; ok {
		t.Fatal("responses effort was not cleared")
	}
	if reasoning["summary"] != "auto" {
		t.Fatal("responses summary was removed")
	}

	anthropic := map[string]any{
		"output_config": map[string]any{"effort": "max", "format": "json"},
		"thinking":      map[string]any{"type": "enabled"},
	}
	g.applyEffort(wire.Anthropic, anthropic, "m", config.TierZen)
	outputConfig, _ := anthropic["output_config"].(map[string]any)
	if _, ok := outputConfig["effort"]; ok {
		t.Fatal("anthropic effort was not cleared")
	}
	if outputConfig["format"] != "json" {
		t.Fatal("anthropic format was removed")
	}
	if _, ok := anthropic["thinking"]; ok {
		t.Fatal("anthropic thinking was not cleared")
	}
}

func TestSupportedEffortsUsesConfiguredList(t *testing.T) {
	g := &Gateway{cfg: config.Config{Reasoning: config.ReasoningConfig{
		SupportedByModel: map[string][]string{"m": {"low", "high"}},
	}}}
	got := g.supportedEfforts("m", config.TierZen, wire.Chat)
	if !reflect.DeepEqual(got, []string{"low", "high"}) {
		t.Fatalf("supportedEfforts() = %v", got)
	}
}

func TestSupportedEffortsFallsBackToCanonical(t *testing.T) {
	g := &Gateway{}
	got := g.supportedEfforts("m", config.TierZen, wire.Chat)
	if !reflect.DeepEqual(got, config.ReasoningLevels) {
		t.Fatalf("supportedEfforts() = %v, want %v", got, config.ReasoningLevels)
	}
}

func TestReasoningEffortsUsesRoute(t *testing.T) {
	g := &Gateway{cfg: config.Config{Reasoning: config.ReasoningConfig{
		SupportedByModel: map[string][]string{"m": {"minimal", "low"}},
	}}}
	route := modelcatalog.Route{ID: "m", Tier: config.TierZen, Protocol: wire.Chat}
	if got := g.reasoningEfforts("m", route); !reflect.DeepEqual(got, []string{"minimal", "low"}) {
		t.Fatalf("reasoningEfforts() = %v", got)
	}
}
