package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"opencode2api/internal/protocol"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeClient(fn rtFunc) *Client {
	return NewClient(&http.Client{Transport: rtFunc(fn)})
}

func httpResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func testCredential() Credential {
	return Credential{
		AccessToken:  "sk-test-access",
		RefreshToken: "sk-test-refresh",
		ExpiresAt:    time.Now().Add(time.Hour),
	}
}

func TestOAuthErrorMessage(t *testing.T) {
	tests := []struct {
		code string
		want string
	}{
		{"authorization_pending", "awaiting approval"},
		{"slow_down", "slow down"},
		{"invalid_grant", "expired or was revoked"},
		{"expired_token", "expired or was revoked"},
		{"access_denied", "denied"},
		{"unauthorized", "no longer authorized"},
		{"sso_required", "SSO"},
		{"no_go_oauth", "Go OAuth"},
		{"no_zen_oauth", "Zen OAuth"},
		{"invalid_plan", "plan is invalid"},
		{"rate_limited", "rate limited"},
		{"invalid_credential", "credential is invalid"},
		{"invalid_response", "invalid response"},
		{"request_timeout", "timed out"},
		{"connection_failed", "could not be reached"},
		{"something_else", "rejected the request"},
	}
	for _, tt := range tests {
		got := (&OAuthError{Code: tt.code}).Error()
		if !strings.Contains(got, tt.want) {
			t.Errorf("code %q: message %q does not contain %q", tt.code, got, tt.want)
		}
	}
}

func TestCredentialValidate(t *testing.T) {
	valid := testCredential()
	tests := []struct {
		name string
		cred Credential
		ok   bool
	}{
		{"valid", valid, true},
		{"missing access", Credential{RefreshToken: valid.RefreshToken, ExpiresAt: valid.ExpiresAt}, false},
		{"missing refresh", Credential{AccessToken: valid.AccessToken, ExpiresAt: valid.ExpiresAt}, false},
		{"zero expiry", Credential{AccessToken: valid.AccessToken, RefreshToken: valid.RefreshToken}, false},
		{"space in token", Credential{AccessToken: "a b", RefreshToken: valid.RefreshToken, ExpiresAt: valid.ExpiresAt}, false},
		{"control in org", Credential{AccessToken: valid.AccessToken, RefreshToken: valid.RefreshToken, ExpiresAt: valid.ExpiresAt, OrganizationID: "a\nb"}, false},
		{"control in email", Credential{AccessToken: valid.AccessToken, RefreshToken: valid.RefreshToken, ExpiresAt: valid.ExpiresAt, Email: "a\x00b"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cred.Validate()
			if (err == nil) != tt.ok {
				t.Fatalf("Validate() error = %v, ok = %v", err, tt.ok)
			}
			if err != nil {
				if oe, ok := err.(*OAuthError); !ok || oe.Code != "invalid_credential" {
					t.Fatalf("unexpected error: %#v", err)
				}
			}
		})
	}
}

func TestConnectionValidateForPlan(t *testing.T) {
	cred := testCredential()
	validRoute := Route{ModelID: "m", Protocol: protocol.Chat, BaseURL: "https://opencode.ai/inference/go/openai"}
	tests := []struct {
		name string
		conn Connection
		plan Plan
		ok   bool
	}{
		{"valid go", Connection{Credential: cred, Routes: map[string]Route{"alias": validRoute}}, PlanGo, true},
		{"valid zen", Connection{Credential: cred, Routes: map[string]Route{"alias": {ModelID: "m", Protocol: protocol.Chat, BaseURL: "https://opencode.ai/zen"}}}, PlanZen, true},
		{"invalid plan", Connection{Credential: cred, Routes: map[string]Route{"alias": validRoute}}, Plan("bad"), false},
		{"no routes", Connection{Credential: cred}, PlanGo, false},
		{"bad route url", Connection{Credential: cred, Routes: map[string]Route{"alias": {ModelID: "m", Protocol: protocol.Chat, BaseURL: "https://evil.example/x"}}}, PlanGo, false},
		{"bad model", Connection{Credential: cred, Routes: map[string]Route{"a b": validRoute}}, PlanGo, false},
		{"control proxy", Connection{Credential: cred, Proxy: "a\nb", Routes: map[string]Route{"alias": validRoute}}, PlanGo, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.conn.ValidateForPlan(tt.plan)
			if (err == nil) != tt.ok {
				t.Fatalf("ValidateForPlan() error = %v, ok = %v", err, tt.ok)
			}
		})
	}
}

func TestPackageProtocol(t *testing.T) {
	tests := []struct {
		pkg  string
		want protocol.Protocol
		ok   bool
	}{
		{"@ai-sdk/openai-compatible", protocol.Chat, true},
		{"aisdk:@ai-sdk/openai-compatible", protocol.Chat, true},
		{"@opencode/ai/providers/openai/chat", protocol.Chat, true},
		{"@opencode-ai/ai/providers/openai/chat", protocol.Chat, true},
		{"@ai-sdk/openai", protocol.Responses, true},
		{"@opencode-ai/ai/providers/openai/responses", protocol.Responses, true},
		{"@ai-sdk/anthropic", protocol.Anthropic, true},
		{"@opencode-ai/ai/providers/anthropic-compatible", protocol.Anthropic, true},
		{"@ai-sdk/unknown", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := packageProtocol(tt.pkg)
		if got != tt.want || ok != tt.ok {
			t.Errorf("packageProtocol(%q) = (%q, %v), want (%q, %v)", tt.pkg, got, ok, tt.want, tt.ok)
		}
	}
}

func TestNormalizeBaseForPlan(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		wire protocol.Protocol
		plan Plan
		want string
		ok   bool
	}{
		{"go chat", "https://opencode.ai/inference/go", protocol.Chat, PlanGo, "https://opencode.ai/inference/go/openai", true},
		{"go anthropic", "https://opencode.ai/inference/go", protocol.Anthropic, PlanGo, "https://opencode.ai/inference/go/anthropic", true},
		{"go openai v1", "https://opencode.ai/inference/go/openai/v1", protocol.Chat, PlanGo, "https://opencode.ai/inference/go/openai", true},
		{"go anthropic v1", "https://opencode.ai/inference/go/anthropic/v1", protocol.Anthropic, PlanGo, "https://opencode.ai/inference/go/anthropic", true},
		{"protocol mismatch openai", "https://opencode.ai/inference/go/openai", protocol.Anthropic, PlanGo, "", false},
		{"protocol mismatch anthropic", "https://opencode.ai/inference/go/anthropic", protocol.Chat, PlanGo, "", false},
		{"zen root", "https://opencode.ai/zen", protocol.Chat, PlanZen, "https://opencode.ai/zen", true},
		{"zen v1", "https://opencode.ai/zen/v1", protocol.Responses, PlanZen, "https://opencode.ai/zen", true},
		{"zen under go plan", "https://opencode.ai/zen", protocol.Chat, PlanGo, "", false},
		{"go under zen plan", "https://opencode.ai/inference/go", protocol.Chat, PlanZen, "", false},
		{"http rejected", "http://opencode.ai/inference/go", protocol.Chat, PlanGo, "", false},
		{"host rejected", "https://evil.example/inference/go", protocol.Chat, PlanGo, "", false},
		{"query rejected", "https://opencode.ai/inference/go?x=1", protocol.Chat, PlanGo, "", false},
		{"fragment rejected", "https://opencode.ai/inference/go#x", protocol.Chat, PlanGo, "", false},
		{"userinfo rejected", "https://user:pass@opencode.ai/inference/go", protocol.Chat, PlanGo, "", false},
		{"unknown path", "https://opencode.ai/other", protocol.Chat, PlanGo, "", false},
		{"invalid plan", "https://opencode.ai/inference/go", protocol.Chat, Plan("bad"), "", false},
		{"invalid protocol", "https://opencode.ai/inference/go", protocol.SystemOne, PlanGo, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := normalizeBaseForPlan(tt.raw, tt.wire, tt.plan)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("normalizeBaseForPlan() = (%q, %v), want (%q, %v)", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestOfficialURL(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{"https://opencode.ai/x", true},
		{"https://opencode.ai:443/x", true},
		{"https://OPENCODE.AI/x", true},
		{"http://opencode.ai/x", false},
		{"https://evil.example/x", false},
		{"https://opencode.ai:8443/x", false},
		{"https://user@opencode.ai/x", false},
	}
	for _, tt := range tests {
		u, err := url.Parse(tt.raw)
		if err != nil {
			t.Fatalf("parse %q: %v", tt.raw, err)
		}
		if got := officialURL(u); got != tt.want {
			t.Errorf("officialURL(%q) = %v, want %v", tt.raw, got, tt.want)
		}
	}
	if officialURL(nil) {
		t.Error("officialURL(nil) = true")
	}
}

func TestValidOpaqueAndText(t *testing.T) {
	if !validOpaque("sk-test", 32) {
		t.Error("valid token rejected")
	}
	for _, bad := range []string{"", "a b", "a\tb", "héllo", strings.Repeat("a", 5)} {
		if validOpaque(bad, 4) {
			t.Errorf("validOpaque(%q) accepted", bad)
		}
	}
	if !validText("hello world", 32) {
		t.Error("valid text rejected")
	}
	for _, bad := range []string{"a\x00b", "a\u2028b", string([]byte{0xff})} {
		if validText(bad, 32) {
			t.Errorf("validText(%q) accepted", bad)
		}
	}
	if validText(strings.Repeat("a", 5), 4) {
		t.Error("oversized text accepted")
	}
}

func TestNewClient(t *testing.T) {
	if got := NewClient(nil).http.Timeout; got != requestTimeout {
		t.Errorf("nil client timeout = %v, want %v", got, requestTimeout)
	}
	if got := NewClient(&http.Client{Timeout: time.Second}).http.Timeout; got != time.Second {
		t.Errorf("short timeout changed to %v", got)
	}
	if got := NewClient(&http.Client{Timeout: time.Hour}).http.Timeout; got != requestTimeout {
		t.Errorf("long timeout = %v, want %v", got, requestTimeout)
	}
	c := NewClient(nil)
	if err := c.http.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Errorf("CheckRedirect = %v, want ErrUseLastResponse", err)
	}
}

func TestStart(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]any
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		gotMethod, gotPath = r.Method, r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		return httpResponse(200, `{"device_code":"dev-code","user_code":"USER-1","verification_uri_complete":"/device","expires_in":600,"interval":5}`), nil
	})
	device, err := c.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/console/auth/device/code" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotBody["client_id"] != clientID || gotBody["supports_org_scope"] != true {
		t.Errorf("request body = %#v", gotBody)
	}
	if device.DeviceCode != "dev-code" || device.UserCode != "USER-1" || device.VerificationURI != "https://opencode.ai/device" || device.Interval != 5*time.Second {
		t.Errorf("device = %#v", device)
	}
	if time.Until(device.ExpiresAt) < 9*time.Minute {
		t.Errorf("expiry too soon: %v", device.ExpiresAt)
	}
}

func TestStartDefaultsIntervalAndRejectsBadResponses(t *testing.T) {
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		return httpResponse(200, `{"device_code":"dev","user_code":"u","verification_uri_complete":"https://opencode.ai/device","expires_in":600}`), nil
	})
	device, err := c.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if device.Interval != 5*time.Second {
		t.Errorf("default interval = %v", device.Interval)
	}

	bodies := []string{
		`{}`,
		`{"device_code":"dev","user_code":"u","verification_uri_complete":"https://opencode.ai/device","expires_in":0}`,
		`{"device_code":"dev","user_code":"u","verification_uri_complete":"https://evil.example/device","expires_in":600}`,
		`{"device_code":"dev","user_code":"u","verification_uri_complete":"https://opencode.ai/device","expires_in":600,"interval":301}`,
		`not json`,
	}
	for _, body := range bodies {
		c := fakeClient(func(r *http.Request) (*http.Response, error) { return httpResponse(200, body), nil })
		if _, err := c.Start(context.Background()); err == nil {
			t.Errorf("Start accepted body %q", body)
		}
	}
}

func TestPollEncodesAndDecodes(t *testing.T) {
	var gotBody map[string]string
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		gotBody = map[string]string{}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		return httpResponse(200, `{"access_token":"sk-test-access","refresh_token":"sk-test-refresh","expires_in":3600,"org_id":"org-1"}`), nil
	})
	token, err := c.Poll(context.Background(), "dev-code")
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if gotBody["grant_type"] != "urn:ietf:params:oauth:grant-type:device_code" || gotBody["device_code"] != "dev-code" || gotBody["client_id"] != clientID {
		t.Errorf("request body = %#v", gotBody)
	}
	if token.AccessToken != "sk-test-access" || token.RefreshToken != "sk-test-refresh" || token.OrganizationID != "org-1" {
		t.Errorf("token = %#v", token)
	}
	if _, err := c.Poll(context.Background(), ""); err == nil {
		t.Error("Poll accepted empty device code")
	}
}

func TestPollMapsOAuthErrors(t *testing.T) {
	for _, code := range []string{"authorization_pending", "slow_down", "invalid_grant", "expired_token", "access_denied"} {
		c := fakeClient(func(r *http.Request) (*http.Response, error) {
			return httpResponse(400, `{"error":"`+code+`"}`), nil
		})
		_, err := c.Poll(context.Background(), "dev")
		oe, ok := err.(*OAuthError)
		if !ok || oe.Code != code {
			t.Errorf("code %q: got %#v", code, err)
		}
	}
}

func TestExchangeRejectsBadTokenResponses(t *testing.T) {
	bodies := []string{
		`{}`,
		`{"access_token":"a","refresh_token":"r","expires_in":0}`,
		`{"access_token":"a","refresh_token":"r","expires_in":2592001}`,
		`{"access_token":"a b","refresh_token":"r","expires_in":60}`,
		`{"access_token":"a","refresh_token":"r","expires_in":60,"org_id":"a b"}`,
		`not json`,
	}
	for _, body := range bodies {
		c := fakeClient(func(r *http.Request) (*http.Response, error) { return httpResponse(200, body), nil })
		if _, err := c.Poll(context.Background(), "dev"); err == nil {
			t.Errorf("Poll accepted body %q", body)
		}
	}
}

func TestIdentify(t *testing.T) {
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer sk-test-access" {
			t.Errorf("missing bearer header: %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/console/api/user":
			return httpResponse(200, `{"id":"u1","email":"a@b.c"}`), nil
		case "/console/api/orgs":
			return httpResponse(200, `[{"id":"o1","name":"Org"}]`), nil
		default:
			return httpResponse(404, `{}`), nil
		}
	})
	user, orgs, err := c.Identify(context.Background(), Token{AccessToken: "sk-test-access"})
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	if user.ID != "u1" || len(orgs) != 1 || orgs[0].ID != "o1" {
		t.Errorf("user = %#v orgs = %#v", user, orgs)
	}

	if _, _, err := c.Identify(context.Background(), Token{}); err == nil {
		t.Error("Identify accepted empty token")
	}
	if _, _, err := c.Identify(context.Background(), Token{AccessToken: "sk-test-access", OrganizationID: "o2"}); err == nil {
		t.Error("Identify accepted missing organization")
	}
}

func TestIdentifyRejectsBadResponses(t *testing.T) {
	tests := []struct {
		name string
		user string
		orgs string
	}{
		{"bad user", `{}`, `[]`},
		{"malformed user", `not json`, `[]`},
		{"null orgs", `{"id":"u"}`, `null`},
		{"bad org id", `{"id":"u"}`, `[{"id":"a b","name":"x"}]`},
		{"duplicate org", `{"id":"u"}`, `[{"id":"o","name":"x"},{"id":"o","name":"y"}]`},
		{"malformed orgs", `{"id":"u"}`, `not json`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := fakeClient(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/console/api/user" {
					return httpResponse(200, tt.user), nil
				}
				return httpResponse(200, tt.orgs), nil
			})
			if _, _, err := c.Identify(context.Background(), Token{AccessToken: "sk-test-access"}); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestRefresh(t *testing.T) {
	var gotBody map[string]string
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		gotBody = map[string]string{}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		return httpResponse(200, `{"access_token":"sk-test-new","refresh_token":"sk-test-refresh-2","expires_in":3600,"org_id":"org-2"}`), nil
	})
	cred, err := c.Refresh(context.Background(), testCredential())
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if gotBody["grant_type"] != "refresh_token" || gotBody["refresh_token"] != "sk-test-refresh" || gotBody["client_id"] != clientID {
		t.Errorf("request body = %#v", gotBody)
	}
	if cred.AccessToken != "sk-test-new" || cred.RefreshToken != "sk-test-refresh-2" || cred.OrganizationID != "org-2" || cred.OrganizationName != "org-2" {
		t.Errorf("credential = %#v", cred)
	}
	if _, err := c.Refresh(context.Background(), Credential{}); err == nil {
		t.Error("Refresh accepted invalid credential")
	}
}

func TestRequestErrorMapping(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"unauthorized", 401, `{}`, "unauthorized"},
		{"forbidden", 403, `{}`, "access_denied"},
		{"rate limited", 429, `{}`, "rate_limited"},
		{"upstream", 500, `{}`, "upstream_error"},
		{"sso tag", 400, `{"_tag":"SsoRequired"}`, "sso_required"},
		{"unauthorized tag", 400, `{"_tag":"Unauthorized"}`, "unauthorized"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := fakeClient(func(r *http.Request) (*http.Response, error) {
				return httpResponse(tt.status, tt.body), nil
			})
			_, err := c.request(context.Background(), http.MethodGet, "/x", nil, nil)
			oe, ok := err.(*OAuthError)
			if !ok || oe.Code != tt.want {
				t.Fatalf("error = %#v, want code %q", err, tt.want)
			}
		})
	}
}

func TestRequestTransportFailures(t *testing.T) {
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("dial refused")
	})
	_, err := c.request(context.Background(), http.MethodGet, "/x", nil, nil)
	if oe, ok := err.(*OAuthError); !ok || oe.Code != "connection_failed" {
		t.Fatalf("error = %#v, want connection_failed", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.request(ctx, http.MethodGet, "/x", nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestRequestRejectsOversizedBody(t *testing.T) {
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		return httpResponse(200, strings.Repeat("a", responseLimit+10)), nil
	})
	_, err := c.request(context.Background(), http.MethodGet, "/x", nil, nil)
	if oe, ok := err.(*OAuthError); !ok || oe.Code != "invalid_response" {
		t.Fatalf("error = %#v, want invalid_response", err)
	}
}

func TestDiscoverForPlan(t *testing.T) {
	configJSON := `{
		"providers": {
			"p1": {
				"package": "@ai-sdk/openai-compatible",
				"settings": {"baseURL": "https://opencode.ai/inference/go"},
				"models": {
					"gpt-x": {"modelID": "up-x"},
					"alias-y": {"package": "@ai-sdk/anthropic"}
				}
			},
			"p2": {
				"disabled": true,
				"package": "@ai-sdk/openai",
				"models": {"hidden": {}}
			}
		}
	}`
	var gotPath string
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		gotPath = r.URL.Path
		return httpResponse(200, configJSON), nil
	})
	routes, err := c.Discover(context.Background(), testCredential())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if gotPath != "/console/api/v2/config" {
		t.Errorf("path = %q", gotPath)
	}
	if len(routes) != 2 {
		t.Fatalf("routes = %#v", routes)
	}
	if got := routes["gpt-x"]; got.ModelID != "up-x" || got.Protocol != protocol.Chat || got.BaseURL != "https://opencode.ai/inference/go/openai" {
		t.Errorf("gpt-x = %#v", got)
	}
	if got := routes["alias-y"]; got.ModelID != "alias-y" || got.Protocol != protocol.Anthropic || got.BaseURL != "https://opencode.ai/inference/go/anthropic" {
		t.Errorf("alias-y = %#v", got)
	}
}

func TestDiscoverDropsAmbiguousAliases(t *testing.T) {
	configJSON := `{
		"providers": {
			"p1": {"package": "@ai-sdk/openai-compatible", "settings": {"baseURL": "https://opencode.ai/inference/go"}, "models": {"dup": {}}},
			"p2": {"package": "@ai-sdk/anthropic", "settings": {"baseURL": "https://opencode.ai/inference/go"}, "models": {"dup": {}}}
		}
	}`
	c := fakeClient(func(r *http.Request) (*http.Response, error) { return httpResponse(200, configJSON), nil })
	if _, err := c.Discover(context.Background(), testCredential()); err == nil {
		t.Fatal("expected no routes error for fully ambiguous config")
	}
}

func TestDiscoverSkipsUnsupportedEntries(t *testing.T) {
	configJSON := `{
		"providers": {
			"p1": {
				"package": "@ai-sdk/openai-compatible",
				"settings": {"baseURL": "https://opencode.ai/inference/go"},
				"models": {
					"good": {},
					"disabled": {"disabled": true},
					"badname": {},
					"unknownpkg": {"package": "@ai-sdk/unknown"},
					"badbase": {"settings": {"baseURL": "https://evil.example/x"}}
				}
			}
		}
	}`
	c := fakeClient(func(r *http.Request) (*http.Response, error) { return httpResponse(200, configJSON), nil })
	routes, err := c.Discover(context.Background(), testCredential())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(routes) != 2 {
		t.Fatalf("routes = %#v", routes)
	}
	if _, ok := routes["good"]; !ok {
		t.Error("good route missing")
	}
	if _, ok := routes["unknownpkg"]; ok {
		t.Error("unknown package route included")
	}
}

func TestDiscoverErrors(t *testing.T) {
	cred := testCredential()
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		return httpResponse(200, `{}`), nil
	})
	if _, err := c.DiscoverForPlan(context.Background(), cred, Plan("bad")); err == nil {
		t.Error("invalid plan accepted")
	}
	if _, err := c.DiscoverForPlan(context.Background(), Credential{}, PlanGo); err == nil {
		t.Error("invalid credential accepted")
	}
	if _, err := c.DiscoverForPlan(context.Background(), cred, PlanGo); err == nil {
		t.Error("nil providers accepted")
	}
	c = fakeClient(func(r *http.Request) (*http.Response, error) {
		return httpResponse(200, `{"providers":{}}`), nil
	})
	_, err := c.DiscoverForPlan(context.Background(), cred, PlanZen)
	if oe, ok := err.(*OAuthError); !ok || oe.Code != "no_zen_oauth" {
		t.Errorf("zen empty error = %#v", err)
	}
}

// TestResponseErrorDirect pins the two fallback branches of responseError that
// the request-level table in TestRequestErrorMapping does not reach: a 200 with
// no usable body and an unknown error code.
func TestResponseErrorDirect(t *testing.T) {
	tests := []struct {
		status int
		body   string
		want   string
	}{
		{200, `{}`, "upstream_error"},
		{400, `{"error":"bogus"}`, "upstream_error"},
	}
	for _, tt := range tests {
		err := responseError(tt.status, []byte(tt.body))
		if oe, ok := err.(*OAuthError); !ok || oe.Code != tt.want {
			t.Errorf("responseError(%d, %q) = %#v, want %q", tt.status, tt.body, err, tt.want)
		}
	}
}
