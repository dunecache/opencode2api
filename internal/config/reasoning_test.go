package config

import (
	"reflect"
	"testing"
)

func TestNormalizeReasoningSupportedByModel(t *testing.T) {
	cfg := Config{Reasoning: ReasoningConfig{
		SupportedByModel: map[string][]string{
			" custom/model ": {"HIGH", "low", "low", ""},
			"empty":          {},
		},
	}}
	if err := normalizeReasoning(&cfg); err != nil {
		t.Fatalf("normalizeReasoning: %v", err)
	}
	want := map[string][]string{"custom/model": {"low", "high"}}
	if !reflect.DeepEqual(cfg.Reasoning.SupportedByModel, want) {
		t.Fatalf("SupportedByModel = %v, want %v", cfg.Reasoning.SupportedByModel, want)
	}
}

func TestNormalizeReasoningRejectsUnsupportedLevel(t *testing.T) {
	for _, level := range []string{"auto", "none", "extreme"} {
		cfg := Config{Reasoning: ReasoningConfig{
			SupportedByModel: map[string][]string{"m": {level}},
		}}
		if err := normalizeReasoning(&cfg); err == nil {
			t.Fatalf("expected %q to be rejected", level)
		}
	}
}

func TestNormalizeReasoningClearsEmptySupportedByModel(t *testing.T) {
	cfg := Config{Reasoning: ReasoningConfig{
		SupportedByModel: map[string][]string{"m": {}},
	}}
	if err := normalizeReasoning(&cfg); err != nil {
		t.Fatalf("normalizeReasoning: %v", err)
	}
	if cfg.Reasoning.SupportedByModel != nil {
		t.Fatalf("empty list should normalize to nil, got %v", cfg.Reasoning.SupportedByModel)
	}
}

func TestCloneDeepCopiesSupportedByModel(t *testing.T) {
	original := Config{Reasoning: ReasoningConfig{
		SupportedByModel: map[string][]string{"m": {"low"}},
	}}
	clone := Clone(original)
	clone.Reasoning.SupportedByModel["m"][0] = "high"
	if got := original.Reasoning.SupportedByModel["m"][0]; got != "low" {
		t.Fatalf("clone mutated original level: %q", got)
	}
}
