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

func TestP2AvailabilityStoreLoadAndMigration(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "availability.json")
	items := map[string]Availability{
		"legacy": {Model: "legacy", Disabled: true, ProbeVersion: 0, Reason: "old"},
		"manual": {Model: "manual", Reason: "manually_enabled"},
		"keep":   {Model: "keep", Disabled: true, ProbeVersion: 1, Reason: "model_unavailable"},
	}
	data, err := json.Marshal(items)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	writeP2File(t, path, string(data))

	store, err := AvailabilityStore(path)
	if err != nil {
		t.Fatalf("AvailabilityStore: %v", err)
	}
	legacy := store.Get("legacy")
	if legacy.Disabled || legacy.Reason != "legacy_probe_recheck" || !legacy.NextCheck.IsZero() {
		t.Fatalf("legacy record not migrated: %+v", legacy)
	}
	if !store.Get("manual").Manual {
		t.Fatal("manually_enabled record should be migrated to manual")
	}
	if !store.Disabled("keep") {
		t.Fatal("current disabled record should stay disabled")
	}
	if store.Disabled("missing") {
		t.Fatal("unknown model should be enabled")
	}
	if got := store.Get("missing"); got.Model != "missing" || got.Disabled {
		t.Fatalf("Get(missing) = %+v", got)
	}
}

func TestP2AvailabilityStoreErrorsAndEmpty(t *testing.T) {
	dir := t.TempDir()
	if store, err := AvailabilityStore(filepath.Join(dir, "missing.json")); err != nil || store == nil {
		t.Fatalf("missing file: %v", err)
	}

	bad := filepath.Join(dir, "bad.json")
	writeP2File(t, bad, "{not json")
	if _, err := AvailabilityStore(bad); err == nil {
		t.Fatal("malformed file should fail")
	}

	if store, err := AvailabilityStore(""); err != nil || store == nil {
		t.Fatalf("in-memory store: %v", err)
	}
}

func TestP2AvailabilitySetManualAndRestore(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "availability.json")
	store, err := AvailabilityStore(path)
	if err != nil {
		t.Fatalf("AvailabilityStore: %v", err)
	}
	now := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)

	if err := store.SetManual("m", true, now); err != nil {
		t.Fatalf("SetManual: %v", err)
	}
	item := store.Get("m")
	if !item.Manual || item.Disabled || item.Reason != "manually_enabled" || item.Generation != 1 {
		t.Fatalf("manual item = %+v", item)
	}
	if !item.NextCheck.Equal(now.Add(FreeModelCheckInterval)) {
		t.Fatalf("NextCheck = %v", item.NextCheck)
	}

	if err := store.SetManual("m", true, now); err != nil {
		t.Fatalf("no-op SetManual: %v", err)
	}
	if got := store.Get("m"); got.Generation != 1 {
		t.Fatalf("no-op bumped generation: %+v", got)
	}
	if err := store.Restore("m", now); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := store.Get("m"); got.Generation != 1 {
		t.Fatalf("Restore on a manual model bumped generation: %+v", got)
	}

	if err := store.SetManual("m", false, now); err != nil {
		t.Fatalf("disable manual: %v", err)
	}
	item = store.Get("m")
	if item.Manual || item.Reason != "auto_probe" || !item.NextCheck.IsZero() || item.Generation != 2 {
		t.Fatalf("automatic item = %+v", item)
	}

	reloaded, err := AvailabilityStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := reloaded.Get("m"); got.Manual || got.Generation != 0 {
		t.Fatalf("reloaded item = %+v", got)
	}
}

func TestP2AvailabilityRecord(t *testing.T) {
	store, err := AvailabilityStore("")
	if err != nil {
		t.Fatalf("AvailabilityStore: %v", err)
	}
	now := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)

	if err := store.Record("m", 0, false, "model_unavailable", "chan", now, EffortProbe{}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	item := store.Get("m")
	if !item.Disabled || item.Reason != "model_unavailable" || item.ProbeVersion != 1 {
		t.Fatalf("disabled item = %+v", item)
	}
	if !item.NextCheck.Equal(now.Add(FailedModelCheckInterval)) {
		t.Fatalf("NextCheck = %v", item.NextCheck)
	}

	later := now.Add(25 * time.Hour)
	if err := store.Record("m", 0, false, "timeout", "chan", later, EffortProbe{}); err != nil {
		t.Fatalf("inconclusive Record: %v", err)
	}
	item = store.Get("m")
	if !item.Disabled || item.Reason != "model_unavailable" {
		t.Fatalf("inconclusive recheck cleared disable evidence: %+v", item)
	}
	if !item.NextCheck.Equal(later.Add(FailedModelCheckInterval)) {
		t.Fatalf("inconclusive NextCheck = %v", item.NextCheck)
	}

	if err := store.Record("m", 0, true, "ok", "chan", later, EffortProbe{Effort: "high", Protocol: "chat"}); err != nil {
		t.Fatalf("success Record: %v", err)
	}
	item = store.Get("m")
	if item.Disabled || item.AutoEffort.Effort != "high" || item.AutoEffort.Protocol != "chat" {
		t.Fatalf("success item = %+v", item)
	}
	if !item.NextCheck.Equal(later.Add(FreeModelCheckInterval)) {
		t.Fatalf("success NextCheck = %v", item.NextCheck)
	}

	if err := store.Record("m", 0, true, "ok", "chan", later, EffortProbe{Reset: true}); err != nil {
		t.Fatalf("reset Record: %v", err)
	}
	if got := store.Get("m"); got.AutoEffort != (EffortProbe{}) || !got.EffortCheckedAt.IsZero() {
		t.Fatalf("effort not reset: %+v", got)
	}

	if err := store.Record("m", 99, false, "model_unavailable", "chan", later, EffortProbe{}); err != nil {
		t.Fatalf("stale generation Record: %v", err)
	}
	if store.Get("m").Disabled {
		t.Fatal("stale generation result should be dropped")
	}
}

func TestP2AvailabilityRecordManualFreeze(t *testing.T) {
	store, err := AvailabilityStore("")
	if err != nil {
		t.Fatalf("AvailabilityStore: %v", err)
	}
	now := time.Now().UTC()
	if err := store.SetManual("m", true, now); err != nil {
		t.Fatalf("SetManual: %v", err)
	}
	if err := store.Record("m", 1, false, "model_unavailable", "chan", now, EffortProbe{}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if got := store.Get("m"); got.Disabled || got.Reason != "manually_enabled" {
		t.Fatalf("manual record was overwritten: %+v", got)
	}
}

func TestP2AvailabilityRecordPassiveObservation(t *testing.T) {
	store, err := AvailabilityStore("")
	if err != nil {
		t.Fatalf("AvailabilityStore: %v", err)
	}
	now := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)

	if err := store.RecordPassiveObservation("m", true, 200, "", "chan", now); err != nil {
		t.Fatalf("RecordPassiveObservation: %v", err)
	}
	item := store.Get("m")
	if item.Disabled || item.Reason != "passive_traffic_succeeded" {
		t.Fatalf("success item = %+v", item)
	}
	if !item.NextCheck.Equal(now.Add(FreeModelCheckInterval)) {
		t.Fatalf("NextCheck = %v", item.NextCheck)
	}

	if err := store.RecordPassiveObservation("m", false, 500, "server error", "chan", now); err != nil {
		t.Fatalf("RecordPassiveObservation: %v", err)
	}
	if store.Get("m").Disabled {
		t.Fatal("generic 500 should not disable a model")
	}

	if err := store.RecordPassiveObservation("m", false, 404, "model_not_found", "chan", now); err != nil {
		t.Fatalf("RecordPassiveObservation: %v", err)
	}
	item = store.Get("m")
	if !item.Disabled || item.Reason != "model_unavailable" {
		t.Fatalf("authoritative failure item = %+v", item)
	}
	if !item.NextCheck.Equal(now.Add(FailedModelCheckInterval)) {
		t.Fatalf("NextCheck = %v", item.NextCheck)
	}
}

func TestP2AvailabilityPassiveObservationManualFreeze(t *testing.T) {
	store, err := AvailabilityStore("")
	if err != nil {
		t.Fatalf("AvailabilityStore: %v", err)
	}
	now := time.Now().UTC()
	if err := store.SetManual("m", true, now); err != nil {
		t.Fatalf("SetManual: %v", err)
	}
	if err := store.RecordPassiveObservation("m", false, 404, "model_not_found", "chan", now); err != nil {
		t.Fatalf("RecordPassiveObservation: %v", err)
	}
	if got := store.Get("m"); got.Disabled {
		t.Fatalf("manual model disabled by passive traffic: %+v", got)
	}
}

func TestP2IsModelUnavailableReason(t *testing.T) {
	trueCases := []struct {
		status int
		body   string
	}{
		{400, "model_not_found"},
		{404, "unknown model: gpt-x"},
		{410, "model has been retired"},
		{422, "model is no longer available"},
		{400, "MODEL_DEPRECATED"},
		{404, "model does not exist"},
		{400, "model_not_available"},
		{400, "model_retired"},
	}
	for _, tc := range trueCases {
		if !IsModelUnavailableReason(tc.status, tc.body) {
			t.Errorf("IsModelUnavailableReason(%d, %q) = false", tc.status, tc.body)
		}
	}
	falseCases := []struct {
		status int
		body   string
	}{
		{500, "model_not_found"},
		{429, "model_not_found"},
		{400, "bad request"},
		{404, "not found"},
	}
	for _, tc := range falseCases {
		if IsModelUnavailableReason(tc.status, tc.body) {
			t.Errorf("IsModelUnavailableReason(%d, %q) = true", tc.status, tc.body)
		}
	}
}

func TestP2AvailabilityScheduleSweep(t *testing.T) {
	store, err := AvailabilityStore("")
	if err != nil {
		t.Fatalf("AvailabilityStore: %v", err)
	}
	now := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := store.Record("auto", 0, true, "ok", "", now, EffortProbe{}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := store.SetManual("manual", true, now); err != nil {
		t.Fatalf("SetManual: %v", err)
	}

	if err := store.ScheduleSweep(); err != nil {
		t.Fatalf("ScheduleSweep: %v", err)
	}
	if !store.Get("auto").NextCheck.IsZero() {
		t.Fatal("automatic model was not scheduled for a sweep")
	}
	if store.Get("manual").NextCheck.IsZero() {
		t.Fatal("manual model should keep its schedule")
	}
}

func TestP2CatalogAvailabilityIntegration(t *testing.T) {
	store, err := AvailabilityStore("")
	if err != nil {
		t.Fatalf("AvailabilityStore: %v", err)
	}
	if err := store.Record("disabled-model", 0, false, "model_unavailable", "", time.Now().UTC(), EffortProbe{}); err != nil {
		t.Fatalf("Record: %v", err)
	}

	c := Catalog(config.TierZen, nil)
	c.SetAvailabilityStore(store)
	c.ReplaceWithCapabilities([]string{"disabled-model"}, nil, map[config.Tier]map[string]wire.Protocol{
		config.TierZen: {"disabled-model": wire.Chat},
	}, nil, nil)

	if _, err := c.Route("disabled-model", true, false, false); err == nil {
		t.Fatal("Route should reject a disabled model")
	}
	if _, err := c.RouteForTier("disabled-model", config.TierZen, true, false); err == nil {
		t.Fatal("RouteForTier should reject a disabled model")
	}
	routes, _ := c.AvailableModels(true, false, false)
	if len(routes) != 0 {
		t.Fatalf("AvailableModels exposed a disabled model: %v", routes)
	}
}

func TestP2AvailabilitySavePermissions(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "availability.json")
	store, err := AvailabilityStore(path)
	if err != nil {
		t.Fatalf("AvailabilityStore: %v", err)
	}
	if err := store.SetManual("m", true, time.Now().UTC()); err != nil {
		t.Fatalf("SetManual: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("availability file mode = %v, want no group/other access", info.Mode().Perm())
	}
}
