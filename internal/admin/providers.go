package admin

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"opencode2api/internal/config"
	"opencode2api/internal/httpx"
)

// ProviderView is one effective provider as GET/PUT /api/providers exposes it.
// The runtime-only Priority and Anonymous fields are deliberately not part of
// the management API, and Keys always carry fingerprints instead of plaintext.
type ProviderView struct {
	ID          string                          `json:"id"`
	Kind        config.ProviderKind             `json:"kind"`
	BaseURL     string                          `json:"base_url"`
	APIStyle    config.ProviderAPIStyle         `json:"api_style,omitempty"`
	Keys        []SecretView                    `json:"keys"`
	Headers     map[string]string               `json:"headers,omitempty"`
	Transforms  []string                        `json:"transforms,omitempty"`
	ModelPrefix string                          `json:"model_prefix"`
	Models      []string                        `json:"models"`
	Discovery   *config.ProviderDiscoveryConfig `json:"discovery"`
	Origin      string                          `json:"origin"`
}

// LegacyProvidersView summarizes the legacy OpenCode configuration the built-in
// providers are synthesized from.
type LegacyProvidersView struct {
	Anonymous bool `json:"anonymous"`
	ZenKeys   int  `json:"zen_keys"`
	GoKeys    int  `json:"go_keys"`
}

// ProviderInput is one provider in a PUT /api/providers body. Its keys carry
// either a new value or the fingerprint of a key to keep.
type ProviderInput struct {
	ID          string                          `json:"id"`
	Kind        config.ProviderKind             `json:"kind"`
	BaseURL     string                          `json:"base_url"`
	APIStyle    config.ProviderAPIStyle         `json:"api_style"`
	Keys        []SecretInput                   `json:"keys"`
	Headers     map[string]string               `json:"headers"`
	Transforms  []string                        `json:"transforms"`
	ModelPrefix string                          `json:"model_prefix"`
	Models      []string                        `json:"models"`
	Discovery   *config.ProviderDiscoveryConfig `json:"discovery"`
}

// ProviderUpdate is the body of PUT /api/providers. It replaces the configured
// provider list; built-ins that are not overridden are left out of the body.
type ProviderUpdate struct {
	Providers []ProviderInput `json:"providers"`
}

var (
	errProviderBuiltin  = errors.New("cannot delete a built-in provider; override it first")
	errProviderNotFound = errors.New("provider not found")
)

func isBuiltinProviderID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case config.ProviderIDOpencodeZen, config.ProviderIDOpencodeGo, config.ProviderIDOpencodeAnonymous:
		return true
	default:
		return false
	}
}

// providerOrigin classifies an effective provider: a built-in that also has a
// configured entry is an override, an untouched built-in is builtin, and any
// other entry is custom.
func providerOrigin(id string, configured []config.ProviderConfig) string {
	if !isBuiltinProviderID(id) {
		return "custom"
	}
	for _, item := range configured {
		if strings.EqualFold(strings.TrimSpace(item.ID), strings.TrimSpace(id)) {
			return "override"
		}
	}
	return "builtin"
}

// providerViews builds the masked provider list from an effective configuration.
func providerViews(cfg config.Config) []ProviderView {
	providers := cfg.EffectiveProviders()
	views := make([]ProviderView, 0, len(providers))
	for _, item := range providers {
		models := append([]string{}, item.Models...)
		views = append(views, ProviderView{
			ID: item.ID, Kind: item.Kind, BaseURL: item.BaseURL, APIStyle: item.APIStyle,
			Keys: maskSecrets(item.Keys, false), Headers: item.Headers, Transforms: item.Transforms,
			ModelPrefix: item.ModelPrefix, Models: models, Discovery: item.Discovery,
			Origin: providerOrigin(item.ID, cfg.Providers),
		})
	}
	return views
}

func mergeDiscoveredModels(views []ProviderView, discovered map[string][]string) {
	for index := range views {
		listed := map[string]bool{}
		for _, model := range views[index].Models {
			listed[model] = true
		}
		for _, model := range discovered[views[index].ID] {
			if listed[model] || strings.TrimSpace(model) == "" {
				continue
			}
			listed[model] = true
			views[index].Models = append(views[index].Models, model)
		}
	}
}

func providersResponse(cfg config.Config, discovered map[string][]string) map[string]any {
	views := providerViews(cfg)
	mergeDiscoveredModels(views, discovered)
	return map[string]any{
		"providers": views,
		"legacy": LegacyProvidersView{
			Anonymous: cfg.Anonymous,
			ZenKeys:   len(cfg.ZenKeys),
			GoKeys:    len(cfg.GoKeys),
		},
	}
}

// providersFromInputs rebuilds the configured provider list from an update,
// resolving each key ID against the effective provider with the same ID so an
// unchanged masked key keeps its plaintext value. New keys supply a value, and
// a provider that does not exist yet starts with no existing keys.
func providersFromInputs(inputs []ProviderInput, cfg config.Config) ([]config.ProviderConfig, error) {
	result := make([]config.ProviderConfig, 0, len(inputs))
	for _, input := range inputs {
		id := strings.ToLower(strings.TrimSpace(input.ID))
		if isBuiltinProviderID(id) && input.Kind != "" && input.Kind != config.ProviderKindOpenCode {
			return nil, fmt.Errorf("built-in provider %q must use kind %q", id, config.ProviderKindOpenCode)
		}
		existing, _ := cfg.ProviderByID(id)
		keys, err := resolveSecrets(input.Keys, existing.Keys)
		if err != nil {
			return nil, fmt.Errorf("provider %q: %w", id, err)
		}
		result = append(result, config.ProviderConfig{
			ID: input.ID, Kind: input.Kind, BaseURL: input.BaseURL, APIStyle: input.APIStyle,
			Keys: keys, Headers: input.Headers, Transforms: input.Transforms,
			ModelPrefix: input.ModelPrefix, Models: input.Models, Discovery: input.Discovery,
		})
	}
	return result, nil
}

// deleteProvider removes the configured entry with id. A built-in without an
// override cannot be removed, and an unknown id is reported separately so the
// handler can answer 409 or 404.
func deleteProvider(cfg *config.Config, id string) error {
	id = strings.ToLower(strings.TrimSpace(id))
	for index, item := range cfg.Providers {
		if strings.EqualFold(strings.TrimSpace(item.ID), id) {
			cfg.Providers = append(cfg.Providers[:index], cfg.Providers[index+1:]...)
			return nil
		}
	}
	if isBuiltinProviderID(id) {
		return errProviderBuiltin
	}
	return errProviderNotFound
}

// handleListProviders answers with the effective providers and the legacy
// OpenCode summary, with every provider key masked.
func (a *Server) handleListProviders(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, providersResponse(a.manager.Config(), a.manager.ProviderDiscoveredModels()))
}

// handlePutProviders replaces the configured provider list, resolving unchanged
// key fingerprints against the current effective providers.
func (a *Server) handlePutProviders(w http.ResponseWriter, r *http.Request) {
	var update ProviderUpdate
	if err := decodeAdminJSON(w, r, &update); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	count := 0
	_, err := a.manager.Update(func(latest *config.Config) error {
		if !a.sessionValid(sessionID(r), *latest) {
			return errors.New("management session is no longer active")
		}
		providers, err := providersFromInputs(update.Providers, *latest)
		if err != nil {
			return err
		}
		latest.Providers = providers
		count = len(providers)
		return nil
	})
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, "provider_rejected", err.Error())
		return
	}
	a.logger.Info("providers updated", "component", "config", "event", "providers_updated", "count", count)
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, providersResponse(a.manager.Config(), a.manager.ProviderDiscoveredModels()))
}

// handleDeleteProvider removes a custom provider or a built-in override.
func (a *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	_, err := a.manager.Update(func(latest *config.Config) error {
		if !a.sessionValid(sessionID(r), *latest) {
			return errors.New("management session is no longer active")
		}
		return deleteProvider(latest, id)
	})
	switch {
	case errors.Is(err, errProviderBuiltin):
		writeAdminError(w, http.StatusConflict, "provider_builtin", err.Error())
		return
	case errors.Is(err, errProviderNotFound):
		writeAdminError(w, http.StatusNotFound, "provider_not_found", err.Error())
		return
	case err != nil:
		writeAdminError(w, http.StatusBadRequest, "provider_rejected", err.Error())
		return
	}
	a.logger.Info("provider deleted", "component", "config", "event", "provider_deleted", "id", id)
	w.WriteHeader(http.StatusNoContent)
}
