package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"opencode2api/internal/config"
)

type providerModelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

func providerDiscoveryEnabled(item config.ProviderConfig) bool {
	return item.Discovery != nil && item.Discovery.Mode == "openai"
}

func providerModelsEndpoint(baseURL, path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = "/models"
	}
	if parsed, err := url.Parse(path); err == nil && parsed.IsAbs() {
		if parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return "", fmt.Errorf("provider discovery path %q is not a valid URL", path)
		}
		return parsed.String(), nil
	}
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("provider base_url %q is not a valid URL", baseURL)
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	versioned := strings.HasSuffix(parsed.Path, "/v1")
	if path == "/v1" || strings.HasPrefix(path, "/v1/") {
		if versioned {
			path = strings.TrimPrefix(path, "/v1")
		}
	} else if !versioned {
		path = "/v1" + path
	}
	parsed.Path += path
	return parsed.String(), nil
}

func fetchProviderModels(ctx context.Context, client *http.Client, item config.ProviderConfig, key string) ([]string, int, error) {
	if !providerDiscoveryEnabled(item) {
		return nil, 0, errors.New("provider discovery is not enabled")
	}
	if client == nil {
		client = http.DefaultClient
	}
	endpoint, err := providerModelsEndpoint(item.BaseURL, item.Discovery.Path)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	for name, value := range item.Headers {
		req.Header.Set(name, value)
	}
	applyProviderAuth(req.Header, item.APIStyle, key)
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, resp.StatusCode, fmt.Errorf("models endpoint returned HTTP %d", resp.StatusCode)
	}
	var payload providerModelsResponse
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
	if err := dec.Decode(&payload); err != nil {
		return nil, resp.StatusCode, err
	}
	ids := make([]string, 0, len(payload.Data))
	for _, entry := range payload.Data {
		if id := strings.TrimSpace(entry.ID); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, resp.StatusCode, errors.New("models endpoint returned an empty list")
	}
	return ids, resp.StatusCode, nil
}

func (g *Gateway) refreshProviderModels(ctx context.Context) {
	if g.providers == nil {
		return
	}
	proxy := g.providerProxy()
	if proxy == nil {
		return
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	discovered := make(map[string][]string)
	for _, item := range g.providers.All() {
		if item.Kind != config.ProviderKindOpenAICompatible || !providerDiscoveryEnabled(item) {
			continue
		}
		item := item
		wg.Add(1)
		go func() {
			defer wg.Done()
			listed, err := g.discoverProviderModels(ctx, proxy, item)
			if err != nil {
				g.logger.Debug("provider model discovery failed", "component", "models", "event", "provider_discovery_failed", "provider", item.ID, "error", err)
				return
			}
			mu.Lock()
			discovered[item.ID] = listed
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(discovered) == 0 {
		return
	}
	g.providerMu.Lock()
	for id, listed := range discovered {
		g.providerDiscovered[id] = listed
	}
	g.providerMu.Unlock()
}

func (g *Gateway) discoverProviderModels(ctx context.Context, proxy *proxyTransport, item config.ProviderConfig) ([]string, error) {
	keys := item.Keys
	if len(keys) == 0 {
		keys = []string{""}
	}
	limit := g.cfg.Retry.MaxAttempts
	if limit < 1 {
		limit = 1
	}
	if limit > len(keys) {
		limit = len(keys)
	}
	var lastErr error
	for attempt := 0; attempt < limit; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		discoveryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		listed, status, err := fetchProviderModels(discoveryCtx, proxy.client, item, keys[attempt])
		cancel()
		g.syncProxyResult(ctx, proxy, status, err)
		if err == nil {
			return listed, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no usable provider key")
	}
	return nil, lastErr
}
