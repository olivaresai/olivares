// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	departmentRemote       = "https://git.larkspur.example/larkspur/platform-api.git"
	departmentRemoteSecond = "https://git.larkspur.example/larkspur/platform-web.git"
)

// departmentOwners is an organization with two departments. Ivan and Marta are of
// «platform», Leo is its administrator, Nora is of «legal»; Ana administers the
// organization and belongs to no department.
type departmentOwners struct {
	*streamConfinementFixture
	tenant                      model.TenantID
	platform, legal             model.ID
	ana, ivan, marta, leo, nora string
	ivanOwner, martaOwner       string
	leoOwner, noraOwner         string
	vault                       *handOverVault
	hooks                       *remoteHookCalls
	hookReadOnly                int
}

// handOverVault runs sealing, when it is set, between a route's check and its write.
type handOverVault struct {
	*fakeVault
	sealing func()
}

func (v *handOverVault) Seal(ctx context.Context, actor auth.Principal, tenant model.TenantID, name string, value []byte) (string, error) {
	if v.sealing != nil {
		v.sealing()
	}
	return v.fakeVault.Seal(ctx, actor, tenant, name, value)
}

func newDepartmentOwners(t *testing.T) *departmentOwners {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	if err := f.m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	d := &departmentOwners{streamConfinementFixture: f, vault: &handOverVault{fakeVault: newFakeVault()}, hooks: &remoteHookCalls{}}
	f.m.rt.ProviderVault = d.vault
	// The publication path keeps the folder's target in its own registry, which a person of
	// a department cannot write either: it is told with the authority that stored the remote.
	f.m.rt.FolderRemoteHook = func(ctx context.Context, tenant model.TenantID, folder model.ID, remote *FolderRemote, actor auth.Principal) error {
		if err := f.m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(workspaceKind)
			if err != nil {
				return err
			}
			if _, ok := repo.(store.RowLocker[model.Record]); !ok {
				return errors.New("the publication path was told with a read-only view")
			}
			return nil
		}); err != nil {
			d.hookReadOnly++
			return err
		}
		return d.hooks.hook(ctx, tenant, folder, remote, actor)
	}
	root := f.adminLogin()
	d.tenant = f.createOrg(root, "larkspur")
	ctx := t.Context()
	if err := f.st.Mutate(ctx, d.tenant, func(sc store.Scope) error {
		for slug, id := range map[string]*model.ID{"platform": &d.platform, "legal": &d.legal} {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive})
			if err != nil {
				return err
			}
			*id = ws.ID
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		email, role  string
		department   model.ID
		token, owner *string
	}{
		{"ana@larkspur.example", auth.RoleAdmin, "", &d.ana, new(string)},
		{"ivan@larkspur.example", auth.RoleEditor, d.platform, &d.ivan, &d.ivanOwner},
		{"marta@larkspur.example", auth.RoleEditor, d.platform, &d.marta, &d.martaOwner},
		{"leo@larkspur.example", auth.RoleAdmin, d.platform, &d.leo, &d.leoOwner},
		{"nora@larkspur.example", auth.RoleEditor, d.legal, &d.nora, &d.noraOwner},
	} {
		*p.token = f.memberAs(t, root, d.tenant, p.email, p.department, p.role)
		who, err := f.authr.Authenticate(ctx, *p.token)
		if err != nil {
			t.Fatal(err)
		}
		if in, confined := who.ConfinedWorkspaceIn(d.tenant); confined != (p.department != "") || in != p.department {
			t.Fatalf("%s is confined to %q (%v), want %q", p.email, in, confined, p.department)
		}
		*p.owner = personalOwnerPrefix + who.UserID.String()
	}
	return d
}

// home is the person's «My files», which the first list of their folders creates.
func (d *departmentOwners) home(t *testing.T, token string) string {
	t.Helper()
	r := d.do(http.MethodGet, "/v1/m/sessions/workspaces", token, tenantHdr(d.tenant))
	items, _ := r.body["items"].([]any)
	for _, it := range items {
		if m := it.(map[string]any); m["name"] == personalFolderName && m["personal_kind"] == personalOwn {
			return m["workspace_ref"].(string)
		}
	}
	t.Fatalf("no «My files» in the folder list: %d %s", r.code, r.raw)
	return ""
}

func (d *departmentOwners) registered(t *testing.T, name, owner string, department model.ID) string {
	t.Helper()
	return mkWorkspace(t, d.m, d.tenant, CreateWorkspaceParams{Name: name, Owner: owner, Department: department}).WorkspaceRef
}

func (d *departmentOwners) send(method, token, ref, route string, body map[string]any) resp {
	path := "/v1/m/sessions/workspaces/" + ref + route
	if body == nil {
		return d.do(method, path, token, tenantHdr(d.tenant))
	}
	return d.doJSON(method, path, token, body, tenantHdr(d.tenant))
}

func (d *departmentOwners) record(t *testing.T, ref string) model.Record {
	t.Helper()
	rec, err := d.m.loadWorkspaceRec(context.Background(), d.tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func departmentRemoteBody(remote string) map[string]any {
	return map[string]any{"remote": remote, "kind": "forgejo", "base": "main", "credential": folderRemoteToken}
}

// A person of a department sets, changes and removes the Git remote of their own folder,
// sets and approves its setup command and approves its project configuration: on their
// «My files» and on a folder an administrator registered for them. Each answered 503,
// because a department's view of the folder registry is read-only.
func TestAPersonOfADepartmentConfiguresTheirOwnFolder(t *testing.T) {
	d := newDepartmentOwners(t)
	approval := strings.Repeat("ab", 32)
	for name, ref := range map[string]string{
		"my files":            d.home(t, d.ivan),
		"registered for them": d.registered(t, "platform-api", d.ivanOwner, d.platform),
	} {
		t.Run(name, func(t *testing.T) {
			sealed := d.vault.count()
			for _, remote := range []string{departmentRemote, departmentRemoteSecond} {
				r := d.send(http.MethodPut, d.ivan, ref, "/remote", departmentRemoteBody(remote))
				if r.code != http.StatusOK {
					t.Fatalf("setting the remote = %d %s, want 200", r.code, r.raw)
				}
				rec := d.record(t, ref)
				if rec.String(colWsRemote) != remote || rec.String(colWsRemoteBy) != d.ivanOwner || rec.String(colWsRemoteSecret) == "" {
					t.Fatalf("stored remote = %q by %q", rec.String(colWsRemote), rec.String(colWsRemoteBy))
				}
				if got := d.vault.count(); got != sealed+1 {
					t.Fatalf("sealed credentials = %d, want the %d before and this folder's one", got, sealed)
				}
				if !strings.HasPrefix(d.hooks.last(), "set "+rec.String(model.ColID)+" ") {
					t.Fatalf("the publication path was told %q", d.hooks.last())
				}
				got := d.send(http.MethodGet, d.ivan, ref, "/remote", nil)
				if got.code != http.StatusOK || got.body["remote"] != remote || strings.Contains(got.raw, folderRemoteToken) {
					t.Fatalf("reading the remote = %d %s", got.code, got.raw)
				}
			}

			const command = "echo ready"
			if r := d.send(http.MethodPut, d.ivan, ref, "/setup-command", map[string]any{"command": command}); r.code != http.StatusOK {
				t.Fatalf("setting the setup command = %d %s, want 200", r.code, r.raw)
			}
			hash := sha256Hex([]byte(command))
			if r := d.send(http.MethodPost, d.ivan, ref, "/setup-command/approve", map[string]any{"sha256": hash}); r.code != http.StatusOK || r.body["setup_approved"] != true {
				t.Fatalf("approving the setup command = %d %s, want 200 and approved", r.code, r.raw)
			}
			if r := d.send(http.MethodPost, d.ivan, ref, "/project-config/approve", map[string]any{"sha256": approval}); r.code != http.StatusOK {
				t.Fatalf("approving the project configuration = %d %s, want 200", r.code, r.raw)
			}
			rec := d.record(t, ref)
			if rec.String(colWsSetupCommand) != command || rec.String(colWsSetupHash) != hash || rec.String(colWsSetupActor) != d.ivanOwner {
				t.Fatalf("stored setup = %q approved %q by %q", rec.String(colWsSetupCommand), rec.String(colWsSetupHash), rec.String(colWsSetupActor))
			}
			if rec.String(colWsProjectConfigHash) != approval || rec.String(colWsProjectConfigActor) != d.ivanOwner {
				t.Fatalf("stored project configuration approval = %q by %q", rec.String(colWsProjectConfigHash), rec.String(colWsProjectConfigActor))
			}

			if r := d.send(http.MethodDelete, d.ivan, ref, "/remote", nil); r.code != http.StatusOK {
				t.Fatalf("removing the remote = %d %s, want 200", r.code, r.raw)
			}
			rec = d.record(t, ref)
			if rec.String(colWsRemote) != "" || rec.String(colWsRemoteSecret) != "" || d.vault.count() != sealed {
				t.Fatalf("after removal the folder holds remote %q, and the vault %d credentials, want %d", rec.String(colWsRemote), d.vault.count(), sealed)
			}
			if want := "removed " + rec.String(model.ColID) + " "; !strings.HasPrefix(d.hooks.last(), want) {
				t.Fatalf("the publication path was told %q, want %q", d.hooks.last(), want)
			}
		})
	}
	if d.hookReadOnly != 0 {
		t.Fatalf("the publication path was told %d times with a view it cannot write with", d.hookReadOnly)
	}
}

// An administrator placed in a department renames and removes their own folder there.
func TestADepartmentsAdministratorRenamesAndRemovesTheirOwnFolder(t *testing.T) {
	d := newDepartmentOwners(t)
	ref := d.registered(t, "leo-tools", d.leoOwner, d.platform)
	if r := d.send(http.MethodPatch, d.leo, ref, "", map[string]any{"name": "leo-scripts"}); r.code != http.StatusOK {
		t.Fatalf("renaming = %d %s, want 200", r.code, r.raw)
	}
	if got := d.record(t, ref).String(colWsName); got != "leo-scripts" {
		t.Fatalf("stored name = %q", got)
	}
	if r := d.send(http.MethodDelete, d.leo, ref, "", nil); r.code != http.StatusOK {
		t.Fatalf("removing = %d %s, want 200", r.code, r.raw)
	}
	if _, err := d.m.loadWorkspaceRec(t.Context(), d.tenant, ref); !errors.Is(err, errWorkspaceNotFound) {
		t.Fatalf("the removed folder reads %v, want not found", err)
	}
}

// Nobody gains a folder that is not theirs: a colleague's, a folder of the department
// nobody owns, or one of another department is refused as before and keeps what it holds.
// An administrator without a department sets a shared folder's and their own.
func TestAPersonOfADepartmentChangesNoFolderOfOthers(t *testing.T) {
	d := newDepartmentOwners(t)
	d.home(t, d.ivan)
	requests := []struct {
		method, route string
		body          map[string]any
	}{
		{http.MethodPut, "/remote", departmentRemoteBody(departmentRemote)},
		{http.MethodDelete, "/remote", nil},
		{http.MethodPut, "/setup-command", map[string]any{"command": "echo ready"}},
		{http.MethodPost, "/setup-command/approve", map[string]any{"sha256": sha256Hex([]byte("echo ready"))}},
		{http.MethodPost, "/project-config/approve", map[string]any{"sha256": strings.Repeat("ab", 32)}},
		{http.MethodPatch, "", map[string]any{"name": "taken"}},
		{http.MethodDelete, "", nil},
	}
	for name, ref := range map[string]string{
		"a colleague's my files":              d.home(t, d.marta),
		"a colleague's registered folder":     d.registered(t, "marta-api", d.martaOwner, d.platform),
		"the department's shared folder":      d.registered(t, "platform-shared", "", d.platform),
		"another department's my files":       d.home(t, d.nora),
		"another department's registered one": d.registered(t, "nora-contracts", d.noraOwner, d.legal),
		"another department's shared folder":  d.registered(t, "legal-shared", "", d.legal),
	} {
		before := d.record(t, ref)
		for _, q := range requests {
			r := d.send(q.method, d.ivan, ref, q.route, q.body)
			if r.code != http.StatusNotFound && r.code != http.StatusForbidden {
				t.Errorf("%s: %s %s = %d %s, want 403 or 404", name, q.method, q.route, r.code, r.raw)
			}
		}
		after := d.record(t, ref)
		for _, col := range []string{model.ColVersion, colWsName, colWsRemote, colWsSetupCommand, colWsSetupHash, colWsProjectConfigHash} {
			if before[col] != after[col] {
				t.Errorf("%s: %s changed from %v to %v", name, col, before[col], after[col])
			}
		}
	}
	if d.vault.count() != 0 || d.hooks.last() != "" {
		t.Fatalf("refused requests left %d credentials and told the publication path %q", d.vault.count(), d.hooks.last())
	}

	for name, ref := range map[string]string{"shared folder": d.registered(t, "everyone", "", ""), "own my files": d.home(t, d.ana)} {
		for _, q := range requests[:4] {
			if q.method == http.MethodDelete {
				continue
			}
			if r := d.send(q.method, d.ana, ref, q.route, q.body); r.code != http.StatusOK {
				t.Errorf("administrator, %s: %s %s = %d %s, want 200", name, q.method, q.route, r.code, r.raw)
			}
		}
	}
	theirs := d.registered(t, "ivan-api", d.ivanOwner, d.platform)
	for _, token := range []string{d.ana, d.leo, d.nora} {
		if r := d.send(http.MethodPut, token, theirs, "/remote", departmentRemoteBody(departmentRemote)); r.code != http.StatusNotFound {
			t.Errorf("another person sets the remote of a person's folder = %d %s, want 404", r.code, r.raw)
		}
	}
	if got := d.record(t, theirs).String(colWsRemote); got != "" {
		t.Errorf("the person's folder holds the remote %q", got)
	}
}

// The write reads the folder's person again under the record's lock: a folder handed to a
// colleague after the check keeps what it held, and the credential just sealed is destroyed.
func TestAFolderHandedOverAfterTheCheckIsNotWritten(t *testing.T) {
	d := newDepartmentOwners(t)
	ref := d.registered(t, "platform-api", d.ivanOwner, d.platform)
	folder := recordID(d.record(t, ref))
	d.vault.sealing = func() {
		ctx := context.Background()
		if err := d.st.Mutate(ctx, d.tenant, func(sc store.Scope) error {
			res, err := sc.Resources().Get(ctx, folder)
			if err != nil {
				return err
			}
			res.Owner = d.martaOwner
			_, err = sc.Resources().Update(ctx, res)
			return err
		}); err != nil {
			t.Error(err)
		}
	}
	if r := d.send(http.MethodPut, d.ivan, ref, "/remote", departmentRemoteBody(departmentRemote)); r.code != http.StatusNotFound {
		t.Fatalf("setting the remote of a folder handed over meanwhile = %d %s, want 404", r.code, r.raw)
	}
	if got := d.record(t, ref).String(colWsRemote); got != "" || d.vault.count() != 0 || d.hooks.last() != "" {
		t.Fatalf("the folder handed over holds remote %q, the vault %d credentials, the publication path was told %q", got, d.vault.count(), d.hooks.last())
	}
}
