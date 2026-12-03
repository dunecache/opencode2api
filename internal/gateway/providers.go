package gateway

import (
	"strings"

	"opencode2api/internal/config"
	"opencode2api/internal/models"
	wire "opencode2api/internal/protocol"
)

// providerBaseURL returns the configured base URL of the provider backing a
// legacy OpenCode tier. The registry always contains the built-in providers, so
// the legacy upstream fields remain the final fallback for a hand-built
// Gateway.
func (g *Gateway) providerBaseURL(tier config.Tier) string {
	if g.providers != nil {
		if item, ok := g.providers.ForTier(tier); ok && strings.TrimSpace(item.BaseURL) != "" {
			return item.BaseURL
		}
	}
	switch tier {
	case config.TierGo:
		return g.cfg.Upstream.Go
	case config.TierZen:
		return g.cfg.Upstream.Zen
	default:
		return g.anonymousBaseURL()
	}
}

// anonymousBaseURL returns the base URL of the keyless free-tier provider.
func (g *Gateway) anonymousBaseURL() string {
	if g.providers != nil {
		if item, ok := g.providers.Anonymous(); ok && strings.TrimSpace(item.BaseURL) != "" {
			return item.BaseURL
		}
	}
	if base := strings.TrimSpace(g.cfg.Upstream.Anonymous); base != "" {
		return base
	}
	return "https://opencode.ai/inference"
}

// providerModelSet maps every model advertised by a configured generic
// provider to that provider and its wire protocol. Built-in OpenCode providers
// are handled by the legacy tier pools, so only openai-compatible providers
// contribute here.
func (g *Gateway) providerModelSet() map[string]models.ProviderModel {
	result := make(map[string]models.ProviderModel)
	if g.providers == nil {
		return result
	}
	for _, item := range g.providers.All() {
		if item.Kind != config.ProviderKindOpenAICompatible {
			continue
		}
		protocol := providerProtocol(item.APIStyle)
		for _, model := range item.Models {
			model = strings.TrimSpace(model)
			if model == "" {
				continue
			}
			if _, exists := result[model]; exists {
				continue
			}
			result[model] = models.ProviderModel{ProviderID: item.ID, Protocol: protocol}
		}
	}
	return result
}

// providerProtocol maps a provider API style to the wire protocol the gateway
// must speak upstream. Generic OpenAI-compatible providers use Chat; an
// Anthropic-style provider uses Messages.
func providerProtocol(style config.ProviderAPIStyle) wire.Protocol {
	if style == config.ProviderAPIStyleAnthropic {
		return wire.Anthropic
	}
	return wire.Chat
}

// providerProxy returns the transport generic providers use. It prefers the
// direct route when configured and otherwise reuses the first proxy, so
// provider traffic obeys the same transport settings as the rest of the
// gateway.
func (g *Gateway) providerProxy() *proxyTransport {
	if g.transports == nil || len(g.transports.items) == 0 {
		return nil
	}
	for _, item := range g.transports.items {
		if item.name == "direct" {
			return item
		}
	}
	return g.transports.items[0]
}
