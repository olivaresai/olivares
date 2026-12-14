// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// sentContents is what each user frame the child received says.
func sentContents(t *testing.T, proc *fakeProc) []string {
	t.Helper()
	proc.mu.Lock()
	defer proc.mu.Unlock()
	out := make([]string, 0, len(proc.sent))
	for _, line := range proc.sent {
		var frame struct {
			Type    string `json:"type"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal(line, &frame); err != nil || frame.Type != "user" {
			t.Fatalf("sent line is not a user frame: %v\n%s", err, line)
		}
		out = append(out, frame.Message.Content)
	}
	return out
}

// ageKeepingLease moves the clock d ahead in steps shorter than the run's lease, sending the
// run's heartbeat after each, as a live launch renews its lease: the session stays the run's
// own while it waits (runtime_idle_policy_test.go ages a session the same way). The heartbeat
// carries no input or output, so it does not end the idle window.
func ageKeepingLease(t *testing.T, m *Module, tenant model.TenantID, clk *testClock, runRef string, d time.Duration) {
	t.Helper()
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		t.Fatalf("run %s is not live", runRef)
	}
	for d > 0 {
		step := min(d, 4*time.Minute)
		clk.advance(step)
		d -= step
		if _, err := m.Heartbeat(context.Background(), tenant, lr.claim.SID, lr.claim.Holder, lr.claim.Fence, 0); err != nil {
			t.Fatal(err)
		}
	}
}

// waitForInitCaptured waits until bridgeOutput has read the pre-loaded launch init frame
// and recorded its initial activity timestamp before the test advances the fake clock;
// otherwise a late-scheduled bridgeOutput stamps lastIOAt after the simulated idle window.
func waitForInitCaptured(t *testing.T, m *Module, tenant model.TenantID, runRef string) {
	t.Helper()
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		t.Fatalf("run %s is not live", runRef)
	}
	waitFor(t, "the launch init frame was processed", func() bool {
		lr.mu.Lock()
		defer lr.mu.Unlock()
		return lr.sessionIDCaptured
	})
}

// A Claude profile can say that a session idle for longer than N minutes is compacted on
// its next turn: the engine sends Claude Code's own /compact first, then the turn. A turn
// inside the window is sent as it is.
func TestProfileIdleCompaction_CompactsOnTheNextTurnAfterTheWindow(t *testing.T) {
	t.Parallel()
	fr := &fakeRunner{initSID: "sess-idle"}
	m, _, tenant, clk := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	ctx := context.Background()
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	minutes := 30
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{IdleCompactMinutes: &minutes}); err != nil {
		t.Fatalf("declare idle compaction: %v", err)
	}
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		ProviderProfileRef: ref,
		Transport:          TransportStreamJSON, PermissionMode: "default", Isolation: IsolationNative,
		WorkspaceRef: registerTestWorkspace(t, m, tenant, t.TempDir()), Actor: "user:u1", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	waitForInitCaptured(t, m, tenant, dto.RunRef)
	proc := fr.lastProc()
	send := func(text string, want int) {
		t.Helper()
		if err := m.sendTextInput(ctx, tenant, dto.RunRef, text); err != nil {
			t.Fatalf("send %q: %v", text, err)
		}
		if got := proc.sentCount(); got != want {
			t.Fatalf("after %q, child received %d frames (%q), want %d", text, got, sentContents(t, proc), want)
		}
	}

	send("first", 1)
	ageKeepingLease(t, m, tenant, clk, dto.RunRef, 29*time.Minute)
	send("inside the window", 2)
	ageKeepingLease(t, m, tenant, clk, dto.RunRef, 31*time.Minute)
	send("after the window", 4)
	got := sentContents(t, proc)
	want := []string{"first", "inside the window", "/compact", "after the window"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("the child received %q, want %q", got, want)
		}
	}
}

// The console sends a Claude Code turn as its own user frame (the {line} body of
// POST /runs/{ref}/input), not as {text}: a session launched after the window was saved
// compacts before such a turn too. A tool result and the person's own /compact are not a
// turn the window acts on.
func TestProfileIdleCompaction_CompactsBeforeAConsoleTurn(t *testing.T) {
	t.Parallel()
	fr := &fakeRunner{initSID: "sess-idle-line"}
	m, _, tenant, clk := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	ctx := context.Background()
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	minutes := 1
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{IdleCompactMinutes: &minutes}); err != nil {
		t.Fatalf("declare idle compaction: %v", err)
	}
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		ProviderProfileRef: ref,
		Transport:          TransportStreamJSON, PermissionMode: "default", Isolation: IsolationNative,
		WorkspaceRef: registerTestWorkspace(t, m, tenant, t.TempDir()), Actor: "user:u1", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	waitForInitCaptured(t, m, tenant, dto.RunRef)
	proc := fr.lastProc()
	line := func(content string) []byte {
		b, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}})
		return b
	}
	send := func(raw []byte, want int) {
		t.Helper()
		if err := m.sendInput(ctx, tenant, dto.RunRef, raw); err != nil {
			t.Fatalf("send %s: %v", raw, err)
		}
		if got := proc.sentCount(); got != want {
			t.Fatalf("after %s, child received %d frames (%q), want %d", raw, got, sentContents(t, proc), want)
		}
	}

	send(line("RUN: echo idle-test-1"), 1)
	ageKeepingLease(t, m, tenant, clk, dto.RunRef, 81*time.Second)
	send(line("RUN: echo idle-test-2"), 3)
	ageKeepingLease(t, m, tenant, clk, dto.RunRef, 2*time.Minute)
	send(line("/compact"), 4)
	got := sentContents(t, proc)
	want := []string{"RUN: echo idle-test-1", "/compact", "RUN: echo idle-test-2", "/compact"}
	if len(got) != len(want) {
		t.Fatalf("the child received %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("the child received %q, want %q", got, want)
		}
	}
	// A tool's result after the window is the tool's own turn going on: nothing before it.
	ageKeepingLease(t, m, tenant, clk, dto.RunRef, 2*time.Minute)
	result, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user",
		"content": []map[string]any{{"type": "tool_result", "tool_use_id": "toolu_1", "content": "ok"}}}})
	if err := m.sendInput(ctx, tenant, dto.RunRef, result); err != nil {
		t.Fatalf("send a tool result: %v", err)
	}
	if n := proc.sentCount(); n != 5 {
		t.Fatalf("the child received %d lines after a tool result, want 5: nothing compacts before it", n)
	}
}

// Without a declaration nothing is ever compacted, however long the session waited.
func TestProfileIdleCompaction_NoneDeclaredNeverCompacts(t *testing.T) {
	t.Parallel()
	fr := &fakeRunner{initSID: "sess-idle-none"}
	m, _, tenant, clk := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	ctx := context.Background()
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, PermissionMode: "default", Isolation: IsolationNative,
		WorkspaceRef: registerTestWorkspace(t, m, tenant, t.TempDir()), Actor: "user:u1", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	waitForInitCaptured(t, m, tenant, dto.RunRef)
	proc := fr.lastProc()
	for i, text := range []string{"first", "much later"} {
		if err := m.sendTextInput(ctx, tenant, dto.RunRef, text); err != nil {
			t.Fatal(err)
		}
		if got := proc.sentCount(); got != i+1 {
			t.Fatalf("after %q, child received %d frames (%q), want %d", text, got, sentContents(t, proc), i+1)
		}
		ageKeepingLease(t, m, tenant, clk, dto.RunRef, 24*time.Hour)
	}
}

// The window is declared in whole minutes from 1 to 1440, only on a Claude profile, is
// read back, and 0 withdraws it.
func TestProfileIdleCompaction_Declaration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, _, _ := registriesHarness(t)
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	for _, bad := range []int{-1, 1441} {
		if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{IdleCompactMinutes: &bad}); statusOf(err) != http.StatusBadRequest {
			t.Errorf("idle compaction %d: %v, want 400", bad, err)
		}
	}
	minutes := 45
	prof, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{IdleCompactMinutes: &minutes})
	if err != nil || prof.IdleCompactMinutes != 45 || m.toProfileDTO(prof).IdleCompactMinutes != 45 {
		t.Fatalf("declare: %+v %v", prof.IdleCompactMinutes, err)
	}
	if got, _ := m.GetProfile(ctx, tenant, ref); got.IdleCompactMinutes != 45 {
		t.Fatalf("read back %d", got.IdleCompactMinutes)
	}
	none := 0
	if prof, err = m.PatchProfile(ctx, tenant, ref, ProfilePatch{IdleCompactMinutes: &none}); err != nil || prof.IdleCompactMinutes != 0 {
		t.Fatalf("withdraw: %d %v", prof.IdleCompactMinutes, err)
	}
	m.UseExecutionEnvironmentRef(testEnvRef)
	codex := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "codex",
	})
	if _, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{IdleCompactMinutes: &minutes}); statusOf(err) != http.StatusUnprocessableEntity {
		t.Fatalf("a Codex profile's idle compaction: %v, want 422", err)
	}
}

// The configuration directory is shown only to a profile's owner when a person owns it,
// and only to superadmins when nobody owns it.
func TestProviderAccountConfigDirOnlyForOwnerAndSuperadmin(t *testing.T) {
	t.Parallel()
	owner := model.NewID()
	account := ProviderAccount{ProviderProfile: ProviderProfile{Ref: "ppf_x", Driver: "claude", ConfigHome: "/data/accounts/x/.claude", OwnerRef: owner.String()}}
	shared := ProviderAccount{ProviderProfile: ProviderProfile{Ref: "ppf_y", Driver: "claude", ConfigHome: "/data/accounts/y/.claude"}}
	person := func(id model.ID, superadmin bool) api.ModuleContext {
		return api.ModuleContext{Principal: auth.Principal{Kind: auth.KindUser, UserID: id, Superadmin: superadmin}}
	}
	for _, tc := range []struct {
		name    string
		mc      api.ModuleContext
		account ProviderAccount
		want    string
	}{
		{"owner", person(owner, false), account, "/data/accounts/x/.claude"},
		{"superadmin on another person's account", person(model.NewID(), true), account, ""},
		{"another person", person(model.NewID(), false), account, ""},
		{"nobody's account, a member", person(model.NewID(), false), shared, ""},
		{"nobody's account, a superadmin", person(model.NewID(), true), shared, "/data/accounts/y/.claude"},
	} {
		if got := (&Module{}).accountDTOFor(t.Context(), tc.mc, tc.account).ConfigDir; got != tc.want {
			t.Errorf("%s: config_dir = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Every read of the configuration directory, through its route, follows one rule (P2, S6):
// when a person owns a profile, only its owner sees its homes (even as an editor) and
// everyone else — profile administrator or superadmin included — gets 404 on /configuration
// and no config_dir on account reads. A profile nobody owns shows its homes to superadmins
// only and requires profile administration on /configuration.
func TestConfigDirReadsOnlyForOwnerAndSuperadmin(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "acme")
	hdr := tenantHdr(tenant)
	ana := h.userToken(root, tenant, "ana@acme.test", auth.RoleAdmin)
	elena := h.userToken(root, tenant, "elena@acme.test", auth.RoleEditor)
	luis := h.userToken(root, tenant, "luis@acme.test", auth.RoleAdmin)
	uid := func(tok string) string {
		who := h.do("GET", "/v1/auth/whoami", tok, hdr)
		id, _ := who.body["user_id"].(string)
		if id == "" {
			t.Fatalf("whoami = %d %s", who.code, who.raw)
		}
		return id
	}
	anaID, elenaID := uid(ana), uid(elena)
	configA, userA, configB, userB := twoHomes(t)
	configC, userC, _, _ := twoHomes(t)
	profile := func(config, user, name string) string {
		r := h.doJSON("POST", "/v1/m/sessions/provider-profiles", root,
			map[string]any{"driver": "claude", "config_home": config, "user_home": user, "display_name": name}, hdr)
		if r.code != http.StatusCreated {
			t.Fatalf("profile %s = %d %s", name, r.code, r.raw)
		}
		ref := r.body["profile_ref"].(string)
		if r := h.doJSON("POST", "/v1/m/sessions/provider-accounts/"+ref+"/adopt", root, map[string]any{"name": name}, hdr); r.code != http.StatusOK {
			t.Fatalf("adopt %s = %d %s", name, r.code, r.raw)
		}
		return ref
	}
	owned, shared, elenaOwned := profile(configA, userA, "ana-own"), profile(configB, userB, "org-shared"), profile(configC, userC, "elena-own")
	setProfileOwner(t, m, tenant, owned, anaID)
	setProfileOwner(t, m, tenant, elenaOwned, elenaID)
	homes := map[string][2]string{owned: {configA, userA}, shared: {configB, userB}, elenaOwned: {configC, userC}}

	for _, tc := range []struct {
		who, token, ref string
		sees            bool
	}{
		{"admin owner, own login", ana, owned, true},
		{"editor owner, own login", elena, elenaOwned, true},
		{"superadmin, nobody's login", root, shared, true},
		{"profile admin, nobody's login", luis, shared, false},
		{"owner of another login, nobody's login", ana, shared, false},
	} {
		r := h.do("GET", "/v1/m/sessions/provider-profiles/"+tc.ref+"/configuration", tc.token, hdr)
		if r.code != http.StatusOK {
			t.Errorf("%s: configuration = %d %s, want 200", tc.who, r.code, r.raw)
			continue
		}
		config, hasConfig := r.body["config_home"]
		user, hasUser := r.body["user_home"]
		if tc.sees && (config != homes[tc.ref][0] || user != homes[tc.ref][1]) {
			t.Errorf("%s: homes = %v %v, want %q %q", tc.who, config, user, homes[tc.ref][0], homes[tc.ref][1])
		}
		if !tc.sees && (hasConfig || hasUser) {
			t.Errorf("%s: the configuration read showed the homes: %s", tc.who, r.raw)
		}
		get := h.do("GET", "/v1/m/sessions/provider-accounts/"+tc.ref, tc.token, hdr)
		if get.code != http.StatusOK {
			t.Errorf("%s: account = %d %s, want 200", tc.who, get.code, get.raw)
			continue
		}
		if dir, _ := get.body["config_dir"].(string); (dir == homes[tc.ref][0]) != tc.sees || (!tc.sees && dir != "") {
			t.Errorf("%s: account config_dir = %q, sees %v", tc.who, dir, tc.sees)
		}
	}
	// An editor without profile administration still gets 403 on an ownerless profile's configuration.
	if r := h.do("GET", "/v1/m/sessions/provider-profiles/"+shared+"/configuration", elena, hdr); r.code != http.StatusForbidden {
		t.Errorf("editor, nobody's login: configuration = %d %s, want 403", r.code, r.raw)
	}
	// Another person's own login returns 404 on /configuration for both a profile admin and a superadmin.
	for who, token := range map[string]string{"profile admin": luis, "superadmin": root} {
		if r := h.do("GET", "/v1/m/sessions/provider-profiles/"+owned+"/configuration", token, hdr); r.code != http.StatusNotFound {
			t.Errorf("%s, another person's login: configuration = %d %s, want 404", who, r.code, r.raw)
		}
		if get := h.do("GET", "/v1/m/sessions/provider-accounts/"+owned, token, hdr); get.code == http.StatusOK {
			if dir, _ := get.body["config_dir"].(string); dir != "" {
				t.Errorf("%s: account get on another person's login leaked config_dir %q", who, dir)
			}
		}
	}
	for who, token := range map[string]string{"profile admin": luis, "superadmin": root} {
		list := h.do("GET", "/v1/m/sessions/provider-accounts", token, hdr)
		items, _ := list.body["items"].([]any)
		if list.code != http.StatusOK || len(items) == 0 {
			t.Fatalf("%s: account list = %d %s", who, list.code, list.raw)
		}
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			ref, _ := item["account_ref"].(string)
			dir, _ := item["config_dir"].(string)
			if who == "superadmin" {
				want := ""
				if ref == shared {
					want = homes[shared][0]
				}
				if dir != want {
					t.Errorf("superadmin: listed %s config_dir = %q, want %q", ref, dir, want)
				}
			}
			if who == "profile admin" && dir != "" {
				t.Errorf("profile admin: listed %s with config_dir %q", ref, dir)
			}
		}
	}
}
