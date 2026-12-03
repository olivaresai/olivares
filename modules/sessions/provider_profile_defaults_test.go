// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func defaultText(s string) *string { return &s }

// A Codex profile declares the model and the effort its new sessions start on. The
// profile read carries them, the launch that names neither starts on them, a launch
// that names its own keeps its own, a resume keeps what its run ran, and "" withdraws.
func TestProfileDefaults_CodexDefaultsReachANewLaunch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, _, _ := registriesHarness(t, WithProviderDriver(NewCodexDriver()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	codex := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "codex",
		AuthSource: AuthSourceAccountHome,
	})

	prof, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{
		DefaultModel: defaultText(" gpt-5.5-codex "), DefaultEffort: defaultText("xhigh"),
	})
	if err != nil {
		t.Fatalf("declare the defaults: %v", err)
	}
	dto := m.toProfileDTO(prof)
	if dto.DefaultModel != "gpt-5.5-codex" || dto.DefaultEffort != "xhigh" {
		t.Fatalf("profile read = %q/%q, want gpt-5.5-codex/xhigh", dto.DefaultModel, dto.DefaultEffort)
	}
	account := toProviderAccountDTO(ProviderAccount{ProviderProfile: prof})
	if account.DefaultModel != "gpt-5.5-codex" || account.DefaultEffort != "xhigh" {
		t.Fatalf("account read = %q/%q, want gpt-5.5-codex/xhigh", account.DefaultModel, account.DefaultEffort)
	}

	_, policy, err := m.resolveLaunchProfile(ctx, tenant, codex.Ref)
	if err != nil {
		t.Fatal(err)
	}
	fresh := CreateRunParams{Isolation: IsolationNative}
	if err := applySessionPolicy(&fresh, providerDriverCodex, policy); err != nil {
		t.Fatal(err)
	}
	if fresh.Model != "gpt-5.5-codex" || fresh.Effort != "xhigh" {
		t.Fatalf("a launch naming neither starts on %q/%q, want the profile's defaults", fresh.Model, fresh.Effort)
	}

	named := CreateRunParams{Isolation: IsolationNative, Model: "gpt-5.4-mini", Effort: "low"}
	if err := applySessionPolicy(&named, providerDriverCodex, policy); err != nil {
		t.Fatal(err)
	}
	if named.Model != "gpt-5.4-mini" || named.Effort != "low" {
		t.Fatalf("a launch naming its own runs %q/%q, want gpt-5.4-mini/low", named.Model, named.Effort)
	}

	resumed := CreateRunParams{Isolation: IsolationNative, resuming: true}
	if err := applySessionPolicy(&resumed, providerDriverCodex, policy); err != nil {
		t.Fatal(err)
	}
	if resumed.Model != "" || resumed.Effort != "" {
		t.Fatalf("a resume was given %q/%q, want what its run ran", resumed.Model, resumed.Effort)
	}

	// Only the effort changes; the model stays declared.
	if prof, err = m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{DefaultEffort: defaultText("")}); err != nil {
		t.Fatalf("withdraw the effort: %v", err)
	}
	if prof.DefaultModel != "gpt-5.5-codex" || prof.DefaultEffort != "" {
		t.Fatalf("after withdrawing the effort = %q/%q", prof.DefaultModel, prof.DefaultEffort)
	}
	if prof, err = m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{DefaultModel: defaultText("")}); err != nil || prof.DefaultModel != "" {
		t.Fatalf("withdraw the model: %q %v", prof.DefaultModel, err)
	}
	_, policy, err = m.resolveLaunchProfile(ctx, tenant, codex.Ref)
	if err != nil {
		t.Fatal(err)
	}
	none := CreateRunParams{Isolation: IsolationNative}
	if err := applySessionPolicy(&none, providerDriverCodex, policy); err != nil {
		t.Fatal(err)
	}
	if none.Model != "" || none.Effort != "" {
		t.Fatalf("withdrawn defaults still filled %q/%q", none.Model, none.Effort)
	}
}

// A default is checked when it is declared: its shape, Claude Code's own effort levels,
// and whether the tool's launch carries it at all. A refused value stores nothing.
func TestProfileDefaults_RefusedWhereTheLaunchCannotCarryThem(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, _, _ := registriesHarness(t, WithProviderDriver(NewCodexDriver()), WithProviderDriver(NewGeminiDriver()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	codex := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "codex",
	})
	gemini := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "gemini-cli", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "gemini",
	})
	claude := ensureRuntimeTestProfileRef(t, m, tenant)

	for _, tc := range []struct {
		name  string
		ref   string
		patch ProfilePatch
		want  int
	}{
		{"a model with a space", codex.Ref, ProfilePatch{DefaultModel: defaultText("gpt 5")}, http.StatusBadRequest},
		{"a model past 200 characters", codex.Ref, ProfilePatch{DefaultModel: defaultText(strings.Repeat("m", 201))}, http.StatusBadRequest},
		{"an effort with a space", codex.Ref, ProfilePatch{DefaultEffort: defaultText("very high")}, http.StatusBadRequest},
		{"a Claude Code effort it does not take", claude, ProfilePatch{DefaultEffort: defaultText("ultra")}, http.StatusBadRequest},
		{"an effort for a tool whose launch takes none", gemini.Ref, ProfilePatch{DefaultEffort: defaultText("high")}, http.StatusUnprocessableEntity},
	} {
		if _, err := m.PatchProfile(ctx, tenant, tc.ref, tc.patch); statusOf(err) != tc.want {
			t.Errorf("%s: %v, want %d", tc.name, err, tc.want)
		}
	}
	for _, ref := range []string{codex.Ref, gemini.Ref, claude} {
		if got, err := m.GetProfile(ctx, tenant, ref); err != nil || got.DefaultModel != "" || got.DefaultEffort != "" {
			t.Fatalf("a refused value was stored on %s: %q/%q %v", ref, got.DefaultModel, got.DefaultEffort, err)
		}
	}

	// Codex's efforts are the ones its models report, not Claude Code's list.
	if prof, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{DefaultEffort: defaultText("ultra")}); err != nil || prof.DefaultEffort != "ultra" {
		t.Fatalf("a Codex effort its models report: %q %v", prof.DefaultEffort, err)
	}
	// Claude Code carries both; Gemini CLI carries the model.
	if prof, err := m.PatchProfile(ctx, tenant, claude, ProfilePatch{DefaultModel: defaultText("opus"), DefaultEffort: defaultText("high")}); err != nil || prof.DefaultModel != "opus" || prof.DefaultEffort != "high" {
		t.Fatalf("Claude Code defaults: %q/%q %v", prof.DefaultModel, prof.DefaultEffort, err)
	}
	if prof, err := m.PatchProfile(ctx, tenant, gemini.Ref, ProfilePatch{DefaultModel: defaultText("gemini-3-pro")}); err != nil || prof.DefaultModel != "gemini-3-pro" {
		t.Fatalf("a Gemini CLI default model: %q %v", prof.DefaultModel, err)
	}
}

// A tool this node has no driver for says nothing about what its launch carries, so a
// default for it is refused rather than stored and never applied.
func TestProfileDefaults_UnknownDriverRefusesThem(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, _, _ := registriesHarness(t)
	m.UseExecutionEnvironmentRef(testEnvRef)
	codex := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "codex",
	})
	if _, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{DefaultModel: defaultText("gpt-5.5-codex")}); statusOf(err) != http.StatusUnprocessableEntity {
		t.Fatalf("a default for a driver this node does not run: %v, want 422", err)
	}
	// Withdrawing needs no driver: it only clears what is stored.
	if _, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{DefaultModel: defaultText("")}); err != nil {
		t.Fatalf("withdraw on an unknown driver: %v", err)
	}
}

// The HTTP surface: the PATCH body takes both defaults, the profile read and the
// profile's model catalog say them, and a body with only them is a change.
func TestProfileDefaults_HTTPAndCatalog(t *testing.T) {
	peer := &catalogToolPeer{t: t, signed: true,
		codexModels: []map[string]any{{"model": "gpt-5.5-codex", "displayName": "GPT-5.5 Codex", "isDefault": true, "upgrade": nil, "supportedReasoningEfforts": []map[string]string{{"reasoningEffort": "medium"}, {"reasoningEffort": "high"}}, "defaultReasoningEffort": "medium"}, {"model": "gpt-5.4-mini", "displayName": "GPT-5.4 mini", "upgrade": nil, "supportedReasoningEfforts": []map[string]string{{"reasoningEffort": "low"}}, "defaultReasoningEffort": "low"}},
	}
	m := New(WithRunner(peer), WithProviderDriver(NewCodexDriver()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "profile-defaults")
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "codex", UserHome: t.TempDir(), ConfigHome: t.TempDir(), AuthSource: AuthSourceAccountHome})
	path := "/v1/m/sessions/provider-profiles/" + profile.Ref

	catalog := h.do(http.MethodGet, path+"/models", admin, tenantHdr(tenant))
	if catalog.code != http.StatusOK || strings.Contains(catalog.raw, "profile_default_") {
		t.Fatalf("catalog before any default = %d %s", catalog.code, catalog.raw)
	}

	patched := h.doJSON(http.MethodPatch, path, admin,
		map[string]any{"default_model": "gpt-5.4-mini", "default_effort": "low"}, tenantHdr(tenant))
	if patched.code != http.StatusOK || patched.body["default_model"] != "gpt-5.4-mini" || patched.body["default_effort"] != "low" {
		t.Fatalf("PATCH defaults = %d %s", patched.code, patched.raw)
	}
	read := h.doJSON(http.MethodGet, path, admin, nil, tenantHdr(tenant))
	if read.code != http.StatusOK || read.body["default_model"] != "gpt-5.4-mini" || read.body["default_effort"] != "low" {
		t.Fatalf("profile read = %d %s", read.code, read.raw)
	}
	// The cached list answers again, with the profile's defaults read now.
	catalog = h.doJSON(http.MethodGet, path+"/models", admin, nil, tenantHdr(tenant))
	if catalog.code != http.StatusOK || catalog.body["profile_default_model"] != "gpt-5.4-mini" ||
		catalog.body["profile_default_effort"] != "low" || catalog.body["default_model"] != "gpt-5.5-codex" {
		t.Fatalf("catalog with defaults = %d %s", catalog.code, catalog.raw)
	}

	bad := h.doJSON(http.MethodPatch, path, admin, map[string]any{"default_model": "gpt 5"}, tenantHdr(tenant))
	if bad.code != http.StatusBadRequest {
		t.Fatalf("a model with a space = %d %s, want 400", bad.code, bad.raw)
	}
	cleared := h.doJSON(http.MethodPatch, path, admin, map[string]any{"default_model": "", "default_effort": ""}, tenantHdr(tenant))
	if cleared.code != http.StatusOK || cleared.body["default_model"] != nil || cleared.body["default_effort"] != nil {
		t.Fatalf("withdraw = %d %s", cleared.code, cleared.raw)
	}
}

// Who may launch on a profile nobody owns does not change the model and effort every other
// person's new sessions on it start on, as they do not change a shared key's default model:
// its administrators do. A person's own profile is its owner's to set.
func TestProfileDefaults_ASharedProfilesAreItsAdministrators(t *testing.T) {
	f := newLaunchPeople(t)
	org := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{Kind: "anthropic", DisplayName: "Server key", APIKey: testProviderKey})
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+org.Ref, f.marta, map[string]any{"shared": true}, f.hdr); got.code != http.StatusOK {
		t.Fatalf("Marta shares the server key = %d %s", got.code, got.raw)
	}
	home := t.TempDir()
	for _, dir := range []string{filepath.Join(home, "config"), filepath.Join(home, "home")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	shared, err := f.m.CreateProfile(context.Background(), f.tenant, CreateProfileInput{Driver: "claude",
		ConfigHome: filepath.Join(home, "config"), UserHome: filepath.Join(home, "home"),
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: org.Ref})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+shared.Ref, f.ivan, f.hdr); got.code != http.StatusOK {
		t.Fatalf("fixture: Ivan may not use the server's profile = %d %s", got.code, got.raw)
	}
	path := "/v1/m/sessions/provider-profiles/" + shared.Ref
	for what, body := range map[string]map[string]any{
		"default model":  {"default_model": "claude-opus-5-5"},
		"default effort": {"default_effort": "max"},
		"withdraw both":  {"default_model": "", "default_effort": ""},
	} {
		if got := f.h.doJSON("PATCH", path, f.ivan, body, f.hdr); got.code != http.StatusForbidden ||
			!strings.Contains(got.raw, "launching on a profile does not let you change it") {
			t.Errorf("Ivan: %s of the server's profile = %d %s, want 403", what, got.code, got.raw)
		}
	}
	if after, err := f.m.GetProfile(context.Background(), f.tenant, shared.Ref); err != nil || after.DefaultModel != "" || after.DefaultEffort != "" {
		t.Fatalf("the server's profile changed under Ivan's writes: %q/%q %v", after.DefaultModel, after.DefaultEffort, err)
	}
	got := f.h.doJSON("PATCH", path, f.marta, map[string]any{"default_model": "claude-sonnet-5-5", "default_effort": "high"}, f.hdr)
	if got.code != http.StatusOK || got.body["default_model"] != "claude-sonnet-5-5" || got.body["default_effort"] != "high" {
		t.Fatalf("Marta setting the server's profile's defaults = %d %s, want 200", got.code, got.raw)
	}

	own := f.h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", f.ivan, map[string]any{"driver": "claude"}, f.hdr)
	if own.code != http.StatusCreated {
		t.Fatalf("Ivan's own account = %d %s", own.code, own.raw)
	}
	mine := "/v1/m/sessions/provider-profiles/" + own.body["account_ref"].(string)
	got = f.h.doJSON("PATCH", mine, f.ivan, map[string]any{"default_model": "claude-opus-5-5", "default_effort": "max"}, f.hdr)
	if got.code != http.StatusOK || got.body["default_model"] != "claude-opus-5-5" || got.body["default_effort"] != "max" {
		t.Fatalf("Ivan setting his own profile's defaults = %d %s, want 200", got.code, got.raw)
	}
}
