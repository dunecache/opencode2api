package models

import (
	"testing"
	"time"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
)

func TestP2CatalogReplaceKeepsCapabilities(t *testing.T) {
	c := Catalog(config.TierZen, nil)
	c.Replace([]string{"zen-a"}, []string{"go-b"})

	if !c.Known("zen-a") || !c.Known("go-b") {
		t.Fatal("Replace should make models known")
	}
	if c.Supported("zen-a") {
		t.Fatal("model without capability data should not be supported after a non-pending replace")
	}
	if got := c.List(); len(got) != 0 {
		t.Fatalf("List = %v, want empty before capabilities arrive", got)
	}

	native := map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"zen-a": wire.Chat},
		config.TierGo:  {"go-b": wire.Responses},
	}
	c.ReplaceWithCapabilities(nil, nil, native, nil, nil)

	if !c.Supported("zen-a") || !c.Supported("go-b") {
		t.Fatal("models should be supported once capabilities are installed")
	}
	if got := c.List(); len(got) != 2 || got[0] != "go-b" || got[1] != "zen-a" {
		t.Fatalf("List = %v, want sorted [go-b zen-a]", got)
	}

	// Replace keeps the capability data that was installed above.
	c.Replace([]string{"zen-a", "zen-c"}, nil)
	if !c.Supported("zen-a") {
		t.Fatal("Replace dropped existing capabilities")
	}
	if c.Supported("zen-c") {
		t.Fatal("new model without capabilities should be unsupported")
	}
}

func TestP2CatalogReplaceWithCapabilitiesNilLeavesState(t *testing.T) {
	c := Catalog(config.TierZen, nil)
	c.ReplaceWithCapabilities([]string{"zen-a"}, []string{"go-b"}, map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"zen-a": wire.Chat},
	}, nil, nil)

	c.ReplaceWithCapabilities(nil, nil, nil, nil, nil)

	if !c.Known("zen-a") || !c.Known("go-b") {
		t.Fatal("nil replace arguments should not clear state")
	}
	if !c.Supported("zen-a") {
		t.Fatal("nil native argument should keep capability data")
	}
}

func TestP2CatalogRouteAndRouteForTier(t *testing.T) {
	native := map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"both": wire.Chat},
		config.TierGo:  {"both": wire.Anthropic},
	}
	c := Catalog(config.TierZen, nil)
	c.ReplaceWithCapabilities([]string{"both"}, []string{"both"}, native, nil, nil)

	route, err := c.Route("both", true, true, false)
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if route.Tier != config.TierZen || route.Protocol != wire.Chat {
		t.Fatalf("route = %+v, want zen/chat", route)
	}
	if route.ProtocolFor(config.TierGo) != wire.Anthropic {
		t.Fatalf("ProtocolFor(go) = %q", route.ProtocolFor(config.TierGo))
	}
	if len(route.KeyTiers) != 2 || route.KeyTiers[0] != config.TierZen || route.KeyTiers[1] != config.TierGo {
		t.Fatalf("KeyTiers = %v", route.KeyTiers)
	}

	goFirst := Catalog(config.TierGo, nil)
	goFirst.ReplaceWithCapabilities([]string{"both"}, []string{"both"}, native, nil, nil)
	route, err = goFirst.Route("both", true, true, false)
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if route.Tier != config.TierGo || route.Protocol != wire.Anthropic {
		t.Fatalf("route = %+v, want go/anthropic", route)
	}

	if _, err := c.Route("both", false, false, false); err == nil {
		t.Fatal("Route without keys should fail")
	}

	pinned, err := c.RouteForTier("both", config.TierGo, true, true)
	if err != nil {
		t.Fatalf("RouteForTier: %v", err)
	}
	if pinned.Tier != config.TierGo || pinned.Protocol != wire.Anthropic || len(pinned.KeyTiers) != 1 {
		t.Fatalf("pinned route = %+v", pinned)
	}
	if _, err := c.RouteForTier("both", "bogus", true, true); err == nil {
		t.Fatal("RouteForTier accepted an invalid tier")
	}
	if _, err := c.RouteForTier("both", config.TierGo, true, false); err == nil {
		t.Fatal("RouteForTier without a Go key should fail")
	}
	if _, err := c.RouteForTier("missing", config.TierZen, true, true); err == nil {
		t.Fatal("RouteForTier on an unadvertised model should fail")
	}
}

func TestP2CatalogRouteForTierUnsupportedProtocol(t *testing.T) {
	c := Catalog(config.TierZen, nil)
	c.ReplaceWithCapabilities([]string{"m"}, nil, map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"m": wire.Chat},
	}, map[config.Tier]map[string]bool{
		config.TierGo: {"m": true},
	}, nil)

	if _, err := c.RouteForTier("m", config.TierGo, false, true); err == nil {
		t.Fatal("RouteForTier should reject a tier that cannot carry the model")
	}
}

func TestP2CatalogAnonymousFreeRoute(t *testing.T) {
	c := Catalog(config.TierZen, nil)
	c.ReplaceWithCapabilities([]string{"free-model"}, nil, map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"free-model": wire.Chat},
	}, nil, nil)

	route, err := c.Route("free-model", false, false, true)
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if !route.Anonymous || route.Tier != config.TierZen {
		t.Fatalf("route = %+v, want anonymous zen", route)
	}
}

func TestP2CatalogIsFreeModelAndFreeOnly(t *testing.T) {
	c := Catalog(config.TierZen, nil)
	c.ReplaceWithCapabilities([]string{"free-model", "paid-model"}, nil, map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"free-model": wire.Chat, "paid-model": wire.Chat},
	}, nil, nil)

	if !c.IsFreeModel("free-model") {
		t.Fatal("IsFreeModel(free-model) = false")
	}
	if c.IsFreeModel("paid-model") {
		t.Fatal("IsFreeModel(paid-model) = true")
	}
	if !c.IsFreeModel("SOME-FREE-THING") {
		t.Fatal("free matching should be case-insensitive")
	}

	c.SetFreeOnly(true)
	if _, err := c.Route("paid-model", true, false, false); err == nil {
		t.Fatal("free_only should reject a paid model")
	}
	if _, err := c.RouteForTier("paid-model", config.TierZen, true, false); err == nil {
		t.Fatal("free_only should reject a paid model in RouteForTier")
	}
	if _, err := c.Route("free-model", true, false, false); err != nil {
		t.Fatalf("free model should still route: %v", err)
	}

	routes, _ := c.AvailableModels(true, false, false)
	for _, route := range routes {
		if route.ID == "paid-model" {
			t.Fatal("free_only leaked a paid model into AvailableModels")
		}
	}

	c.SetFreeOnly(false)
	if _, err := c.Route("paid-model", true, false, false); err != nil {
		t.Fatalf("paid model should route after disabling free_only: %v", err)
	}
}

func TestP2CatalogSnapshotCountsAndStaleness(t *testing.T) {
	c := Catalog(config.TierZen, nil)
	c.ReplaceWithCapabilities([]string{"a", "b"}, []string{"c"}, map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"a": wire.Chat, "b": wire.Chat},
		config.TierGo:  {"c": wire.Chat},
	}, nil, nil)

	snapshot := c.Snapshot()
	if snapshot.Zen != 2 || snapshot.Go != 1 || snapshot.Total != 3 || snapshot.Exposed != 3 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.CacheSource != "live" || snapshot.Stale || snapshot.UpdatedAt.IsZero() {
		t.Fatalf("snapshot freshness = %+v", snapshot)
	}

	c.mu.Lock()
	c.updatedAt = time.Now().Add(-2 * time.Minute)
	c.mu.Unlock()
	c.SetRefreshInterval(30 * time.Second)
	if !c.Snapshot().Stale {
		t.Fatal("snapshot should be stale once older than twice the refresh interval")
	}

	c.mu.Lock()
	c.updatedAt = time.Now()
	c.mu.Unlock()
	c.SetRefreshInterval(0)
	if c.Snapshot().Stale {
		t.Fatal("snapshot should not be stale with a fresh timestamp and no interval")
	}

	routes, available := c.AvailableModels(false, false, false)
	if len(routes) != 0 || available.Exposed != 0 {
		t.Fatalf("AvailableModels without keys = %d routes, exposed %d", len(routes), available.Exposed)
	}
	routes, available = c.AvailableModels(true, true, false)
	if len(routes) != 3 || available.Exposed != 3 {
		t.Fatalf("AvailableModels with keys = %d routes, exposed %d", len(routes), available.Exposed)
	}
}

func TestP2CatalogCopyStateAndOAuthTier(t *testing.T) {
	src := Catalog(config.TierZen, map[string]string{"override": string(wire.Anthropic)})
	src.ReplaceWithCapabilities([]string{"zen-a"}, []string{"go-b"}, map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"zen-a": wire.Chat},
		config.TierGo:  {"go-b": wire.Anthropic},
	}, nil, map[config.Tier]map[string]Metadata{
		config.TierZen: {"zen-a": {ContextWindow: 111}},
	}, config.TierGo)

	dst := Catalog(config.TierGo, nil)
	dst.CopyState(src)

	if !dst.Supported("zen-a") || !dst.Known("go-b") {
		t.Fatal("CopyState did not copy discovered models")
	}
	if dst.prefer != config.TierGo {
		t.Fatalf("CopyState overwrote preference: %q", dst.prefer)
	}
	if got := dst.MetadataForTier("zen-a", config.TierZen); got.ContextWindow != 111 {
		t.Fatalf("metadata not copied: %+v", got)
	}
	if dst.TierPending(config.TierGo) {
		t.Fatal("go should not be pending before invalidation")
	}

	dst.ClearOAuthTier(config.TierGo)
	if !dst.TierPending(config.TierGo) {
		t.Fatal("ClearOAuthTier should mark the tier pending")
	}
	if dst.Known("go-b") {
		t.Fatal("ClearOAuthTier should drop the tier's discovered models")
	}
	if !dst.Snapshot().Stale {
		t.Fatal("ClearOAuthTier should mark the catalog stale")
	}
	dst.ClearOAuthTier(config.TierZen)
	if dst.TierPending(config.TierZen) {
		t.Fatal("ClearOAuthTier should ignore tiers that were not OAuth-discovered")
	}

	dst.CopyState(nil)
}

func TestP2CatalogProviderModelsReplaceClears(t *testing.T) {
	c := Catalog(config.TierZen, nil)
	c.ReplaceProviderModels(map[string]ProviderModel{
		" ":        {ProviderID: "blank", Protocol: wire.Chat},
		"provider": {ProviderID: "acme", Protocol: wire.Chat},
	})
	if c.Known("") || c.Known(" ") {
		t.Fatal("blank provider model IDs should be skipped")
	}
	if !c.Supported("provider") {
		t.Fatal("provider model should be supported")
	}
	if got := c.List(); len(got) != 1 || got[0] != "provider" {
		t.Fatalf("List = %v", got)
	}

	c.ReplaceProviderModels(nil)
	if c.Known("provider") {
		t.Fatal("ReplaceProviderModels(nil) should clear provider models")
	}
}

func TestP2CatalogMetadataForTierFillsFromPricing(t *testing.T) {
	c := Catalog(config.TierZen, nil)
	c.ReplaceWithCapabilities([]string{"m"}, nil, map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"m": wire.Chat},
	}, nil, map[config.Tier]map[string]Metadata{
		config.TierZen: {"m": {Reasoning: true}},
	})

	store := PricingStore("", nil)
	zero, one := 0.0, 1.5
	store.models = map[string]Price{"m": {ID: "m", Input: &zero, Output: &one, ContextWindow: 4096, MaxInput: 3000, MaxOutput: 1000}}
	store.updatedAt = time.Now()
	c.SetPricingStore(store)

	md := c.MetadataForTier("m", config.TierZen)
	if !md.Reasoning {
		t.Fatal("capability flags should come from the catalog")
	}
	if md.ContextWindow != 4096 || md.MaxInput != 3000 || md.MaxOutput != 1000 {
		t.Fatalf("metadata limits not filled from pricing: %+v", md)
	}
	if md.Cost == nil || md.Cost.Input == nil || *md.Cost.Input != 0 || *md.Cost.Output != 1.5 {
		t.Fatalf("Cost = %+v", md.Cost)
	}
	if got := c.MetadataSnapshot(); !got.Ready {
		t.Fatal("MetadataSnapshot should be ready")
	}

	unattached := Catalog(config.TierZen, nil)
	if snapshot := unattached.MetadataSnapshot(); snapshot.Ready || snapshot.Models != 0 {
		t.Fatalf("unattached MetadataSnapshot = %+v", snapshot)
	}
}
