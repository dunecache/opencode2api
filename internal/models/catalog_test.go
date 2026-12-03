package models

import (
	"testing"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
)

func TestReplaceProviderModelsRoutesGenericProvider(t *testing.T) {
	catalog := Catalog(config.TierZen, nil)
	catalog.ReplaceProviderModels(map[string]ProviderModel{
		"gpt-custom": {ProviderID: "acme", Protocol: wire.Chat},
	})

	route, err := catalog.Route("gpt-custom", false, false, false)
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if route.ProviderID != "acme" {
		t.Fatalf("ProviderID = %q", route.ProviderID)
	}
	if route.Tier != config.Tier("acme") {
		t.Fatalf("Tier = %q", route.Tier)
	}
	if route.Protocol != wire.Chat {
		t.Fatalf("Protocol = %q", route.Protocol)
	}
	if !catalog.Supported("gpt-custom") {
		t.Fatal("Supported = false")
	}
	if !catalog.Known("gpt-custom") {
		t.Fatal("Known = false")
	}
}

func TestReplaceProviderModelsReplacesPreviousSet(t *testing.T) {
	catalog := Catalog(config.TierZen, nil)
	catalog.ReplaceProviderModels(map[string]ProviderModel{
		"old-model": {ProviderID: "acme", Protocol: wire.Chat},
	})
	catalog.ReplaceProviderModels(map[string]ProviderModel{
		"new-model": {ProviderID: "beta", Protocol: wire.Anthropic},
	})

	if _, err := catalog.Route("old-model", false, false, false); err == nil {
		t.Fatal("old provider model still routes")
	}
	route, err := catalog.Route("new-model", false, false, false)
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if route.ProviderID != "beta" || route.Protocol != wire.Anthropic {
		t.Fatalf("route = %+v", route)
	}
}

func TestAvailableModelsIncludesProviderModels(t *testing.T) {
	catalog := Catalog(config.TierZen, nil)
	catalog.ReplaceProviderModels(map[string]ProviderModel{
		"gpt-custom": {ProviderID: "acme", Protocol: wire.Chat},
	})

	routes, snapshot := catalog.AvailableModels(false, false, false)
	found := false
	for _, route := range routes {
		if route.ID == "gpt-custom" {
			found = true
			if route.ProviderID != "acme" {
				t.Fatalf("ProviderID = %q", route.ProviderID)
			}
		}
	}
	if !found {
		t.Fatal("provider model missing from AvailableModels")
	}
	if snapshot.Exposed == 0 {
		t.Fatal("snapshot.Exposed = 0")
	}
}

func TestDiagnosticReportsProvider(t *testing.T) {
	catalog := Catalog(config.TierZen, nil)
	catalog.ReplaceProviderModels(map[string]ProviderModel{
		"gpt-custom": {ProviderID: "acme", Protocol: wire.Chat},
	})

	diagnostic := catalog.Diagnostic("gpt-custom", wire.Chat, false, false, false)
	if diagnostic.ProviderID != "acme" {
		t.Fatalf("ProviderID = %q", diagnostic.ProviderID)
	}
	if diagnostic.RouteError != "" {
		t.Fatalf("RouteError = %q", diagnostic.RouteError)
	}
}
