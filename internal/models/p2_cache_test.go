package models

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"opencode2api/internal/config"
	wire "opencode2api/internal/protocol"
)

func p2PopulatedCatalog() *ModelCatalog {
	c := Catalog(config.TierZen, map[string]string{"override-model": string(wire.Responses)})
	c.ReplaceWithCapabilities(
		[]string{"zen-a", "shared"},
		[]string{"go-b", "shared"},
		map[config.Tier]map[string]wire.Protocol{
			config.TierZen: {"zen-a": wire.Chat, "shared": wire.Chat},
			config.TierGo:  {"go-b": wire.Anthropic, "shared": wire.Anthropic},
		},
		map[config.Tier]map[string]bool{
			config.TierZen: {"zen-bad": true},
		},
		map[config.Tier]map[string]Metadata{
			config.TierZen: {"zen-a": {ContextWindow: 1234, Reasoning: true}},
			config.TierGo:  {"go-b": {ContextWindow: 5678}},
		},
	)
	return c
}

func TestP2CatalogCacheRoundTrip(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "catalog.json")
	c := p2PopulatedCatalog()
	c.SetCachePath(path)
	if err := c.SaveCache(); err != nil {
		t.Fatalf("SaveCache: %v", err)
	}

	loaded := Catalog(config.TierGo, nil)
	if err := loaded.LoadCache(path); err != nil {
		t.Fatalf("LoadCache: %v", err)
	}

	if !loaded.Supported("zen-a") || !loaded.Supported("go-b") || !loaded.Supported("shared") {
		t.Fatal("loaded catalog lost supported models")
	}
	if !loaded.Known("zen-bad") {
		t.Fatal("loaded catalog lost unsupported model knowledge")
	}
	if loaded.Known("override-model") {
		t.Fatal("configured overrides should not be loaded from disk")
	}
	if got := loaded.MetadataForTier("zen-a", config.TierZen); got.ContextWindow != 1234 || !got.Reasoning {
		t.Fatalf("zen metadata = %+v", got)
	}
	if got := loaded.MetadataForTier("go-b", config.TierGo); got.ContextWindow != 5678 {
		t.Fatalf("go metadata = %+v", got)
	}
	snapshot := loaded.Snapshot()
	if snapshot.CacheSource != "disk" || !snapshot.Stale {
		t.Fatalf("loaded snapshot = %+v", snapshot)
	}
	if snapshot.Zen != 2 || snapshot.Go != 2 || snapshot.Total != 3 {
		t.Fatalf("loaded counts = %+v", snapshot)
	}
	if loaded.cachePath != path {
		t.Fatalf("cachePath = %q, want %q", loaded.cachePath, path)
	}
	if got := loaded.List(); len(got) != 3 {
		t.Fatalf("List = %v", got)
	}
}

func TestP2CatalogCacheLoadClearsOAuthTier(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "catalog.json")
	c := Catalog(config.TierZen, nil)
	c.ReplaceWithCapabilities(
		[]string{"zen-a"}, []string{"go-b"},
		map[config.Tier]map[string]wire.Protocol{
			config.TierZen: {"zen-a": wire.Chat},
			config.TierGo:  {"go-b": wire.Chat},
		},
		nil, nil,
		config.TierZen,
	)
	c.SetCachePath(path)
	if err := c.SaveCache(); err != nil {
		t.Fatalf("SaveCache: %v", err)
	}

	loaded := Catalog(config.TierZen, nil)
	if err := loaded.LoadCache(path); err != nil {
		t.Fatalf("LoadCache: %v", err)
	}
	if loaded.Known("zen-a") {
		t.Fatal("OAuth-discovered Zen models should be discarded on load")
	}
	if !loaded.TierPending(config.TierZen) {
		t.Fatal("discarded OAuth tier should be pending")
	}
	if !loaded.Supported("go-b") {
		t.Fatal("non-OAuth tier should survive load")
	}
}

func TestP2CatalogSaveCacheNoPath(t *testing.T) {
	c := Catalog(config.TierZen, nil)
	if err := c.SaveCache(); err != nil {
		t.Fatalf("SaveCache without a path: %v", err)
	}
}

func TestP2CatalogCachePath(t *testing.T) {
	if got := CatalogCachePath(""); got != "" {
		t.Fatalf("CatalogCachePath(\"\") = %q", got)
	}
	if got := CatalogCachePath("/etc/opencode/config.json"); got != "/etc/opencode/config.json.models.catalog.json" {
		t.Fatalf("CatalogCachePath = %q", got)
	}
}

func TestP2LoadModelCatalogCacheValidation(t *testing.T) {
	valid := modelCatalogCache{
		SchemaVersion: modelCatalogCacheSchemaVersion,
		UpdatedAt:     time.Now().UTC(),
		Zen:           []string{"a"},
	}
	tests := []struct {
		name    string
		cache   modelCatalogCache
		raw     string
		wantErr string
	}{
		{name: "wrong schema", cache: func() modelCatalogCache { c := valid; c.SchemaVersion = 1; return c }()},
		{name: "missing updated_at", cache: func() modelCatalogCache { c := valid; c.UpdatedAt = time.Time{}; return c }()},
		{name: "empty", cache: modelCatalogCache{SchemaVersion: modelCatalogCacheSchemaVersion, UpdatedAt: time.Now().UTC()}},
		{name: "invalid protocol", cache: func() modelCatalogCache {
			c := valid
			c.NativeProtocols = map[config.Tier]map[string]wire.Protocol{config.TierZen: {"a": wire.Protocol("bogus")}}
			return c
		}()},
		{name: "unknown tier", cache: func() modelCatalogCache {
			c := valid
			c.NativeProtocols = map[config.Tier]map[string]wire.Protocol{config.Tier("mars"): {"a": wire.Chat}}
			return c
		}()},
		{name: "empty unsupported model", cache: func() modelCatalogCache {
			c := valid
			c.Unsupported = map[config.Tier]map[string]bool{config.TierZen: {" ": true}}
			return c
		}()},
		{name: "invalid oauth tier", cache: func() modelCatalogCache {
			c := valid
			c.OAuthTiers = []config.Tier{config.Tier("mars")}
			return c
		}()},
		{name: "invalid pending tier", cache: func() modelCatalogCache {
			c := valid
			c.PendingTiers = []config.Tier{config.Tier("mars")}
			return c
		}()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.cache)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			path := filepath.Join(t.TempDir(), "cache.json")
			writeP2File(t, path, string(data))
			if _, err := loadModelCatalogCache(path); err == nil {
				t.Fatal("loadModelCatalogCache succeeded, want error")
			}
		})
	}

	multi := filepath.Join(t.TempDir(), "multi.json")
	writeP2File(t, multi, `{"schema_version":4,"updated_at":"2025-01-01T00:00:00Z","zen":["a"]} {}`)
	if _, err := loadModelCatalogCache(multi); err == nil {
		t.Fatal("multiple JSON values should fail")
	}
	if _, err := loadModelCatalogCache(""); err == nil {
		t.Fatal("empty path should fail")
	}
}

func TestP2LoadModelCatalogCacheNormalizes(t *testing.T) {
	cache := modelCatalogCache{
		SchemaVersion: modelCatalogCacheSchemaVersion,
		UpdatedAt:     time.Now().UTC(),
		Zen:           []string{" b ", "a", "a", "", "c"},
	}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	path := filepath.Join(t.TempDir(), "cache.json")
	writeP2File(t, path, string(data))
	loaded, err := loadModelCatalogCache(path)
	if err != nil {
		t.Fatalf("loadModelCatalogCache: %v", err)
	}
	if len(loaded.Zen) != 3 || loaded.Zen[0] != "a" || loaded.Zen[1] != "b" || loaded.Zen[2] != "c" {
		t.Fatalf("normalized Zen = %v", loaded.Zen)
	}
}

func TestP2NormalizeModelIDs(t *testing.T) {
	got := normalizeModelIDs([]string{" b ", "a", "a", " ", "c"})
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("normalizeModelIDs = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("normalizeModelIDs = %v, want %v", got, want)
		}
	}
}

func TestP2SaveModelCatalogCachePermissions(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "cache.json")
	cache := modelCatalogCache{
		SchemaVersion: modelCatalogCacheSchemaVersion,
		UpdatedAt:     time.Now().UTC(),
		Zen:           []string{"a"},
	}
	if err := saveModelCatalogCache(path, cache); err != nil {
		t.Fatalf("saveModelCatalogCache: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	if err := saveModelCatalogCache("", cache); err != nil {
		t.Fatalf("saveModelCatalogCache with empty path: %v", err)
	}
}
