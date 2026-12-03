package provider

import (
	"testing"

	"opencode2api/internal/config"
)

func legacyConfig() config.Config {
	return config.Config{
		ZenKeys: []string{"zen-key"},
		GoKeys:  []string{"go-key"},
		Upstream: config.UpstreamConfig{
			Zen:       "https://zen.test/zen",
			Go:        "https://go.test/zen/go",
			Anonymous: "https://anon.test/inference",
		},
	}
}

func TestForTierReturnsBuiltins(t *testing.T) {
	registry := New(legacyConfig())

	zen, ok := registry.ForTier(config.TierZen)
	if !ok || zen.ID != config.ProviderIDOpencodeZen || zen.BaseURL != "https://zen.test/zen" {
		t.Fatalf("unexpected zen provider: %+v %v", zen, ok)
	}
	providerGo, ok := registry.ForTier(config.TierGo)
	if !ok || providerGo.ID != config.ProviderIDOpencodeGo || providerGo.BaseURL != "https://go.test/zen/go" {
		t.Fatalf("unexpected go provider: %+v %v", providerGo, ok)
	}
	if _, ok := registry.ForTier(""); ok {
		t.Fatal("the empty tier is not a keyed tier")
	}
}

func TestAnonymousReturnsAnonymousProvider(t *testing.T) {
	registry := New(legacyConfig())
	anonymous, ok := registry.Anonymous()
	if !ok || anonymous.ID != config.ProviderIDOpencodeAnonymous {
		t.Fatalf("unexpected anonymous provider: %+v %v", anonymous, ok)
	}
	if anonymous.BaseURL != "https://anon.test/inference" {
		t.Fatalf("anonymous base URL not inherited: %q", anonymous.BaseURL)
	}
}

func TestBaseURLForTier(t *testing.T) {
	registry := New(legacyConfig())
	if got := registry.BaseURLForTier(config.TierZen); got != "https://zen.test/zen" {
		t.Fatalf("unexpected zen base URL: %q", got)
	}
	if got := registry.BaseURLForTier(config.TierGo); got != "https://go.test/zen/go" {
		t.Fatalf("unexpected go base URL: %q", got)
	}
	if got := registry.BaseURLForTier(""); got != "" {
		t.Fatalf("unexpected empty-tier base URL: %q", got)
	}
}

func TestByIDOverrideAndCustomLookup(t *testing.T) {
	cfg := legacyConfig()
	cfg.Providers = []config.ProviderConfig{
		{
			ID:       config.ProviderIDOpencodeGo,
			Kind:     config.ProviderKindOpenAICompatible,
			BaseURL:  "https://override.test/v1",
			APIStyle: config.ProviderAPIStyleOpenAI,
		},
		{
			ID:       "custom",
			Kind:     config.ProviderKindOpenAICompatible,
			BaseURL:  "https://custom.test/v1",
			APIStyle: config.ProviderAPIStyleOpenAI,
		},
	}
	registry := New(cfg)

	overridden, ok := registry.ForTier(config.TierGo)
	if !ok || overridden.BaseURL != "https://override.test/v1" {
		t.Fatalf("built-in go provider was not overridden: %+v %v", overridden, ok)
	}
	custom, ok := registry.ByID(" CUSTOM ")
	if !ok || custom.ID != "custom" {
		t.Fatalf("custom provider lookup failed: %+v %v", custom, ok)
	}
	if _, ok := registry.ByID("missing"); ok {
		t.Fatal("unexpected provider found")
	}
}

func TestAllReturnsConfigurationOrder(t *testing.T) {
	cfg := legacyConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID:      "custom",
		BaseURL: "https://custom.test/v1",
	}}
	registry := New(cfg)
	all := registry.All()
	if len(all) != 4 {
		t.Fatalf("expected 3 built-ins plus custom, got %d", len(all))
	}
	if all[0].ID != config.ProviderIDOpencodeZen || all[3].ID != "custom" {
		t.Fatalf("unexpected order: %+v", all)
	}
}

func TestNilRegistryIsSafe(t *testing.T) {
	var registry *Registry
	if registry.All() != nil {
		t.Fatal("nil registry All should be nil")
	}
	if _, ok := registry.ByID("x"); ok {
		t.Fatal("nil registry ByID should miss")
	}
	if _, ok := registry.ForTier(config.TierZen); ok {
		t.Fatal("nil registry ForTier should miss")
	}
	if _, ok := registry.Anonymous(); ok {
		t.Fatal("nil registry Anonymous should miss")
	}
	if got := registry.BaseURLForTier(config.TierZen); got != "" {
		t.Fatalf("nil registry BaseURLForTier = %q", got)
	}
}
