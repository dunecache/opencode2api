package httpx

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

func TestUserAgents(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"v2", V2UserAgent(), "opencode/latest/" + v2ClientVersion + "/cli"},
		{"v1", V1UserAgent(), "opencode/" + v1ClientVersion},
		{"v1 model", V1ModelUserAgent(V1ChatSDK), "opencode/" + v1ClientVersion + " ai-sdk/provider-utils/" + V1ChatSDK + " runtime/bun/" + v1BunVersion},
		{"v1 responses", V1ModelUserAgent(V1ResponsesSDK), "opencode/" + v1ClientVersion + " ai-sdk/provider-utils/" + V1ResponsesSDK + " runtime/bun/" + v1BunVersion},
		{"v1 anthropic", V1ModelUserAgent(V1AnthropicSDK), "opencode/" + v1ClientVersion + " ai-sdk/provider-utils/" + V1AnthropicSDK + " runtime/bun/" + v1BunVersion},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.got != test.want {
				t.Fatalf("got %q, want %q", test.got, test.want)
			}
		})
	}
}

func TestWriteJSON(t *testing.T) {
	recorder := httptest.NewRecorder()
	WriteJSON(recorder, http.StatusCreated, map[string]any{"ok": true})
	if recorder.Code != http.StatusCreated {
		t.Errorf("status = %d, want 201", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := strings.TrimSpace(recorder.Body.String()); got != `{"ok":true}` {
		t.Errorf("body = %q", got)
	}
}

func TestWriteJSONStatus(t *testing.T) {
	recorder := httptest.NewRecorder()
	recorder.Header().Set("Content-Type", "text/plain")
	WriteJSONStatus(recorder, http.StatusAccepted, []int{1, 2})
	if recorder.Code != http.StatusAccepted {
		t.Errorf("status = %d, want 202", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/plain" {
		t.Errorf("Content-Type changed to %q", got)
	}
	if got := strings.TrimSpace(recorder.Body.String()); got != "[1,2]" {
		t.Errorf("body = %q", got)
	}
}

func TestWriteSSE(t *testing.T) {
	recorder := httptest.NewRecorder()
	if err := WriteSSE(recorder, "log", 7, map[string]int{"a": 1}); err != nil {
		t.Fatalf("WriteSSE error: %v", err)
	}
	want := "id: 7\nevent: log\ndata: {\"a\":1}\n\n"
	if got := recorder.Body.String(); got != want {
		t.Errorf("WriteSSE = %q, want %q", got, want)
	}

	recorder = httptest.NewRecorder()
	if err := WriteSSE(recorder, "", 0, "plain"); err != nil {
		t.Fatalf("WriteSSE error: %v", err)
	}
	if got := recorder.Body.String(); got != "data: \"plain\"\n\n" {
		t.Errorf("WriteSSE without metadata = %q", got)
	}

	recorder = httptest.NewRecorder()
	if err := WriteSSE(recorder, "bad", 1, make(chan int)); err == nil {
		t.Error("WriteSSE did not fail on an unencodable value")
	}
	if recorder.Body.Len() != 0 {
		t.Errorf("WriteSSE wrote before encoding: %q", recorder.Body.String())
	}

	if err := WriteSSE(errorWriter{}, "event", 1, map[string]int{"a": 1}); err == nil {
		t.Error("WriteSSE did not report a write error")
	}
}

type errorWriter struct{}

func (errorWriter) Header() http.Header        { return http.Header{} }
func (errorWriter) Write([]byte) (int, error)  { return 0, errors.New("write failed") }
func (errorWriter) WriteHeader(statusCode int) {}

type trackingBody struct {
	reader io.Reader
	read   int
	closed bool
}

func (b *trackingBody) Read(p []byte) (int, error) {
	n, err := b.reader.Read(p)
	b.read += n
	return n, err
}

func (b *trackingBody) Close() error {
	b.closed = true
	return nil
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestDrainAndClose(t *testing.T) {
	DrainAndClose(nil)

	small := &trackingBody{reader: strings.NewReader("hello")}
	DrainAndClose(small)
	if !small.closed || small.read != 5 {
		t.Errorf("small body read=%d closed=%v", small.read, small.closed)
	}

	large := &trackingBody{reader: strings.NewReader(strings.Repeat("x", 200<<10))}
	DrainAndClose(large)
	if !large.closed {
		t.Error("large body was not closed")
	}
	if large.read > 64<<10 {
		t.Errorf("drained %d bytes, want at most %d", large.read, 64<<10)
	}

	failing := &trackingBody{reader: failingReader{}}
	DrainAndClose(failing)
	if !failing.closed {
		t.Error("failing body was not closed")
	}
}

func TestNewBunTransport(t *testing.T) {
	transport, err := NewBunTransport(BunOptions{})
	if err != nil {
		t.Fatalf("NewBunTransport error: %v", err)
	}
	if transport.maxIdlePerHost != http.DefaultMaxIdleConnsPerHost {
		t.Errorf("maxIdlePerHost = %d, want default", transport.maxIdlePerHost)
	}
	if !transport.keepAlive {
		t.Error("keepAlive = false by default")
	}
	if transport.idle == nil {
		t.Error("idle map is nil")
	}

	transport, err = NewBunTransport(BunOptions{MaxIdleConnsPerHost: 3, DisableKeepAlives: true})
	if err != nil {
		t.Fatalf("NewBunTransport error: %v", err)
	}
	if transport.maxIdlePerHost != 3 {
		t.Errorf("maxIdlePerHost = %d, want 3", transport.maxIdlePerHost)
	}
	if transport.keepAlive {
		t.Error("keepAlive = true with DisableKeepAlives")
	}

	for _, scheme := range []string{"http", "https", "socks5", "socks5h"} {
		if _, err := NewBunTransport(BunOptions{Proxy: &url.URL{Scheme: scheme}}); err != nil {
			t.Errorf("proxy scheme %q rejected: %v", scheme, err)
		}
	}
	if _, err := NewBunTransport(BunOptions{Proxy: &url.URL{Scheme: "ftp"}}); err == nil {
		t.Error("unsupported proxy scheme accepted")
	}
}

func TestBunReplayable(t *testing.T) {
	get := &http.Request{Method: http.MethodGet, Header: http.Header{}}
	head := &http.Request{Method: http.MethodHead, Header: http.Header{}}
	options := &http.Request{Method: http.MethodOptions, Header: http.Header{}}
	trace := &http.Request{Method: http.MethodTrace, Header: http.Header{}}
	empty := &http.Request{Method: "", Header: http.Header{}}
	post := &http.Request{Method: http.MethodPost, Header: http.Header{}}
	idempotent := &http.Request{Method: http.MethodPost, Header: http.Header{"Idempotency-Key": []string{"k"}}}
	lowerIdempotent := &http.Request{Method: http.MethodPost, Header: http.Header{"X-Idempotency-Key": []string{"k"}}}
	bodyPost := &http.Request{Method: http.MethodPost, Header: http.Header{"Idempotency-Key": []string{"k"}}}

	tests := []struct {
		name string
		req  *http.Request
		body []byte
		want bool
	}{
		{"get", get, nil, true},
		{"head", head, nil, true},
		{"options", options, nil, true},
		{"trace", trace, nil, true},
		{"empty method", empty, nil, true},
		{"post without idempotency", post, nil, false},
		{"post with idempotency", idempotent, nil, true},
		{"post with x-idempotency", lowerIdempotent, nil, true},
		{"post with body and no getbody", bodyPost, []byte("x"), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := bunReplayable(test.req, test.body); got != test.want {
				t.Fatalf("bunReplayable = %v, want %v", got, test.want)
			}
		})
	}

	replayableBody := &http.Request{Method: http.MethodPost, Header: http.Header{"Idempotency-Key": []string{"k"}}, GetBody: func() (io.ReadCloser, error) { return http.NoBody, nil }}
	if !bunReplayable(replayableBody, []byte("x")) {
		t.Error("post with GetBody should be replayable")
	}
}

func TestReadRequestBody(t *testing.T) {
	req := &http.Request{}
	if body, err := readRequestBody(req); body != nil || err != nil {
		t.Errorf("nil body = %#v, %v", body, err)
	}

	req = &http.Request{Body: http.NoBody}
	if body, err := readRequestBody(req); body != nil || err != nil {
		t.Errorf("NoBody = %#v, %v", body, err)
	}

	tracked := &trackingBody{reader: strings.NewReader("hello")}
	req = &http.Request{Body: tracked}
	body, err := readRequestBody(req)
	if err != nil {
		t.Fatalf("readRequestBody error: %v", err)
	}
	if string(body) != "hello" {
		t.Errorf("body = %q", body)
	}
	if !tracked.closed {
		t.Error("request body was not closed")
	}

	req = &http.Request{Body: &trackingBody{reader: failingReader{}}}
	if _, err := readRequestBody(req); err == nil {
		t.Error("readRequestBody ignored a read error")
	}
}

func TestBunContextError(t *testing.T) {
	sentinel := errors.New("plain")
	if got := bunContextError(context.Background(), sentinel); got != sentinel {
		t.Errorf("bunContextError active = %v", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := bunContextError(ctx, sentinel); got != context.Canceled {
		t.Errorf("bunContextError canceled = %v, want context.Canceled", got)
	}

	cause := errors.New("cause")
	causeCtx, cancelCause := context.WithCancelCause(context.Background())
	cancelCause(cause)
	if got := bunContextError(causeCtx, sentinel); got != cause {
		t.Errorf("bunContextError cause = %v, want %v", got, cause)
	}
}

func TestIsBunEncoding(t *testing.T) {
	for _, encoding := range []string{"gzip", "x-gzip", "deflate", "br", "zstd"} {
		if !isBunEncoding(encoding) {
			t.Errorf("isBunEncoding(%q) = false", encoding)
		}
	}
	for _, encoding := range []string{"", "identity", "compress", "GZIP"} {
		if isBunEncoding(encoding) {
			t.Errorf("isBunEncoding(%q) = true", encoding)
		}
	}
}

func TestValidHeaderField(t *testing.T) {
	tests := []struct {
		name  string
		field string
		value string
		want  bool
	}{
		{"token", "Content-Type", "application/json", true},
		{"underscore", "x_test", "value", true},
		{"tab value", "X-Test", "a\tb", true},
		{"empty name", "", "value", false},
		{"space in name", "bad name", "value", false},
		{"colon in name", "bad:name", "value", false},
		{"newline in name", "bad\nname", "value", false},
		{"non-ascii name", "bad\x80name", "value", false},
		{"newline in value", "X-Test", "bad\nvalue", false},
		{"nul in value", "X-Test", "bad\x00value", false},
		{"del in value", "X-Test", "bad\x7fvalue", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validHeaderField(test.field, test.value); got != test.want {
				t.Fatalf("validHeaderField(%q, %q) = %v, want %v", test.field, test.value, got, test.want)
			}
		})
	}
}

func TestBunRequestHead(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "https://example.com/path?q=1", strings.NewReader("hi"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Test", "v")
	req.Header.Set("Accept", "*/*")

	head, decompress, err := bunRequestHead(req, []byte("hi"))
	if err != nil {
		t.Fatalf("bunRequestHead error: %v", err)
	}
	if !decompress {
		t.Error("decompress = false, want transport-provided Accept-Encoding")
	}
	text := string(head)
	for _, want := range []string{
		"POST /path?q=1 HTTP/1.1\r\n",
		"Content-Length: 2\r\n",
		"Connection: keep-alive\r\n",
		"Host: example.com\r\n",
		"Accept: */*\r\n",
		"Accept-Encoding: gzip, deflate, br, zstd\r\n",
		"x-test: v\r\n",
		"User-Agent: Bun/" + v1BunVersion + "\r\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("request head missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "X-Test:") {
		t.Errorf("custom header not lowercased:\n%s", text)
	}

	req, err = http.NewRequest(http.MethodGet, "https://example.com:443/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", "custom")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Host", "ignored.example")
	head, decompress, err = bunRequestHead(req, nil)
	if err != nil {
		t.Fatalf("bunRequestHead error: %v", err)
	}
	if decompress {
		t.Error("decompress = true with caller Accept-Encoding")
	}
	text = string(head)
	for _, want := range []string{
		"User-Agent: custom\r\n",
		"Accept-Encoding: identity\r\n",
		"Host: example.com\r\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("request head missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "ignored.example") {
		t.Errorf("caller Host was not ignored:\n%s", text)
	}
	if strings.Contains(text, "Content-Length") {
		t.Errorf("bodyless request has Content-Length:\n%s", text)
	}

	badHeader, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	badHeader.Header["Bad Header"] = []string{"x"}
	if _, _, err := bunRequestHead(badHeader, nil); err == nil {
		t.Error("invalid header accepted")
	}

	badMethod, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	badMethod.Method = "BAD METHOD"
	if _, _, err := bunRequestHead(badMethod, nil); err == nil {
		t.Error("invalid method accepted")
	}

	badHost, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	badHost.URL.Host = "bad host"
	badHost.Host = ""
	if _, _, err := bunRequestHead(badHost, nil); err == nil {
		t.Error("invalid host accepted")
	}

	badURI, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	badURI.URL.Opaque = "/a b"
	if _, _, err := bunRequestHead(badURI, nil); err == nil {
		t.Error("invalid request URI accepted")
	}
}

func TestNewBunDecoder(t *testing.T) {
	data := []byte(strings.Repeat("compress me ", 100))

	roundTrip := func(t *testing.T, encoding string, encode func(io.Writer)) {
		t.Helper()
		var buffer bytes.Buffer
		encode(&buffer)
		reader, release, err := newBunDecoder(encoding, &buffer)
		if err != nil {
			t.Fatalf("newBunDecoder(%q) error: %v", encoding, err)
		}
		if release != nil {
			defer release()
		}
		got, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("ReadAll(%q) error: %v", encoding, err)
		}
		if !bytes.Equal(got, data) {
			t.Errorf("decoded %q data mismatch", encoding)
		}
	}

	roundTrip(t, "gzip", func(w io.Writer) {
		writer := gzip.NewWriter(w)
		_, _ = writer.Write(data)
		_ = writer.Close()
	})
	roundTrip(t, "deflate", func(w io.Writer) {
		writer := zlib.NewWriter(w)
		_, _ = writer.Write(data)
		_ = writer.Close()
	})
	roundTrip(t, "deflate", func(w io.Writer) {
		writer, _ := flate.NewWriter(w, flate.DefaultCompression)
		_, _ = writer.Write(data)
		_ = writer.Close()
	})
	roundTrip(t, "br", func(w io.Writer) {
		writer := brotli.NewWriter(w)
		_, _ = writer.Write(data)
		_ = writer.Close()
	})
	roundTrip(t, "zstd", func(w io.Writer) {
		writer, err := zstd.NewWriter(w)
		if err != nil {
			t.Fatalf("zstd writer: %v", err)
		}
		_, _ = writer.Write(data)
		_ = writer.Close()
	})

	if _, _, err := newBunDecoder("gzip", bytes.NewReader([]byte("not gzip"))); err == nil {
		t.Error("newBunDecoder accepted invalid gzip")
	}
	if _, _, err := newBunDecoder("deflate", bytes.NewReader(nil)); err == nil {
		t.Error("newBunDecoder accepted empty deflate")
	}
}

func TestBunTransportRoundTripValidation(t *testing.T) {
	transport, err := NewBunTransport(BunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	transport.CloseIdleConnections()

	req := &http.Request{Method: http.MethodGet}
	if _, err := transport.RoundTrip(req); err == nil {
		t.Error("RoundTrip accepted a nil URL")
	}

	req, _ = http.NewRequest(http.MethodGet, "ftp://example.com/", nil)
	if _, err := transport.RoundTrip(req); err == nil {
		t.Error("RoundTrip accepted an unsupported scheme")
	}

	req, _ = http.NewRequest(http.MethodGet, "https://example.com/", nil)
	req.Header["Bad Header"] = []string{"x"}
	if _, err := transport.RoundTrip(req); err == nil {
		t.Error("RoundTrip accepted an invalid header")
	}

	req, _ = http.NewRequest(http.MethodPost, "https://example.com/", nil)
	req.Body = &trackingBody{reader: failingReader{}}
	if _, err := transport.RoundTrip(req); err == nil {
		t.Error("RoundTrip ignored a request body read error")
	}
}
