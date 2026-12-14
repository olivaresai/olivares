// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

// A session launched in a registered folder reads it, and writes it unless the
// folder is mounted read-only: the launch asks the same trustee rights the file
// routes ask for those actions, so a folder a person cannot write is not one a
// session of theirs can write. A folder they may not read is not theirs to see: the
// launch is answered as one in a folder never registered.
func TestWorkspaceLaunchFolderRights(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	WithRunner(&fakeRunner{initSID: "folder-launch"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "folder-launch")
	token := f.member(t, admin, tenant, "launcher@test.io", "")
	principal, err := f.authr.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	profile := ensureRuntimeTestProfileRef(t, f.m, tenant)
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "claude", token).withProfiles(profile)
	forbid := func(action string, id string) string {
		return fmt.Sprintf(`forbid(principal in User::"%s", action == Action::"%s", resource in Resource::"%s");`, principal.UserID, action, id)
	}
	for _, tc := range []struct {
		name, mount, action string
		want                int
	}{
		{"rw with every right", mountRW, "", http.StatusCreated},
		{"rw without canonical Write", mountRW, "resource:write", http.StatusForbidden},
		{"rw without module Write", mountRW, "sessions:workspace:write", http.StatusForbidden},
		{"rw without canonical Read", mountRW, "resource:read", http.StatusBadRequest},
		{"no_delete without canonical Write", mountNoDelete, "resource:write", http.StatusForbidden},
		{"ro needs no Write", mountRO, "resource:write", http.StatusCreated},
		{"ro without canonical Read", mountRO, "resource:read", http.StatusBadRequest},
		{"ro without module Read", mountRO, "sessions:workspace:read", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := mkWorkspace(t, f.m, tenant, CreateWorkspaceParams{RootPath: t.TempDir(), MountMode: tc.mount})
			rec, err := f.m.loadWorkspaceRec(t.Context(), tenant, ws.WorkspaceRef)
			if err != nil {
				t.Fatal(err)
			}
			policy := `permit(principal in Role::"nobody", action, resource);`
			if tc.action != "" {
				policy = forbid(tc.action, rec.String(model.ColID))
			}
			testsupport.SeedCedar(t, f.st, tenant, policy, f.gov)
			got := f.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{
				"provider_profile_ref": profile, "workspace_ref": ws.WorkspaceRef,
				"transport": "stream-json", "permission_mode": "default", "isolation": "native",
			}, tenantHdr(tenant))
			if got.code != tc.want {
				t.Errorf("launch = %d %s, want %d", got.code, got.raw, tc.want)
			}
		})
	}
}

// A launcher restored from a queue or the engine's resume is asked through the
// authorizer, as it is for its other launch questions: no authorizer is a no.
func TestWorkspaceRestoredLauncherFolderRights(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t)
	rw := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: t.TempDir()})
	ro := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: t.TempDir(), MountMode: mountRO})
	ask := func(ref string) error {
		return m.principalAsks(t.Context(), tenant, auth.Principal{}).workspaceRights(ref, false)
	}
	if err := ask(ro.WorkspaceRef); err == nil {
		t.Error("no authorizer wired: the restored launcher was admitted")
	}
	// A launch reads the folder's files, so it asks the content read beside the listing
	// read: with the listing read alone it is still refused.
	az := &questionedAuthorizer{allow: map[auth.Permission]bool{permWsRead: true}}
	WithWorkAuthorizer(az)(m)
	if err := ask(ro.WorkspaceRef); err == nil {
		t.Error("read-only folder with the listing read only: the restored launcher was admitted")
	}
	az.allow[permWsContent] = true
	if err := ask(ro.WorkspaceRef); err != nil {
		t.Errorf("read-only folder with Read: %v", err)
	}
	if err := ask(rw.WorkspaceRef); err == nil {
		t.Error("read-write folder without Write: the restored launcher was admitted")
	}
	az.allow[permWsWrite] = true
	if err := ask(rw.WorkspaceRef); err != nil {
		t.Errorf("read-write folder with Read and Write: %v", err)
	}
}

// A resume is a launch in the same folder: the rights taken away after the first
// launch stop the next one, and giving them back lets it through.
func TestWorkspaceResumeFolderRights(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	WithRunner(&fakeRunner{initSID: "folder-resume"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "folder-resume")
	token := f.member(t, admin, tenant, "resumer@test.io", "")
	principal, err := f.authr.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	ws := mkWorkspace(t, f.m, tenant, CreateWorkspaceParams{RootPath: t.TempDir()})
	rec, err := f.m.loadWorkspaceRec(t.Context(), tenant, ws.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	profile := ensureRuntimeTestProfileRef(t, f.m, tenant)
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "claude", token).withProfiles(profile)
	launched := f.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{
		"provider_profile_ref": profile, "workspace_ref": ws.WorkspaceRef,
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
	}, tenantHdr(tenant))
	if launched.code != http.StatusCreated {
		t.Fatalf("launch: %d %s", launched.code, launched.raw)
	}
	base := "/v1/m/sessions/runs/" + launched.body["run_ref"].(string)
	if got := f.doJSON("POST", base+"/stop", token, map[string]any{}, tenantHdr(tenant)); got.code != http.StatusOK {
		t.Fatalf("stop: %d %s", got.code, got.raw)
	}
	forbid := fmt.Sprintf(`forbid(principal in User::"%s", action == Action::"resource:write", resource in Resource::"%s");`, principal.UserID, rec.String(model.ColID))
	testsupport.SeedCedar(t, f.st, tenant, forbid, f.gov)
	if got := f.doJSON("POST", base+"/resume", token, map[string]any{}, tenantHdr(tenant)); got.code != http.StatusForbidden {
		t.Fatalf("resume without Write: %d %s, want 403", got.code, got.raw)
	}
	testsupport.SeedCedar(t, f.st, tenant, `permit(principal in Role::"nobody", action, resource);`, f.gov)
	if got := f.doJSON("POST", base+"/resume", token, map[string]any{}, tenantHdr(tenant)); got.code != http.StatusOK {
		t.Fatalf("resume with every right: %d %s, want 200", got.code, got.raw)
	}
}

// A person granted a folder to read starts a session in it Read only (folders are granted to
// read or to work): that session takes the folder's reading alone and the operating
// system confines it to reading. A session that would change the folder is refused with what to
// do instead, and a Read only session is not resumed into changing it.
func TestAFolderGrantedToReadStartsAReadOnlySessionAndNoOther(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	WithRunner(&fakeRunner{initSID: "folder-reader"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "folder-reader")
	token := f.member(t, admin, tenant, "reader@test.io", "")
	principal, err := f.authr.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	ws := mkWorkspace(t, f.m, tenant, CreateWorkspaceParams{RootPath: t.TempDir()})
	rec, err := f.m.loadWorkspaceRec(t.Context(), tenant, ws.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	// The person reads the folder and may not change it.
	forbid := fmt.Sprintf(`forbid(principal in User::"%s", action == Action::"resource:write", resource in Resource::"%s");`, principal.UserID, rec.String(model.ColID))
	testsupport.SeedCedar(t, f.st, tenant, forbid, f.gov)
	profile := ensureRuntimeTestProfileRef(t, f.m, tenant)
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "claude", token).withProfiles(profile)
	launch := func(mode string) resp {
		return f.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{
			"provider_profile_ref": profile, "workspace_ref": ws.WorkspaceRef,
			"transport": "stream-json", "permission_mode": mode, "isolation": "native",
		}, tenantHdr(tenant))
	}

	for _, mode := range []string{"default", "acceptEdits"} {
		got := launch(mode)
		if got.code != http.StatusForbidden || !strings.Contains(got.raw, "start the session as Read only") || !strings.Contains(got.raw, `"folder_read_only"`) {
			t.Errorf("launch %s in a folder granted to read = %d %s, want 403 folder_read_only naming Read only", mode, got.code, got.raw)
		}
	}
	readOnly := launch("plan")
	if readOnly.code != http.StatusCreated {
		t.Fatalf("launch Read only in a folder granted to read = %d %s, want 201", readOnly.code, readOnly.raw)
	}
	base := "/v1/m/sessions/runs/" + readOnly.body["run_ref"].(string)
	if got := f.doJSON("POST", base+"/stop", token, map[string]any{}, tenantHdr(tenant)); got.code != http.StatusOK {
		t.Fatalf("stop: %d %s", got.code, got.raw)
	}
	if got := f.doJSON("POST", base+"/resume", token, map[string]any{"permission_mode": "default"}, tenantHdr(tenant)); got.code != http.StatusForbidden || !strings.Contains(got.raw, "start the session as Read only") {
		t.Errorf("resume of the Read only session with more access = %d %s, want 403 naming Read only", got.code, got.raw)
	}
	if got := f.doJSON("POST", base+"/resume", token, map[string]any{}, tenantHdr(tenant)); got.code != http.StatusOK {
		t.Errorf("resume of the Read only session as it was = %d %s, want 200", got.code, got.raw)
	}
}
