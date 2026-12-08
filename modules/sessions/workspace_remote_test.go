// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const folderRemoteToken = "glpat-FOLDER-REMOTE-CANARY-7171"

// remoteHookCalls records what the composition root's FolderRemoteHook was told.
type remoteHookCalls struct {
	mu    sync.Mutex
	calls []string
	fail  error
}

func (r *remoteHookCalls) hook(_ context.Context, _ model.TenantID, folder model.ID, remote *FolderRemote, actor auth.Principal) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if remote == nil {
		r.calls = append(r.calls, "removed "+folder.String()+" by "+actor.Actor())
	} else {
		r.calls = append(r.calls, fmt.Sprintf("set %s %s %s %s/%s base %s by %s", folder, remote.Kind, remote.Host, remote.Owner, remote.Name, remote.Base, actor.Actor()))
	}
	return r.fail
}

func (r *remoteHookCalls) last() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		return ""
	}
	return r.calls[len(r.calls)-1]
}

// TestOnlyAFoldersRegistrarSetsItsRemote: the registrar
// sets a folder's remote and its credential (the administrator of folders for a shared
// folder, the person for their own folder); another person is refused; an administrator
// reads and removes any folder's remote and never sets a personal folder's; the
// credential is sealed in the vault and never answered.
func TestOnlyAFoldersRegistrarSetsItsRemote(t *testing.T) {
	vault := newFakeVault()
	m := New(WithProviderSecretVault(vault))
	if err := m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	hooks := &remoteHookCalls{}
	m.FolderRemoteHook = hooks.hook
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "remote")
	dev := h.userToken(admin, tenant, "ivan@brezo.test", auth.RoleEditor)
	reader := h.viewerToken(admin, tenant, "lucia@brezo.test")

	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": t.TempDir(), "name": "app"}, tenantHdr(tenant))
	shared, _ := created.body["workspace_ref"].(string)
	if created.code != http.StatusCreated {
		t.Fatalf("registering = %d %s", created.code, created.raw)
	}
	remote := func(ref string) string { return "/v1/m/sessions/workspaces/" + ref + "/remote" }
	body := map[string]any{"remote": "https://git.brezo.test/team/app.git", "kind": "gitea", "base": "main", "credential": folderRemoteToken}

	// Another person of the server cannot set the shared folder's remote.
	for who, token := range map[string]string{"a developer": dev, "a reader": reader} {
		if r := h.doJSON(http.MethodPut, remote(shared), token, body, tenantHdr(tenant)); r.code != http.StatusForbidden && r.code != http.StatusNotFound {
			t.Fatalf("%s setting a shared folder's remote = %d %s, want 403 or 404", who, r.code, r.raw)
		}
	}
	if vault.count() != 0 || hooks.last() != "" {
		t.Fatal("a refused remote sealed a credential or reached the publication path")
	}
	// The administrator of folders sets it.
	set := h.doJSON(http.MethodPut, remote(shared), admin, body, tenantHdr(tenant))
	if set.code != http.StatusOK || set.body["remote"] != "https://git.brezo.test/team/app.git" || set.body["kind"] != "gitea" ||
		set.body["pull_requests"] != true || set.body["can_set"] != true {
		t.Fatalf("the administrator setting the remote = %d %s", set.code, set.raw)
	}
	if !strings.HasPrefix(hooks.last(), "set ") || !strings.Contains(hooks.last(), "gitea git.brezo.test team/app base main") {
		t.Fatalf("the publication path was told %q", hooks.last())
	}
	if vault.count() != 1 {
		t.Fatalf("sealed credentials = %d, want 1", vault.count())
	}
	// Everyone who reads the folder reads its remote, never the credential.
	for who, token := range map[string]string{"the administrator": admin, "a developer": dev, "a reader": reader} {
		r := h.do(http.MethodGet, remote(shared), token, tenantHdr(tenant))
		if r.code != http.StatusOK || r.body["remote"] != "https://git.brezo.test/team/app.git" || strings.Contains(r.raw, folderRemoteToken) {
			t.Fatalf("%s reading the remote = %d %s", who, r.code, r.raw)
		}
		if who != "the administrator" && r.body["can_set"] != false {
			t.Fatalf("%s is told they may set the remote: %s", who, r.raw)
		}
		folder := h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+shared, token, tenantHdr(tenant))
		if strings.Contains(folder.raw, folderRemoteToken) {
			t.Fatalf("the folder answer carries the credential for %s", who)
		}
	}
	if strings.Contains(set.raw, folderRemoteToken) {
		t.Fatal("setting the remote answered its credential")
	}
	// Set again: the new credential is sealed and the old one destroyed.
	body["credential"] = folderRemoteToken + "-ROTATED"
	if r := h.doJSON(http.MethodPut, remote(shared), admin, body, tenantHdr(tenant)); r.code != http.StatusOK || vault.count() != 1 {
		t.Fatalf("setting the remote again = %d %s, sealed %d, want one", r.code, r.raw, vault.count())
	}

	// A person's own «My files»: while they work in the organization, only they read,
	// set, or remove its remote; an administrator gets 404. Once they leave, an
	// administrator can read and remove the leaver's remote.
	var personal string
	list := h.do(http.MethodGet, "/v1/m/sessions/workspaces?pagination=cursor", dev, tenantHdr(tenant))
	for _, item := range list.body["items"].([]any) {
		if folder := item.(map[string]any); folder["name"] == "My files" && folder["workspace_ref"] != shared {
			personal = folder["workspace_ref"].(string)
		}
	}
	if personal == "" {
		t.Fatalf("no personal folder: %s", list.raw)
	}
	mine := map[string]any{"remote": "https://github.com/ivan/notes", "kind": "github", "credential": "github_pat_IVAN_CANARY"}
	if r := h.doJSON(http.MethodPut, remote(personal), admin, mine, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("the administrator setting an active person's «My files» remote = %d %s, want 404", r.code, r.raw)
	}
	if r := h.doJSON(http.MethodPut, remote(personal), dev, mine, tenantHdr(tenant)); r.code != http.StatusOK || r.body["base"] != "main" || r.body["can_set"] != true {
		t.Fatalf("the person setting their own folder's remote = %d %s", r.code, r.raw)
	}
	if r := h.do(http.MethodGet, remote(personal), admin, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("the administrator reading an active person's «My files» remote = %d %s, want 404", r.code, r.raw)
	}
	if r := h.do(http.MethodDelete, remote(personal), admin, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("the administrator removing an active person's «My files» remote = %d %s, want 404", r.code, r.raw)
	}
	if vault.count() != 2 {
		t.Fatalf("refused admin remote removal left %d sealed credentials, want 2", vault.count())
	}
	// The owner reads and removes their own remote.
	if r := h.do(http.MethodGet, remote(personal), dev, tenantHdr(tenant)); r.code != http.StatusOK || r.body["remote"] != "https://github.com/ivan/notes.git" || r.body["can_set"] != true {
		t.Fatalf("the person reading their own folder's remote = %d %s", r.code, r.raw)
	}
	if r := h.do(http.MethodDelete, remote(personal), dev, tenantHdr(tenant)); r.code != http.StatusOK || r.body["remote"] != nil {
		t.Fatalf("the person removing their own folder's remote = %d %s", r.code, r.raw)
	}
	if !strings.HasPrefix(hooks.last(), "removed ") || vault.count() != 1 {
		t.Fatalf("removal told %q and left %d sealed credentials, want the shared folder's only", hooks.last(), vault.count())
	}
	// Once the person leaves the organization, an administrator can read and remove their remote.
	if r := h.doJSON(http.MethodPut, remote(personal), dev, mine, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("the person re-setting their remote = %d %s", r.code, r.raw)
	}
	devWho := h.do(http.MethodGet, "/v1/auth/whoami", dev, tenantHdr(tenant))
	devID, _ := devWho.body["user_id"].(string)
	if devID == "" {
		t.Fatalf("dev whoami = %d %s", devWho.code, devWho.raw)
	}
	if r := h.do(http.MethodDelete, "/v1/members/"+devID, admin, tenantHdr(tenant)); r.code != http.StatusOK && r.code != http.StatusNoContent {
		t.Fatalf("remove dev from org = %d %s", r.code, r.raw)
	}
	if r := h.do(http.MethodGet, remote(personal), admin, tenantHdr(tenant)); r.code != http.StatusOK || r.body["remote"] != "https://github.com/ivan/notes.git" || r.body["can_set"] != false {
		t.Fatalf("the administrator reading a leaver's «My files» remote = %d %s", r.code, r.raw)
	}
	if r := h.do(http.MethodDelete, remote(personal), admin, tenantHdr(tenant)); r.code != http.StatusOK || r.body["remote"] != nil {
		t.Fatalf("the administrator removing a leaver's «My files» remote = %d %s", r.code, r.raw)
	}
	if vault.count() != 1 {
		t.Fatalf("leaver remote removal left %d sealed credentials, want the shared folder's only", vault.count())
	}
	if r := h.do(http.MethodDelete, remote(shared), dev, tenantHdr(tenant)); r.code != http.StatusForbidden && r.code != http.StatusNotFound && r.code != http.StatusUnauthorized {
		t.Fatalf("a developer removing the shared folder's remote = %d %s", r.code, r.raw)
	}
	// An onboarded human user (whose login carries a tenant custody SessionScope) can still
	// set, read, and remove the remote on their own «My files», while an agent identity cannot.
	ob := h.doJSON(http.MethodPost, "/v1/onboard", admin, map[string]any{
		"email": "onboarded-remote@brezo.test", "display_name": "Onboarded Dev",
		"role": auth.RoleEditor, "mode": "password", "password": "TempOnboardPass123!",
	}, tenantHdr(tenant))
	if ob.code != http.StatusOK && ob.code != http.StatusCreated {
		t.Fatalf("onboard dev = %d %s", ob.code, ob.raw)
	}
	fl := h.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": "onboarded-remote@brezo.test", "password": "TempOnboardPass123!"}, nil)
	if fl.code != http.StatusOK {
		t.Fatalf("first login onboarded dev = %d %s", fl.code, fl.raw)
	}
	if chg := h.doJSON(http.MethodPost, "/v1/account/password", fl.body["token"].(string), map[string]any{
		"current_password": "TempOnboardPass123!", "new_password": "OwnOnboardPass456!",
	}, nil); chg.code != http.StatusOK && chg.code != http.StatusNoContent {
		t.Fatalf("password change onboarded dev = %d %s", chg.code, chg.raw)
	}
	obLogin := h.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": "onboarded-remote@brezo.test", "password": "OwnOnboardPass456!"}, nil)
	if obLogin.code != http.StatusOK {
		t.Fatalf("relogin onboarded dev = %d %s", obLogin.code, obLogin.raw)
	}
	obTok := obLogin.body["token"].(string)
	var obPersonal string
	for _, item := range h.do(http.MethodGet, "/v1/m/sessions/workspaces?pagination=cursor", obTok, tenantHdr(tenant)).body["items"].([]any) {
		if folder := item.(map[string]any); folder["name"] == "My files" {
			obPersonal = folder["workspace_ref"].(string)
		}
	}
	if obPersonal == "" {
		t.Fatal("onboarded developer has no personal folder")
	}
	if r := h.doJSON(http.MethodPut, remote(obPersonal), obTok, mine, tenantHdr(tenant)); r.code != http.StatusOK || r.body["can_set"] != true {
		t.Fatalf("onboarded developer setting own remote = %d %s, want 200", r.code, r.raw)
	}
	if r := h.do(http.MethodDelete, remote(obPersonal), obTok, tenantHdr(tenant)); r.code != http.StatusOK || r.body["remote"] != nil {
		t.Fatalf("onboarded developer removing own remote = %d %s, want 200", r.code, r.raw)
	}
	agentTok := k2AgentToken(t, h, tenant, "remote-agent", "", auth.RoleOwner)
	if r := h.doJSON(http.MethodPut, remote(shared), agentTok, body, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("agent setting shared remote = %d %s, want 403", r.code, r.raw)
	}
}

// What a remote is set with is checked before anything is sealed: an https repository
// address on a named server, a known kind, a branch, one token.
func TestAFolderRemoteIsCheckedBeforeItIsSealed(t *testing.T) {
	vault := newFakeVault()
	m := New(WithProviderSecretVault(vault))
	hooks := &remoteHookCalls{}
	m.FolderRemoteHook = hooks.hook
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "remote-check")
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": t.TempDir()}, tenantHdr(tenant))
	path := "/v1/m/sessions/workspaces/" + created.body["workspace_ref"].(string) + "/remote"
	for _, tc := range []struct {
		what string
		body map[string]any
	}{
		{"plain http", map[string]any{"remote": "http://git.brezo.test/team/app", "kind": "gitea", "credential": "t"}},
		{"an address for a host", map[string]any{"remote": "https://10.0.0.5/team/app", "kind": "gitea", "credential": "t"}},
		{"a user in the URL", map[string]any{"remote": "https://ivan:pw@git.brezo.test/team/app", "kind": "gitea", "credential": "t"}},
		{"another port", map[string]any{"remote": "https://git.brezo.test:3000/team/app", "kind": "gitea", "credential": "t"}},
		{"no repository", map[string]any{"remote": "https://git.brezo.test/team", "kind": "gitea", "credential": "t"}},
		{"ssh", map[string]any{"remote": "ssh://git@git.brezo.test/team/app", "kind": "git", "credential": "t"}},
		{"an unknown kind", map[string]any{"remote": "https://git.brezo.test/team/app", "kind": "bitbucket", "credential": "t"}},
		{"a bad base", map[string]any{"remote": "https://git.brezo.test/team/app", "kind": "gitea", "base": "../main", "credential": "t"}},
		{"no credential", map[string]any{"remote": "https://git.brezo.test/team/app", "kind": "gitea"}},
		{"two words of credential", map[string]any{"remote": "https://git.brezo.test/team/app", "kind": "gitea", "credential": "a b"}},
		{"a plain Git token with no user", map[string]any{"remote": "https://git.brezo.test/team/app", "kind": "git", "credential": "token"}},
		{"this machine", map[string]any{"remote": "https://localhost/team/app", "kind": "git", "credential": "bot:t"}},
		{"a name of this machine", map[string]any{"remote": "https://git.localhost/team/app", "kind": "git", "credential": "bot:t"}},
	} {
		if r := h.doJSON(http.MethodPut, path, admin, tc.body, tenantHdr(tenant)); r.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", tc.what, r.code, r.raw)
		}
	}
	if vault.count() != 0 || hooks.last() != "" {
		t.Fatal("a refused remote sealed a credential or reached the publication path")
	}
	// When the publication path cannot follow, nothing is kept.
	hooks.fail = errors.New("no target store")
	if r := h.doJSON(http.MethodPut, path, admin, map[string]any{"remote": "https://git.brezo.test/team/app", "kind": "forgejo", "credential": folderRemoteToken}, tenantHdr(tenant)); r.code != http.StatusServiceUnavailable {
		t.Fatalf("a remote the publication path refused = %d %s, want 503", r.code, r.raw)
	}
	if r := h.do(http.MethodGet, path, admin, tenantHdr(tenant)); r.body["remote"] != nil || vault.count() != 0 {
		t.Fatalf("an undone remote was kept: %s, %d sealed", r.raw, vault.count())
	}

	// A folder that has a remote, set again while the publication path cannot follow,
	// keeps its old remote and its old token; the new token is destroyed.
	hooks.fail = nil
	if r := h.doJSON(http.MethodPut, path, admin, map[string]any{"remote": "https://git.brezo.test/team/app", "kind": "forgejo", "credential": "OLD-" + folderRemoteToken}, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("setting the remote = %d %s", r.code, r.raw)
	}
	hooks.fail = errors.New("no target store")
	if r := h.doJSON(http.MethodPut, path, admin, map[string]any{"remote": "https://code.brezo.test/team/other", "kind": "gitea", "credential": "NEW-" + folderRemoteToken}, tenantHdr(tenant)); r.code != http.StatusServiceUnavailable {
		t.Fatalf("a re-set the publication path refused = %d %s, want 503", r.code, r.raw)
	}
	if r := h.do(http.MethodGet, path, admin, tenantHdr(tenant)); r.body["remote"] != "https://git.brezo.test/team/app.git" || r.body["kind"] != "forgejo" {
		t.Fatalf("after a refused re-set the folder answers %s, want its old remote", r.raw)
	}
	vault.mu.Lock()
	values := make([]string, 0, len(vault.values))
	for _, v := range vault.values {
		values = append(values, v)
	}
	vault.mu.Unlock()
	if len(values) != 1 || values[0] != "OLD-"+folderRemoteToken {
		t.Fatalf("sealed after a refused re-set = %d values, want only the old token", len(values))
	}
	// And the old remote still opens with its old token.
	rec, err := m.loadWorkspaceRec(context.Background(), tenant, created.body["workspace_ref"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if cred, err := m.OpenFolderRemoteCredential(context.Background(), tenant, model.ID(rec.String(model.ColID))); err != nil || string(cred) != "OLD-"+folderRemoteToken {
		t.Fatalf("the old remote's credential after a refused re-set = %v", err)
	}
}

// TestTheFolderRemotesCredentialNeverEntersASession: a session started in a folder with
// a remote receives nothing of the remote's credential, in its environment, arguments,
// files or network policy: the same rule as a provider key.
func TestTheFolderRemotesCredentialNeverEntersASession(t *testing.T) {
	m, tenant, runner, _, vault, _, prof := boundHarness(t)
	ctx := context.Background()
	ws, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{RootPath: t.TempDir(), MountMode: mountRW, Actor: "user:d19", ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	locator, err := vault.Seal(ctx, auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}, tenant, folderRemoteVaultName(ws.WorkspaceRef)+"/1", []byte(folderRemoteToken))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := lockWorkspaceRec(ctx, repo, ws.WorkspaceRef)
		if err != nil {
			return err
		}
		rec[colWsRemote], rec[colWsRemoteKind], rec[colWsRemoteBase], rec[colWsRemoteSecret] = "https://git.brezo.test/team/app.git", "gitea", "main", locator
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.createRun(ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, WorkspaceRef: ws.WorkspaceRef,
		Actor: "user:d19", ActorKind: model.ActorUser, ProviderProfileRef: prof.Ref,
	}); err != nil {
		t.Fatalf("starting a session in a folder with a remote: %v", err)
	}
	spec := runner.lastSpec()
	if dump := fmt.Sprintf("%+v", spec); strings.Contains(dump, folderRemoteToken) {
		t.Fatal("the folder remote's credential entered the session's launch")
	}
	if spec.NetworkPolicy != nil {
		if policy := fmt.Sprintf("%+v", *spec.NetworkPolicy); strings.Contains(policy, "git.brezo.test") || strings.Contains(policy, folderRemoteToken) {
			t.Fatalf("the folder's remote became part of the session's network policy: %s", policy)
		}
	}
	got, err := m.FolderRemoteOf(ctx, tenant, ws.ResourceID)
	if err != nil || got.Owner != "team" || got.Name != "app" || got.Host != "git.brezo.test" || got.Kind != "gitea" {
		t.Fatalf("FolderRemoteOf = %+v, %v", got, err)
	}
	cred, err := m.OpenFolderRemoteCredential(ctx, tenant, ws.ResourceID)
	if err != nil || string(cred) != folderRemoteToken {
		t.Fatalf("the publication's credential = %v", err)
	}
}
