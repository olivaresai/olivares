// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"testing"
)

// Mistral Vibe 3.1.1 reads no endpoint from MISTRAL_API_BASE: a session bound to an
// OpenAI-compatible provider ran its own default model on Mistral's API with the session's
// token, which answered 401, and every turn failed. Its VIBE_* environment layer, above the
// user's and the project's config.toml, takes a provider, the models and the active model
// as JSON: the launch gives it the bound endpoint and model there.
func TestMistralVibeRunsOnTheBoundProvidersEndpointAndModel(t *testing.T) {
	t.Parallel()
	env := appendDriverCredentialAliases("mistral-vibe", ProviderKindOpenAICompatible,
		"http://llm.example.com:8080/v1", "session-token", "local-model-1", nil)
	got := map[string]string{}
	for _, e := range env {
		got[e.Name] = e.Value
	}
	if got["MISTRAL_API_KEY"] != "session-token" {
		t.Fatalf("MISTRAL_API_KEY = %q, want the session token", got["MISTRAL_API_KEY"])
	}
	var providers []map[string]any
	if err := json.Unmarshal([]byte(got["VIBE_PROVIDERS"]), &providers); err != nil || len(providers) != 1 {
		t.Fatalf("VIBE_PROVIDERS = %q (%v), want one provider", got["VIBE_PROVIDERS"], err)
	}
	p := providers[0]
	for field, want := range map[string]string{"name": "olivares", "api_base": "http://llm.example.com:8080/v1",
		"api_key_env_var": "MISTRAL_API_KEY", "api_style": "openai", "backend": "generic"} {
		if p[field] != want {
			t.Errorf("provider %s = %v, want %q", field, p[field], want)
		}
	}
	var models map[string]map[string]any
	if err := json.Unmarshal([]byte(got["VIBE_MODELS"]), &models); err != nil || len(models) != 1 {
		t.Fatalf("VIBE_MODELS = %q (%v), want one model", got["VIBE_MODELS"], err)
	}
	m := models["local-model-1"]
	if m["name"] != "local-model-1" || m["alias"] != "local-model-1" || m["provider"] != "olivares" {
		t.Errorf("model = %v, want local-model-1 on %s", m, "olivares")
	}
	if got["VIBE_ACTIVE_MODEL"] != "local-model-1" {
		t.Errorf("VIBE_ACTIVE_MODEL = %q, want local-model-1", got["VIBE_ACTIVE_MODEL"])
	}
	if _, ok := got["MISTRAL_API_BASE"]; ok {
		t.Error("MISTRAL_API_BASE is set; Mistral Vibe 3.1.1 never reads it")
	}
}

// A launch on a provider with a default model gives Mistral Vibe that model, on the
// provider's own endpoint, and never the organization's key.
func TestMistralVibeLaunchRunsOnTheProvidersDefaultModel(t *testing.T) {
	model := "devstral-test"
	pair := keyPair{name: "mistral-vibe/openai_compatible with a model", driver: "mistral-vibe",
		in: CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Gateway",
			BaseURL: "https://llm.example.com/v1", APIKey: testProviderKey, DefaultModel: &model},
		keyEnv: "MISTRAL_API_KEY", endpoint: "https://llm.example.com/v1", proven: true}
	m, tenant := keyHarness(t)
	spec, _, err := keyPairSpec(t, m, tenant, pair)
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	requireNoKey(t, "the child's environment", envLines(spec.Env)...)
	if got := envOf(spec.Env, "VIBE_ACTIVE_MODEL"); got != model {
		t.Errorf("VIBE_ACTIVE_MODEL = %q, want %q", got, model)
	}
	var providers []map[string]any
	if err := json.Unmarshal([]byte(envOf(spec.Env, "VIBE_PROVIDERS")), &providers); err != nil || len(providers) != 1 ||
		providers[0]["api_base"] != pair.endpoint {
		t.Errorf("VIBE_PROVIDERS = %q, want one provider on %s", envOf(spec.Env, "VIBE_PROVIDERS"), pair.endpoint)
	}
}
