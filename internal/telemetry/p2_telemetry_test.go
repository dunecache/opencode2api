package telemetry

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"opencode2api/internal/config"
	"opencode2api/internal/protocol"
)

func testRedactor(secrets ...string) *config.Redactor {
	r := config.SecretRedactor()
	r.Replace(config.Config{ServerKeys: secrets})
	return r
}

func TestMetaFromRequest(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://example.test/x", nil)
	if MetaFromRequest(r) != nil {
		t.Error("expected nil meta")
	}
	if MetaFromContext(r.Context()) != nil {
		t.Error("expected nil meta from context")
	}
	meta := &RequestMeta{Model: "m1"}
	r = r.WithContext(WithRequestMeta(r.Context(), meta))
	if got := MetaFromRequest(r); got != meta {
		t.Errorf("MetaFromRequest = %#v, want %#v", got, meta)
	}
	if got := MetaFromContext(r.Context()); got != meta {
		t.Errorf("MetaFromContext = %#v, want %#v", got, meta)
	}
}

func TestLogHubRingBuffer(t *testing.T) {
	hub := LogHub(10)
	if len(hub.buffer) != 100 {
		t.Fatalf("capacity = %d, want 100", len(hub.buffer))
	}
	for i := 1; i <= 150; i++ {
		hub.Publish(LogEvent{Message: fmt.Sprint(i)})
	}
	events, gap := hub.Recent(0, 0)
	if len(events) != 100 {
		t.Fatalf("events = %d", len(events))
	}
	if events[0].Sequence != 51 || events[99].Sequence != 150 {
		t.Errorf("sequences = %d..%d", events[0].Sequence, events[99].Sequence)
	}
	if gap {
		t.Error("unexpected gap for after=0")
	}
	events, gap = hub.Recent(50, 10)
	if len(events) != 10 || events[0].Sequence != 141 || events[9].Sequence != 150 {
		t.Errorf("limited events = %#v", events)
	}
	if gap {
		t.Error("unexpected gap for after=50")
	}
	_, gap = hub.Recent(40, 0)
	if !gap {
		t.Error("expected gap for after=40")
	}
}

func TestLogHubResize(t *testing.T) {
	hub := LogHub(100)
	for i := 1; i <= 150; i++ {
		hub.Publish(LogEvent{Message: fmt.Sprint(i)})
	}
	hub.Resize(120)
	if len(hub.buffer) != 120 {
		t.Fatalf("capacity = %d", len(hub.buffer))
	}
	events, _ := hub.Recent(0, 0)
	if len(events) != 100 || events[0].Sequence != 51 || events[99].Sequence != 150 {
		t.Fatalf("after grow = %d events %d..%d", len(events), events[0].Sequence, events[len(events)-1].Sequence)
	}
	hub.Resize(10)
	if len(hub.buffer) != 100 {
		t.Fatalf("capacity = %d, want clamp to 100", len(hub.buffer))
	}
	events, _ = hub.Recent(0, 0)
	if len(events) != 100 || events[0].Sequence != 51 || events[99].Sequence != 150 {
		t.Fatalf("after shrink = %d events", len(events))
	}
	hub.Resize(100)
	if len(hub.buffer) != 100 {
		t.Fatalf("no-op resize changed capacity to %d", len(hub.buffer))
	}
}

func TestLogHubSubscribe(t *testing.T) {
	hub := LogHub(100)
	ch, cancel := hub.Subscribe()
	hub.Publish(LogEvent{Message: "one"})
	select {
	case event := <-ch:
		if event.Sequence != 1 || event.Message != "one" {
			t.Errorf("event = %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("subscriber did not receive event")
	}
	cancel()
	hub.Publish(LogEvent{Message: "two"})
	select {
	case event := <-ch:
		t.Errorf("received event after cancel: %#v", event)
	default:
	}
}

func TestLogHubSlowSubscriberDrops(t *testing.T) {
	hub := LogHub(100)
	_, cancel := hub.Subscribe()
	defer cancel()
	for i := 0; i < 300; i++ {
		hub.Publish(LogEvent{Message: fmt.Sprint(i)})
	}
	if len(hub.subscribers) != 1 {
		t.Fatalf("subscribers = %d", len(hub.subscribers))
	}
	for _, sub := range hub.subscribers {
		if got := len(sub.ch); got != 128 {
			t.Errorf("buffered events = %d, want 128", got)
		}
	}
}

func TestStructuredLoggerRedacts(t *testing.T) {
	hub := LogHub(100)
	var buf bytes.Buffer
	level := new(slog.LevelVar)
	level.Set(slog.LevelDebug)
	logger := structuredLogger(&buf, level, hub, testRedactor("sk-test"))

	logger.Info("hello sk-test",
		"component", "http",
		"authorization", "Bearer sk-test",
		slog.Group("nested", slog.Group("g", "secret", "sk-test")),
		"count", 42,
	)
	events, _ := hub.Recent(0, 0)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	event := events[0]
	if strings.Contains(event.Message, "sk-test") {
		t.Errorf("message not redacted: %q", event.Message)
	}
	if event.Component != "http" {
		t.Errorf("component = %q", event.Component)
	}
	if event.Level != "info" {
		t.Errorf("level = %q", event.Level)
	}
	if got := event.Fields["authorization"]; got != "***" {
		t.Errorf("authorization = %#v", got)
	}
	if _, ok := event.Fields["component"]; ok {
		t.Error("component should be removed from fields")
	}
	if got := event.Fields["nested.g.secret"]; got != "***" {
		t.Errorf("nested secret = %#v", got)
	}
	if got := event.Fields["count"]; got != int64(42) {
		t.Errorf("count = %#v", got)
	}
	if strings.Contains(buf.String(), "sk-test") {
		t.Errorf("output contains secret: %s", buf.String())
	}

	bound := logger.With("session_token", "sk-test")
	bound.Info("bound")
	events, _ = hub.Recent(1, 0)
	if len(events) != 1 || events[0].Fields["session_token"] != "***" {
		t.Errorf("bound fields = %#v", events)
	}
}

func TestConsoleLoggerRendersReadableLine(t *testing.T) {
	hub := LogHub(100)
	var buf bytes.Buffer
	level := new(slog.LevelVar)
	level.Set(slog.LevelDebug)
	logger := structuredLoggerFormat(&buf, level, hub, testRedactor("sk-test"), "text", false)

	logger.Warn("OpenCode capability catalog refresh failed",
		"component", "models",
		"event", "capability_refresh_failed",
		"error", errors.New(`Get "https://models.opencode.ai/api.json": dial tcp 104.18.10.66:443: i/o timeout`),
	)

	line := buf.String()
	if !strings.Contains(line, "WARN ") {
		t.Errorf("missing level: %q", line)
	}
	if !strings.Contains(line, "[models]") {
		t.Errorf("missing component: %q", line)
	}
	if !strings.Contains(line, "event=capability_refresh_failed") {
		t.Errorf("missing event: %q", line)
	}
	if strings.Contains(line, "104.18.10.66") {
		t.Errorf("raw address leaked into console: %q", line)
	}
	if !strings.Contains(line, "models.opencode.ai: timed out (i/o timeout)") {
		t.Errorf("error not humanized: %q", line)
	}
	events, _ := hub.Recent(0, 0)
	if len(events) != 1 || !strings.Contains(fmt.Sprint(events[0].Fields["error"]), "dial tcp") {
		t.Errorf("hub should keep the raw error: %#v", events)
	}
}

func TestConsoleLoggerGroupsAndRedacts(t *testing.T) {
	hub := LogHub(100)
	var buf bytes.Buffer
	level := new(slog.LevelVar)
	level.Set(slog.LevelDebug)
	logger := structuredLoggerFormat(&buf, level, hub, testRedactor("sk-test"), "text", false)

	logger.With("component", "gateway").WithGroup("upstream").
		Info("dialing sk-test", "host", "example.test", "authorization", "Bearer sk-test")

	line := buf.String()
	if !strings.Contains(line, "[gateway]") {
		t.Errorf("missing component: %q", line)
	}
	if !strings.Contains(line, "upstream.host=example.test") {
		t.Errorf("missing grouped field: %q", line)
	}
	if strings.Contains(line, "sk-test") {
		t.Errorf("secret leaked: %q", line)
	}
	if !strings.Contains(line, "upstream.authorization=***") {
		t.Errorf("missing mask: %q", line)
	}
}

func TestConsoleFormatSelection(t *testing.T) {
	tests := map[string]struct {
		format string
		tty    bool
		want   bool
	}{
		"json":       {"json", true, false},
		"text":       {"text", false, true},
		"auto tty":   {"auto", true, true},
		"auto pipe":  {"auto", false, false},
		"unset tty":  {"", true, true},
		"unset pipe": {"", false, false},
	}
	for name, test := range tests {
		if got := consoleFormat(test.format, test.tty); got != test.want {
			t.Errorf("%s: consoleFormat(%q, %v) = %v, want %v", name, test.format, test.tty, got, test.want)
		}
	}
}

func TestHumanizeError(t *testing.T) {
	tests := map[string]string{
		`Get "https://models.opencode.ai/api.json": dial tcp 104.18.10.66:443: i/o timeout`: "models.opencode.ai: timed out (i/o timeout)",
		`Get "https://api.example.test/x": context deadline exceeded`:                       "api.example.test: timed out (deadline exceeded)",
		`dial tcp 10.0.0.1:443: connect: connection refused`:                                "connection refused",
		`lookup missing.test: no such host`:                                                 "host not found",
		`synthetic failure`:                                                                 "synthetic failure",
	}
	for input, want := range tests {
		if got := humanizeError(input); got != want {
			t.Errorf("humanizeError(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSensitiveLogKey(t *testing.T) {
	tests := map[string]bool{
		"authorization":       true,
		"api-key":             true,
		"api_key":             true,
		"accessToken":         true,
		"refresh-token":       true,
		"password":            true,
		"client_secret":       true,
		"cookie":              true,
		"token":               true,
		"bearer":              true,
		"jwt":                 true,
		"model":               false,
		"component":           false,
		"tokens_total":        false,
		"private_key":         true,
		"my.credential.value": true,
	}
	for key, want := range tests {
		if got := sensitiveLogKey(key); got != want {
			t.Errorf("sensitiveLogKey(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestSanitizeLogAttrAny(t *testing.T) {
	redactor := testRedactor("sk-test")
	attr := sanitizeLogAttr(redactor, slog.Any("err", errors.New("boom sk-test")))
	if got := attr.Value.String(); strings.Contains(got, "sk-test") {
		t.Errorf("error not redacted: %q", got)
	}
	attr = sanitizeLogAttr(redactor, slog.Any("data", map[string]any{"api_key": "sk-test", "ok": "sk-test"}))
	encoded := fmt.Sprint(attr.Value.Any())
	if strings.Contains(encoded, "sk-test") {
		t.Errorf("map not redacted: %s", encoded)
	}
	if !strings.Contains(encoded, "***") {
		t.Errorf("map missing mask: %s", encoded)
	}
}

func TestSetLogLevel(t *testing.T) {
	tests := map[string]slog.Level{
		"debug":   slog.LevelDebug,
		"warn":    slog.LevelWarn,
		"error":   slog.LevelError,
		"info":    slog.LevelInfo,
		"unknown": slog.LevelInfo,
		"":        slog.LevelInfo,
	}
	for value, want := range tests {
		level := new(slog.LevelVar)
		SetLogLevel(level, value)
		if got := level.Level(); got != want {
			t.Errorf("SetLogLevel(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestRecoverMiddleware(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	server := httptest.NewServer(Recover(logger, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})))
	defer server.Close()

	resp, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("status = %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), "internal server error") {
		t.Errorf("body = %s", body)
	}
	if got := resp.Header.Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Errorf("content type = %q", got)
	}
}

func TestRecoverPassesThrough(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	server := httptest.NewServer(Recover(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	defer server.Close()
	resp, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("status = %d", resp.StatusCode)
	}
}

func TestMonitorEmptySnapshot(t *testing.T) {
	m := Monitor()
	snap := m.Snapshot()
	if snap.Lifetime.Total != 0 || snap.Window.Total != 0 {
		t.Errorf("unexpected totals: %#v %#v", snap.Lifetime, snap.Window)
	}
	if len(snap.Series) != 60 {
		t.Errorf("series = %d, want 60", len(snap.Series))
	}
	if snap.Usage.Lifetime.Models == nil || snap.Usage.Lifetime.Tiers == nil || snap.Usage.Lifetime.Sessions == nil || snap.Usage.Lifetime.ServerKeys == nil {
		t.Errorf("usage maps not allocated: %#v", snap.Usage.Lifetime)
	}
	if snap.Upstream.Lifetime.Tiers == nil || snap.Upstream.Lifetime.Channels == nil || snap.Upstream.Lifetime.Keys == nil {
		t.Errorf("attempt maps not allocated: %#v", snap.Upstream.Lifetime)
	}
	if snap.UptimeSeconds < 0 {
		t.Errorf("uptime = %d", snap.UptimeSeconds)
	}
}

func TestRecordSuccessAndError(t *testing.T) {
	m := Monitor()
	m.Record("/v1/chat/completions", 200, 120*time.Millisecond, &RequestMeta{
		Model: "m1", Tier: "go", Usage: protocol.Usage{Input: 10, Output: 5, Total: 15}, UsageReported: true,
		Request: "r1", Session: "s1", ServerKeyID: "k1", Channel: "go-key", KeyID: "up1", Attempts: 1,
	})
	m.Record("/unknown", 500, 2*time.Second, nil)

	snap := m.Snapshot()
	if snap.Lifetime.Total != 2 || snap.Lifetime.Success != 1 || snap.Lifetime.Errors != 1 {
		t.Errorf("lifetime = %#v", snap.Lifetime)
	}
	if snap.Lifetime.SuccessRate != 0.5 {
		t.Errorf("success rate = %v", snap.Lifetime.SuccessRate)
	}
	if snap.Window.Total != 2 || snap.Window.Success != 1 || snap.Window.Errors != 1 {
		t.Errorf("window = %#v", snap.Window)
	}
	if snap.Endpoints["/v1/chat/completions"] != 1 || snap.Endpoints["other"] != 1 {
		t.Errorf("endpoints = %#v", snap.Endpoints)
	}
	if snap.Statuses["200"] != 1 || snap.Statuses["500"] != 1 {
		t.Errorf("statuses = %#v", snap.Statuses)
	}
	usage := snap.Usage.Lifetime
	if usage.Requests != 1 || usage.Reported != 1 || usage.Coverage != 1 {
		t.Errorf("usage = %#v", usage)
	}
	if usage.Tokens.Input != 10 || usage.Tokens.Output != 5 || usage.Tokens.Total != 15 {
		t.Errorf("tokens = %#v", usage.Tokens)
	}
	if usage.Models["m1"].Output != 5 || usage.Tiers["go"].Input != 10 {
		t.Errorf("usage maps = %#v %#v", usage.Models, usage.Tiers)
	}
	if usage.Sessions["s1"].Input != 10 {
		t.Errorf("sessions = %#v", usage.Sessions)
	}
	if usage.ServerKeys["k1"].Requests != 1 || usage.ServerKeys["k1"].Input != 10 {
		t.Errorf("server keys = %#v", usage.ServerKeys)
	}
	if len(snap.Upstream.Requests) != 1 {
		t.Fatalf("recent requests = %#v", snap.Upstream.Requests)
	}
	request := snap.Upstream.Requests[0]
	if request.Channel != "go-key" || request.Outcome != "success" || !request.Success {
		t.Errorf("request = %#v", request)
	}
}

func TestRecordMetaOutcomeAndNotRouted(t *testing.T) {
	m := Monitor()
	m.Record("/v1/responses", 200, time.Millisecond, &RequestMeta{Outcome: "upstream_error", Model: "m", Tier: "go"})
	m.Record("/v1/messages", 404, time.Millisecond, &RequestMeta{Model: "m2", Request: "r2"})
	m.Record("/v1/chat/completions", 200, time.Millisecond, &RequestMeta{Model: "m3", Request: "r3", Anonymous: true, Channel: "anon"})

	snap := m.Snapshot()
	if snap.Lifetime.Success != 1 || snap.Lifetime.Errors != 2 {
		t.Errorf("lifetime = %#v", snap.Lifetime)
	}
	if len(snap.Upstream.Requests) != 2 {
		t.Fatalf("requests = %#v", snap.Upstream.Requests)
	}
	notRouted := snap.Upstream.Requests[0]
	if notRouted.Channel != "not_routed" || notRouted.Outcome != "not_routed" || notRouted.Success {
		t.Errorf("not routed = %#v", notRouted)
	}
	anonymous := snap.Upstream.Requests[1]
	if anonymous.KeyID != "anonymous" || !anonymous.Anonymous {
		t.Errorf("anonymous = %#v", anonymous)
	}
}

func TestMetricEndpoint(t *testing.T) {
	tests := map[string]string{
		"/healthz":             "/healthz",
		"/v1/models":           "/v1/models",
		"/v1/chat/completions": "/v1/chat/completions",
		"/v1/responses":        "/v1/responses",
		"/v1/messages":         "/v1/messages",
		"/v1/systemone":        "/v1/systemone",
		"/random/path":         "other",
		"":                     "other",
	}
	for input, want := range tests {
		if got := metricEndpoint(input); got != want {
			t.Errorf("metricEndpoint(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestRequestOutcome(t *testing.T) {
	tests := []struct {
		status  int
		channel string
		want    string
	}{
		{200, "", "not_routed"},
		{200, "not_routed", "not_routed"},
		{200, "go", "success"},
		{302, "go", "success"},
		{404, "go", "client_error"},
		{500, "go", "server_error"},
		{100, "go", "unknown"},
	}
	for _, tt := range tests {
		if got := requestOutcome(tt.status, tt.channel); got != tt.want {
			t.Errorf("requestOutcome(%d, %q) = %q, want %q", tt.status, tt.channel, got, tt.want)
		}
	}
}

func TestRequestSucceeded(t *testing.T) {
	tests := []struct {
		status int
		meta   *RequestMeta
		want   bool
	}{
		{200, &RequestMeta{}, true},
		{302, &RequestMeta{}, true},
		{400, &RequestMeta{}, false},
		{200, nil, false},
		{200, &RequestMeta{Outcome: "error"}, false},
	}
	for _, tt := range tests {
		if got := requestSucceeded(tt.status, tt.meta); got != tt.want {
			t.Errorf("requestSucceeded(%d, %#v) = %v, want %v", tt.status, tt.meta, got, tt.want)
		}
	}
}

func TestHistogramPercentile(t *testing.T) {
	var histogram [11]uint64
	histogram[0] = 50
	histogram[1] = 50
	if got := histogramPercentile(histogram, 100, 0.50); got != 50 {
		t.Errorf("p50 = %d", got)
	}
	if got := histogramPercentile(histogram, 100, 0.95); got != 100 {
		t.Errorf("p95 = %d", got)
	}
	var overflow [11]uint64
	overflow[10] = 1
	if got := histogramPercentile(overflow, 1, 0.99); got != latencyBounds[len(latencyBounds)-1]+1 {
		t.Errorf("overflow = %d", got)
	}
}

func TestRecordAttempt(t *testing.T) {
	m := Monitor()
	m.RecordAttempt(UpstreamAttempt{Model: "m", Tier: "go", Channel: "key", KeyID: "k", Success: true})
	m.RecordAttempt(UpstreamAttempt{Model: "m", Tier: "go", Channel: "key", KeyID: "k", Success: false})
	snap := m.Snapshot()
	up := snap.Upstream.Lifetime
	if up.Total != 2 || up.Success != 1 || up.Failed != 1 || up.SuccessRate != 0.5 {
		t.Errorf("lifetime = %#v", up)
	}
	if up.Tiers["go"].Total != 2 || up.Channels["key"].Success != 1 || up.Keys["k"].Failed != 1 {
		t.Errorf("maps = %#v %#v %#v", up.Tiers, up.Channels, up.Keys)
	}
	if len(snap.Upstream.Recent) != 2 {
		t.Errorf("recent = %d", len(snap.Upstream.Recent))
	}
}

func TestRecordAttemptPrunesOld(t *testing.T) {
	m := Monitor()
	old := time.Now().Add(-2 * time.Hour)
	m.RecordAttempt(UpstreamAttempt{Time: old, Model: "old"})
	m.RecordAttempt(UpstreamAttempt{Model: "new"})
	snap := m.Snapshot()
	if snap.Upstream.Lifetime.Total != 2 {
		t.Errorf("lifetime total = %d", snap.Upstream.Lifetime.Total)
	}
	if len(snap.Upstream.Recent) != 1 || snap.Upstream.Recent[0].Model != "new" {
		t.Errorf("recent = %#v", snap.Upstream.Recent)
	}
}

func TestServerKeyUsage(t *testing.T) {
	m := Monitor()
	m.Record("/v1/models", 200, time.Millisecond, &RequestMeta{Model: "m", Tier: "go", ServerKeyID: "k1", Usage: protocol.Usage{Input: 1}})
	m.Record("/v1/models", 200, time.Millisecond, &RequestMeta{Model: "m", Tier: "go", ServerKeyID: "k2", Usage: protocol.Usage{Input: 2}})
	lifetime, window := m.ServerKeyUsage()
	if lifetime["k1"].Requests != 1 || lifetime["k1"].Input != 1 {
		t.Errorf("lifetime k1 = %#v", lifetime["k1"])
	}
	if window["k2"].Requests != 1 || window["k2"].Input != 2 {
		t.Errorf("window k2 = %#v", window["k2"])
	}
}

func TestStreamCounters(t *testing.T) {
	m := Monitor()
	m.BeginStream()
	m.BeginStream()
	m.EndStream()
	snap := m.Snapshot()
	if snap.ActiveStreams != 1 {
		t.Errorf("active streams = %d", snap.ActiveStreams)
	}
	if snap.Active != 0 {
		t.Errorf("active requests = %d", snap.Active)
	}
}

func TestUpstreamRequestRing(t *testing.T) {
	ring := upstreamRequestBuffer{items: make([]UpstreamRequest, 3)}
	base := time.Now()
	for i := 0; i < 4; i++ {
		ring.Add(UpstreamRequest{RequestID: fmt.Sprint(i), Time: base.Add(time.Duration(i) * time.Second)})
	}
	if ring.count != 3 {
		t.Fatalf("count = %d", ring.count)
	}
	snap := ring.Snapshot(base.Add(-time.Hour), 10)
	if len(snap) != 3 || snap[0].RequestID != "1" || snap[2].RequestID != "3" {
		t.Fatalf("snapshot = %#v", snap)
	}
	limited := ring.Snapshot(base.Add(-time.Hour), 2)
	if len(limited) != 2 || limited[0].RequestID != "2" || limited[1].RequestID != "3" {
		t.Errorf("limited = %#v", limited)
	}
	ring.PruneBefore(base.Add(2 * time.Second))
	snap = ring.Snapshot(base.Add(-time.Hour), 10)
	if len(snap) != 2 || snap[0].RequestID != "2" || snap[1].RequestID != "3" {
		t.Errorf("after prune = %#v", snap)
	}
	if got := ring.Snapshot(base, 10); len(got) != 2 {
		t.Errorf("cutoff snapshot = %#v", got)
	}
}

func TestUpstreamAttemptRing(t *testing.T) {
	ring := upstreamAttemptBuffer{items: make([]UpstreamAttempt, 2)}
	base := time.Now()
	ring.Add(UpstreamAttempt{Model: "a", Time: base})
	ring.Add(UpstreamAttempt{Model: "b", Time: base.Add(time.Second)})
	ring.Add(UpstreamAttempt{Model: "c", Time: base.Add(2 * time.Second)})
	snap := ring.Snapshot(base.Add(-time.Hour), 10)
	if len(snap) != 2 || snap[0].Model != "b" || snap[1].Model != "c" {
		t.Fatalf("snapshot = %#v", snap)
	}
	ring.PruneBefore(base.Add(2 * time.Second))
	snap = ring.Snapshot(base.Add(-time.Hour), 10)
	if len(snap) != 1 || snap[0].Model != "c" {
		t.Errorf("after prune = %#v", snap)
	}
	if got := ring.Snapshot(base, 10); len(got) != 1 {
		t.Errorf("cutoff snapshot = %#v", got)
	}
}

func TestAddLifetimeSessionEviction(t *testing.T) {
	m := Monitor()
	for i := 0; i < maxLifetimeSessions+10; i++ {
		m.mu.Lock()
		m.addLifetimeSessionLocked(fmt.Sprintf("s%d", i), TokenCounts{Input: 1})
		m.mu.Unlock()
	}
	if len(m.lifetimeUsage.Sessions) != maxLifetimeSessions {
		t.Errorf("sessions = %d, want %d", len(m.lifetimeUsage.Sessions), maxLifetimeSessions)
	}
	if len(m.sessionSeen) != maxLifetimeSessions {
		t.Errorf("sessionSeen = %d, want %d", len(m.sessionSeen), maxLifetimeSessions)
	}
	if _, ok := m.lifetimeUsage.Sessions["s0"]; ok {
		t.Error("oldest session was not evicted")
	}
}

func TestTokenCountsClampNegatives(t *testing.T) {
	got := tokenCounts(protocol.Usage{Input: -1, Output: -2, Cached: -3, Reasoning: -4, Total: -5})
	if got != (TokenCounts{}) {
		t.Errorf("tokenCounts = %#v, want zero", got)
	}
}

func TestCloneUsagePeriodDeepCopy(t *testing.T) {
	source := usagePeriod()
	source.Requests = 1
	addTokenMap(source.Models, "m", TokenCounts{Input: 1})
	addServerKeyUsage(source.ServerKeys, "k", ServerKeyUsage{Requests: 1, TokenCounts: TokenCounts{Input: 1}})
	clone := cloneUsagePeriod(source)
	addTokenMap(clone.Models, "m", TokenCounts{Input: 10})
	clone.ServerKeys["k"] = ServerKeyUsage{Requests: 99}
	if source.Models["m"].Input != 1 {
		t.Errorf("clone mutated models: %#v", source.Models)
	}
	if source.ServerKeys["k"].Requests != 1 {
		t.Errorf("clone mutated server keys: %#v", source.ServerKeys)
	}
}

func TestStatusWriter(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := &statusWriter{ResponseWriter: recorder}
	writer.WriteHeader(http.StatusCreated)
	writer.WriteHeader(http.StatusInternalServerError)
	if _, err := writer.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if writer.status != http.StatusCreated || writer.bytes != 3 {
		t.Errorf("status=%d bytes=%d", writer.status, writer.bytes)
	}
	if recorder.Code != http.StatusCreated {
		t.Errorf("underlying status = %d", recorder.Code)
	}

	recorder = httptest.NewRecorder()
	writer = &statusWriter{ResponseWriter: recorder}
	if _, err := writer.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if writer.status != http.StatusOK || recorder.Code != http.StatusOK {
		t.Errorf("implicit status = %d / %d", writer.status, recorder.Code)
	}
	writer.Flush()
	if writer.Unwrap() != recorder {
		t.Error("Unwrap returned wrong writer")
	}
}

func TestMiddlewareRecordsAndAttachesMeta(t *testing.T) {
	monitor := Monitor()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	var seen *RequestMeta
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = MetaFromRequest(r)
		seen.Model = "m1"
		seen.Channel = "go"
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("ok"))
	})
	server := httptest.NewServer(Middleware(monitor, logger, handler))
	defer server.Close()

	resp, err := server.Client().Get(server.URL + "/v1/chat/completions")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("status = %d", resp.StatusCode)
	}
	if seen == nil || seen.Model != "m1" {
		t.Errorf("meta = %#v", seen)
	}
	snap := monitor.Snapshot()
	if snap.Lifetime.Total != 1 || snap.Lifetime.Success != 1 {
		t.Errorf("lifetime = %#v", snap.Lifetime)
	}
	if snap.Statuses["201"] != 1 {
		t.Errorf("statuses = %#v", snap.Statuses)
	}
	if snap.Active != 0 {
		t.Errorf("active = %d", snap.Active)
	}
}

func TestMiddlewareReusesMetaAndBypassesHealthz(t *testing.T) {
	monitor := Monitor()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	meta := &RequestMeta{Model: "pre"}
	var got *RequestMeta
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = MetaFromRequest(r)
		w.WriteHeader(http.StatusOK)
	})
	wrapped := Middleware(monitor, logger, handler)

	req := httptest.NewRequest(http.MethodGet, "http://example.test/v1/models", nil)
	req = req.WithContext(WithRequestMeta(req.Context(), meta))
	wrapped.ServeHTTP(httptest.NewRecorder(), req)
	if got != meta {
		t.Errorf("meta not reused: %#v", got)
	}
	if monitor.Snapshot().Lifetime.Total != 1 {
		t.Error("request not recorded")
	}

	got = nil
	healthReq := httptest.NewRequest(http.MethodGet, "http://example.test/healthz", nil)
	wrapped.ServeHTTP(httptest.NewRecorder(), healthReq)
	if got != nil {
		t.Error("healthz should bypass meta attachment")
	}
	if monitor.Snapshot().Lifetime.Total != 1 {
		t.Error("healthz should not be recorded")
	}
}

func TestRecoverUsesChatErrorShape(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	server := httptest.NewServer(Recover(logger, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(errors.New("kaboom"))
	})))
	defer server.Close()
	resp, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !bytes.Contains(body, []byte(`"type":"server_error"`)) {
		t.Errorf("body = %s", body)
	}
}

// TestMetaFromRequest also covers the context round trip that a bare
// context carries no meta and WithRequestMeta/MetaFromContext are inverse.
