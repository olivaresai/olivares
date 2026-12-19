// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"maps"
	"net/http"
	"testing"
)

// A profile's environment variables pass the engine's allow-list for its tool, as
// its launch arguments do. A name that carries a credential, moves the tool's traffic, its
// files or settings, its permissions, sandbox or MCP servers, or that the engine sets itself
// is refused with 422, and so is any name or value off the list; the stored variables reach
// the launch and every change is audited with the launch terms.
func TestProfileLaunchEnv_AllowListPerTool(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, ref, _ := launchTermsHarness(t)
	actor := testActor()

	for _, bad := range []map[string]string{
		{"ANTHROPIC_API_KEY": "sk-x"},
		{"ANTHROPIC_AUTH_TOKEN": "t"},
		{"ANTHROPIC_BASE_URL": "https://elsewhere.example"},
		{"HTTPS_PROXY": "http://p:1"},
		{"CLAUDE_CODE_USE_BEDROCK": "1"},
		{"CLAUDE_CONFIG_DIR": "/tmp"},
		{"HOME": "/"},
		{"PATH": "/tmp"},
		{"LD_PRELOAD": "/tmp/x.so"},
		{"MCP_TIMEOUT": "1000"},
		{"CLAUDE_CODE_BYPASS_PERMISSIONS": "1"},
		{"OLIVARES_HOOK_PEP_URL": "http://x"},
		{"DISABLE_AUTOUPDATER": "0"},
		{"CLAUDE_CODE_AUTO_COMPACT_WINDOW": "200000"},
		{"ENABLE_TOOL_SEARCH": "1"},
		{"FROBNICATE": "1"},
		{"MAX_THINKING_TOKENS": "lots"},
		{"MAX_THINKING_TOKENS": "-1"},
		{"MAX_THINKING_TOKENS": "0800"},
		{"BASH_DEFAULT_TIMEOUT_MS": "10"},
		{"DISABLE_TELEMETRY": "true"},
		{"DISABLE_TELEMETRY": ""},
		{"DISABLE_TELEMETRY": "1\nPATH=/tmp"},
	} {
		bad := bad
		if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{LaunchEnv: &bad, WorkGrantActor: actor}); statusOf(err) != http.StatusUnprocessableEntity {
			t.Errorf("launch env %q: %v, want 422", bad, err)
		}
	}
	if got, _ := m.GetProfile(ctx, tenant, ref); len(got.LaunchEnv) != 0 {
		t.Fatalf("a refused change was stored: %q", got.LaunchEnv)
	}
	if got := len(acctAuditsOf(t, m, tenant, "sessions.provider_profile.launch_terms")); got != 0 {
		t.Fatalf("a refused change was audited: %d events", got)
	}

	env := map[string]string{"MAX_THINKING_TOKENS": "8000", "DISABLE_TELEMETRY": "1", "BASH_DEFAULT_TIMEOUT_MS": "120000"}
	prof, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{LaunchEnv: &env, WorkGrantActor: actor})
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(prof.LaunchEnv, env) || !maps.Equal(m.toProfileDTO(prof).LaunchEnv, env) {
		t.Fatalf("stored env = %q, read %q, want %q", prof.LaunchEnv, m.toProfileDTO(prof).LaunchEnv, env)
	}
	_, policy, err := m.resolveLaunchProfile(ctx, tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	p := CreateRunParams{Isolation: IsolationNative}
	if err := applySessionPolicy(&p, providerDriverClaude, policy); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(p.profileLaunchEnv, env) {
		t.Fatalf("the launch carries %q, want %q", p.profileLaunchEnv, env)
	}
	events := acctAuditsOf(t, m, tenant, "sessions.provider_profile.launch_terms")
	if len(events) != 1 || events[0].actor != actor.Actor() {
		t.Fatalf("audit events = %+v, want one by %q", events, actor.Actor())
	}

	none := map[string]string{}
	if prof, err = m.PatchProfile(ctx, tenant, ref, ProfilePatch{LaunchEnv: &none, WorkGrantActor: actor}); err != nil || len(prof.LaunchEnv) != 0 {
		t.Fatalf("withdraw: %q %v", prof.LaunchEnv, err)
	}
	if got := len(acctAuditsOf(t, m, tenant, "sessions.provider_profile.launch_terms")); got != 2 {
		t.Fatalf("audit events after the withdrawal = %d, want 2", got)
	}

	// A tool whose launch the engine owns end to end takes no variable at all.
	codex := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "codex",
	})
	one := map[string]string{"DISABLE_TELEMETRY": "1"}
	if _, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{LaunchEnv: &one, WorkGrantActor: actor}); statusOf(err) != http.StatusUnprocessableEntity {
		t.Fatalf("a Codex profile's launch env: %v, want 422", err)
	}
}

// A stored variable the current allow-list refuses (a release narrowed it, or the column
// cannot be read) refuses the launch instead of passing it on.
func TestProfileLaunchEnv_RecheckedAtLaunch(t *testing.T) {
	t.Parallel()
	for _, stored := range []map[string]string{{"ANTHROPIC_BASE_URL": "https://elsewhere.example"}, decodeLaunchEnv("{not json")} {
		p := CreateRunParams{Isolation: IsolationNative}
		if err := applySessionPolicy(&p, providerDriverClaude, sessionPolicy{launchEnv: stored}); statusOf(err) != http.StatusUnprocessableEntity {
			t.Fatalf("stored %q at launch: %v, want 422", stored, err)
		}
	}
}

// Every accepted name must still reject personal references and free-form text.
// A variable that can name a person needs a retirement classification of its own.
func TestProfileLaunchEnvCannotStorePersonalReferences(t *testing.T) {
	t.Parallel()
	for driver, variables := range launchEnvAllowList {
		for name := range variables {
			for _, value := range []string{"person@example.test", "user:00000000-0000-4000-8000-000000000001", "/home/person", "personal note"} {
				if err := validateLaunchEnv(driver, map[string]string{name: value}); statusOf(err) != http.StatusUnprocessableEntity {
					t.Errorf("%s %s accepted personal text %q: %v", driver, name, value, err)
				}
			}
		}
	}
}
