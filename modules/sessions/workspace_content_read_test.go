// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

// Listing a folder and reading what its files hold are two permissions:
// sessions:workspace:read lists the folder (names, sizes,
// owner, state), sessions:workspace-content:read reads a file, the zip and the lines a
// search of the text answers. A person whose policy forbids the content read still lists
// the folder and searches it by name, and is refused the file, the zip and the text
// search with the answer any forbidden folder read gets (403). A person the policy does
// not forbid reads them as before: a permit written with sessions:workspace:read still
// covers the content read.
func TestAFolderListedWithoutItsContentReadsNoFile(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "folder-content")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hello agent output"), 0600); err != nil {
		t.Fatal(err)
	}
	ws := mkWorkspace(t, f.m, tenant, CreateWorkspaceParams{RootPath: root})
	rec, err := f.m.loadWorkspaceRec(t.Context(), tenant, ws.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	id := rec.String(model.ColID)
	person := func(email string) (string, auth.Principal) {
		t.Helper()
		created := f.doJSON("POST", "/v1/users", admin, map[string]any{"email": email, "password": "folder-content-pass1", "tenant": tenant.String(), "role": auth.RoleViewer}, nil)
		if created.code != http.StatusCreated {
			t.Fatalf("user %s: %d %s", email, created.code, created.raw)
		}
		login := f.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "folder-content-pass1"}, nil)
		if login.code != http.StatusOK {
			t.Fatalf("login %s: %d %s", email, login.code, login.raw)
		}
		token := login.body["token"].(string)
		principal, err := f.authr.Authenticate(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		return token, principal
	}
	listerToken, lister := person("folder-lister@test.io")
	readerToken, reader := person("folder-reader@test.io")
	listers := authtest.Group(t, f.st, tenant, "Folder listers", "", lister.UserID)
	readers := authtest.Group(t, f.st, tenant, "Folder readers", "", reader.UserID)

	policy := ""
	for _, group := range []model.ID{listers.Group.ID, readers.Group.ID} {
		policy += fmt.Sprintf(`permit(principal in Group::"%s", action in [Action::"sessions:workspace:read", Action::"resource:read"], resource in Resource::"%s");`, group, id)
	}
	policy += fmt.Sprintf(`forbid(principal in Group::"%s", action == Action::"sessions:workspace-content:read", resource in Resource::"%s");`, listers.Group.ID, id)
	testsupport.SeedCedar(t, f.st, tenant, policy, f.gov)

	base := "/v1/m/sessions/workspaces/" + ws.WorkspaceRef
	get := func(token, path string) resp {
		t.Helper()
		return f.do("GET", base+path, token, tenantHdr(tenant))
	}
	// The lister finds the folder and what is in it.
	for _, path := range []string{"", "/files", "/files/stat?path=hello.txt", "/files/search?q=hello&in=name"} {
		if got := get(listerToken, path); got.code != http.StatusOK {
			t.Errorf("the lister's GET %s = %d %s; want 200", path, got.code, got.raw)
		}
	}
	// The lister reads nothing a file holds.
	for _, path := range []string{"/files/raw?path=hello.txt", "/files/archive?path=hello.txt", "/files/search?q=agent&in=content"} {
		got := get(listerToken, path)
		if got.code != http.StatusForbidden {
			t.Errorf("the lister's GET %s = %d; want 403", path, got.code)
		}
		if strings.Contains(got.raw, "agent output") {
			t.Errorf("the lister's GET %s answered what the file holds: %s", path, got.raw)
		}
	}
	// The reader, whose policy names only the folder read, reads the file, the zip and the text.
	if got := get(readerToken, "/files/raw?path=hello.txt"); got.code != http.StatusOK || got.body["content"] != "hello agent output" {
		t.Errorf("the reader's file read = %d %s; want 200 with the file", got.code, got.raw)
	}
	for _, path := range []string{"/files/archive?path=hello.txt", "/files/search?q=agent&in=content"} {
		if got := get(readerToken, path); got.code != http.StatusOK {
			t.Errorf("the reader's GET %s = %d %s; want 200", path, got.code, got.raw)
		}
	}
}

// A session started in a folder, and a terminal opened in one, read what its files hold: they
// ask the content read, as the file routes do, so a person who may only list a folder can do
// neither. A launch into a read-only folder asks the folder read and
// the content read; a terminal asks the content read before the write rights it needs.
func TestALaunchAndATerminalAskTheContentRead(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "folder-launch")
	ws := mkWorkspace(t, f.m, tenant, CreateWorkspaceParams{RootPath: t.TempDir(), MountMode: mountRO})
	rec, err := f.m.loadWorkspaceRec(t.Context(), tenant, ws.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	id := rec.String(model.ColID)
	// The terminal is opened in a folder that may be written, so its refusal is the content read's.
	rw := mkWorkspace(t, f.m, tenant, CreateWorkspaceParams{RootPath: t.TempDir()})
	rwRec, err := f.m.loadWorkspaceRec(t.Context(), tenant, rw.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	rwID := rwRec.String(model.ColID)
	person := func(email string) (string, auth.Principal) {
		t.Helper()
		created := f.doJSON("POST", "/v1/users", admin, map[string]any{"email": email, "password": "folder-launch-pass1", "tenant": tenant.String(), "role": auth.RoleViewer}, nil)
		if created.code != http.StatusCreated {
			t.Fatalf("user %s: %d %s", email, created.code, created.raw)
		}
		login := f.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "folder-launch-pass1"}, nil)
		if login.code != http.StatusOK {
			t.Fatalf("login %s: %d %s", email, login.code, login.raw)
		}
		token := login.body["token"].(string)
		principal, err := f.authr.Authenticate(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		return token, principal
	}
	listerToken, lister := person("launch-lister@test.io")
	readerToken, reader := person("launch-reader@test.io")
	shellToken, shell := person("shell-lister@test.io")
	listers := authtest.Group(t, f.st, tenant, "Launch listers", "", lister.UserID, shell.UserID)
	readers := authtest.Group(t, f.st, tenant, "Launch readers", "", reader.UserID)
	shells := authtest.Group(t, f.st, tenant, "Shell writers", "", shell.UserID)

	policy := ""
	for _, folder := range []string{id, rwID} {
		for _, group := range []model.ID{listers.Group.ID, readers.Group.ID} {
			policy += fmt.Sprintf(`permit(principal in Group::"%s", action in [Action::"sessions:workspace:read", Action::"resource:read"], resource in Resource::"%s");`, group, folder)
		}
		policy += fmt.Sprintf(`forbid(principal in Group::"%s", action == Action::"sessions:workspace-content:read", resource in Resource::"%s");`, listers.Group.ID, folder)
	}
	policy += fmt.Sprintf(`permit(principal in Group::"%s", action in [Action::"sessions:workspace:write", Action::"sessions:terminal:write", Action::"resource:write"], resource in Resource::"%s");`, shells.Group.ID, rwID)
	testsupport.SeedCedar(t, f.st, tenant, policy, f.gov)

	// A principal carries the groups it was authenticated with: read the two people again
	// now that they are in their groups, as a launch after this sign-in would.
	again := func(token string) auth.Principal {
		t.Helper()
		p, err := f.authr.Authenticate(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	lister, reader = again(listerToken), again(readerToken)
	launch := func(p auth.Principal) error {
		return f.m.askWorkspaceRights(context.Background(), tenant, p, func(q auth.Request) bool {
			return f.authz.Authorize(context.Background(), q).Allow
		})(ws.WorkspaceRef, false)
	}
	if err := launch(lister); err == nil {
		t.Error("a person who may only list the read-only folder may start a session in it")
	}
	if err := launch(reader); err != nil {
		t.Errorf("a person who may read the read-only folder may not start a session in it: %v", err)
	}
	// The shell writer holds every right a terminal asks but the content read.
	got := f.doJSON("POST", "/v1/m/sessions/workspaces/"+rw.WorkspaceRef+"/terminals", shellToken, map[string]any{}, tenantHdr(tenant))
	if got.code != http.StatusForbidden && got.code != http.StatusNotFound {
		t.Errorf("a terminal for a person who may not read the folder's files = %d %s; want refused", got.code, got.raw)
	}
	if strings.Contains(got.raw, "step_up_required") {
		t.Errorf("the terminal was refused for the step-up, not the content read: %s", got.raw)
	}
}
