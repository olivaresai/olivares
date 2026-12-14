// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person confined to a department who added a key and never started on it starts a session
// that names the tool and no profile: the engine's launch decision names their key, and the
// start makes their profile on it, once. A colleague with no key of the tool is refused as
// before, and nothing is made for them.
func TestAConfinedPersonStartsOnTheirOwnKeyWithNoProfileYet(t *testing.T) {
	aConfinedPersonStartsOnTheirOwnKey(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
}

func aConfinedPersonStartsOnTheirOwnKey(t *testing.T, cfg store.Config) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, cfg)
	f.authr.SetMemberRoleGate(func() error { return nil })
	WithProviderSecretVault(newFakeVault())(f.m)
	WithProviderDriver(NewCodexDriver())(f.m)
	WithRunner(&fakeRunner{})(f.m)
	WithCredentialSource(staticCred())(f.m)
	WithSessionWorkspaceRoot(t.TempDir())(f.m)
	f.m.UseExecutionEnvironmentRef(testEnvRef)
	f.m.UseProfileHomesRoot(t.TempDir())
	f.m.UseToolLoginsRoot(t.TempDir())
	acctHomeRoot(t, f.m)
	f.m.rt.ProviderProbe = &fakeProbe{}
	stub := &loginStub{installed: map[string]bool{"claude": true, "codex": true}}
	f.m.ToolLogin = stub.status

	ctx := t.Context()
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "own-key-start")
	hdr := tenantHdr(tenant)
	var finance model.ID
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "finance", Slug: "finance", Status: model.StatusActive})
		finance = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "opencode", admin)
	owen := f.memberAs(t, admin, tenant, "owen@own-key.test", finance, auth.RoleEditor)
	olivia := f.memberAs(t, admin, tenant, "olivia@own-key.test", finance, auth.RoleMember)
	owenP, err := f.authr.Authenticate(ctx, owen)
	if err != nil {
		t.Fatal(err)
	}
	key := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "Owen Anthropic", APIKey: testProviderKey, ownerPerson: owenP.UserID.String(),
	})
	profilesOn := func() []ProviderProfile {
		t.Helper()
		got, _, err := f.m.ListProfiles(ctx, tenant, ProfileActive, model.Query{Filters: []model.Filter{eq(colPPProviderRecordRef, key.Ref)}, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	all := func() int {
		t.Helper()
		got, _, err := f.m.ListProfiles(ctx, tenant, "", model.Query{Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	start := func(tok string, extra map[string]any) resp {
		t.Helper()
		body := map[string]any{"transport": "stream-json", "permission_mode": "default", "isolation": "native"}
		for k, v := range extra {
			body[k] = v
		}
		return f.doJSON(http.MethodPost, "/v1/m/sessions/runs", tok, body, hdr)
	}

	// The preview names Owen's key and no profile on it: there is none yet.
	prev := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/resolve?driver=claude", owen, hdr)
	if prev.code != http.StatusOK || prev.body["reason"] != ResolveAPIKey {
		t.Fatalf("Owen's Claude Code preview = %d %s, want 200 on his key", prev.code, prev.raw)
	}
	if p, _ := prev.body["provider"].(map[string]any); p == nil || p["provider_ref"] != key.Ref {
		t.Fatalf("Owen's Claude Code preview names %v, want his key %s", prev.body["provider"], key.Ref)
	}
	if p, _ := prev.body["profile"].(map[string]any); p != nil && p["profile_ref"] != nil && p["profile_ref"] != "" {
		t.Fatalf("Owen's Claude Code preview names a profile %v before any start", p)
	}
	if n := len(profilesOn()); n != 0 {
		t.Fatalf("profiles on Owen's key before his start = %d, want 0", n)
	}

	// He starts Claude Code naming no profile: the start makes his profile on his key and runs there.
	first := start(owen, map[string]any{"driver": "claude"})
	if first.code != http.StatusCreated || first.body["provider_driver"] != "claude" {
		t.Fatalf("Owen starts Claude Code naming no profile = %d %s, want 201 on claude", first.code, first.raw)
	}
	made := profilesOn()
	if len(made) != 1 || made[0].OwnerRef != owenP.UserID.String() || made[0].Driver != "claude" {
		t.Fatalf("profiles on Owen's key after his start = %+v, want one Claude Code profile of his own", made)
	}
	if first.body["provider_profile_ref"] != made[0].Ref {
		t.Fatalf("Owen's session runs on %v, want his profile %s", first.body["provider_profile_ref"], made[0].Ref)
	}
	// The next start reuses it, and the preview now names it.
	if again := start(owen, map[string]any{"driver": "claude"}); again.code != http.StatusCreated || again.body["provider_profile_ref"] != made[0].Ref {
		t.Fatalf("Owen's second start = %d %s, want 201 on %s", again.code, again.raw, made[0].Ref)
	}
	if n := len(profilesOn()); n != 1 {
		t.Fatalf("profiles on Owen's key after two starts = %d, want 1", n)
	}
	if p, _ := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/resolve?driver=claude", owen, hdr).body["profile"].(map[string]any); p == nil || p["profile_ref"] != made[0].Ref {
		t.Fatalf("Owen's Claude Code preview after his start names %v, want %s", p, made[0].Ref)
	}

	// Olivia has no key of the tool: her start naming no profile is refused as before, with
	// the tool named or not, and nothing is made.
	before := all()
	plain := start(olivia, nil)
	if plain.code != http.StatusBadRequest {
		t.Fatalf("Olivia starts naming no profile = %d %s, want 400", plain.code, plain.raw)
	}
	if named := start(olivia, map[string]any{"driver": "claude"}); named.code != plain.code || errMessageOf(named) != errMessageOf(plain) {
		t.Errorf("Olivia starts Claude Code naming no profile = %d %s, want her refusal without a tool %d %s", named.code, named.raw, plain.code, plain.raw)
	}
	if after := all(); after != before {
		t.Errorf("Olivia's refused starts made %d profiles, want none", after-before)
	}

	// His key runs Claude Code only: naming a tool it does not run starts nothing on it.
	if r := start(owen, map[string]any{"driver": "codex"}); r.code != http.StatusBadRequest {
		t.Errorf("Owen starts Codex, which his key does not run, naming no profile = %d %s, want 400", r.code, r.raw)
	}

	// The tool is named only for a start with no profile, and must be one this engine knows.
	for name, extra := range map[string]map[string]any{
		"with a profile":  {"driver": "claude", "provider_profile_ref": made[0].Ref},
		"an unknown tool": {"driver": "notatool"},
	} {
		if r := start(owen, extra); r.code != http.StatusBadRequest {
			t.Errorf("Owen starts %s = %d %s, want 400", name, r.code, r.raw)
		}
	}
}
