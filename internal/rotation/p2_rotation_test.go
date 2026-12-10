package rotation

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"opencode2api/internal/config"
)

func newTestManager(t *testing.T, path string, cfg config.RotationConfig) *Manager {
	t.Helper()
	m, err := New(path, cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return m
}

func TestNewMissingFileCreatesGroups(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.json")
	m := newTestManager(t, path, config.RotationConfig{})
	snap := m.Snapshot()
	if len(snap.Groups) != 2 || snap.Groups[0].ID != "sota" || snap.Groups[1].ID != "sweet" {
		t.Fatalf("groups = %#v", snap.Groups)
	}
	if snap.FirstOutputSeconds != 30 {
		t.Errorf("FirstOutputSeconds = %d", snap.FirstOutputSeconds)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("state file not persisted: %v", err)
	}
}

func TestNewInvalidState(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"bad json":         `{not json`,
		"one group":        `{"groups":[{"id":"sota"}]}`,
		"wrong ids":        `{"groups":[{"id":"sweet"},{"id":"sota"}]}`,
		"null first group": `{"groups":[null,{"id":"sweet"}]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name+".json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := New(path, config.RotationConfig{}); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestNewPersistenceFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "state.json")
	if _, err := New(path, config.RotationConfig{}); err == nil {
		t.Fatal("expected persistence error for missing directory")
	}
}

func TestConfigureAppliesOrdersAndCurrent(t *testing.T) {
	cfg := config.RotationConfig{
		SOTA:               config.RotationGroup{Alias: "alpha", Order: []string{"deepseek-v4.1-flash", "glm-5.3"}},
		Sweet:              config.RotationGroup{Alias: "beta", Order: []string{"sweet-a"}},
		FirstOutputSeconds: 12,
	}
	m := newTestManager(t, "", cfg)
	snap := m.Snapshot()
	sota, sweet := snap.Groups[0], snap.Groups[1]
	if sota.Alias != "alpha" || sweet.Alias != "beta" {
		t.Fatalf("aliases = %q, %q", sota.Alias, sweet.Alias)
	}
	if got := sota.Order; len(got) != 2 || got[0] != "deepseek-v4.1-flash" || got[1] != "glm-5.3" {
		t.Fatalf("sota order = %v", got)
	}
	if sota.Current != "deepseek-v4.1-flash" {
		t.Errorf("sota current = %q", sota.Current)
	}
	if snap.FirstOutputSeconds != 12 {
		t.Errorf("FirstOutputSeconds = %d", snap.FirstOutputSeconds)
	}
	gen := sota.Generation

	cfg.SOTA.Order = []string{"glm-5.3", "kimi-k3"}
	m.Configure(cfg)
	snap = m.Snapshot()
	sota = snap.Groups[0]
	if got := sota.Order; len(got) != 3 || got[0] != "glm-5.3" || got[1] != "kimi-k3" || got[2] != "deepseek-v4.1-flash" {
		t.Fatalf("merged order = %v", got)
	}
	if sota.Current != "deepseek-v4.1-flash" {
		t.Errorf("current should stay in order, got %q", sota.Current)
	}
	if sota.Generation <= gen {
		t.Errorf("generation did not grow: %d -> %d", gen, sota.Generation)
	}

	cfg.SOTA.Order = []string{"glm-5.3"}
	m.Configure(cfg)
	snap = m.Snapshot()
	sota = snap.Groups[0]
	if got := sota.Order; len(got) != 3 || got[0] != "glm-5.3" || got[1] != "kimi-k3" || got[2] != "deepseek-v4.1-flash" {
		t.Fatalf("order after shrink = %v", got)
	}
	if sota.Current != "deepseek-v4.1-flash" {
		t.Errorf("current should remain in appended order, got %q", sota.Current)
	}
}

func TestConfigureMovesCurrentOutsideOrder(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.json")
	body := `{"groups":[{"id":"sota","order":["alpha","beta"],"current":"gamma"},{"id":"sweet"}]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, path, config.RotationConfig{})
	snap := m.Snapshot()
	if snap.Groups[0].Current != config.SOTAModels[0] {
		t.Errorf("current = %q, want %q", snap.Groups[0].Current, config.SOTAModels[0])
	}
	if !slices.Contains(snap.Groups[0].Order, "alpha") || !slices.Contains(snap.Groups[0].Order, "beta") {
		t.Errorf("old order not preserved: %v", snap.Groups[0].Order)
	}
}

func TestSyncFiltersAndAppends(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	m.Sync(map[string]bool{
		"deepseek-v4.1-flash": true,
		"glm-5.3":             true,
		"glm-5.3-flash":       true,
		"alpha":               true,
	})
	snap := m.Snapshot()
	sota, sweet := snap.Groups[0], snap.Groups[1]
	if len(sota.Available) != 2 || !sota.Available["deepseek-v4.1-flash"] || !sota.Available["glm-5.3"] {
		t.Errorf("sota available = %#v", sota.Available)
	}
	if len(sweet.Available) != 2 || !sweet.Available["glm-5.3-flash"] || !sweet.Available["alpha"] {
		t.Errorf("sweet available = %#v", sweet.Available)
	}
	if got := sweet.Order; len(got) != 2 || got[0] != "glm-5.3-flash" || got[1] != "alpha" {
		t.Errorf("sweet order = %v", got)
	}
	if sweet.Current != "glm-5.3-flash" {
		t.Errorf("sweet current = %q", sweet.Current)
	}

	m.Sync(map[string]bool{"deepseek-v4.1-flash": true})
	snap = m.Snapshot()
	sota, sweet = snap.Groups[0], snap.Groups[1]
	if len(sota.Available) != 1 || sota.Available["glm-5.3"] {
		t.Errorf("sota available not replaced: %#v", sota.Available)
	}
	if len(sweet.Available) != 0 {
		t.Errorf("sweet available not replaced: %#v", sweet.Available)
	}
	if len(sweet.Order) != 2 {
		t.Errorf("sweet order should be preserved: %v", sweet.Order)
	}
}

func TestSelectSwitchesUnusableCurrent(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	m.Sync(map[string]bool{"glm-5.3": true, "kimi-k3": true})
	token, ok := m.Select("sota", nil)
	if !ok || token.Model != "glm-5.3" || token.Group != "sota" {
		t.Fatalf("Select = %#v, %v", token, ok)
	}
	snap := m.Snapshot()
	if snap.Groups[0].Current != "glm-5.3" {
		t.Errorf("current = %q, want glm-5.3", snap.Groups[0].Current)
	}
	if len(snap.Groups[0].Switches) != 1 || snap.Groups[0].Switches[0].To != "glm-5.3" {
		t.Errorf("switches = %#v", snap.Groups[0].Switches)
	}

	token, ok = m.Select("sota", map[string]bool{"glm-5.3": true})
	if !ok || token.Model != "kimi-k3" {
		t.Fatalf("visited select = %#v, %v", token, ok)
	}
	if got := m.Snapshot().Groups[0].Current; got != "glm-5.3" {
		t.Errorf("request-local skip changed current to %q", got)
	}

	if _, ok := m.Select("sota", map[string]bool{"glm-5.3": true, "kimi-k3": true}); ok {
		t.Error("Select should fail when all visited")
	}
	if _, ok := m.Select("unknown", nil); ok {
		t.Error("Select accepted unknown group")
	}
}

func TestFailPausesAndSwitches(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	m.Sync(map[string]bool{"deepseek-v4.1-flash": true, "glm-5.3": true})
	token, ok := m.Select("sota", nil)
	if !ok || token.Model != "deepseek-v4.1-flash" {
		t.Fatalf("Select = %#v, %v", token, ok)
	}
	m.Fail(token, time.Minute, "boom")
	snap := m.Snapshot()
	g := snap.Groups[0]
	if !g.Paused["deepseek-v4.1-flash"].After(time.Now()) {
		t.Errorf("model not paused: %#v", g.Paused)
	}
	if g.Current != "glm-5.3" {
		t.Errorf("current = %q, want glm-5.3", g.Current)
	}
	if len(g.Switches) != 1 || g.Switches[0].From != "deepseek-v4.1-flash" || g.Switches[0].To != "glm-5.3" {
		t.Errorf("switches = %#v", g.Switches)
	}
}

func TestFailStaleGenerationDoesNotSwitch(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	m.Sync(map[string]bool{"deepseek-v4.1-flash": true, "glm-5.3": true})
	token, _ := m.Select("sota", nil)
	if err := m.Manual("sota", "glm-5.3"); err != nil {
		t.Fatalf("Manual: %v", err)
	}
	m.Fail(token, time.Minute, "stale")
	snap := m.Snapshot()
	if snap.Groups[0].Current != "glm-5.3" {
		t.Errorf("stale fail changed current to %q", snap.Groups[0].Current)
	}
	if !snap.Groups[0].Paused["deepseek-v4.1-flash"].After(time.Now()) {
		t.Error("stale fail did not pause the model")
	}
}

func TestFailWithoutNextBumpsGenerationOnly(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	m.Sync(map[string]bool{"deepseek-v4.1-flash": true})
	token, ok := m.Select("sota", nil)
	if !ok {
		t.Fatal("Select failed")
	}
	gen := token.Generation
	m.Fail(token, time.Minute, "boom")
	snap := m.Snapshot()
	g := snap.Groups[0]
	if g.Current != "deepseek-v4.1-flash" {
		t.Errorf("current = %q", g.Current)
	}
	if len(g.Switches) != 0 {
		t.Errorf("unexpected switches = %#v", g.Switches)
	}
	if g.Generation <= gen {
		t.Errorf("generation did not grow: %d -> %d", gen, g.Generation)
	}
}

func TestFailNeverShortensPause(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	m.Sync(map[string]bool{"deepseek-v4.1-flash": true})
	token, _ := m.Select("sota", nil)
	m.Fail(token, time.Hour, "long")
	long := m.Snapshot().Groups[0].Paused["deepseek-v4.1-flash"]
	m.Fail(token, time.Minute, "short")
	short := m.Snapshot().Groups[0].Paused["deepseek-v4.1-flash"]
	if short.Before(long) {
		t.Errorf("pause shortened: %v -> %v", long, short)
	}
}

func TestModelUsable(t *testing.T) {
	g := &Group{
		Available: map[string]bool{"a": true},
		Paused:    map[string]time.Time{"a": time.Now().Add(time.Hour)},
	}
	if modelUsable(g, "a") {
		t.Error("paused model reported usable")
	}
	g.Paused["a"] = time.Now().Add(-time.Hour)
	if !modelUsable(g, "a") {
		t.Error("expired pause still blocks")
	}
	g.Available["a"] = false
	if modelUsable(g, "a") {
		t.Error("unavailable model reported usable")
	}
}

func TestManual(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	m.Sync(map[string]bool{"glm-5.3": true, "kimi-k3": true})
	if err := m.Manual("sota", "glm-5.3"); err != nil {
		t.Fatalf("Manual: %v", err)
	}
	snap := m.Snapshot()
	if snap.Groups[0].Current != "glm-5.3" {
		t.Errorf("current = %q", snap.Groups[0].Current)
	}
	if len(snap.Groups[0].Switches) != 1 || snap.Groups[0].Switches[0].Reason != "管理员手动切换" {
		t.Errorf("switches = %#v", snap.Groups[0].Switches)
	}

	if err := m.Manual("sota", "qwen3.8-max"); err == nil {
		t.Error("Manual accepted unavailable model")
	}
	if err := m.Manual("sota", "nope"); err == nil {
		t.Error("Manual accepted model outside order")
	}
	if err := m.Manual("unknown", "glm-5.3"); err == nil {
		t.Error("Manual accepted unknown group")
	}
}

func TestManualLiftsPause(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	m.Sync(map[string]bool{"deepseek-v4.1-flash": true, "glm-5.3": true})
	token, _ := m.Select("sota", nil)
	m.Fail(token, time.Hour, "boom")
	if _, ok := m.Snapshot().Groups[0].Paused["deepseek-v4.1-flash"]; !ok {
		t.Fatal("model not paused")
	}
	if err := m.Manual("sota", "deepseek-v4.1-flash"); err != nil {
		t.Fatalf("Manual: %v", err)
	}
	if _, ok := m.Snapshot().Groups[0].Paused["deepseek-v4.1-flash"]; ok {
		t.Error("Manual did not lift pause")
	}
}

func TestManualPersistenceFailure(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.json")
	m := newTestManager(t, path, config.RotationConfig{})
	m.Sync(map[string]bool{"glm-5.3": true})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := m.Manual("sota", "glm-5.3"); err == nil {
		t.Fatal("expected persistence failure")
	}
	if m.Snapshot().PersistenceError == "" {
		t.Error("PersistenceError not set")
	}
}

func TestRecordKeepsLatestHundred(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	for i := 0; i < 105; i++ {
		m.Record(Attempt{Request: fmt.Sprint(i)})
	}
	snap := m.Snapshot()
	if len(snap.Attempts) != 100 {
		t.Fatalf("attempts = %d", len(snap.Attempts))
	}
	if snap.Attempts[0].Request != "5" || snap.Attempts[99].Request != "104" {
		t.Errorf("attempt window = %q..%q", snap.Attempts[0].Request, snap.Attempts[99].Request)
	}
	for _, a := range snap.Attempts {
		if a.Time.IsZero() {
			t.Error("Record did not stamp Time")
			break
		}
	}
}

func TestSnapshotIsDeepCopy(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	m.Sync(map[string]bool{"glm-5.3": true})
	snap := m.Snapshot()
	snap.Groups[0].Order[0] = "mutated"
	snap.Groups[0].Available["injected"] = true
	again := m.Snapshot()
	if again.Groups[0].Order[0] == "mutated" {
		t.Error("snapshot shares order slice")
	}
	if again.Groups[0].Available["injected"] {
		t.Error("snapshot shares available map")
	}
}

func TestGroupID(t *testing.T) {
	m := newTestManager(t, "", config.RotationConfig{})
	if got := m.GroupID("sota"); got != "sota" {
		t.Errorf("GroupID(sota) = %q", got)
	}
	if got := m.GroupID("sweet"); got != "sweet" {
		t.Errorf("GroupID(sweet) = %q", got)
	}
	if got := m.GroupID("nope"); got != "" {
		t.Errorf("GroupID(nope) = %q", got)
	}
}

func TestPersistenceRoundTrip(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.json")
	cfg := config.RotationConfig{}
	m := newTestManager(t, path, cfg)
	m.Sync(map[string]bool{"glm-5.3": true, "kimi-k3": true})
	if err := m.Manual("sota", "kimi-k3"); err != nil {
		t.Fatalf("Manual: %v", err)
	}
	m.Record(Attempt{Request: "r1", Model: "kimi-k3"})

	reloaded := newTestManager(t, path, cfg)
	snap := reloaded.Snapshot()
	if snap.Groups[0].Current != "kimi-k3" {
		t.Errorf("reloaded current = %q", snap.Groups[0].Current)
	}
	if !snap.Groups[0].Available["glm-5.3"] || !snap.Groups[0].Available["kimi-k3"] {
		t.Errorf("reloaded available = %#v", snap.Groups[0].Available)
	}
	if len(snap.Attempts) != 1 || snap.Attempts[0].Request != "r1" {
		t.Errorf("reloaded attempts = %#v", snap.Attempts)
	}
}
