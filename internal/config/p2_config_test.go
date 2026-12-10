package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"opencode2api/internal/oauth"
)

// p2BaseConfig is the smallest Config that Normalize accepts. Individual tests
// copy it and change one field to exercise a validation branch.
func p2BaseConfig() Config {
	return Config{
		Listen:      "127.0.0.1:8080",
		ServerKeys:  []string{"sk-test-server"},
		ZenKeys:     []string{"sk-test-zen"},
		Prefer:      TierGo,
		Upstream:    UpstreamConfig{Zen: "https://zen.test/zen", Go: "https://go.test/zen/go", Anonymous: "https://anon.test/inference"},
		Retry:       RetryConfig{MaxAttempts: 3, TimeoutSeconds: 300},
		Models:      ModelsConfig{RefreshSeconds: 300},
		Performance: PerformanceConfig{MaxIdleConns: 2048, MaxIdleConnsPerHost: 256, MaxConnsPerHost: 0, IdleConnTimeoutSeconds: 120, ConnectTimeoutSeconds: 5, FailureCooldownSeconds: 15},
		Logging:     LoggingConfig{Level: "info", RingSize: 2000},
		WebUI:       WebUIConfig{Listen: "0.0.0.0:8081", SessionTTLMinutes: 720},
	}
}

func TestP2WarpNormalize(t *testing.T) {
	warp := WarpConfig{}
	if err := warp.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if warp.PoolSize != 2 || warp.Stack != "ipv6" {
		t.Fatalf("defaults not applied: %+v", warp)
	}

	if err := (&WarpConfig{Stack: "carrier-pigeon"}).Normalize(); err == nil {
		t.Fatal("expected invalid stack error")
	}
	if err := (&WarpConfig{PoolSize: 33}).Normalize(); err == nil {
		t.Fatal("expected pool size error")
	}
	if err := (&WarpConfig{SourceIPv6: "not-an-ip"}).Normalize(); err == nil {
		t.Fatal("expected invalid source prefix error")
	}
	if err := (&WarpConfig{SourceIPv6: "2001:db8::/80"}).Normalize(); err == nil {
		t.Fatal("expected prefix longer than /64 error")
	}
	if err := (&WarpConfig{Stack: "ipv4", SourceIPv6: "2001:db8::/64"}).Normalize(); err == nil {
		t.Fatal("expected source IPv6 to require ipv6 stack")
	}

	valid := WarpConfig{Stack: "ipv6", SourceIPv6: "2001:db8:1::abcd/64"}
	if err := valid.Normalize(); err != nil {
		t.Fatalf("Normalize valid source: %v", err)
	}
	if valid.SourceIPv6 != "2001:db8:1::/64" {
		t.Fatalf("source prefix not masked: %q", valid.SourceIPv6)
	}
}

func TestP2PromptEnvironmentNormalize(t *testing.T) {
	var nilEnvironment *PromptEnvironmentConfig
	if err := nilEnvironment.Normalize(); err != nil {
		t.Fatalf("nil receiver should be a no-op: %v", err)
	}

	environment := PromptEnvironmentConfig{WorkingDirectory: " /tmp/work ", WorkspaceRoot: "/tmp/root", Platform: " Windows "}
	if err := environment.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if environment.WorkingDirectory != "/tmp/work" || environment.Platform != "win32" {
		t.Fatalf("values not canonicalized: %+v", environment)
	}

	for name, environment := range map[string]PromptEnvironmentConfig{
		"control":  {WorkingDirectory: "bad\x00path"},
		"angle":    {WorkspaceRoot: "<root>"},
		"platform": {Platform: "plan9"},
	} {
		environment := environment
		if err := environment.Normalize(); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}

func TestP2AnonymousBackoffNormalize(t *testing.T) {
	var nilBackoff *AnonymousBackoffConfig
	if err := nilBackoff.Normalize(); err != nil {
		t.Fatalf("nil receiver should be a no-op: %v", err)
	}

	backoff := AnonymousBackoffConfig{}
	if err := backoff.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if backoff.Threshold != 6 || backoff.BaseHours != 1 || backoff.MaxHours != 24 {
		t.Fatalf("defaults not applied: %+v", backoff)
	}

	if err := (&AnonymousBackoffConfig{Threshold: -1}).Normalize(); err == nil {
		t.Fatal("expected negative threshold error")
	}
	if err := (&AnonymousBackoffConfig{BaseHours: 5, MaxHours: 2}).Normalize(); err == nil {
		t.Fatal("expected max smaller than base error")
	}
}

func TestP2AttemptTimeout(t *testing.T) {
	cases := []struct {
		name    string
		seconds int
		request time.Duration
		want    time.Duration
	}{
		{"unset keeps request timeout", 0, 90 * time.Second, 90 * time.Second},
		{"attempt used when request unset", 10, 0, 10 * time.Second},
		{"attempt capped by request", 10, 5 * time.Second, 5 * time.Second},
		{"attempt under request kept", 10, 20 * time.Second, 10 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := PerformanceConfig{AttemptTimeoutSeconds: tc.seconds}.AttemptTimeout(tc.request)
			if got != tc.want {
				t.Fatalf("AttemptTimeout = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestP2NormalizeAppliesDefaults(t *testing.T) {
	cfg := p2BaseConfig()
	cfg.Warp = WarpConfig{}
	cfg.Upstream.Anonymous = ""
	cfg.ProxyFile = "  "
	got, err := Normalize("", cfg)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if got.Rotation.SOTA.Alias != "sota" || got.Rotation.Sweet.Alias != "sweet" {
		t.Fatalf("rotation aliases not defaulted: %+v", got.Rotation)
	}
	if len(got.Rotation.SOTA.Order) != len(SOTAModels) {
		t.Fatalf("SOTA order not defaulted: %v", got.Rotation.SOTA.Order)
	}
	if got.Warp.PoolSize != 2 || got.Warp.Stack != "ipv6" {
		t.Fatalf("warp defaults not applied: %+v", got.Warp)
	}
	if got.Upstream.Anonymous != "https://opencode.ai/inference" {
		t.Fatalf("anonymous upstream not defaulted: %q", got.Upstream.Anonymous)
	}
	if proxies := got.RuntimeProxies(); len(proxies) != 1 || proxies[0] != "direct" {
		t.Fatalf("RuntimeProxies = %v, want [direct]", proxies)
	}
}

func TestP2NormalizeRejectsInvalidConfig(t *testing.T) {
	cases := map[string]func(*Config){
		"prefer":         func(c *Config) { c.Prefer = "other" },
		"empty listen":   func(c *Config) { c.Listen = "" },
		"no server keys": func(c *Config) { c.ServerKeys = nil },
		"all keys disabled": func(c *Config) {
			c.ServerKeyMetadata = map[string]ServerKeyMetadata{Fingerprint(c.ServerKeys[0]): {Disabled: true}}
		},
		"no credentials":      func(c *Config) { c.ZenKeys = nil },
		"retry attempts":      func(c *Config) { c.Retry.MaxAttempts = 0 },
		"retry timeout":       func(c *Config) { c.Retry.TimeoutSeconds = 0 },
		"refresh seconds":     func(c *Config) { c.Models.RefreshSeconds = 0 },
		"max idle conns":      func(c *Config) { c.Performance.MaxIdleConns = 0 },
		"attempt negative":    func(c *Config) { c.Performance.AttemptTimeoutSeconds = -1 },
		"first event huge":    func(c *Config) { c.Performance.FirstEventTimeoutSeconds = 86401 },
		"anon exits negative": func(c *Config) { c.Performance.MaxAnonymousExits = -1 },
		"block negative":      func(c *Config) { c.Performance.FreeTierBlockSeconds = -1 },
		"log level":           func(c *Config) { c.Logging.Level = "trace" },
		"log format":          func(c *Config) { c.Logging.Format = "xml" },
		"ring size":           func(c *Config) { c.Logging.RingSize = 10 },
		"short password":      func(c *Config) { c.WebUI.Password = "short" },
		"webui listen": func(c *Config) {
			c.WebUI.Enabled = true
			c.WebUI.Username = "admin"
			c.WebUI.Password = "long-enough-password"
			c.WebUI.Listen = ""
		},
		"webui username": func(c *Config) {
			c.WebUI.Enabled = true
			c.WebUI.Username = ""
			c.WebUI.Password = "long-enough-password"
		},
		"webui password": func(c *Config) { c.WebUI.Enabled = true; c.WebUI.Username = "admin" },
		"webui ttl": func(c *Config) {
			c.WebUI.Enabled = true
			c.WebUI.Username = "admin"
			c.WebUI.Password = "long-enough-password"
			c.WebUI.SessionTTLMinutes = 1
		},
		"bad proxy":       func(c *Config) { c.Proxies = []string{"ftp://proxy.test"} },
		"bad protocol":    func(c *Config) { c.Models.Protocols = map[string]string{"m": "nope"} },
		"bad reasoning":   func(c *Config) { c.Reasoning.Effort = "extreme" },
		"bad upstream":    func(c *Config) { c.Upstream.Zen = "ftp://zen.test" },
		"bad binding key": func(c *Config) { c.ProxyBindings = map[string]string{"unknown": "direct"} },
		"bad oauth":       func(c *Config) { c.GoOAuth = &oauth.Connection{} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := p2BaseConfig()
			mutate(&cfg)
			if _, err := Normalize("", cfg); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestP2NormalizeAcceptsValidConfig(t *testing.T) {
	cfg := p2BaseConfig()
	cfg.ServerKeyMetadata = map[string]ServerKeyMetadata{Fingerprint(cfg.ServerKeys[0]): {Name: "primary"}}
	cfg.Providers = []ProviderConfig{{ID: "custom", BaseURL: "https://custom.test/v1", Keys: []string{"sk-test-custom"}}}
	cfg.Proxies = []string{"http://proxy.test:8080"}
	cfg.ProxyBindings = map[string]string{"sk-test-zen": "http://proxy.test:8080"}
	cfg.Models.Protocols = map[string]string{"custom/m": "chat"}
	cfg.Reasoning.Effort = " HIGH "
	got, err := Normalize("", cfg)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if got.Reasoning.Effort != "high" {
		t.Fatalf("effort not lowercased: %q", got.Reasoning.Effort)
	}
	if got.ProxyBindings[Fingerprint("sk-test-zen")] != "http://proxy.test:8080" {
		t.Fatalf("proxy binding not mapped to fingerprint: %v", got.ProxyBindings)
	}
	if len(got.Providers) != 1 || got.Providers[0].Kind != ProviderKindOpenAICompatible {
		t.Fatalf("provider not normalized: %+v", got.Providers)
	}
}

func TestP2NormalizeProxyBindings(t *testing.T) {
	base := func() *Config {
		return &Config{
			ZenKeys:       []string{"sk-test-zen"},
			Proxies:       []string{"http://proxy.test:8080"},
			ProxyBindings: map[string]string{"sk-test-zen": "http://proxy.test:8080"},
		}
	}

	cfg := base()
	if err := normalizeProxyBindings(cfg); err != nil {
		t.Fatalf("normalizeProxyBindings: %v", err)
	}
	want := Fingerprint("sk-test-zen")
	if cfg.ProxyBindings[want] != "http://proxy.test:8080" {
		t.Fatalf("binding not canonicalized: %v", cfg.ProxyBindings)
	}

	byFingerprint := base()
	byFingerprint.ProxyBindings = map[string]string{want: "http://proxy.test:8080"}
	if err := normalizeProxyBindings(byFingerprint); err != nil {
		t.Fatalf("fingerprint binding rejected: %v", err)
	}

	for name, cfg := range map[string]*Config{
		"unknown key":   {ZenKeys: []string{"sk-test-zen"}, ProxyBindings: map[string]string{"nope": "direct"}},
		"unknown proxy": {ZenKeys: []string{"sk-test-zen"}, Proxies: []string{"http://proxy.test:8080"}, ProxyBindings: map[string]string{"sk-test-zen": "http://other.test"}},
		"conflict": {
			ZenKeys: []string{"sk-test-zen"},
			Proxies: []string{"http://a.test", "http://b.test"},
			ProxyBindings: map[string]string{
				"sk-test-zen": "http://a.test",
				want:          "http://b.test",
			},
		},
	} {
		if err := normalizeProxyBindings(cfg); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}

func TestP2RemapServerKeyMetadata(t *testing.T) {
	key := "sk-test-server"
	oldID := Fingerprint(key)[:10]
	cfg := Config{
		ServerKeys: []string{key},
		ServerKeyMetadata: map[string]ServerKeyMetadata{
			oldID: {Name: "legacy"},
		},
	}
	remapServerKeyMetadata(&cfg)
	if _, ok := cfg.ServerKeyMetadata[oldID]; ok {
		t.Fatal("old fingerprint was not removed")
	}
	if got := cfg.ServerKeyMetadata[Fingerprint(key)]; got.Name != "legacy" {
		t.Fatalf("metadata not remapped: %+v", cfg.ServerKeyMetadata)
	}
}

func TestP2ForcedEffort(t *testing.T) {
	cfg := Config{Reasoning: ReasoningConfig{
		Effort:        "low",
		EffortByModel: map[string]string{"m": "high", "off": ""},
	}}
	if got := cfg.ForcedEffort("other"); got != "low" {
		t.Fatalf("default effort = %q", got)
	}
	if got := cfg.ForcedEffort("m"); got != "high" {
		t.Fatalf("model effort = %q", got)
	}
	if got := cfg.ForcedEffort("off"); got != "" {
		t.Fatalf("empty override should win, got %q", got)
	}
}

func TestP2ServerKeyEnabledAndFingerprint(t *testing.T) {
	key := "sk-test-server"
	if got := Fingerprint(key); len(got) != 16 {
		t.Fatalf("fingerprint length = %d, want 16", len(got))
	}
	first := Fingerprint(key)
	second := Fingerprint(key)
	if first != second {
		t.Fatal("fingerprint is not deterministic")
	}
	if Fingerprint(key) == Fingerprint("sk-test-other") {
		t.Fatal("distinct keys share a fingerprint")
	}

	cfg := Config{
		ServerKeys:        []string{key, "sk-test-backup"},
		ServerKeyMetadata: map[string]ServerKeyMetadata{Fingerprint(key): {Disabled: true}},
	}
	if cfg.ServerKeyEnabled(key) {
		t.Fatal("disabled key reported enabled")
	}
	if !cfg.ServerKeyEnabled("sk-test-backup") {
		t.Fatal("key without metadata should be enabled")
	}
	if got := cfg.FirstEnabledServerKey(); got != "sk-test-backup" {
		t.Fatalf("FirstEnabledServerKey = %q", got)
	}

	cfg.ServerKeyMetadata[Fingerprint("sk-test-backup")] = ServerKeyMetadata{Disabled: true}
	if got := cfg.FirstEnabledServerKey(); got != "" {
		t.Fatalf("all-disabled FirstEnabledServerKey = %q, want empty", got)
	}
}

func TestP2MaskValueAndKeyDisplayID(t *testing.T) {
	if got := MaskValue("short"); got != "••••" {
		t.Fatalf("MaskValue short = %q", got)
	}
	got := MaskValue("sk-test-secret")
	if got != "••••ecret" {
		t.Fatalf("MaskValue long = %q", got)
	}
	if strings.Contains(got, "sk-test") {
		t.Fatalf("MaskValue leaked the prefix: %q", got)
	}

	if got := KeyDisplayID("short"); got != Fingerprint("short") {
		t.Fatalf("KeyDisplayID short = %q, want fingerprint", got)
	}
	if got := KeyDisplayID("sk-test-secret"); got != "ecret" {
		t.Fatalf("KeyDisplayID long = %q", got)
	}
}

func TestP2RedactURL(t *testing.T) {
	got := RedactURL("http://user:pass@proxy.test:8080#pool")
	if !strings.Contains(got, "%2A%2A%2A") || !strings.Contains(got, "#pool") {
		t.Fatalf("RedactURL = %q", got)
	}
	for _, secret := range []string{"user", "pass"} {
		if strings.Contains(got, secret) {
			t.Fatalf("RedactURL leaked %q: %q", secret, got)
		}
	}
	if got := RedactURL("://bad"); got != "<invalid>" {
		t.Fatalf("RedactURL invalid = %q", got)
	}
}

func TestP2RedactorScrubsAllSecretSources(t *testing.T) {
	cfg := Config{
		ServerKeys: []string{"sk-test-server-secret"},
		ZenKeys:    []string{"sk-test-zen-secret"},
		GoKeys:     []string{"sk-test-go-secret"},
		WebUI:      WebUIConfig{Password: "sk-test-webui-secret"},
		Upstream: UpstreamConfig{
			Zen: "https://upuser:uppass@zen.test/zen",
		},
		Proxies: []string{"http://proxyuser:proxypass@proxy.test:8080"},
	}
	redactor := SecretRedactor()
	redactor.Replace(cfg)

	input := strings.Join([]string{
		"sk-test-server-secret", "sk-test-zen-secret", "sk-test-go-secret",
		"sk-test-webui-secret", "upuser", "uppass", "proxyuser", "proxypass",
		"harmless",
	}, " ")
	output := redactor.String(input)
	if !strings.Contains(output, "***") {
		t.Fatalf("no mask marker in %q", output)
	}
	for _, secret := range []string{"sk-test-server-secret", "sk-test-zen-secret", "sk-test-go-secret", "sk-test-webui-secret", "upuser", "uppass", "proxyuser", "proxypass"} {
		if strings.Contains(output, secret) {
			t.Fatalf("secret %q was not scrubbed: %q", secret, output)
		}
	}
	if !strings.Contains(output, "harmless") {
		t.Fatalf("harmless text was removed: %q", output)
	}
}

func TestP2RedactorLongerSecretFirst(t *testing.T) {
	redactor := SecretRedactor()
	redactor.Replace(Config{ServerKeys: []string{"sk-test", "sk-test-extra"}})
	if got := redactor.String("sk-test-extra"); got != "***" {
		t.Fatalf("longer secret not scrubbed whole: %q", got)
	}
}

func TestP2SecretRedactorEmpty(t *testing.T) {
	redactor := SecretRedactor()
	if got := redactor.String("sk-test stays"); got != "sk-test stays" {
		t.Fatalf("empty redactor changed text: %q", got)
	}
}

// precomputedPasswordHash is an argon2id hash of "sk-test-password" produced
// by HashPassword. VerifyPassword re-derives the key on every call, so tests
// pin one fixture instead of paying a fresh 64 MiB derivation per case; a
// change to the argon2 parameters in password.go makes this fixture stop
// verifying, which keeps the coupling checked.
const precomputedPasswordHash = "$argon2id$v=19$m=65536,t=3,p=2$pZZqdY2P4CqDYxGdNOywgg$2ZJLamugXwJ7vsb6qLLFh0r8ipSaFNEpR/qcUO8vOBU"

func TestP2HashAndVerifyPassword(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected short password error")
	}
	if !strings.HasPrefix(precomputedPasswordHash, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected hash format: %q", precomputedPasswordHash)
	}
	if !VerifyPassword(precomputedPasswordHash, "sk-test-password") {
		t.Fatal("valid password did not verify")
	}
	if VerifyPassword(precomputedPasswordHash, "sk-test-wrong") {
		t.Fatal("wrong password verified")
	}

	for name, malformed := range map[string]string{
		"empty":        "",
		"not a hash":   "plaintext",
		"wrong scheme": "$argon2i$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA",
		"wrong params": "$argon2id$v=19$m=65536,t=3$c2FsdA$aGFzaA",
		"bad memory":   "$argon2id$v=19$m=1,t=3,p=2$c2FsdA$aGFzaA",
		"bad salt":     "$argon2id$v=19$m=65536,t=3,p=2$%%%$aGFzaA",
	} {
		if VerifyPassword(malformed, "sk-test-password") {
			t.Fatalf("%s: malformed hash verified", name)
		}
	}
}

func TestP2IsPlaceholderKey(t *testing.T) {
	for _, key := range []string{"sk-your-zen-key", "  CHANGE-THIS-LOCAL-KEY  "} {
		if !IsPlaceholderKey(key) {
			t.Fatalf("%q should be a placeholder", key)
		}
	}
	if IsPlaceholderKey("sk-test-real") {
		t.Fatal("real key treated as placeholder")
	}
}

func TestP2DropPlaceholderKeys(t *testing.T) {
	cfg := Config{
		ZenKeys: []string{"sk-your-zen-key", "sk-test-zen"},
		GoKeys:  []string{"change-this-local-key", "sk-test-go"},
	}
	got := DropPlaceholderKeys(cfg)
	if len(got.ZenKeys) != 1 || got.ZenKeys[0] != "sk-test-zen" {
		t.Fatalf("zen keys = %v", got.ZenKeys)
	}
	if len(got.GoKeys) != 1 || got.GoKeys[0] != "sk-test-go" {
		t.Fatalf("go keys = %v", got.GoKeys)
	}
}

func TestP2RuntimeProxies(t *testing.T) {
	if got := (Config{}).RuntimeProxies(); len(got) != 1 || got[0] != "direct" {
		t.Fatalf("empty RuntimeProxies = %v", got)
	}
	if got := (Config{Proxies: []string{"http://proxy.test"}}).RuntimeProxies(); len(got) != 1 || got[0] != "http://proxy.test" {
		t.Fatalf("configured RuntimeProxies = %v", got)
	}
}

func TestP2SaveAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	cfg, err := Normalize("", p2BaseConfig())
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	cfg.ServerKeyMetadata = map[string]ServerKeyMetadata{Fingerprint(cfg.ServerKeys[0]): {Name: "primary"}}

	if err := SaveAtomic(path, cfg); err != nil {
		t.Fatalf("SaveAtomic: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Listen != cfg.Listen || loaded.Prefer != cfg.Prefer {
		t.Fatalf("round trip changed fields: %+v", loaded)
	}
	if len(loaded.ServerKeys) != 1 || loaded.ServerKeys[0] != "sk-test-server" {
		t.Fatalf("server keys not preserved: %v", loaded.ServerKeys)
	}
	if got := loaded.ServerKeyMetadata[Fingerprint("sk-test-server")]; got.Name != "primary" {
		t.Fatalf("metadata not preserved: %+v", loaded.ServerKeyMetadata)
	}
}

func TestP2SaveAtomicCreatesBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg, err := Normalize("", p2BaseConfig())
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if err := SaveAtomic(path, cfg); err != nil {
		t.Fatalf("first SaveAtomic: %v", err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read first: %v", err)
	}
	cfg.Listen = "127.0.0.1:9090"
	if err := SaveAtomic(path, cfg); err != nil {
		t.Fatalf("second SaveAtomic: %v", err)
	}
	backup, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(backup) != string(first) {
		t.Fatal("backup does not hold the previous contents")
	}
}

func TestP2LoadDefaultsAndComments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := `{
		// local keys and one upstream key
		"listen": "127.0.0.1:9999",
		"server_keys": ["sk-test-server"],
		"zen_keys": ["sk-test-zen"]
	}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Listen != "127.0.0.1:9999" {
		t.Fatalf("listen = %q", cfg.Listen)
	}
	if cfg.Prefer != TierGo || cfg.Retry.MaxAttempts != 3 || cfg.Models.RefreshSeconds != 300 {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
	if cfg.Logging.Level != "info" || cfg.Logging.Format != "auto" || cfg.Logging.RingSize != 2000 {
		t.Fatalf("logging defaults not applied: %+v", cfg.Logging)
	}
	if cfg.WebUI.SessionTTLMinutes != 720 {
		t.Fatalf("webui defaults not applied: %+v", cfg.WebUI)
	}
}

func TestP2LoadRejectsMalformed(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"unknown field": `{"server_keys":["sk-test"],"zen_keys":["sk-test-zen"],"nope":true}`,
		"broken json":   `{"server_keys":[`,
		"trailing json": `{"server_keys":["sk-test"],"zen_keys":["sk-test-zen"]} {}`,
		"unterminated":  `{"server_keys":["sk-test"],"zen_keys":["sk-test-zen"] /* nope`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(name, " ", "_")+".json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			if _, err := Load(path); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestP2LoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("expected a read error")
	}
}

func TestP2RotationDefaultsAndValidate(t *testing.T) {
	rotation := RotationConfig{}
	rotation.Defaults()
	if rotation.SOTA.Alias != "sota" || rotation.Sweet.Alias != "sweet" || rotation.FirstOutputSeconds != 30 {
		t.Fatalf("defaults not applied: %+v", rotation)
	}
	if len(rotation.SOTA.Order) != len(SOTAModels) {
		t.Fatalf("SOTA order not defaulted: %v", rotation.SOTA.Order)
	}
	if err := rotation.Validate(nil); err != nil {
		t.Fatalf("defaults should validate: %v", err)
	}

	valid := RotationConfig{
		SOTA:               RotationGroup{Alias: "sota", Order: append([]string(nil), SOTAModels...)},
		Sweet:              RotationGroup{Alias: "sweet", Order: []string{"other-model"}},
		FirstOutputSeconds: 30,
	}
	if err := valid.Validate([]string{"real-model"}); err != nil {
		t.Fatalf("valid rotation rejected: %v", err)
	}

	cases := map[string]RotationConfig{
		"timeout zero":    {SOTA: RotationGroup{Alias: "sota", Order: append([]string(nil), SOTAModels...)}, Sweet: RotationGroup{Alias: "sweet"}},
		"same alias":      {SOTA: RotationGroup{Alias: "same", Order: append([]string(nil), SOTAModels...)}, Sweet: RotationGroup{Alias: "same"}, FirstOutputSeconds: 30},
		"invalid alias":   {SOTA: RotationGroup{Alias: "-bad", Order: append([]string(nil), SOTAModels...)}, Sweet: RotationGroup{Alias: "sweet"}, FirstOutputSeconds: 30},
		"real model":      {SOTA: RotationGroup{Alias: "real-model", Order: append([]string(nil), SOTAModels...)}, Sweet: RotationGroup{Alias: "sweet"}, FirstOutputSeconds: 30},
		"sota model":      {SOTA: RotationGroup{Alias: "glm-5.3", Order: append([]string(nil), SOTAModels...)}, Sweet: RotationGroup{Alias: "sweet"}, FirstOutputSeconds: 30},
		"short sota":      {SOTA: RotationGroup{Alias: "sota", Order: SOTAModels[:2]}, Sweet: RotationGroup{Alias: "sweet"}, FirstOutputSeconds: 30},
		"duplicate order": {SOTA: RotationGroup{Alias: "sota", Order: append(append([]string(nil), SOTAModels[:4]...), SOTAModels[0])}, Sweet: RotationGroup{Alias: "sweet"}, FirstOutputSeconds: 30},
		"empty order":     {SOTA: RotationGroup{Alias: "sota", Order: append(append([]string(nil), SOTAModels[:4]...), "")}, Sweet: RotationGroup{Alias: "sweet"}, FirstOutputSeconds: 30},
		"sweet gets sota": {SOTA: RotationGroup{Alias: "sota", Order: append([]string(nil), SOTAModels...)}, Sweet: RotationGroup{Alias: "sweet", Order: []string{"glm-5.3"}}, FirstOutputSeconds: 30},
	}
	for name, rotation := range cases {
		if err := rotation.Validate([]string{"real-model"}); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}

func TestP2ProviderNormalizeStylesAndDiscovery(t *testing.T) {
	anthropic := ProviderConfig{ID: "claude", BaseURL: "https://api.anthropic.test", APIStyle: ProviderAPIStyleAnthropic}
	if err := anthropic.Normalize(); err != nil {
		t.Fatalf("anthropic provider rejected: %v", err)
	}
	if anthropic.Kind != ProviderKindOpenAICompatible || anthropic.APIStyle != ProviderAPIStyleAnthropic {
		t.Fatalf("anthropic provider not normalized: %+v", anthropic)
	}

	discovery := ProviderConfig{
		ID:        "disco",
		BaseURL:   "https://disco.test",
		Discovery: &ProviderDiscoveryConfig{Mode: " OpenAI "},
	}
	if err := discovery.Normalize(); err != nil {
		t.Fatalf("discovery provider rejected: %v", err)
	}
	if discovery.Discovery.Mode != "openai" || discovery.Discovery.Path != "/models" {
		t.Fatalf("discovery not normalized: %+v", discovery.Discovery)
	}

	off := ProviderConfig{ID: "off", BaseURL: "https://off.test", Discovery: &ProviderDiscoveryConfig{Mode: "off"}}
	if err := off.Normalize(); err != nil {
		t.Fatalf("off provider rejected: %v", err)
	}
	if off.Discovery != nil {
		t.Fatalf("empty off discovery should be dropped: %+v", off.Discovery)
	}

	zen := ProviderConfig{ID: ProviderIDOpencodeZen, BaseURL: "https://opencode.ai/zen"}
	if err := zen.Normalize(); err != nil {
		t.Fatalf("zen provider rejected: %v", err)
	}
	if zen.Kind != ProviderKindOpenCode || zen.APIStyle != ProviderAPIStyleOpenCodeV1 {
		t.Fatalf("builtin zen defaults wrong: %+v", zen)
	}

	goProvider := ProviderConfig{ID: ProviderIDOpencodeGo, BaseURL: "https://opencode.ai/zen/go"}
	if err := goProvider.Normalize(); err != nil {
		t.Fatalf("go provider rejected: %v", err)
	}
	if goProvider.APIStyle != ProviderAPIStyleOpenCodeV2 {
		t.Fatalf("go provider style = %q", goProvider.APIStyle)
	}

	contradictions := map[string]ProviderConfig{
		"opencode with anthropic": {ID: "x", BaseURL: "https://x.test", Kind: ProviderKindOpenCode, APIStyle: ProviderAPIStyleAnthropic},
		"openai with v1":          {ID: "x", BaseURL: "https://x.test", Kind: ProviderKindOpenAICompatible, APIStyle: ProviderAPIStyleOpenCodeV1},
		"bad style":               {ID: "x", BaseURL: "https://x.test", APIStyle: "grpc"},
	}
	for name, provider := range contradictions {
		provider := provider
		if err := provider.Normalize(); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}

func TestP2ProviderLookups(t *testing.T) {
	cfg := Config{Providers: []ProviderConfig{{
		ID:       "custom",
		BaseURL:  "https://custom.test",
		Kind:     ProviderKindOpenAICompatible,
		APIStyle: ProviderAPIStyleOpenAI,
	}}}
	if provider, ok := cfg.ProviderByID("  CUSTOM "); !ok || provider.ID != "custom" {
		t.Fatalf("ProviderByID = %+v %v", provider, ok)
	}
	if _, ok := cfg.ProviderByID("missing"); ok {
		t.Fatal("unknown provider was found")
	}
	if provider, ok := cfg.ProviderForTier("unknown"); !ok || provider.ID != ProviderIDOpencodeZen {
		t.Fatalf("unknown tier should fall back to zen: %+v %v", provider, ok)
	}
}

func TestP2CloneDeepCopiesReasoningAndBindings(t *testing.T) {
	original := Config{
		Reasoning:     ReasoningConfig{EffortByModel: map[string]string{"m": "low"}},
		ProxyBindings: map[string]string{"k": "direct"},
		Models:        ModelsConfig{Protocols: map[string]string{"m": "chat"}},
	}
	clone := Clone(original)
	clone.Reasoning.EffortByModel["m"] = "high"
	clone.ProxyBindings["k"] = "http://other.test"
	clone.Models.Protocols["m"] = "responses"

	if original.Reasoning.EffortByModel["m"] != "low" {
		t.Fatal("EffortByModel was shared")
	}
	if original.ProxyBindings["k"] != "direct" {
		t.Fatal("ProxyBindings was shared")
	}
	if original.Models.Protocols["m"] != "chat" {
		t.Fatal("Protocols was shared")
	}
}
