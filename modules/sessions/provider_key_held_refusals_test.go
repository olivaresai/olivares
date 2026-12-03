// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A companion of a session (a managed stdio MCP server the engine starts with the session's
// launch spec) is not the session's tool and holds no token: its proxy holds no key.
func TestCompanionHoldsNoProviderKey(t *testing.T) {
	m, tenant := keyHarness(t)
	spec, _, err := keyPairSpec(t, m, tenant, keyPairs()[0])
	if err != nil {
		t.Fatal(err)
	}
	if spec.NetworkPolicy == nil || len(spec.NetworkPolicy.ProviderKey) == 0 {
		t.Fatal("the session's own policy does not hold the key")
	}
	companion := companionSpec(spec)
	if companion.NetworkPolicy == nil {
		t.Fatal("the companion lost the session's network boundary")
	}
	if len(companion.NetworkPolicy.ProviderKey) != 0 {
		t.Error("a companion of the session gets a proxy that holds the organization's key")
	}
	if len(spec.NetworkPolicy.ProviderKey) == 0 {
		t.Error("making the companion's spec took the key from the session's own proxy")
	}
	if strings.Join(companion.NetworkPolicy.Providers, " ") != strings.Join(spec.NetworkPolicy.Providers, " ") {
		t.Error("the companion reaches other destinations than the session")
	}
}

// bindProfileBeforeUpgrade binds a profile to a record the way a 0.9 install could have,
// past today's binding rule.
func bindProfileBeforeUpgrade(t *testing.T, m *Module, tenant model.TenantID, profileRef, recordRef string) {
	t.Helper()
	ctx := context.Background()
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		rec, err := findProfileRec(ctx, sc, profileRef)
		if err != nil {
			return err
		}
		rec[colPPProviderRecordRef] = recordRef
		rec[colPPAuthSource] = AuthSourceManagedInjection
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Grok Build cannot run on a key the server holds in 0.10 (owner's decision on). No
// source offers it one: the binding rule, the profile write, launch readiness, and the
// launch of a profile bound before the upgrade all say so.
func TestGrokBuildIsNotOfferedAKeyFromProviders(t *testing.T) {
	facts, _ := driverfacts.Lookup(providerDriverGrok)
	if facts.CanBind(ProviderKindXAI, "") || len(facts.Bindings) != 0 {
		t.Errorf("driverfacts still offers Grok Build a key from Providers: %+v", facts.Bindings)
	}

	m, tenant := keyHarness(t)
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindXAI, DisplayName: "xAI", APIKey: testProviderKey})
	if _, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{Driver: providerDriverGrok, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		DisplayName: "Grok on a key", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref}); err == nil {
		t.Error("binding Grok Build to an xAI key is accepted when it is written")
	}

	check := m.credentialSourceCheck(ProviderProfile{Driver: providerDriverGrok, AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref},
		LaunchReadinessSelection{Transport: string(TransportStreamJSON), Isolation: string(IsolationNative)}, true)
	if check.State == ReadinessReady || check.Code != "provider_key_tool_unsupported" {
		t.Errorf("launch readiness of Grok Build on a key = %s/%s, want not ready with provider_key_tool_unsupported", check.State, check.Code)
	}

	// A profile bound before the upgrade refuses with one sentence and a next step.
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverGrok, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		DisplayName: "Grok before the upgrade", AuthSource: AuthSourceAccountHome})
	bindProfileBeforeUpgrade(t, m, tenant, prof.Ref, rec.Ref)
	_, _, err := m.mintFromProviderRecord(context.Background(), tenant, providerDriverGrok, rec.Ref)
	var re *runErr
	if !errors.As(err, &re) || !strings.Contains(re.msg, "Grok Build") || !strings.Contains(re.msg, "own sign-in") || !strings.Contains(re.msg, "OpenCode") {
		t.Errorf("Grok Build on an xAI key bound before the upgrade = %v, want the refusal that names its own sign-in and OpenCode", err)
	}
}

// Each refusal names one cause, in the person's words, and a next step.
func TestKeyRefusalsNameOneCauseAndANextStep(t *testing.T) {
	// A tool whose sessions keep the server's network, and a tool behind the proxy whose
	// pair is not proved, are two causes with two sentences.
	offPath := heldKeyRefusal(providerDriverGrok, ProviderKindXAI)
	unproven := heldKeyRefusal(providerDriverCodex, ProviderKindAnthropic)
	var a, b *runErr
	if !errors.As(offPath, &a) || !errors.As(unproven, &b) {
		t.Fatalf("refusals = %v, %v", offPath, unproven)
	}
	for _, msg := range []string{a.msg, b.msg} {
		if strings.Contains(msg, "session proxy") {
			t.Errorf("a person's refusal uses engine words: %q", msg)
		}
		if !strings.Contains(msg, "Use ") {
			t.Errorf("a refusal names no next step: %q", msg)
		}
	}
	if strings.Contains(b.msg, "do not go through") || strings.Contains(b.msg, "keep the server's network") {
		t.Errorf("a tool that runs through the server is told it does not: %q", b.msg)
	}
	if a.msg == strings.ReplaceAll(b.msg, "Codex", "Grok Build") {
		t.Error("two causes are told with one sentence")
	}

	// The last look before a child: a next step, no engine words.
	guard := heldKeyLaunchRefusal(Credential{heldKey: []byte(testProviderKey), sessionToken: "olivares-session-x"}, LaunchSpec{})
	var g *runErr
	if !errors.As(guard, &g) || g.status != http.StatusServiceUnavailable || strings.Contains(g.msg, "session proxy") || !strings.Contains(g.msg, "Start the session again") {
		t.Errorf("the launch guard's refusal = %v, want a next step in a person's words", guard)
	}

	// Another node: a next step, no engine words.
	var n *runErr
	if !errors.As(errHeldKeyOnAnotherNode, &n) || strings.Contains(n.msg, "session proxy") || !strings.Contains(n.msg, "on this server") {
		t.Errorf("the other-node refusal = %q", n.msg)
	}

	// The other refusals of another node no longer point at a key from Providers.
	m, _, _, _ := newRuntimeHarness(t)
	err := m.refuseRemoteInputs(CreateRunParams{RunOn: "node-remote", ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude, AuthSource: AuthSourceAccountHome}})
	var r *runErr
	if !errors.As(err, &r) || strings.Contains(r.msg, "provider key") {
		t.Errorf("the account-home refusal on another node = %v, want no pointer to a key from Providers", err)
	}
}

// A run writes a bounded number of credential findings, whatever its sessions send: each
// launch's proxy is capped, and the run's earlier findings count.
func TestRunCredentialFindingsAreCapped(t *testing.T) {
	m, tenant, runner, _, _, _, prof := boundHarness(t)
	dto, err := launchBound(m, tenant, prof)
	if err != nil {
		t.Fatal(err)
	}
	policy := runner.lastSpec().NetworkPolicy
	if policy == nil || policy.OnRefusal == nil {
		t.Fatal("the launch reports no refusal")
	}
	for i := 0; i < 40; i++ {
		if err := policy.OnRefusal(egress.Refusal{Host: fmt.Sprintf("host-%d.example", i), Header: "header", Token: true}); err != nil {
			t.Fatal(err)
		}
	}
	var found []model.Finding
	if err := m.Data.View(context.Background(), tenant, func(sc store.Scope) error {
		var err error
		found, _, err = sc.Findings().List(context.Background(), model.Query{Filters: []model.Filter{eq("subject_kind", "session"), eq("subject_id", dto.CoreSessionID)}, Limit: 100})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(found) != 16 {
		t.Fatalf("40 refusals of one run wrote %d findings, want 16", len(found))
	}
	for _, f := range found {
		if !strings.Contains(f.Title, "in a header") {
			t.Fatalf("a token finding's title = %q, want the fixed words", f.Title)
		}
	}
}

// Grok Build's refusal on a key names, as its next step, only a tool that runs on that
// key with that base_url, or says that none does (review of, round 2): OpenCode
// runs on an xAI key at xAI's own address only, and on no Gemini key or OpenAI-compatible
// gateway; Gemini CLI and Antigravity run on a Gemini key.
func TestGrokRefusalNamesOnlyAToolThatRunsOnTheKey(t *testing.T) {
	m, tenant := keyHarness(t)
	const cause = "Grok Build runs only on its own sign-in. A key from Providers stays in the server, and Grok Build's requests do not go through the server. "
	for _, tc := range []struct {
		name string
		in   CreateProviderRecordInput
		want string
	}{
		{"xai at xAI's own address", CreateProviderRecordInput{Kind: ProviderKindXAI, DisplayName: "xAI", APIKey: testProviderKey},
			cause + "Use OpenCode with this key, or sign Grok Build in under AI tools."},
		{"xai at a custom base_url", CreateProviderRecordInput{Kind: ProviderKindXAI, DisplayName: "xAI gateway", APIKey: testProviderKey, BaseURL: "https://xai-gateway.example/v1"},
			cause + "No tool runs on this key in this release. Sign Grok Build in under AI tools."},
		{"gemini", CreateProviderRecordInput{Kind: ProviderKindGemini, DisplayName: "Gemini", APIKey: testProviderKey},
			cause + "Use Gemini CLI or Antigravity with this key, or sign Grok Build in under AI tools."},
		{"openai_compatible gateway", CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Gateway", APIKey: testProviderKey, BaseURL: "https://llm.example.com/v1"},
			cause + "Use Codex, Qwen Code, Mistral Vibe, Kimi Code or GLM Agent with this key, or sign Grok Build in under AI tools."},
		{"anthropic", CreateProviderRecordInput{Kind: ProviderKindAnthropic, DisplayName: "Anthropic", APIKey: testProviderKey},
			cause + "Use Claude Code, OpenCode, Kimi Code or GLM Agent with this key, or sign Grok Build in under AI tools."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := mustCreateRecord(t, m, tenant, tc.in)
			_, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{Driver: providerDriverGrok, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
				DisplayName: "Grok on " + tc.name, AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})
			if statusOf(err) != http.StatusUnprocessableEntity || err.Error() != tc.want {
				t.Errorf("bind Grok Build to %s = %v, want 422 %q", tc.name, err, tc.want)
			}
			_, _, err = m.mintFromProviderRecord(context.Background(), tenant, providerDriverGrok, rec.Ref)
			var re *runErr
			if !errors.As(err, &re) || re.msg != tc.want {
				t.Errorf("launch Grok Build on %s = %v, want %q", tc.name, err, tc.want)
			}
		})
	}
}

// An Ollama record holds no key, so the next step says «with this provider» and not «with
// this key». (CS-05 follow-up.)
func TestGrokRefusalOnALocalModelDoesNotCallItAKey(t *testing.T) {
	m, tenant := keyHarness(t)
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOllama, DisplayName: "Ollama", BaseURL: "http://127.0.0.1:11434"})
	const want = "Grok Build runs only on its own sign-in. A key from Providers stays in the server, and Grok Build's requests do not go through the server. " +
		"Use Codex, OpenCode or Qwen Code with this provider, or sign Grok Build in under AI tools."
	_, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{Driver: providerDriverGrok, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		DisplayName: "Grok on Ollama", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})
	if statusOf(err) != http.StatusUnprocessableEntity || err.Error() != want {
		t.Errorf("bind Grok Build to an Ollama record = %v, want 422 %q", err, want)
	}
}
