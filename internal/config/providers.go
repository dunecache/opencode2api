package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Built-in OpenCode provider IDs. They are synthesized from the legacy
// zen_keys, go_keys and upstream fields so existing configurations keep
// working, and a providers entry with the same ID replaces its built-in.
const (
	ProviderIDOpencodeZen       = "opencode-zen"
	ProviderIDOpencodeGo        = "opencode-go"
	ProviderIDOpencodeAnonymous = "opencode-anonymous"
)

// ProviderKind selects the request conventions a provider speaks.
type ProviderKind string

const (
	ProviderKindOpenCode         ProviderKind = "opencode"
	ProviderKindOpenAICompatible ProviderKind = "openai-compatible"
)

// ProviderAPIStyle selects the endpoint and header layout of a provider.
type ProviderAPIStyle string

const (
	ProviderAPIStyleOpenCodeV1 ProviderAPIStyle = "opencode-v1"
	ProviderAPIStyleOpenCodeV2 ProviderAPIStyle = "opencode-v2"
	ProviderAPIStyleOpenAI     ProviderAPIStyle = "openai"
	ProviderAPIStyleAnthropic  ProviderAPIStyle = "anthropic"
)

// Provider transform names. Only the OpenCode agent shaper is implemented so
// far; other providers pass request bodies through unchanged.
const (
	ProviderTransformOpenCodeAgentShape = "opencode-agent-shape"
)

// ProviderDiscoveryConfig configures how a provider advertises its models.
type ProviderDiscoveryConfig struct {
	Mode string `json:"mode,omitempty"`
	Path string `json:"path,omitempty"`
}

// ProviderConfig describes one upstream provider. Kind and APIStyle decide how
// a request is dressed; Keys and Headers carry its authentication; Transforms
// opt into request shaping that is specific to a provider family.
type ProviderConfig struct {
	ID          string                   `json:"id"`
	Kind        ProviderKind             `json:"kind"`
	BaseURL     string                   `json:"base_url"`
	APIStyle    ProviderAPIStyle         `json:"api_style,omitempty"`
	Keys        []string                 `json:"keys,omitempty"`
	Headers     map[string]string        `json:"headers,omitempty"`
	Transforms  []string                 `json:"transforms,omitempty"`
	ModelPrefix string                   `json:"model_prefix,omitempty"`
	Models      []string                 `json:"models,omitempty"`
	Discovery   *ProviderDiscoveryConfig `json:"discovery,omitempty"`
	Priority    int                      `json:"priority,omitempty"`
	Anonymous   bool                     `json:"anonymous,omitempty"`
}

// Normalize canonicalizes one provider and rejects unsafe or contradictory
// fields. The caller validates duplicate IDs across the whole list.
func (p *ProviderConfig) Normalize() error {
	p.ID = strings.ToLower(strings.TrimSpace(p.ID))
	if p.ID == "" {
		return errors.New("providers[].id must not be empty")
	}
	p.BaseURL = strings.TrimSpace(p.BaseURL)
	parsed, err := url.Parse(p.BaseURL)
	if err != nil || parsed.Host == "" || (strings.ToLower(parsed.Scheme) != "http" && strings.ToLower(parsed.Scheme) != "https") {
		return fmt.Errorf("provider %q base_url must be an http or https URL", p.ID)
	}
	if p.Kind == "" {
		if isBuiltinProviderID(p.ID) {
			p.Kind = ProviderKindOpenCode
		} else {
			p.Kind = ProviderKindOpenAICompatible
		}
	}
	switch p.Kind {
	case ProviderKindOpenCode, ProviderKindOpenAICompatible:
	default:
		return fmt.Errorf("provider %q kind must be %q or %q", p.ID, ProviderKindOpenCode, ProviderKindOpenAICompatible)
	}
	if p.APIStyle == "" {
		switch p.Kind {
		case ProviderKindOpenCode:
			if strings.HasSuffix(strings.ToLower(strings.TrimRight(parsed.Path, "/")), "/zen") {
				p.APIStyle = ProviderAPIStyleOpenCodeV1
			} else {
				p.APIStyle = ProviderAPIStyleOpenCodeV2
			}
		case ProviderKindOpenAICompatible:
			p.APIStyle = ProviderAPIStyleOpenAI
		}
	}
	switch p.APIStyle {
	case ProviderAPIStyleOpenCodeV1, ProviderAPIStyleOpenCodeV2, ProviderAPIStyleOpenAI, ProviderAPIStyleAnthropic:
	default:
		return fmt.Errorf("provider %q api_style must be opencode-v1, opencode-v2, openai, or anthropic", p.ID)
	}
	if p.Kind == ProviderKindOpenCode && p.APIStyle != ProviderAPIStyleOpenCodeV1 && p.APIStyle != ProviderAPIStyleOpenCodeV2 {
		return fmt.Errorf("provider %q kind %q requires an opencode api_style", p.ID, p.Kind)
	}
	if p.Kind == ProviderKindOpenAICompatible && (p.APIStyle == ProviderAPIStyleOpenCodeV1 || p.APIStyle == ProviderAPIStyleOpenCodeV2) {
		return fmt.Errorf("provider %q kind %q cannot use %q", p.ID, p.Kind, p.APIStyle)
	}
	trimList(&p.Keys)
	if p.Headers != nil {
		headers := make(map[string]string, len(p.Headers))
		for name, value := range p.Headers {
			name = strings.TrimSpace(name)
			if name == "" || strings.ContainsAny(name, "\r\n:") {
				return fmt.Errorf("provider %q contains an invalid header name", p.ID)
			}
			if strings.ContainsAny(value, "\r\n") {
				return fmt.Errorf("provider %q header %q must not contain line breaks", p.ID, name)
			}
			headers[name] = value
		}
		p.Headers = headers
	}
	if p.Transforms != nil {
		transforms := make([]string, 0, len(p.Transforms))
		seen := make(map[string]bool, len(p.Transforms))
		for _, transform := range p.Transforms {
			transform = strings.ToLower(strings.TrimSpace(transform))
			if transform == "" {
				continue
			}
			switch transform {
			case ProviderTransformOpenCodeAgentShape:
			default:
				return fmt.Errorf("provider %q contains unknown transform %q", p.ID, transform)
			}
			if seen[transform] {
				continue
			}
			seen[transform] = true
			transforms = append(transforms, transform)
		}
		if len(transforms) == 0 {
			transforms = nil
		}
		p.Transforms = transforms
	}
	p.ModelPrefix = strings.TrimSpace(p.ModelPrefix)
	if p.ModelPrefix != "" && !strings.HasSuffix(p.ModelPrefix, "/") {
		p.ModelPrefix += "/"
	}
	trimList(&p.Models)
	if p.Discovery != nil {
		p.Discovery.Mode = strings.ToLower(strings.TrimSpace(p.Discovery.Mode))
		switch p.Discovery.Mode {
		case "", "off":
			p.Discovery.Mode = "off"
		case "openai":
			p.Discovery.Path = strings.TrimSpace(p.Discovery.Path)
			if p.Discovery.Path == "" {
				p.Discovery.Path = "/models"
			}
		default:
			return fmt.Errorf("provider %q discovery.mode must be off or openai", p.ID)
		}
		if p.Discovery.Mode == "off" && p.Discovery.Path == "" {
			p.Discovery = nil
		}
	}
	return nil
}

// LegacyProviders synthesizes the three OpenCode providers from the legacy
// configuration fields. They are always present in the effective provider list
// unless an explicit provider with the same ID replaces one.
func (cfg Config) LegacyProviders() []ProviderConfig {
	zen := cfg.Upstream.Zen
	if zen == "" {
		zen = "https://opencode.ai/zen"
	}
	goBase := cfg.Upstream.Go
	if goBase == "" {
		goBase = "https://opencode.ai/zen/go"
	}
	anonymous := cfg.Upstream.Anonymous
	if anonymous == "" {
		anonymous = "https://opencode.ai/inference"
	}
	return []ProviderConfig{
		{
			ID:         ProviderIDOpencodeZen,
			Kind:       ProviderKindOpenCode,
			BaseURL:    zen,
			APIStyle:   ProviderAPIStyleOpenCodeV1,
			Keys:       append([]string(nil), cfg.ZenKeys...),
			Transforms: []string{ProviderTransformOpenCodeAgentShape},
		},
		{
			ID:         ProviderIDOpencodeGo,
			Kind:       ProviderKindOpenCode,
			BaseURL:    goBase,
			APIStyle:   ProviderAPIStyleOpenCodeV2,
			Keys:       append([]string(nil), cfg.GoKeys...),
			Transforms: []string{ProviderTransformOpenCodeAgentShape},
		},
		{
			ID:         ProviderIDOpencodeAnonymous,
			Kind:       ProviderKindOpenCode,
			BaseURL:    anonymous,
			APIStyle:   ProviderAPIStyleOpenCodeV2,
			Transforms: []string{ProviderTransformOpenCodeAgentShape},
			Anonymous:  true,
		},
	}
}

// EffectiveProviders returns the built-in OpenCode providers overlaid with the
// configured ones. An explicit provider with a built-in ID replaces it in
// place; every other provider is appended in configuration order.
func (cfg Config) EffectiveProviders() []ProviderConfig {
	builtins := cfg.LegacyProviders()
	if len(cfg.Providers) == 0 {
		return builtins
	}
	result := make([]ProviderConfig, 0, len(builtins)+len(cfg.Providers))
	positions := make(map[string]int, len(builtins)+len(cfg.Providers))
	for _, item := range builtins {
		positions[item.ID] = len(result)
		result = append(result, item)
	}
	for _, item := range cfg.Providers {
		id := strings.ToLower(strings.TrimSpace(item.ID))
		if position, ok := positions[id]; ok {
			result[position] = cloneProvider(item)
			continue
		}
		positions[id] = len(result)
		result = append(result, cloneProvider(item))
	}
	return result
}

// ProviderForTier returns the effective provider serving a legacy OpenCode
// tier. The anonymous lane has its own provider.
func (cfg Config) ProviderForTier(tier Tier) (ProviderConfig, bool) {
	id := ProviderIDOpencodeZen
	switch tier {
	case TierGo:
		id = ProviderIDOpencodeGo
	case "":
		id = ProviderIDOpencodeAnonymous
	}
	for _, item := range cfg.EffectiveProviders() {
		if item.ID == id {
			return item, true
		}
	}
	return ProviderConfig{}, false
}

// ProviderByID returns the effective provider with id.
func (cfg Config) ProviderByID(id string) (ProviderConfig, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, item := range cfg.EffectiveProviders() {
		if item.ID == id {
			return item, true
		}
	}
	return ProviderConfig{}, false
}

func normalizeProviders(cfg *Config) error {
	if len(cfg.Providers) == 0 {
		cfg.Providers = nil
		return nil
	}
	seen := make(map[string]bool, len(cfg.Providers))
	for index := range cfg.Providers {
		provider := &cfg.Providers[index]
		if err := provider.Normalize(); err != nil {
			return err
		}
		if seen[provider.ID] {
			return fmt.Errorf("providers contains duplicate id %q", provider.ID)
		}
		seen[provider.ID] = true
		dropProviderPlaceholderKeys(provider)
	}
	return nil
}

func dropProviderPlaceholderKeys(provider *ProviderConfig) {
	if len(provider.Keys) == 0 {
		return
	}
	kept := provider.Keys[:0]
	for _, key := range provider.Keys {
		if IsPlaceholderKey(key) {
			continue
		}
		kept = append(kept, key)
	}
	provider.Keys = kept
}

func cloneProvider(source ProviderConfig) ProviderConfig {
	provider := source
	provider.Keys = append([]string(nil), source.Keys...)
	provider.Models = append([]string(nil), source.Models...)
	provider.Transforms = append([]string(nil), source.Transforms...)
	if source.Headers != nil {
		provider.Headers = make(map[string]string, len(source.Headers))
		for name, value := range source.Headers {
			provider.Headers[name] = value
		}
	}
	if source.Discovery != nil {
		discovery := *source.Discovery
		provider.Discovery = &discovery
	}
	return provider
}

func cloneProviders(source []ProviderConfig) []ProviderConfig {
	if source == nil {
		return nil
	}
	result := make([]ProviderConfig, len(source))
	for index, provider := range source {
		result[index] = cloneProvider(provider)
	}
	return result
}

func isBuiltinProviderID(id string) bool {
	return id == ProviderIDOpencodeZen || id == ProviderIDOpencodeGo || id == ProviderIDOpencodeAnonymous
}
