package identity

import (
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func identityRequest(headers map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "http://example.test/v1/messages", nil)
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	return r
}

func TestDeriveRequestIDsHeaderSignal(t *testing.T) {
	body := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}}
	tests := []struct {
		name     string
		headers  map[string]string
		body     map[string]any
		scope    string
		want     string
		wantSame bool
	}{
		{
			name:    "session header wins and is scoped",
			headers: map[string]string{"x-opencode-session": "conv-a"},
			body:    body,
			scope:   "caller",
			want:    CanonicalSessionID("caller\x00conv-a"),
		},
		{
			name:    "header is trimmed",
			headers: map[string]string{"x-opencode-session": "  conv-a  "},
			body:    body,
			scope:   "caller",
			want:    CanonicalSessionID("caller\x00conv-a"),
		},
		{
			name:    "official session is preserved verbatim",
			headers: map[string]string{"x-opencode-session": "ses_000000000ffeABCDEFGHIJKLMN"},
			scope:   "caller",
			want:    "ses_000000000ffeABCDEFGHIJKLMN",
		},
		{
			name:    "affinity header is used when session is absent",
			headers: map[string]string{"x-session-affinity": "affinity"},
			scope:   "caller",
			want:    CanonicalSessionID("caller\x00affinity"),
		},
		{
			name:  "conversation body seeds the session",
			body:  body,
			scope: "caller",
			want:  CanonicalSessionID("caller\x00" + conversationSeed(body)),
		},
		{
			name:    "different scopes never share a session",
			headers: map[string]string{"x-opencode-session": "conv-a"},
			scope:   "other",
			want:    CanonicalSessionID("other\x00conv-a"),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := DeriveRequestIDs(identityRequest(test.headers), test.body, test.scope)
			if got.Session != test.want {
				t.Fatalf("Session = %q, want %q", got.Session, test.want)
			}
			if !strings.HasPrefix(got.Request, "req_") {
				t.Fatalf("Request = %q, want req_ prefix", got.Request)
			}
			if !messageIDPattern.MatchString(got.Message) {
				t.Fatalf("Message = %q, want message id shape", got.Message)
			}
		})
	}
}

func TestDeriveRequestIDsChildParentProject(t *testing.T) {
	child := "ses_000000000ffeCHILDCHILDCHIL"
	parent := "ses_000000000ffePARENTPARENTPA"
	r := identityRequest(map[string]string{
		"x-opencode-session":    "parent-conv",
		"x-opencode-session-id": child,
		"x-parent-session-id":   parent,
		"x-opencode-project":    "proj-1",
	})
	got := DeriveRequestIDs(r, nil, "scope")
	if got.ChildSession != child {
		t.Errorf("ChildSession = %q, want official child preserved", got.ChildSession)
	}
	if got.ParentSession != parent {
		t.Errorf("ParentSession = %q, want official parent preserved", got.ParentSession)
	}
	if got.Project != "proj-1" {
		t.Errorf("Project = %q, want proj-1", got.Project)
	}

	r = identityRequest(map[string]string{
		"x-opencode-session":    "parent-conv",
		"x-opencode-session-id": "plain-child",
		"x-parent-session-id":   "plain-parent",
	})
	got = DeriveRequestIDs(r, map[string]any{"metadata": map[string]any{"project_id": "body-proj"}}, "scope")
	if got.ChildSession != CanonicalSessionID("scope\x00plain-child") {
		t.Errorf("ChildSession = %q, want scoped child", got.ChildSession)
	}
	if got.ParentSession != CanonicalSessionID("scope\x00plain-parent") {
		t.Errorf("ParentSession = %q, want scoped parent", got.ParentSession)
	}
	if got.Project != "body-proj" {
		t.Errorf("Project = %q, want body-proj", got.Project)
	}
}

func TestDeriveRequestIDsDeterminism(t *testing.T) {
	body := map[string]any{
		"system": "be nice",
		"messages": []any{
			map[string]any{"role": "user", "content": "first"},
		},
	}
	first := DeriveRequestIDs(identityRequest(nil), body, "scope")
	second := DeriveRequestIDs(identityRequest(nil), body, "scope")
	if first.Session != second.Session {
		t.Errorf("session not deterministic: %q != %q", first.Session, second.Session)
	}
	if first.Message != second.Message {
		t.Errorf("message id not pinned to a turn: %q != %q", first.Message, second.Message)
	}
	if first.Request == second.Request {
		t.Errorf("request id should be unique per request: %q", first.Request)
	}
	other := DeriveRequestIDs(identityRequest(nil), body, "other-scope")
	if first.Session == other.Session {
		t.Errorf("different scopes share session %q", first.Session)
	}
}

func TestDeriveRequestIDsFallbacks(t *testing.T) {
	got := DeriveRequestIDs(identityRequest(nil), nil, "")
	if got.Session == "" {
		t.Error("empty request produced no session")
	}
	if !strings.HasPrefix(got.Session, "ses_") || !canonicalSessionPattern.MatchString(got.Session) {
		t.Errorf("Session = %q, want canonical shape", got.Session)
	}
	if got.ChildSession != "" {
		t.Errorf("ChildSession = %q, want empty", got.ChildSession)
	}
	if got.ParentSession != "" {
		t.Errorf("ParentSession = %q, want empty", got.ParentSession)
	}
	if len(got.Project) != 40 || strings.ToLower(got.Project) != got.Project {
		t.Errorf("Project = %q, want 40 lowercase hex", got.Project)
	}

	got = DeriveRequestIDs(identityRequest(nil), map[string]any{"previous_response_id": "resp-1"}, "s")
	if got.Session != CanonicalSessionID("s\x00resp-1") {
		t.Errorf("previous_response_id not used as fallback: %q", got.Session)
	}

	got = DeriveRequestIDs(identityRequest(nil), map[string]any{"conversation_id": "body-conv"}, "s")
	if got.Session != CanonicalSessionID("s\x00body-conv") {
		t.Errorf("body conversation_id not used: %q", got.Session)
	}

	got = DeriveRequestIDs(identityRequest(nil), map[string]any{"metadata": map[string]any{"session_id": "meta-conv"}}, "s")
	if got.Session != CanonicalSessionID("s\x00meta-conv") {
		t.Errorf("metadata session_id not used: %q", got.Session)
	}
}

func TestConversationSeed(t *testing.T) {
	base := map[string]any{
		"system": "system prompt",
		"messages": []any{
			map[string]any{"role": "system", "content": "extra system"},
			map[string]any{"role": "user", "content": "hello"},
		},
	}
	seed := conversationSeed(base)
	if seed == "" {
		t.Fatal("empty seed")
	}
	grown := map[string]any{
		"system": "system prompt",
		"messages": []any{
			map[string]any{"role": "system", "content": "extra system"},
			map[string]any{"role": "user", "content": "hello"},
			map[string]any{"role": "assistant", "content": "hi"},
			map[string]any{"role": "user", "content": "next"},
		},
	}
	if got := conversationSeed(grown); got != seed {
		t.Errorf("seed changed as history grew: %q != %q", got, seed)
	}
	changed := map[string]any{
		"system":   "system prompt",
		"messages": []any{map[string]any{"role": "user", "content": "different"}},
	}
	if got := conversationSeed(changed); got == seed {
		t.Error("different first user turn produced the same seed")
	}
	if got := conversationSeed(map[string]any{"messages": []any{map[string]any{"role": "assistant", "content": "x"}}}); got != "" {
		t.Errorf("seed without user turn = %q, want empty", got)
	}

	input := map[string]any{"input": "responses input"}
	if got := conversationSeed(input); got == "" {
		t.Error("string input produced empty seed")
	}
}

func TestUserTurnFingerprint(t *testing.T) {
	body := map[string]any{"messages": []any{
		map[string]any{"role": "user", "content": "one"},
		map[string]any{"role": "assistant", "content": "reply"},
		map[string]any{"role": "user", "content": "two"},
	}}
	got := userTurn(body)
	if got != turnFingerprint(2, "two") {
		t.Errorf("userTurn = %q, want fingerprint of second user turn", got)
	}
	if got != userTurn(body) {
		t.Error("userTurn is not deterministic")
	}
	if userTurn(map[string]any{"messages": []any{map[string]any{"role": "assistant", "content": "x"}}}) != "" {
		t.Error("assistant-only body should have empty turn")
	}
	if userTurn(map[string]any{"input": "prompt"}) != turnFingerprint(1, "prompt") {
		t.Error("string input not fingerprinted as one turn")
	}

	tool := map[string]any{"messages": []any{
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "content": "ok"},
		}},
	}}
	if got := userTurn(tool); got != "" {
		t.Errorf("tool result counted as user turn: %q", got)
	}
	if !carriesToolResult(tool["messages"].([]any)[0].(map[string]any)["content"]) {
		t.Error("carriesToolResult missed tool_result block")
	}
	if carriesToolResult("plain") || carriesToolResult([]any{map[string]any{"type": "text"}}) {
		t.Error("carriesToolResult false positives")
	}
}

func TestClaudeCodeSessionID(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"empty", "", ""},
		{"underscore form", "user_abc_account_def_session_12345678-1234-1234-1234-123456789abc", "12345678-1234-1234-1234-123456789abc"},
		{"json form", `{"session_id":"json-session"}`, "json-session"},
		{"plain text", "not a session", ""},
		{"json without session", `{"other":"x"}`, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := claudeCodeSessionID(test.input); got != test.want {
				t.Fatalf("claudeCodeSessionID(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestCanonicalSessionID(t *testing.T) {
	official := "ses_000000000ffeABCDEFGHIJKLMN"
	if got := CanonicalSessionID(official); got != official {
		t.Errorf("official session changed: %q", got)
	}

	first := CanonicalSessionID("conversation")
	second := CanonicalSessionID("conversation")
	if first != second {
		t.Errorf("canonical session not deterministic: %q != %q", first, second)
	}
	if !canonicalSessionPattern.MatchString(first) {
		t.Errorf("canonical session shape = %q", first)
	}
	if !descendingTimePartPattern.MatchString(first[4:16]) {
		t.Errorf("canonical time part = %q, want descending shape", first[4:16])
	}
	if got := CanonicalSessionID("different"); got == first {
		t.Error("different signals share a canonical session")
	}

	officialTests := []struct {
		value string
		want  bool
	}{
		{official, true},
		{"ses_000000000fffABCDEFGHIJKLMN", true},
		{"ses_000000000ffeABCDEFGHIJKLM", false},
		{"ses_000000000ffeABCDEFGHIJKLMNO", false},
		{"ses_000000000ffeABCDEFGHIJKLM!", false},
		{"msg_000000000ffeABCDEFGHIJKLMN", false},
		{"", false},
	}
	for _, test := range officialTests {
		if got := isOfficialSessionID(test.value); got != test.want {
			t.Errorf("isOfficialSessionID(%q) = %v, want %v", test.value, got, test.want)
		}
	}
}

func TestScopedSessionID(t *testing.T) {
	official := "ses_000000000ffeABCDEFGHIJKLMN"
	if got := scopedSessionID("scope", official); got != official {
		t.Errorf("official session scoped: %q", got)
	}
	if got := scopedSessionID("scope", "plain"); got != CanonicalSessionID("scope\x00plain") {
		t.Errorf("scoped plain = %q", got)
	}
	if scopedSessionID("a", "x") == scopedSessionID("b", "x") {
		t.Error("scopes do not separate sessions")
	}
}

func TestBase62Fixed(t *testing.T) {
	tests := []struct {
		n     int64
		width int
		want  string
	}{
		{0, 5, "00000"},
		{1, 3, "001"},
		{61, 2, "0z"},
		{62, 3, "010"},
		{3843, 2, "zz"},
	}
	for _, test := range tests {
		if got := base62Fixed(bigInt(test.n), test.width); got != test.want {
			t.Errorf("base62Fixed(%d, %d) = %q, want %q", test.n, test.width, got, test.want)
		}
	}
}

func bigInt(value int64) *big.Int {
	return new(big.Int).SetInt64(value)
}

func TestRandomIdentifiers(t *testing.T) {
	id := RandomID("pre", 8)
	if !strings.HasPrefix(id, "pre_") || len(id) != len("pre_")+16 {
		t.Errorf("RandomID = %q", id)
	}
	if RandomID("pre", 8) == id {
		t.Error("RandomID repeated")
	}

	project := RandomProjectID()
	if len(project) != 40 || strings.ToLower(project) != project {
		t.Errorf("RandomProjectID = %q, want 40 lowercase hex", project)
	}
	if RandomProjectID() == project {
		t.Error("RandomProjectID repeated")
	}

	now := time.UnixMilli(1700000000000)
	ascending := AscendingID("msg", now)
	if !messageIDPattern.MatchString(ascending) {
		t.Errorf("AscendingID = %q, want message id shape", ascending)
	}
	if AscendingID("msg", now) == ascending {
		t.Error("AscendingID repeated")
	}

	if got := randomBase62(16); len(got) != 16 {
		t.Errorf("randomBase62 length = %d", len(got))
	}
}

func TestDescendingTimePart(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	hash := []byte{1, 2, 3, 4, 5, 6}
	got := descendingTimePart(now, hash)
	if len(got) != 12 {
		t.Fatalf("descendingTimePart length = %d, want 12", len(got))
	}
	if !descendingTimePartPattern.MatchString(got) {
		t.Errorf("descendingTimePart = %q, want descending shape", got)
	}
	if got[len(got)-3:] != "ffe" {
		t.Errorf("descendingTimePart = %q, want counter 1 suffix ffe", got)
	}
}

func TestUserMessageID(t *testing.T) {
	official := "msg_000000000001ABCDEFGHIJKLMN"
	r := identityRequest(map[string]string{"x-opencode-request": official})
	if got := UserMessageID(r, nil, "session"); got != official {
		t.Errorf("official message id not preserved: %q", got)
	}

	r = identityRequest(map[string]string{"x-opencode-request": "not-an-id"})
	body := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hello"}}}
	first := UserMessageID(r, body, "session-a")
	second := UserMessageID(identityRequest(nil), body, "session-a")
	if first != second {
		t.Errorf("same turn got different ids: %q != %q", first, second)
	}
	if !messageIDPattern.MatchString(first) {
		t.Errorf("generated message id = %q", first)
	}

	other := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "other"}}}
	if got := UserMessageID(identityRequest(nil), nil, "session-a"); got != first {
		t.Errorf("turn-less request did not reuse latest id: %q != %q", got, first)
	}
	if got := UserMessageID(identityRequest(nil), other, "session-a"); got == first {
		t.Error("different turns share a message id")
	}
}

func TestMessageStoreTTL(t *testing.T) {
	store := &messageStore{turns: map[string]messageEntry{}, latest: map[string]messageEntry{}}
	now := time.UnixMilli(1700000000000)
	id := store.idFor("session", "turn", now)
	if got := store.idFor("session", "turn", now.Add(time.Hour)); got != id {
		t.Errorf("live turn id changed: %q != %q", got, id)
	}
	fresh := store.idFor("session", "turn", now.Add(time.Hour+messageTTL+time.Second))
	if fresh == id {
		t.Error("expired turn kept its id")
	}
	if got := store.idFor("session", "", now.Add(time.Hour+messageTTL+2*time.Second)); got != fresh {
		t.Errorf("empty turn = %q, want latest %q", got, fresh)
	}
	if got := store.idFor("other", "", now); !messageIDPattern.MatchString(got) {
		t.Errorf("unknown session latest = %q", got)
	}
}

func TestMessageStorePrune(t *testing.T) {
	store := &messageStore{turns: map[string]messageEntry{}, latest: map[string]messageEntry{}}
	now := time.UnixMilli(1700000000000)
	for i := 0; i < messageStoreLimit+1; i++ {
		store.turns[string(rune(i))] = messageEntry{id: "old", seen: now.Add(-messageTTL - time.Second)}
	}
	store.idFor("session", "turn", now)
	if len(store.turns) >= messageStoreLimit {
		t.Errorf("prune left %d turns, want fewer than %d", len(store.turns), messageStoreLimit)
	}
}

func TestDeriveRequestIDsMalformedPayload(t *testing.T) {
	bodies := []map[string]any{
		{"messages": "not-a-list"},
		{"messages": []any{"not-an-object", 42}},
		{"metadata": "not-an-object"},
		{"input": 42},
		{"conversation_id": 42},
	}
	for i, body := range bodies {
		got := DeriveRequestIDs(identityRequest(nil), body, "scope")
		if got.Session == "" || !canonicalSessionPattern.MatchString(got.Session) {
			t.Errorf("body %d produced session %q", i, got.Session)
		}
		if !messageIDPattern.MatchString(got.Message) {
			t.Errorf("body %d produced message %q", i, got.Message)
		}
	}
}

func TestDeriveRequestIDsJSONPayload(t *testing.T) {
	var body map[string]any
	if err := json.Unmarshal([]byte(`{"messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"user_x_account_y_session_12345678-1234-1234-1234-123456789abc"}}`), &body); err != nil {
		t.Fatal(err)
	}
	got := DeriveRequestIDs(identityRequest(nil), body, "scope")
	want := CanonicalSessionID("scope\x00" + "12345678-1234-1234-1234-123456789abc")
	if got.Session != want {
		t.Errorf("claude session not used: %q, want %q", got.Session, want)
	}
}
