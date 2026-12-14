// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// Kimi Code 2.7 sets up a provider from its environment only through KIMI_MODEL_NAME,
// KIMI_MODEL_API_KEY, KIMI_MODEL_PROVIDER_TYPE and KIMI_MODEL_BASE_URL. Given only
// KIMI_API_KEY and KIMI_BASE_URL it found no provider and refused every session on a key
// from Providers as not signed in (auth_required). The bound launch names the model, the
// session token, the protocol of the key's kind and the endpoint in that group; a
// provider that names no model is refused before the session starts, with the next step.
func TestBoundKimiCodeLaunchConfiguresItsProviderFromTheKey(t *testing.T) {
	ctx := context.Background()
	m, _, tenant, _ := newRuntimeHarness(t, WithProviderSecretVault(newFakeVault()))
	def := "lab-double-1"
	cases := []struct {
		in                 CreateProviderRecordInput
		wantType, wantBase string
	}{
		{CreateProviderRecordInput{Kind: ProviderKindAnthropic, DisplayName: "Anthropic gateway", BaseURL: "https://anthropic.example.com", APIKey: testProviderKey, DefaultModel: &def},
			"anthropic", "https://anthropic.example.com"},
		{CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Department gateway", BaseURL: "https://llm.example.com/v1", APIKey: testProviderKey, DefaultModel: &def},
			"openai", "https://llm.example.com/v1"},
	}
	for _, c := range cases {
		rec := mustCreateRecord(t, m, tenant, c.in)
		_, env, err := m.mintFromProviderRecord(ctx, tenant, "kimi-code", rec.Ref)
		if err != nil {
			t.Fatalf("%s: mint kimi-code on the provider default: %v", c.in.Kind, err)
		}
		got := envMap(env)
		if got["KIMI_MODEL_NAME"] != def || got["KIMI_MODEL_PROVIDER_TYPE"] != c.wantType || got["KIMI_MODEL_BASE_URL"] != c.wantBase {
			t.Fatalf("%s: KIMI_MODEL_NAME=%q KIMI_MODEL_PROVIDER_TYPE=%q KIMI_MODEL_BASE_URL=%q, want %q %q %q", c.in.Kind,
				got["KIMI_MODEL_NAME"], got["KIMI_MODEL_PROVIDER_TYPE"], got["KIMI_MODEL_BASE_URL"], def, c.wantType, c.wantBase)
		}
		if tok := got["KIMI_MODEL_API_KEY"]; tok == "" || tok == testProviderKey || tok != got["KIMI_API_KEY"] {
			t.Fatalf("%s: KIMI_MODEL_API_KEY is not the session token the proxy swaps", c.in.Kind)
		}
		_, env, err = m.mintFromProviderRecord(ctx, tenant, "kimi-code", rec.Ref, "lab-double-2")
		if err != nil {
			t.Fatalf("%s: mint kimi-code on a chosen model: %v", c.in.Kind, err)
		}
		if got := envMap(env)["KIMI_MODEL_NAME"]; got != "lab-double-2" {
			t.Fatalf("%s: KIMI_MODEL_NAME = %q, want the chosen lab-double-2", c.in.Kind, got)
		}
	}

	// A provider that names no model: refused before the start, with what to do.
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "No model", BaseURL: "https://anthropic.example.com", APIKey: testProviderKey,
	})
	_, _, err := m.mintFromProviderRecord(ctx, tenant, "kimi-code", rec.Ref)
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(re.msg, "default model") {
		t.Fatalf("kimi-code on a provider without a model: err = %v, want a 409 that names the default model", err)
	}
}
