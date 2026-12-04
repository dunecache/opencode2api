package admin

import (
	"reflect"
	"testing"

	"opencode2api/internal/config"
)

func TestProviderViewsOriginAndMasking(t *testing.T) {
	cfg := config.Config{
		ZenKeys: []string{"legacy-zen-key"},
		GoKeys:  []string{"legacy-go-key"},
		Providers: []config.ProviderConfig{
			{
				ID:       config.ProviderIDOpencodeZen,
				Kind:     config.ProviderKindOpenCode,
				BaseURL:  "https://override.test/zen",
				APIStyle: config.ProviderAPIStyleOpenCodeV1,
				Keys:     []string{"override-zen-key"},
			},
			{
				ID:       "custom-one",
				Kind:     config.ProviderKindOpenAICompatible,
				BaseURL:  "https://custom.test/v1",
				APIStyle: config.ProviderAPIStyleOpenAI,
				Keys:     []string{"custom-key-value"},
			},
		},
	}

	views := providerViews(cfg)
	if len(views) != 4 {
		t.Fatalf("expected 4 effective providers, got %d", len(views))
	}
	byID := make(map[string]ProviderView, len(views))
	for _, view := range views {
		byID[view.ID] = view
	}

	origins := map[string]string{
		config.ProviderIDOpencodeZen:       "override",
		config.ProviderIDOpencodeGo:        "builtin",
		config.ProviderIDOpencodeAnonymous: "builtin",
		"custom-one":                       "custom",
	}
	for id, want := range origins {
		view, ok := byID[id]
		if !ok {
			t.Fatalf("missing provider %q", id)
		}
		if view.Origin != want {
			t.Fatalf("provider %q origin = %q, want %q", id, view.Origin, want)
		}
	}

	plaintext := map[string][]string{
		config.ProviderIDOpencodeZen: {"override-zen-key"},
		config.ProviderIDOpencodeGo:  {"legacy-go-key"},
		"custom-one":                 {"custom-key-value"},
	}
	for id, secrets := range plaintext {
		view := byID[id]
		if len(view.Keys) != len(secrets) {
			t.Fatalf("provider %q has %d key views, want %d", id, len(view.Keys), len(secrets))
		}
		for index, key := range view.Keys {
			if key.ID == "" {
				t.Fatalf("provider %q key %d has an empty fingerprint", id, index)
			}
			if key.Display == secrets[index] {
				t.Fatalf("provider %q key %d was not masked", id, index)
			}
		}
	}
}

func TestProvidersFromInputsResolvesKeys(t *testing.T) {
	existing := config.Config{
		ZenKeys: []string{"legacy-zen-key"},
		GoKeys:  []string{"legacy-go-key"},
		Providers: []config.ProviderConfig{
			{
				ID:       "custom-existing",
				Kind:     config.ProviderKindOpenAICompatible,
				BaseURL:  "https://existing.test/v1",
				APIStyle: config.ProviderAPIStyleOpenAI,
				Keys:     []string{"existing-custom-key"},
			},
		},
	}
	inputs := []ProviderInput{
		{
			ID:       config.ProviderIDOpencodeZen,
			Kind:     config.ProviderKindOpenCode,
			BaseURL:  "https://override.test/zen",
			APIStyle: config.ProviderAPIStyleOpenCodeV1,
			Keys: []SecretInput{
				{ID: config.Fingerprint("legacy-zen-key")},
				{Value: "new-zen-key"},
			},
		},
		{
			ID:       "custom-existing",
			Kind:     config.ProviderKindOpenAICompatible,
			BaseURL:  "https://existing.test/v1",
			APIStyle: config.ProviderAPIStyleOpenAI,
			Keys:     []SecretInput{{ID: config.Fingerprint("existing-custom-key")}},
		},
		{
			ID:       "brand-new",
			Kind:     config.ProviderKindOpenAICompatible,
			BaseURL:  "https://new.test/v1",
			APIStyle: config.ProviderAPIStyleOpenAI,
			Keys:     []SecretInput{{Value: "brand-new-key"}},
		},
	}

	providers, err := providersFromInputs(inputs, existing)
	if err != nil {
		t.Fatalf("providersFromInputs returned an error: %v", err)
	}
	if len(providers) != 3 {
		t.Fatalf("expected 3 providers, got %d", len(providers))
	}
	wantKeys := [][]string{
		{"legacy-zen-key", "new-zen-key"},
		{"existing-custom-key"},
		{"brand-new-key"},
	}
	for index, want := range wantKeys {
		if !reflect.DeepEqual(providers[index].Keys, want) {
			t.Fatalf("provider %d keys = %v, want %v", index, providers[index].Keys, want)
		}
	}

	if _, err := providersFromInputs([]ProviderInput{
		{ID: "brand-new", Keys: []SecretInput{{ID: "stale-key-id"}}},
	}, config.Config{}); err == nil {
		t.Fatal("expected an unknown key id to be rejected")
	}
}

func TestProvidersFromInputsRejectsBuiltinKind(t *testing.T) {
	_, err := providersFromInputs([]ProviderInput{
		{
			ID:       config.ProviderIDOpencodeZen,
			Kind:     config.ProviderKindOpenAICompatible,
			BaseURL:  "https://override.test/v1",
			APIStyle: config.ProviderAPIStyleOpenAI,
		},
	}, config.Config{})
	if err == nil {
		t.Fatal("expected a built-in provider override with a non-opencode kind to be rejected")
	}
}

func TestMergeDiscoveredModels(t *testing.T) {
	views := []ProviderView{
		{ID: "custom", Models: []string{"configured"}},
		{ID: "other", Models: []string{"a"}},
	}
	mergeDiscoveredModels(views, map[string][]string{
		"custom": {"configured", "discovered", " "},
		"other":  {"b"},
	})
	if got := views[0].Models; !reflect.DeepEqual(got, []string{"configured", "discovered"}) {
		t.Fatalf("custom models = %v", got)
	}
	if got := views[1].Models; !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("other models = %v", got)
	}
}
