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

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person who is no administrator adds a key that runs a tool installed here, on a server
// whose own login of that tool is not theirs (several people): New session lets them start on
// it at once. Before, the readiness answer left the tool out, so the form said only
// «OpenCode cannot start yet», the preview and the resolve said «sign in to your own account»,
// and the key ran only after an account of the tool happened to be made (the Sign in of
// Connect another tool, not completed), as measured on the published 1.0.0.
func TestAPersonsOwnKeyMakesTheToolReadyWithNoAccountOfIt(t *testing.T) {
	f := newLaunchPeople(t)
	rec := f.h.doJSON("POST", "/v1/m/sessions/providers", f.ivan, map[string]any{
		"kind": "openai", "display_name": "Ivan's key", "api_key": testProviderKey, "default_model": "ivan-model",
	}, f.hdr)
	if rec.code != http.StatusCreated {
		t.Fatalf("ivan adds his key = %d %s", rec.code, rec.raw)
	}
	key := rec.body["provider_ref"].(string)

	ready := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.ivan, f.hdr)
	if ready.code != http.StatusOK {
		t.Fatalf("readiness = %d %s", ready.code, ready.raw)
	}
	var opencode map[string]any
	for _, row := range ready.body["tools"].([]any) {
		if r := row.(map[string]any); r["driver"] == "opencode" {
			opencode = r
		}
	}
	if opencode == nil || opencode["ready"] != true || opencode["reason"] != ResolveAPIKey {
		t.Fatalf("OpenCode in Ivan's readiness = %v, want ready on his own key (%s)", opencode, ready.raw)
	}
	if p, _ := opencode["provider"].(map[string]any); p == nil || p["provider_ref"] != key {
		t.Fatalf("OpenCode runs on %v, want Ivan's key %s", opencode["provider"], key)
	}

	preview := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=opencode", f.ivan, f.hdr)
	if preview.code != http.StatusOK || preview.body["reason"] != ResolveAPIKey {
		t.Fatalf("preview = %d %s, want his key", preview.code, preview.raw)
	}
	resolved := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.ivan, map[string]any{"driver": "opencode"}, f.hdr)
	if resolved.code != http.StatusOK && resolved.code != http.StatusCreated {
		t.Fatalf("resolve = %d %s, want his key's profile", resolved.code, resolved.raw)
	}

	// Nobody else is told of it, nor runs on it: Luis has no key and is not given Ivan's.
	other := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.luis, f.hdr)
	for _, row := range other.body["tools"].([]any) {
		if r := row.(map[string]any); r["driver"] == "opencode" && r["ready"] == true {
			t.Fatalf("Luis's readiness = %v, want OpenCode not ready on Ivan's key", r)
		}
	}
	if got := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.luis, map[string]any{"driver": "opencode"}, f.hdr); got.code == http.StatusOK || got.code == http.StatusCreated {
		t.Fatalf("Luis resolves OpenCode = %d %s, want no profile on Ivan's key", got.code, got.raw)
	}
}

// A person's own key runs only a tool this node can start. For a tool that is not installed,
// the preview and the resolve answer 409 tool_not_installed and make no profile, as for the
// organization's own login; before, the key answered 200 and 201 for it. A sign-in status
// that cannot be read is said as such (503), never turned into a refusal of access (403).
func TestAPersonsOwnKeyDoesNotRunAToolThatIsNotInstalled(t *testing.T) {
	f := newLaunchPeople(t)
	rec := f.h.doJSON("POST", "/v1/m/sessions/providers", f.ivan, map[string]any{
		"kind": "openai", "display_name": "Ivan's key", "api_key": testProviderKey, "default_model": "ivan-model",
	}, f.hdr)
	if rec.code != http.StatusCreated {
		t.Fatalf("ivan adds his key = %d %s", rec.code, rec.raw)
	}
	f.m.ToolLogin = func(_ context.Context, _ model.TenantID, driver string) (bool, bool, error) {
		return driver != "opencode", false, nil
	}
	preview := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=opencode", f.ivan, f.hdr)
	if preview.code != http.StatusConflict || errCodeOf(preview) != resolveCodeToolNotInstalled {
		t.Fatalf("preview of an OpenCode nobody installed = %d %s, want 409 %s", preview.code, preview.raw, resolveCodeToolNotInstalled)
	}
	resolved := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.ivan, map[string]any{"driver": "opencode"}, f.hdr)
	if resolved.code != http.StatusConflict || errCodeOf(resolved) != resolveCodeToolNotInstalled {
		t.Fatalf("resolve of an OpenCode nobody installed = %d %s, want 409 %s", resolved.code, resolved.raw, resolveCodeToolNotInstalled)
	}
	if made, _, err := f.m.ListProfiles(context.Background(), f.tenant, ProfileActive, model.Query{Filters: []model.Filter{eq(colPPDriver, "opencode")}, Limit: 10}); err != nil || len(made) != 0 {
		t.Fatalf("profiles of an OpenCode nobody installed = %+v %v, want none", made, err)
	}
	ready := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.ivan, f.hdr)
	for _, row := range ready.body["tools"].([]any) {
		if r := row.(map[string]any); r["driver"] == "opencode" && (r["ready"] == true || r["code"] != resolveCodeToolNotInstalled) {
			t.Fatalf("OpenCode in Ivan's readiness = %v, want not installed", r)
		}
	}

	f.m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) {
		return false, false, errors.New("the status read failed")
	}
	if got := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=opencode", f.ivan, f.hdr); got.code != http.StatusServiceUnavailable {
		t.Fatalf("preview while the status cannot be read = %d %s, want 503", got.code, got.raw)
	}
}

// A person confined to a department reads tool readiness and previews without hitting
// workspace_confined on their own provider keys: sessions.provider_record declares owner
// lineage on owner_person, so the confined store serves only that person's own keys and
// refuses organization keys, another person's keys, and ownerless confined callers.
func TestConfinedPersonReadsToolReadinessAndOwnKeysOnly(t *testing.T) {
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	f.m.UseExecutionEnvironmentRef(testEnvRef)
	f.m.rt.ProviderVault = newFakeVault()
	f.m.rt.ProviderProbe = &fakeProbe{}
	f.m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, false, nil }
	f.m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, false, nil }

	ctx := t.Context()
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "confined-readiness")
	hdr := tenantHdr(tenant)

	var finance model.ID
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "finance", Slug: "finance", Status: model.StatusActive})
		if err != nil {
			return err
		}
		finance = ws.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	editor := f.memberAs(t, admin, tenant, "editor@confined.test", finance, auth.RoleEditor)
	peer := f.memberAs(t, admin, tenant, "peer@confined.test", finance, auth.RoleEditor)
	viewer := f.memberAs(t, admin, tenant, "viewer@confined.test", finance, auth.RoleViewer)
	deptAdmin := f.memberAs(t, admin, tenant, "deptadmin@confined.test", finance, auth.RoleAdmin)

	var editorID, peerID model.ID
	for token, dst := range map[string]*model.ID{editor: &editorID, peer: &peerID} {
		p, err := f.authr.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		if ws, ok := p.ConfinedWorkspaceIn(tenant); !ok || ws != finance {
			t.Fatalf("fixture did not confine user to finance: %s %v", ws, ok)
		}
		*dst = p.UserID
	}

	// Limit opencode to admin so confined department callers hit the ErrProfileNotAssigned
	// branch in visibleOrOwnKey and handlePreviewProfile, while codex and claude exercise
	// withOwnKeys and allowed-tool preview. Confined department callers run under Business.
	f.m.rt.ProvidersGranted = func() bool { return true }
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "opencode", admin)

	orgRec := f.doJSON("POST", "/v1/m/sessions/providers", admin, map[string]any{
		"kind": "anthropic", "display_name": "Org Anthropic", "api_key": testProviderKey, "organization": true,
	}, hdr)
	if orgRec.code != http.StatusCreated {
		t.Fatalf("admin adds organization key = %d %s", orgRec.code, orgRec.raw)
	}
	orgKey := orgRec.body["provider_ref"].(string)

	// A confined department admin cannot create an organization key (owner_person is unset).
	if denied := f.doJSON("POST", "/v1/m/sessions/providers", deptAdmin, map[string]any{
		"kind": "openai", "display_name": "Confined Org Key", "api_key": testProviderKey, "organization": true,
	}, hdr); denied.code != http.StatusForbidden {
		t.Fatalf("confined admin adding organization key = %d %s, want 403", denied.code, denied.raw)
	}

	editorModel := "editor-model"
	edRec := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindOpenAI, DisplayName: "Editor OpenAI", APIKey: testProviderKey,
		DefaultModel: &editorModel, ownerPerson: editorID.String(),
	})
	editorKey := edRec.Ref

	peerRec := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindOpenAI, DisplayName: "Peer OpenAI", APIKey: testProviderKey,
		ownerPerson: peerID.String(),
	})
	peerKey := peerRec.Ref

	toolRow := func(r resp, driver string) map[string]any {
		tools, _ := r.body["tools"].([]any)
		for _, item := range tools {
			if row, _ := item.(map[string]any); row["driver"] == driver {
				return row
			}
		}
		return nil
	}

	// Readiness answers 200 for every confined person, naming only their own key on tools
	// not withdrawn from them; a withdrawn tool (opencode) stays absent without returning 403.
	edReady := f.do("GET", "/v1/m/sessions/provider-profiles/readiness", editor, hdr)
	if edReady.code != http.StatusOK {
		t.Fatalf("confined editor readiness = %d %s, want 200", edReady.code, edReady.raw)
	}
	cx := toolRow(edReady, "codex")
	if cx == nil || cx["ready"] != true || cx["reason"] != ResolveAPIKey {
		t.Fatalf("confined editor codex readiness = %v (%s), want ready on own key", cx, edReady.raw)
	}
	if p, _ := cx["provider"].(map[string]any); p == nil || p["provider_ref"] != editorKey {
		t.Fatalf("confined editor codex provider = %v, want %s", cx["provider"], editorKey)
	}
	if oc := toolRow(edReady, "opencode"); oc != nil {
		t.Fatalf("confined editor withdrawn opencode readiness = %v, want absent", oc)
	}
	if strings.Contains(edReady.raw, peerKey) || strings.Contains(edReady.raw, orgKey) || strings.Contains(edReady.raw, "Peer OpenAI") || strings.Contains(edReady.raw, "Org Anthropic") {
		t.Fatalf("confined editor readiness leaked another key: %s", edReady.raw)
	}

	peerReady := f.do("GET", "/v1/m/sessions/provider-profiles/readiness", peer, hdr)
	if peerReady.code != http.StatusOK {
		t.Fatalf("confined peer readiness = %d %s, want 200", peerReady.code, peerReady.raw)
	}
	pcx := toolRow(peerReady, "codex")
	if pcx == nil || pcx["ready"] != true || pcx["reason"] != ResolveAPIKey {
		t.Fatalf("confined peer codex readiness = %v (%s), want ready on own key", pcx, peerReady.raw)
	}
	if p, _ := pcx["provider"].(map[string]any); p == nil || p["provider_ref"] != peerKey {
		t.Fatalf("confined peer codex provider = %v, want %s", pcx["provider"], peerKey)
	}
	if strings.Contains(peerReady.raw, editorKey) || strings.Contains(peerReady.raw, orgKey) || strings.Contains(peerReady.raw, "Editor OpenAI") || strings.Contains(peerReady.raw, "Org Anthropic") {
		t.Fatalf("confined peer readiness leaked another key: %s", peerReady.raw)
	}

	viewerReady := f.do("GET", "/v1/m/sessions/provider-profiles/readiness", viewer, hdr)
	if viewerReady.code != http.StatusOK {
		t.Fatalf("confined viewer readiness = %d %s, want 200", viewerReady.code, viewerReady.raw)
	}
	if strings.Contains(viewerReady.raw, editorKey) || strings.Contains(viewerReady.raw, peerKey) || strings.Contains(viewerReady.raw, orgKey) {
		t.Fatalf("confined viewer readiness leaked a key: %s", viewerReady.raw)
	}

	// Preview answers 200 on the caller's own key for an allowed tool and 403 not assigned
	// (never workspace_confined) when the tool is withdrawn from the caller.
	edPreview := f.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=codex", editor, hdr)
	if edPreview.code != http.StatusOK || edPreview.body["reason"] != ResolveAPIKey {
		t.Fatalf("confined editor codex preview = %d %s, want 200 on own key", edPreview.code, edPreview.raw)
	}
	if p, _ := edPreview.body["provider"].(map[string]any); p == nil || p["provider_ref"] != editorKey {
		t.Fatalf("confined editor codex preview provider = %v, want %s", edPreview.body["provider"], editorKey)
	}
	for who, tok := range map[string]string{"editor": editor, "viewer": viewer} {
		withdrawn := f.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=opencode", tok, hdr)
		if withdrawn.code != http.StatusForbidden || !strings.Contains(withdrawn.raw, "not assigned") || strings.Contains(withdrawn.raw, "workspace_confined") {
			t.Fatalf("confined %s withdrawn opencode preview = %d %s, want 403 not assigned", who, withdrawn.code, withdrawn.raw)
		}
	}

	// Confined provider listing and gets see only the caller's own keys; org and peer keys are refused.
	edList := f.do("GET", "/v1/m/sessions/providers", editor, hdr)
	if edList.code != http.StatusOK || !strings.Contains(edList.raw, editorKey) || strings.Contains(edList.raw, peerKey) || strings.Contains(edList.raw, orgKey) {
		t.Fatalf("confined editor providers list = %d %s, want only %s", edList.code, edList.raw, editorKey)
	}
	if own := f.do("GET", "/v1/m/sessions/providers/"+editorKey, editor, hdr); own.code != http.StatusOK || !strings.Contains(own.raw, editorKey) {
		t.Fatalf("confined editor GET own key = %d %s, want 200", own.code, own.raw)
	}
	for label, ref := range map[string]string{"peer": peerKey, "organization": orgKey} {
		if one := f.do("GET", "/v1/m/sessions/providers/"+ref, editor, hdr); one.code != http.StatusForbidden && one.code != http.StatusNotFound {
			t.Fatalf("confined editor GET %s key = %d %s, want 403 or 404", label, one.code, one.raw)
		}
	}

	// Store-level boundary: ownerless confinement still refuses provider_record, confined reads
	// see only the person's own keys, and direct writes naming nobody or another person are refused.
	if err := f.st.View(ctx, tenant, func(sc store.Scope) error {
		confined, err := store.ConfineWorkspace(ctx, sc, finance)
		if err != nil {
			return err
		}
		if _, err := confined.Ext(providerRecordKind); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
			t.Fatalf("ownerless confined Ext(provider_record) = %v, want ErrWorkspaceLineageRequired", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		confined, err := store.ConfineWorkspaceFor(ctx, sc, finance, editorID)
		if err != nil {
			return err
		}
		repo, err := confined.Ext(providerRecordKind)
		if err != nil {
			return err
		}
		visible, _, err := repo.List(ctx, model.Query{Limit: 10})
		if err != nil {
			return err
		}
		if len(visible) != 1 || visible[0].String(colPRRef) != editorKey {
			t.Fatalf("confined store List(provider_record) = %v, want only %s", visible, editorKey)
		}
		for label, owner := range map[string]any{"organization": nil, "peer": peerID.String()} {
			_, err := repo.Create(ctx, model.Record{
				colPRRef: newProviderRecordRef(), colPRKind: ProviderKindAnthropic, colPRDisplayName: "bad-" + label,
				colPRSecretRef: "sec", colPRState: ProviderRecordActive, colPRNameSlot: "slot-" + label,
				colPROwnerPerson: owner,
			})
			if !errors.Is(err, store.ErrWorkspaceConfinement) {
				t.Fatalf("confined store Create with %s owner = %v, want ErrWorkspaceConfinement", label, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
