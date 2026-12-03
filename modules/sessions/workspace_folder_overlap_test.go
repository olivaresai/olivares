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

	"github.com/olivaresai/olivares/core/model"
)

// A folder may not be, contain or lie inside a folder another organization or another person
// registered: it would hand that folder's files to everyone the first one is shared with. A
// folder already registered over another organization's folder is refused at every use, and so is
// the other one while they overlap; a new registration over one answers 400. The refusal names
// the folder judged and never the other one's path. Folders of one organization with no owner
// may nest, as before.

// overlapNode is an upgraded node with a second organization, whose folders the engine reads
// from every organization the composition names.
type overlapNode struct {
	storedFolderNode
	other model.TenantID
}

func newOverlapNode(t *testing.T) overlapNode {
	t.Helper()
	n := overlapNode{storedFolderNode: newStoredFolderNode(t, t.TempDir())}
	n.other = n.h.createOrg(n.admin, "other-org")
	n.h.m.RegisteredFolderTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{n.tenant, n.other}, nil
	}
	return n
}

// registerIn registers root in tenant through the route and returns the answer.
func (n overlapNode) registerIn(t *testing.T, tenant model.TenantID, root string) resp {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return n.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", n.admin, map[string]any{"root_path": root}, tenantHdr(tenant))
}

func (n overlapNode) mustRegisterIn(t *testing.T, tenant model.TenantID, root string) string {
	t.Helper()
	r := n.registerIn(t, tenant, root)
	ref, _ := r.body["workspace_ref"].(string)
	if r.code != http.StatusCreated || ref == "" {
		t.Fatalf("folder registration returned %d without the expected created reference", r.code)
	}
	return ref
}

const anotherFolder = "a folder another organization or person registered"

// A folder already registered that contains a folder another organization
// registered is refused at every use, naming it and not the other folder; the other folder,
// which lies inside it, is refused too while they overlap. Removing the stored registration gives
// the other organization its folder back.
func TestAFolderAlreadyRegisteredContainingAnotherOrganizationsFolderIsRefused(t *testing.T) {
	n := newOverlapNode(t)
	shared, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	theirs := filepath.Join(shared, "their-project")
	theirRef := n.mustRegisterIn(t, n.other, theirs)
	if err := os.WriteFile(filepath.Join(theirs, "secret.txt"), []byte("their secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	mine := n.storedFolder(t, shared)

	for _, rest := range []string{"/files", "/files/raw?path=their-project%2Fsecret.txt"} {
		r := n.use(http.MethodGet, mine, rest)
		switch {
		case r.code != http.StatusConflict || strings.Contains(r.raw, "their secret"):
			t.Fatalf("folder %s returned %d, expected a conflict without private file contents", mine, r.code)
		case !strings.Contains(r.raw, shared) || !strings.Contains(r.raw, "contains "+anotherFolder) || strings.Contains(r.raw, theirs):
			t.Fatalf("folder %s returned %d with an incorrect overlap diagnosis or a private path", mine, r.code)
		case !strings.Contains(r.raw, "register the new path"):
			t.Fatalf("folder %s returned %d without the registration guidance", mine, r.code)
		}
	}
	other := n.h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+theirRef+"/files", n.admin, tenantHdr(n.other))
	if other.code != http.StatusConflict || !strings.Contains(other.raw, "lies inside "+anotherFolder) {
		t.Fatalf("folder %s returned %d without the expected containment refusal", theirRef, other.code)
	}
	if removed := n.use(http.MethodDelete, mine, ""); removed.code != http.StatusOK && removed.code != http.StatusNoContent {
		t.Fatalf("removing folder %s returned %d", mine, removed.code)
	}
	if again := n.h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+theirRef+"/files", n.admin, tenantHdr(n.other)); again.code != http.StatusOK {
		t.Fatalf("folder %s remained unavailable after removal of the overlapping registration, status %d", theirRef, again.code)
	}
}

// A new registration that is, contains or lies inside another organization's folder answers
// 400, links resolved; one beside it registers.
func TestANewRegistrationOverAnotherOrganizationsFolderIsRefused(t *testing.T) {
	n := newOverlapNode(t)
	shared, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	theirs := filepath.Join(shared, "their-project")
	n.mustRegisterIn(t, n.other, theirs)
	if err := os.MkdirAll(filepath.Join(theirs, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link-to-theirs")
	if err := os.Symlink(filepath.Join(theirs, "sub"), link); err != nil {
		t.Skip("symlinks unavailable")
	}
	for what, c := range map[string]struct{ root, clause string }{
		"their folder itself":          {theirs, "is " + anotherFolder},
		"a folder above theirs":        {shared, "contains " + anotherFolder},
		"a folder inside theirs":       {filepath.Join(theirs, "sub"), "lies inside " + anotherFolder},
		"a link into their folder":     {link, "lies inside " + anotherFolder},
		"their folder in the data dir": {filepath.Join(n.data, "workspaces", "arnela-u", "theirs", "sub"), "lies inside " + anotherFolder},
	} {
		if what == "their folder in the data dir" {
			n.mustRegisterIn(t, n.other, filepath.Join(n.data, "workspaces", "arnela-u", "theirs"))
		}
		r := n.registerIn(t, n.tenant, c.root)
		if r.code != http.StatusBadRequest || !strings.Contains(r.raw, c.clause) {
			t.Errorf("%s registration returned %d without the expected overlap refusal", what, r.code)
		}
	}
	n.mustRegisterIn(t, n.tenant, filepath.Join(shared, "my-project"))
}

// Inside one organization, a folder may not overlap a folder that belongs to another person
// (one registered with an owner), and folders with no owner may nest as before.
func TestAFolderMayNotOverlapAnotherPersonsFolder(t *testing.T) {
	n := newOverlapNode(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	personal := filepath.Join(base, "ana")
	if err := os.MkdirAll(personal, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := n.h.m.createWorkspace(t.Context(), n.tenant, CreateWorkspaceParams{RootPath: personal, Owner: "user:" + model.NewID().String(), Actor: "user:admin", ActorKind: "user"}); err != nil {
		t.Fatalf("registering a person's own folder: %v", err)
	}
	if r := n.registerIn(t, n.tenant, filepath.Join(personal, "sub")); r.code != http.StatusBadRequest || !strings.Contains(r.raw, "lies inside "+anotherFolder) {
		t.Fatalf("nested registration returned %d without the expected containment refusal", r.code)
	}
	if r := n.registerIn(t, n.tenant, base); r.code != http.StatusBadRequest || !strings.Contains(r.raw, "contains "+anotherFolder) {
		t.Fatalf("parent registration returned %d without the expected overlap refusal", r.code)
	}

	team := filepath.Join(base, "team")
	teamRef := n.mustRegisterIn(t, n.tenant, team)
	subRef := n.mustRegisterIn(t, n.tenant, filepath.Join(team, "sub"))
	for _, ref := range []string{teamRef, subRef} {
		if r := n.use(http.MethodGet, ref, "/files"); r.code != http.StatusOK {
			t.Fatalf("listing nested folder %s returned %d, want 200", ref, r.code)
		}
	}
}

// The folder home holds every person's folders: it is never a folder itself, registered new
// or registered in storage. A folder under it registers as before.
func TestTheFolderHomeItselfIsRefused(t *testing.T) {
	n := newOverlapNode(t)
	home := filepath.Join(n.data, "workspaces")
	if r := n.registerIn(t, n.tenant, home); r.code != http.StatusBadRequest || !strings.Contains(r.raw, home) || !strings.Contains(r.raw, "every person's folders") {
		t.Fatalf("folder home registration returned %d without the expected refusal", r.code)
	}
	ref := n.storedFolder(t, home)
	if r := n.use(http.MethodGet, ref, "/files"); r.code != http.StatusConflict || !strings.Contains(r.raw, "every person's folders") {
		t.Fatalf("stored folder home %s returned %d without the expected refusal", ref, r.code)
	}
	n.mustRegisterIn(t, n.tenant, filepath.Join(home, "project"))
}
