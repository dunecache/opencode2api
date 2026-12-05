package models

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeP2File(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func float64Ptr(v float64) *float64 { return &v }

func TestP2PricingStoreLoadsCacheAndDecides(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "config.json")
	cachePath := base + ".models.dev.json"
	cache := modelMetadataCache{
		UpdatedAt: time.Now().UTC(),
		Models: map[string]Price{
			"paid":         {ID: "paid", Input: float64Ptr(1), Output: float64Ptr(2)},
			"zero":         {ID: "zero", Input: float64Ptr(0), Output: float64Ptr(0)},
			"deprecated":   {ID: "deprecated", Input: float64Ptr(0), Output: float64Ptr(0), Deprecated: true},
			"unknown":      {ID: "unknown"},
			"free-by-name": {ID: "free-by-name", Input: float64Ptr(1), Output: float64Ptr(1)},
		},
	}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatalf("marshal cache: %v", err)
	}
	writeP2File(t, cachePath, string(data))

	store := PricingStore(base, nil)
	snapshot := store.Snapshot()
	if !snapshot.Ready || snapshot.Models != 5 || snapshot.UpdatedAt == nil {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Stale {
		t.Fatal("fresh cache should not be stale")
	}
	if snapshot.CachePath != cachePath {
		t.Fatalf("CachePath = %q, want %q", snapshot.CachePath, cachePath)
	}

	if price, ok := store.Price("paid"); !ok || *price.Input != 1 {
		t.Fatalf("Price(paid) = %+v, %v", price, ok)
	}
	if _, ok := store.Price("missing"); ok {
		t.Fatal("Price(missing) reported present")
	}

	cases := []struct {
		model      string
		allowed    bool
		source     string
		known      bool
		deprecated bool
	}{
		{"paid", false, "metadata_paid", true, false},
		{"zero", true, "metadata_free", true, false},
		{"deprecated", false, "metadata_deprecated", true, true},
		{"unknown", false, "metadata_cost_unknown", false, false},
		{"free-by-name", true, "name_free", true, false},
		{"missing", false, "metadata_model_missing", false, false},
	}
	for _, tc := range cases {
		got := store.Decide(tc.model)
		if got.Allowed != tc.allowed || got.Source != tc.source || got.Known != tc.known || got.Deprecated != tc.deprecated {
			t.Errorf("Decide(%q) = %+v, want allowed=%v source=%q known=%v deprecated=%v",
				tc.model, got, tc.allowed, tc.source, tc.known, tc.deprecated)
		}
	}
}

func TestP2PricingStorePendingAndNameFree(t *testing.T) {
	store := PricingStore("", nil)
	if snapshot := store.Snapshot(); snapshot.Ready {
		t.Fatalf("empty store should not be ready: %+v", snapshot)
	}
	if got := store.Decide("free-model"); !got.Allowed || got.Source != "name_free" {
		t.Fatalf("Decide(free-model) = %+v", got)
	}
	if got := store.Decide("paid-model"); got.Allowed || got.Source != "metadata_pending" {
		t.Fatalf("Decide(paid-model) = %+v", got)
	}
}

func TestP2PricingStoreMalformedCache(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "config.json")
	cachePath := base + ".models.dev.json"
	writeP2File(t, cachePath, `{"updated_at":"0001-01-01T00:00:00Z","models":{}}`)

	store := PricingStore(base, nil)
	snapshot := store.Snapshot()
	if snapshot.Ready {
		t.Fatal("malformed cache should not be ready")
	}
	if snapshot.LastError == "" {
		t.Fatal("malformed cache should record LastError")
	}
}

func TestP2PricingRefreshSuccessWritesCache(t *testing.T) {
	payload := `{"opencode":{"models":{"m1":{"id":"m1","cost":{"input":0,"output":0},"limit":{"context":2048}}}}}`
	store := PricingStore("", nil)
	store.cachePath = filepath.Join(t.TempDir(), "metadata.json")
	store.endpoint = "http://metadata.test/api.json"
	store.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Accept") != "application/json" {
			t.Errorf("Accept = %q", req.Header.Get("Accept"))
		}
		return p2HTTPResponse(200, payload), nil
	})}

	if err := store.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	snapshot := store.Snapshot()
	if !snapshot.Ready || snapshot.Models != 1 || snapshot.LastError != "" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if price, ok := store.Price("m1"); !ok || price.ContextWindow != 2048 {
		t.Fatalf("Price(m1) = %+v, %v", price, ok)
	}
	if _, err := os.Stat(store.cachePath); err != nil {
		t.Fatalf("cache file not written: %v", err)
	}

	reloaded := PricingStore("", nil)
	reloaded.cachePath = store.cachePath
	if err := reloaded.loadCache(); err != nil {
		t.Fatalf("loadCache: %v", err)
	}
	if got := reloaded.Snapshot(); !got.Ready || got.Models != 1 {
		t.Fatalf("reloaded snapshot = %+v", got)
	}
}

func TestP2PricingRefreshErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"http error", 500, `{}`},
		{"decode error", 200, `not json`},
		{"no opencode models", 200, `{"other":{"models":{"x":{"id":"x"}}}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := PricingStore("", nil)
			store.endpoint = "http://metadata.test/api.json"
			store.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return p2HTTPResponse(tc.status, tc.body), nil
			})}
			if err := store.Refresh(context.Background()); err == nil {
				t.Fatal("Refresh succeeded, want error")
			}
			if store.Snapshot().LastError == "" {
				t.Fatal("Refresh error not recorded in snapshot")
			}
		})
	}
}

func TestP2PricingRefreshClientProviderFallback(t *testing.T) {
	store := PricingStore("", nil)
	store.SetClientProvider(func() []*http.Client { return nil })
	clients := store.refreshClients()
	if len(clients) != 1 || clients[0] != store.client {
		t.Fatalf("refreshClients fallback = %v", clients)
	}
	custom := &http.Client{}
	store.SetClientProvider(func() []*http.Client { return []*http.Client{custom} })
	clients = store.refreshClients()
	if len(clients) != 1 || clients[0] != custom {
		t.Fatalf("refreshClients custom = %v", clients)
	}
}

func TestP2PricingStartRefreshesAndStops(t *testing.T) {
	payload := `{"opencode":{"models":{"m1":{"id":"m1","cost":{"input":0,"output":0}}}}}`
	store := PricingStore("", nil)
	store.endpoint = "http://metadata.test/api.json"
	store.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return p2HTTPResponse(200, payload), nil
	})}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store.Start(ctx)

	waitFor := func(what string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !ready() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitFor("next refresh", func() bool { return store.Snapshot().NextRefresh != nil })
	if snapshot := store.Snapshot(); !snapshot.Ready || snapshot.Models != 1 {
		t.Fatalf("snapshot = %+v", snapshot)
	}

	cancel()
	waitFor("next refresh to clear", func() bool { return store.Snapshot().NextRefresh == nil })
}

func TestP2DecodeMetadataParsing(t *testing.T) {
	payload := `{
		"opencode": {
			"id": "opencode",
			"models": {
				"m1": {"id":"m1","cost":{"input":0,"output":0,"cache_read":0.5,"cache_write":1},"limit":{"context":1000,"input":800,"output":200}},
				"m2": {"id":"m2","deprecated":true,"cost":{"input":1,"output":2}},
				"m3": {"id":"m3","status":"retired"}
			}
		},
		"opencode-zen": {
			"id": "opencode-zen",
			"models": {
				"m1": {"id":"m1","cost":{"input":9,"output":9}},
				"m4": {"id":"m4","retirement_date":"2025-01-01"}
			}
		},
		"opencode-mirror": {
			"id": "other",
			"name": "Other",
			"models": {"ignored": {"id":"ignored"}}
		},
		"random": {
			"models": {"r": {"id":"r"}}
		}
	}`
	prices, err := decodeMetadata([]byte(payload))
	if err != nil {
		t.Fatalf("decodeMetadata: %v", err)
	}
	if len(prices) != 4 {
		t.Fatalf("got %d prices: %+v", len(prices), prices)
	}
	m1 := prices["m1"]
	if m1.Input == nil || *m1.Input != 0 || m1.Output == nil || *m1.Output != 0 {
		t.Fatalf("m1 cost = %+v", m1)
	}
	if m1.CacheRead == nil || *m1.CacheRead != 0.5 || m1.CacheWrite == nil || *m1.CacheWrite != 1 {
		t.Fatalf("m1 cache cost = %+v", m1)
	}
	if m1.ContextWindow != 1000 || m1.MaxInput != 800 || m1.MaxOutput != 200 {
		t.Fatalf("m1 limits = %+v", m1)
	}
	if !prices["m2"].Deprecated || !prices["m3"].Deprecated || !prices["m4"].Deprecated {
		t.Fatalf("deprecation flags = %+v", prices)
	}
	if _, ok := prices["ignored"]; ok {
		t.Fatal("non-opencode provider should be ignored")
	}
	if _, ok := prices["r"]; ok {
		t.Fatal("unrelated provider should be ignored")
	}
}

func TestP2DecodeMetadataErrors(t *testing.T) {
	if _, err := decodeMetadata([]byte(`not json`)); err == nil {
		t.Fatal("invalid JSON should fail")
	}
	if _, err := decodeMetadata([]byte(`{"other":{"models":{"x":{"id":"x"}}}}`)); err == nil {
		t.Fatal("metadata without OpenCode models should fail")
	}
}

func TestP2MetadataProviderRank(t *testing.T) {
	cases := map[string]int{
		"opencode":        0,
		"OpenCode-Zen":    0,
		"opencode_zen":    0,
		"opencode-other":  1,
		"opencode_mirror": 1,
		"random":          2,
	}
	for key, want := range cases {
		if got := metadataProviderRank(key); got != want {
			t.Errorf("metadataProviderRank(%q) = %d, want %d", key, got, want)
		}
	}
}

func TestP2MetadataDeprecated(t *testing.T) {
	cases := []map[string]any{
		{"deprecated": true},
		{"status": "deprecated"},
		{"lifecycle": "RETIRED"},
		{"status": "disabled"},
		{"deprecated_at": "2025-01-01"},
		{"retirement_date": "2025-01-01"},
	}
	for _, model := range cases {
		if !metadataDeprecated(model) {
			t.Errorf("metadataDeprecated(%v) = false", model)
		}
	}
	if metadataDeprecated(map[string]any{"status": "active"}) {
		t.Fatal("active model reported deprecated")
	}
}

func TestP2PricingCacheSaveRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pricing.json")
	now := time.Now().UTC()
	cache := modelMetadataCache{UpdatedAt: now, Models: map[string]Price{
		"m": {ID: "m", Input: float64Ptr(0), Output: float64Ptr(0)},
	}}
	if err := saveMetadataCache(path, cache); err != nil {
		t.Fatalf("saveMetadataCache: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}

	store := PricingStore("", nil)
	store.cachePath = path
	if err := store.loadCache(); err != nil {
		t.Fatalf("loadCache: %v", err)
	}
	if price, ok := store.Price("m"); !ok || price.ID != "m" {
		t.Fatalf("Price(m) = %+v, %v", price, ok)
	}
}

func TestP2NumberPointer(t *testing.T) {
	obj := map[string]any{"a": 1.5, "b": nil, "c": "nope"}
	if got := numberPointer(obj, "a"); got == nil || *got != 1.5 {
		t.Fatalf("numberPointer(a) = %v", got)
	}
	if got := numberPointer(obj, "b"); got != nil {
		t.Fatalf("numberPointer(b) = %v", got)
	}
	if got := numberPointer(obj, "c"); got != nil {
		t.Fatalf("numberPointer(c) = %v", got)
	}
	if got := numberPointer(obj, "missing"); got != nil {
		t.Fatalf("numberPointer(missing) = %v", got)
	}
}
