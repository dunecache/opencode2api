package config

import (
	"strings"
	"testing"
)

func TestLegacyProvidersSynthesizeBuiltins(t *testing.T) {
	cfg := Config{
		ZenKeys: []string{"zen-a"},
		GoKeys:  []string{"go-a"},
		Upstream: UpstreamConfig{
			Zen:       "https://example.test/zen",
			Go:        "https://example.test/go",
			Anonymous: "https://example.test/anon",
		},
	}

	providers := cfg.LegacyProviders()
	if len(providers) != 3 {
		t.Fatalf("expected 3 built-in providers, got %d", len(providers))
	}
	if providers[0].ID != ProviderIDOpencodeZen || providers[0].APIStyle != ProviderAPIStyleOpenCodeV1 {
		t.Fatalf("unexpected zen provider: %+v", providers[0])
	}
	if providers[0].BaseURL != cfg.Upstream.Zen || len(providers[0].Keys) != 1 {
		t.Fatalf("zen provider did not inherit legacy config: %+v", providers[0])
	}
	if providers[1].ID != ProviderIDOpencodeGo || providers[1].APIStyle != ProviderAPIStyleOpenCodeV2 {
		t.Fatalf("unexpected go provider: %+v", providers[1])
	}
	if providers[2].ID != ProviderIDOpencodeAnonymous || !providers[2].Anonymous {
		t.Fatalf("unexpected anonymous provider: %+v", providers[2])
	}
}

func TestLegacyProvidersUseDefaults(t *testing.T) {
	providers := Config{}.LegacyProviders()
	for _, item := range providers {
		if strings.TrimSpace(item.BaseURL) == "" {
			t.Fatalf("provider %q has an empty default base URL", item.ID)
		}
	}
}

func TestEffectiveProvidersOverrideBuiltinsInPlace(t *testing.T) {
	cfg := Config{
		Providers: []ProviderConfig{
			{
				ID:       ProviderIDOpencodeZen,
				Kind:     ProviderKindOpenAICompatible,
				BaseURL:  "https://custom.test/v1",
				APIStyle: ProviderAPIStyleOpenAI,
			},
			{
				ID:       "other",
				Kind:     ProviderKindOpenAICompatible,
				BaseURL:  "https://other.test/v1",
				APIStyle: ProviderAPIStyleOpenAI,
			},
		},
	}

	providers := cfg.EffectiveProviders()
	if len(providers) != 4 {
		t.Fatalf("expected 3 built-ins plus 1 custom, got %d", len(providers))
	}
	if providers[0].ID != ProviderIDOpencodeZen || providers[0].BaseURL != "https://custom.test/v1" {
		t.Fatalf("built-in zen was not replaced in place: %+v", providers[0])
	}
	if providers[3].ID != "other" || providers[3].APIStyle != ProviderAPIStyleOpenAI {
		t.Fatalf("custom provider was not appended/normalized: %+v", providers[3])
	}
}

func TestEffectiveProvidersPreserveLegacyKeysAndTransforms(t *testing.T) {
	cfg := Config{
		ZenKeys:  []string{"zen-key"},
		GoKeys:   []string{"go-key"},
		Upstream: UpstreamConfig{Zen: "https://example.test/zen", Go: "https://example.test/go"},
		Providers: []ProviderConfig{{
			ID:      "custom",
			BaseURL: "https://custom.test/v1",
		}},
	}
	providers := cfg.EffectiveProviders()
	if got := providers[0].Keys; len(got) != 1 || got[0] != "zen-key" {
		t.Fatalf("zen keys not preserved: %v", got)
	}
	if got := providers[1].Keys; len(got) != 1 || got[0] != "go-key" {
		t.Fatalf("go keys not preserved: %v", got)
	}
	if len(providers[0].Transforms) != 1 || providers[0].Transforms[0] != ProviderTransformOpenCodeAgentShape {
		t.Fatalf("zen transforms not preserved: %v", providers[0].Transforms)
	}
}

func TestProviderForTier(t *testing.T) {
	cfg := Config{
		Upstream: UpstreamConfig{Zen: "https://zen.test", Go: "https://go.test"},
	}
	zen, ok := cfg.ProviderForTier(TierZen)
	if !ok || zen.ID != ProviderIDOpencodeZen || zen.BaseURL != "https://zen.test" {
		t.Fatalf("unexpected zen lookup: %+v %v", zen, ok)
	}
	goProvider, ok := cfg.ProviderForTier(TierGo)
	if !ok || goProvider.ID != ProviderIDOpencodeGo || goProvider.BaseURL != "https://go.test" {
		t.Fatalf("unexpected go lookup: %+v %v", goProvider, ok)
	}
	anonymous, ok := cfg.ProviderForTier("")
	if !ok || anonymous.ID != ProviderIDOpencodeAnonymous {
		t.Fatalf("unexpected anonymous lookup: %+v %v", anonymous, ok)
	}
}

func TestNormalizeProviders(t *testing.T) {
	cfg := Config{Providers: []ProviderConfig{
		{
			ID:         "  Custom  ",
			BaseURL:    "  https://custom.test/v1  ",
			Keys:       []string{"sk-live", "sk-your-zen-key"},
			Headers:    map[string]string{" Authorization ": "Bearer x"},
			Models:     []string{" m1 ", ""},
			Transforms: []string{"opencode-agent-shape", "opencode-agent-shape"},
		},
	}}
	if err := normalizeProviders(&cfg); err != nil {
		t.Fatalf("normalizeProviders: %v", err)
	}
	got := cfg.Providers[0]
	if got.ID != "custom" || got.BaseURL != "https://custom.test/v1" {
		t.Fatalf("provider was not trimmed: %+v", got)
	}
	if got.Kind != ProviderKindOpenAICompatible || got.APIStyle != ProviderAPIStyleOpenAI {
		t.Fatalf("generic provider defaults are wrong: %+v", got)
	}
	if len(got.Keys) != 1 || got.Keys[0] != "sk-live" {
		t.Fatalf("placeholder key was not dropped: %v", got.Keys)
	}
	if _, ok := got.Headers["Authorization"]; !ok || len(got.Headers) != 1 {
		t.Fatalf("headers were not trimmed: %v", got.Headers)
	}
	if len(got.Models) != 1 || got.Models[0] != "m1" {
		t.Fatalf("models were not trimmed: %v", got.Models)
	}
	if len(got.Transforms) != 1 {
		t.Fatalf("duplicate transforms were not removed: %v", got.Transforms)
	}
}

func TestNormalizeProvidersAddsModelPrefixSlash(t *testing.T) {
	cases := map[string]string{
		"custom":   "custom/",
		" custom ": "custom/",
		"custom/":  "custom/",
		"":         "",
	}
	for input, want := range cases {
		cfg := Config{Providers: []ProviderConfig{{
			ID:          "custom",
			BaseURL:     "https://custom.test/v1",
			ModelPrefix: input,
		}}}
		if err := normalizeProviders(&cfg); err != nil {
			t.Fatalf("normalizeProviders(%q): %v", input, err)
		}
		if got := cfg.Providers[0].ModelPrefix; got != want {
			t.Fatalf("ModelPrefix(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeProvidersRejectsInvalid(t *testing.T) {
	cases := map[string][]ProviderConfig{
		"empty id":    {{ID: " ", BaseURL: "https://x.test"}},
		"invalid url": {{ID: "x", BaseURL: "ftp://x.test"}},
		"duplicate id": {
			{ID: "x", BaseURL: "https://x.test"},
			{ID: "x", BaseURL: "https://y.test"},
		},
		"bad kind":          {{ID: "x", Kind: "unknown", BaseURL: "https://x.test"}},
		"bad header name":   {{ID: "x", BaseURL: "https://x.test", Headers: map[string]string{"bad:name": "v"}}},
		"bad header value":  {{ID: "x", BaseURL: "https://x.test", Headers: map[string]string{"X-Test": "a\r\nb"}}},
		"unknown transform": {{ID: "x", BaseURL: "https://x.test", Transforms: []string{"nope"}}},
		"bad discovery":     {{ID: "x", BaseURL: "https://x.test", Discovery: &ProviderDiscoveryConfig{Mode: "grpc"}}},
	}
	for name, providers := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := Config{Providers: providers}
			if err := normalizeProviders(&cfg); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestCloneProvidersDeepCopies(t *testing.T) {
	original := []ProviderConfig{{
		ID:         "x",
		BaseURL:    "https://x.test",
		Keys:       []string{"a"},
		Models:     []string{"m"},
		Transforms: []string{ProviderTransformOpenCodeAgentShape},
		Headers:    map[string]string{"X-Test": "v"},
		Discovery:  &ProviderDiscoveryConfig{Mode: "openai", Path: "/models"},
	}}
	cloned := cloneProviders(original)
	cloned[0].Keys[0] = "b"
	cloned[0].Models[0] = "m2"
	cloned[0].Transforms[0] = "changed"
	cloned[0].Headers["X-Test"] = "changed"
	cloned[0].Discovery.Path = "/changed"

	if original[0].Keys[0] != "a" || original[0].Models[0] != "m" {
		t.Fatal("slices were shared")
	}
	if original[0].Transforms[0] == "changed" || original[0].Headers["X-Test"] != "v" {
		t.Fatal("transforms or headers were shared")
	}
	if original[0].Discovery.Path != "/models" {
		t.Fatal("discovery was shared")
	}
	if cloneProviders(nil) != nil {
		t.Fatal("nil should stay nil")
	}
}

func TestRedactorScrubsProviderSecrets(t *testing.T) {
	cfg := Config{
		Providers: []ProviderConfig{{
			ID:      "custom",
			BaseURL: "https://user:pass@custom.test/v1",
			Keys:    []string{"sk-provider-secret"},
			Headers: map[string]string{
				"Authorization": "Bearer header-secret",
				"X-Public":      "not-secret",
			},
		}},
	}
	redactor := SecretRedactor()
	redactor.Replace(cfg)

	output := redactor.String("sk-provider-secret Bearer header-secret user pass not-secret")
	for _, secret := range []string{"sk-provider-secret", "header-secret", "user", "pass"} {
		if strings.Contains(output, secret) {
			t.Fatalf("secret %q was not scrubbed: %q", secret, output)
		}
	}
	if !strings.Contains(output, "not-secret") {
		t.Fatalf("public header value should be kept: %q", output)
	}
}
