// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"
)

// GLM Agent 1.17 advertises its own GLM model list and, at session/new, the model it
// starts on (ACP_GLM_MODEL, default glm-5.3) beside it. A session bound to a provider
// whose model is not one of those was refused at start ("does not offer the model"),
// while the picker offered only the provider's models. The bound launch names the
// session's model to the tool, so it starts on the model the person chose.
func TestBoundGLMAgentLaunchStartsOnTheSessionModel(t *testing.T) {
	ctx := context.Background()
	m, _, tenant, _ := newRuntimeHarness(t, WithProviderSecretVault(newFakeVault()))
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
		Kind:        ProviderKindOpenAICompatible,
		DisplayName: "Department gateway",
		BaseURL:     "https://llm.example.com/v1",
		APIKey:      testProviderKey,
	})

	// The tool keeps its own default when nothing names a model.
	_, env, err := m.mintFromProviderRecord(ctx, tenant, "glm-agent", rec.Ref)
	if err != nil {
		t.Fatalf("mint glm-agent without a model: %v", err)
	}
	if got, ok := envMap(env)["ACP_GLM_MODEL"]; ok {
		t.Fatalf("glm-agent without a model carries ACP_GLM_MODEL=%q, want it absent", got)
	}

	// The provider's saved default is the session's model when the person keeps it.
	def := "lab-double-1"
	if _, err := m.PatchProviderRecord(ctx, tenant, rec.Ref, ProviderRecordPatch{DefaultModel: &def}); err != nil {
		t.Fatalf("patch default model: %v", err)
	}
	_, env, err = m.mintFromProviderRecord(ctx, tenant, "glm-agent", rec.Ref)
	if err != nil {
		t.Fatalf("mint glm-agent on the provider default: %v", err)
	}
	if got := envMap(env)["ACP_GLM_MODEL"]; got != def {
		t.Fatalf("glm-agent ACP_GLM_MODEL = %q, want the provider default %q", got, def)
	}

	// The model the person chose wins over the provider's default.
	_, env, err = m.mintFromProviderRecord(ctx, tenant, "glm-agent", rec.Ref, "lab-double-2")
	if err != nil {
		t.Fatalf("mint glm-agent on a chosen model: %v", err)
	}
	if got := envMap(env)["ACP_GLM_MODEL"]; got != "lab-double-2" {
		t.Fatalf("glm-agent ACP_GLM_MODEL = %q, want the chosen lab-double-2", got)
	}

	// No other tool is handed GLM Agent's variable.
	_, env, err = m.mintFromProviderRecord(ctx, tenant, "kimi-code", rec.Ref, "lab-double-2")
	if err != nil {
		t.Fatalf("mint kimi-code: %v", err)
	}
	if got, ok := envMap(env)["ACP_GLM_MODEL"]; ok {
		t.Fatalf("kimi-code carries ACP_GLM_MODEL=%q", got)
	}
}
