package gateway

import (
	"bytes"
	"context"
	"testing"

	"opencode2api/internal/config"
	"opencode2api/internal/models"
	wire "opencode2api/internal/protocol"
	"opencode2api/internal/provider"
)

func gatewayWithZenTransforms(transforms []string) *Gateway {
	cfg := config.Config{Providers: []config.ProviderConfig{{
		ID:         config.ProviderIDOpencodeZen,
		Kind:       config.ProviderKindOpenCode,
		BaseURL:    "https://opencode.ai/zen",
		APIStyle:   config.ProviderAPIStyleOpenCodeV1,
		Transforms: transforms,
	}}}
	return &Gateway{
		cfg:       cfg,
		providers: provider.New(cfg),
		catalog:   models.Catalog(config.TierZen, nil),
	}
}

func TestShapeKeyBodyRequiresProviderTransform(t *testing.T) {
	body := []byte(`{"model":"test-free","messages":[{"role":"user","content":"hi"}]}`)
	route := models.Route{
		ID: "test-free", Tier: config.TierZen, Protocol: wire.Chat,
		Protocols: map[config.Tier]wire.Protocol{config.TierZen: wire.Chat},
	}

	g := gatewayWithZenTransforms(nil)
	shaped, renames, changed := g.shapeKeyBody(context.Background(), body, route, config.TierZen)
	if changed || renames != nil || !bytes.Equal(shaped, body) {
		t.Fatal("provider without the agent-shape transform must not reshape the body")
	}

	g = gatewayWithZenTransforms([]string{config.ProviderTransformOpenCodeAgentShape})
	shaped, _, changed = g.shapeKeyBody(context.Background(), body, route, config.TierZen)
	if !changed || bytes.Equal(shaped, body) {
		t.Fatal("provider with the agent-shape transform must reshape the body")
	}
}

func TestTierSupportsAgentShape(t *testing.T) {
	cfg := config.Config{}
	g := &Gateway{cfg: cfg, providers: provider.New(cfg)}
	if !g.tierSupportsAgentShape(config.TierZen) {
		t.Fatal("built-in Zen provider should shape")
	}
	if !g.tierSupportsAgentShape(config.TierGo) {
		t.Fatal("built-in Go provider should shape")
	}

	cfg = config.Config{Providers: []config.ProviderConfig{{
		ID:       config.ProviderIDOpencodeZen,
		Kind:     config.ProviderKindOpenCode,
		BaseURL:  "https://example.test/zen",
		APIStyle: config.ProviderAPIStyleOpenCodeV1,
	}}}
	g = &Gateway{cfg: cfg, providers: provider.New(cfg)}
	if g.tierSupportsAgentShape(config.TierZen) {
		t.Fatal("Zen override without the transform should not shape")
	}
}

func TestAnonymousSupportsAgentShape(t *testing.T) {
	cfg := config.Config{}
	g := &Gateway{cfg: cfg, providers: provider.New(cfg)}
	if !g.anonymousSupportsAgentShape() {
		t.Fatal("built-in anonymous provider should shape")
	}

	cfg = config.Config{Providers: []config.ProviderConfig{{
		ID:        config.ProviderIDOpencodeAnonymous,
		Kind:      config.ProviderKindOpenCode,
		BaseURL:   "https://example.test/inference",
		APIStyle:  config.ProviderAPIStyleOpenCodeV2,
		Anonymous: true,
	}}}
	g = &Gateway{cfg: cfg, providers: provider.New(cfg)}
	if g.anonymousSupportsAgentShape() {
		t.Fatal("anonymous override without the transform should not shape")
	}
}
