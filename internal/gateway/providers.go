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
	g.providerMu.RLock()
	defer g.providerMu.RUnlock()
	for _, item := range g.providers.All() {
		if item.Kind != config.ProviderKindOpenAICompatible {
			continue
		}
		protocol := providerProtocol(item.APIStyle)
		candidates := make([]string, 0, len(item.Models)+len(g.providerDiscovered[item.ID]))
		candidates = append(candidates, item.Models...)
		if providerDiscoveryEnabled(item) {
			candidates = append(candidates, g.providerDiscovered[item.ID]...)
		}
		for _, model := range candidates {
			model = strings.TrimSpace(model)
			if model == "" {
				continue
			}
			exposed := item.ModelPrefix + model
			if _, exists := result[exposed]; exists {
				continue
			}
			result[exposed] = models.ProviderModel{ProviderID: item.ID, Protocol: protocol}
		}
	}
	return result
}

func providerUpstreamModel(item config.ProviderConfig, model string) string {
	if prefix := item.ModelPrefix; prefix != "" && strings.HasPrefix(model, prefix) {
		return strings.TrimPrefix(model, prefix)
	}
	return model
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

// providerHasTransform reports whether item opts into transform.
func providerHasTransform(item config.ProviderConfig, transform string) bool {
	for _, candidate := range item.Transforms {
		if candidate == transform {
			return true
		}
	}
	return false
}

// tierSupportsAgentShape reports whether the provider backing a legacy
// OpenCode tier opts into the OpenCode agent shaping transform. A gateway
// without a registry keeps the historical behavior for Zen and Go.
func (g *Gateway) tierSupportsAgentShape(tier config.Tier) bool {
	if g.providers == nil {
		return tier == config.TierZen || tier == config.TierGo
	}
	item, ok := g.providers.ForTier(tier)
	if !ok {
		return false
	}
	return providerHasTransform(item, config.ProviderTransformOpenCodeAgentShape)
}

// anonymousSupportsAgentShape reports whether the keyless provider opts into
// the OpenCode agent shaping transform. A gateway without a registry keeps the
// historical behavior.
func (g *Gateway) anonymousSupportsAgentShape() bool {
	if g.providers == nil {
		return true
	}
	item, ok := g.providers.Anonymous()
	if !ok {
		return false
	}
	return providerHasTransform(item, config.ProviderTransformOpenCodeAgentShape)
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
