package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
	"strings"
	"time"

	"opencode2api/internal/config"
	"opencode2api/internal/identity"
	"opencode2api/internal/models"
	wire "opencode2api/internal/protocol"
	"opencode2api/internal/telemetry"
)

// doProviderUpstream sends one request to a generic provider, rotating through
// its configured keys. It mirrors the key-tier attempt loop but uses the
// provider's own base URL, headers, and API style instead of the OpenCode lane.
func (g *Gateway) doProviderUpstream(ctx context.Context, route models.Route, bodies map[config.Tier][]byte, ids identity.RequestIDs) (*http.Response, models.Route, error) {
	if g.providers == nil {
		return nil, route, fmt.Errorf("provider %q is not configured", route.ProviderID)
	}
	item, ok := g.providers.ByID(route.ProviderID)
	if !ok {
		return nil, route, fmt.Errorf("provider %q is not configured", route.ProviderID)
	}
	body := bodies[route.Tier]
	if len(body) == 0 {
		return nil, route, fmt.Errorf("no prepared %s request body", route.ProviderID)
	}
	proxy := g.providerProxy()
	if proxy == nil {
		return nil, route, errors.New("no HTTP transport is available for the provider")
	}
	client := proxy.client

	keys := item.Keys
	if len(keys) == 0 {
		keys = []string{""}
	}
	attemptLimit := g.cfg.Retry.MaxAttempts
	if attemptLimit < 1 {
		attemptLimit = 1
	}
	if attemptLimit > len(keys) {
		attemptLimit = len(keys)
	}
	start := providerKeyStart(ids.Session, len(keys))

	var lastResponse *http.Response
	var lastErr error
	attempts := 0
	for attempts < attemptLimit {
		if ctx.Err() != nil {
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			break
		}
		key := keys[(start+attempts)%len(keys)]
		attempts++
		if meta := telemetry.MetaFromContext(ctx); meta != nil {
			meta.Attempts = attempts
			meta.Tier = route.ProviderID
		}
		req, err := providerRequest(ctx, item, route.Protocol, body, ids, key)
		if err != nil {
			return nil, route, err
		}
		keyID := config.KeyDisplayID(key)
		setRequestCredential(ctx, route.Tier, keyID, "provider", false, proxy)
		started := time.Now()
		resp, err := doInferenceAttempt(client, req, time.Duration(g.cfg.Performance.FirstEventTimeoutSeconds)*time.Second, g.attemptTimeout)
		duration := time.Since(started)
		lastResponse = replaceRetryResponse(lastResponse, resp)
		g.recordUpstreamAttempt(ctx, route, ids, attempts, keyID, "provider", false, proxy, resp, err, duration)
		if ctx.Err() != nil {
			lastErr = err
			if lastErr == nil && lastResponse == nil {
				lastErr = ctx.Err()
			}
			break
		}
		if err == nil && resp != nil && resp.StatusCode/100 == 2 {
			return resp, route, nil
		}
		if isNonRetryableClientResponse(resp, err) {
			return resp, route, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, route, ctx.Err()
	}
	if lastResponse != nil {
		return lastResponse, route, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no usable provider key")
	}
	return nil, route, lastErr
}

// providerRequest builds the POST for one provider attempt. Configured headers
// are applied first so an operator-supplied Authorization or x-api-key wins
// over the key pool.
func providerRequest(ctx context.Context, item config.ProviderConfig, protocol wire.Protocol, body []byte, ids identity.RequestIDs, key string) (*http.Request, error) {
	endpoint, err := providerEndpoint(item.BaseURL, item.APIStyle, protocol)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for name, value := range item.Headers {
		req.Header.Set(name, value)
	}
	applyProviderAuth(req.Header, item.APIStyle, key)
	if ids.Request != "" {
		req.Header.Set("x-request-id", ids.Request)
	}
	return req, nil
}

// providerEndpoint appends the protocol route to the provider base URL. A base
// that already ends in /v1 keeps its version segment instead of repeating it.
func providerEndpoint(baseURL string, style config.ProviderAPIStyle, protocol wire.Protocol) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("provider base_url %q is not a valid URL", baseURL)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	path := wire.Path(protocol)
	if style == config.ProviderAPIStyleAnthropic {
		if !strings.HasSuffix(parsed.Path, "/v1") {
			parsed.Path += "/v1"
		}
		parsed.Path += "/messages"
		return parsed.String(), nil
	}
	if strings.HasSuffix(parsed.Path, "/v1") {
		parsed.Path += strings.TrimPrefix(path, "/v1")
	} else {
		parsed.Path += path
	}
	return parsed.String(), nil
}

func applyProviderAuth(header http.Header, style config.ProviderAPIStyle, key string) {
	if style == config.ProviderAPIStyleAnthropic {
		if key != "" && header.Get("x-api-key") == "" {
			header.Set("x-api-key", key)
		}
		if header.Get("anthropic-version") == "" {
			header.Set("anthropic-version", "2023-06-01")
		}
		return
	}
	if key != "" && header.Get("Authorization") == "" {
		header.Set("Authorization", "Bearer "+key)
	}
}

// providerKeyStart spreads sessions across the configured keys deterministically,
// so retries within one request stay on the same key order while concurrent
// sessions share the pool.
func providerKeyStart(session string, count int) int {
	if count <= 1 {
		return 0
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(session))
	return int(hash.Sum32() % uint32(count))
}
