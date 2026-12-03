// Package provider resolves the configured providers and the legacy OpenCode
// tiers to the provider that serves them.
package provider

import (
	"strings"

	"opencode2api/internal/config"
)

// Registry is an immutable view of the effective provider list built from one
// configuration.
type Registry struct {
	providers []config.ProviderConfig
	positions map[string]int
}

// New builds the registry for cfg. Legacy configurations without a providers
// block still contain the three built-in OpenCode providers.
func New(cfg config.Config) *Registry {
	providers := cfg.EffectiveProviders()
	positions := make(map[string]int, len(providers))
	for index, item := range providers {
		positions[item.ID] = index
	}
	return &Registry{providers: providers, positions: positions}
}

// All returns the effective providers in configuration order.
func (r *Registry) All() []config.ProviderConfig {
	if r == nil {
		return nil
	}
	return r.providers
}

// ByID returns the provider with id.
func (r *Registry) ByID(id string) (config.ProviderConfig, bool) {
	if r == nil {
		return config.ProviderConfig{}, false
	}
	id = strings.ToLower(strings.TrimSpace(id))
	position, ok := r.positions[id]
	if !ok {
		return config.ProviderConfig{}, false
	}
	return r.providers[position], true
}

// ForTier returns the provider backing a legacy OpenCode tier.
func (r *Registry) ForTier(tier config.Tier) (config.ProviderConfig, bool) {
	switch tier {
	case config.TierZen:
		return r.ByID(config.ProviderIDOpencodeZen)
	case config.TierGo:
		return r.ByID(config.ProviderIDOpencodeGo)
	default:
		return config.ProviderConfig{}, false
	}
}

// Anonymous returns the provider backing the keyless free tier.
func (r *Registry) Anonymous() (config.ProviderConfig, bool) {
	return r.ByID(config.ProviderIDOpencodeAnonymous)
}

// BaseURLForTier returns the configured base URL for a legacy OpenCode tier.
func (r *Registry) BaseURLForTier(tier config.Tier) string {
	if item, ok := r.ForTier(tier); ok {
		return item.BaseURL
	}
	return ""
}
