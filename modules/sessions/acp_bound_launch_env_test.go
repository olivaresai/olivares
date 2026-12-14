// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"
)

type staticProviderProbe struct {
	models []string
}

func (p staticProviderProbe) Probe(context.Context, ProviderProbeRequest) (ProviderProbeResult, error) {
	return ProviderProbeResult{Models: p.models}, nil
}

// Qwen Code 0.28.4 requires OPENAI_MODEL alongside OPENAI_API_KEY and
// OPENAI_BASE_URL during ACP authenticate(openai), and GLM Agent reads
// ACP_GLM_BASE_URL for its bound endpoint rather than OPENAI_BASE_URL.
func TestBoundProviderLaunchEnvForQwenCodeAndGLMAgent(t *testing.T) {
	ctx := context.Background()
	m, _, tenant, _ := newRuntimeHarness(t,
		WithProviderSecretVault(newFakeVault()),
		WithProviderProbe(staticProviderProbe{models: []string{"qwen2.5-coder:7b"}}),
	)

	// 1. Qwen Code on an openai_compatible provider without a saved default model.
	qwenCompat := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
		Kind:        ProviderKindOpenAICompatible,
		DisplayName: "Compat",
		BaseURL:     "https://llm.example.com/v1",
		APIKey:      testProviderKey,
	})
	_, env, err := m.mintFromProviderRecord(ctx, tenant, "qwen-code", qwenCompat.Ref)
	if err != nil {
		t.Fatalf("mint qwen-code/openai_compatible: %v", err)
	}
	if merged := envMap(env); merged["OPENAI_MODEL"] == "" {
		t.Fatalf("qwen-code/openai_compatible missing OPENAI_MODEL: env=%v", merged)
	}

	// 2. Qwen Code honors a saved provider default model.
	chosen := "qwen-plus"
	if _, err := m.PatchProviderRecord(ctx, tenant, qwenCompat.Ref, ProviderRecordPatch{DefaultModel: &chosen}); err != nil {
		t.Fatalf("patch default model: %v", err)
	}
	_, env, err = m.mintFromProviderRecord(ctx, tenant, "qwen-code", qwenCompat.Ref)
	if err != nil {
		t.Fatalf("mint qwen-code with default model: %v", err)
	}
	if merged := envMap(env); merged["OPENAI_MODEL"] != chosen {
		t.Fatalf("qwen-code OPENAI_MODEL = %q, want %q", merged["OPENAI_MODEL"], chosen)
	}

	// 3. Qwen Code on Ollama carries OPENAI_MODEL as well.
	ollamaRec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
		Kind:        ProviderKindOllama,
		DisplayName: "Local Ollama",
		BaseURL:     "http://127.0.0.1:11434",
	})
	if _, err := m.TestProviderRecord(ctx, tenant, ollamaRec.Ref); err != nil {
		t.Fatalf("probe ollama: %v", err)
	}
	_, env, err = m.mintFromProviderRecord(ctx, tenant, "qwen-code", ollamaRec.Ref)
	if err != nil {
		t.Fatalf("mint qwen-code/ollama: %v", err)
	}
	if merged := envMap(env); merged["OPENAI_MODEL"] != "qwen2.5-coder:7b" {
		t.Fatalf("qwen-code/ollama OPENAI_MODEL = %q, want qwen2.5-coder:7b", merged["OPENAI_MODEL"])
	}

	// 4. GLM Agent on an openai_compatible provider carries ACP_GLM_BASE_URL
	// matching the bound provider endpoint.
	glmCompat := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
		Kind:        ProviderKindOpenAICompatible,
		DisplayName: "GLM Gateway",
		BaseURL:     "https://glm-gateway.example.com/v1",
		APIKey:      testProviderKey,
	})
	_, env, err = m.mintFromProviderRecord(ctx, tenant, "glm-agent", glmCompat.Ref)
	if err != nil {
		t.Fatalf("mint glm-agent/openai_compatible: %v", err)
	}
	merged := envMap(env)
	if merged["ACP_GLM_BASE_URL"] != "https://glm-gateway.example.com/v1" {
		t.Fatalf("glm-agent ACP_GLM_BASE_URL = %q, want https://glm-gateway.example.com/v1", merged["ACP_GLM_BASE_URL"])
	}
	if merged["Z_AI_API_KEY"] == "" || merged["Z_AI_API_KEY"] == testProviderKey {
		t.Fatalf("glm-agent Z_AI_API_KEY must carry the held session token, got %q", merged["Z_AI_API_KEY"])
	}
}

func TestResolveACPModelOptionMatchesQwenRuntimeModelName(t *testing.T) {
	opt := acpConfigOption{
		ID:           "model",
		Category:     "model",
		CurrentValue: "$runtime|openai|qwen-plus(openai)",
		Options: []acpConfigChoice{
			{Value: "$runtime|openai|qwen-plus(openai)", Name: "qwen-plus"},
		},
	}
	got, ok := resolveACPModelOptionValue("qwen-plus", opt)
	if !ok || got != "$runtime|openai|qwen-plus(openai)" {
		t.Fatalf("resolveACPModelOptionValue(qwen-plus) = (%q, %v), want ($runtime|openai|qwen-plus(openai), true)", got, ok)
	}
	if _, ok := resolveACPModelOptionValue("other-model", opt); ok {
		t.Fatal("resolveACPModelOptionValue matched an unoffered model")
	}
}
