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

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const netfolderPath = "/v1/m/sessions/network-folders"

// netfolderHostFixture is a server whose network folders `olivares netfolder add` made: each is
// a mount the host reports and a folder registered at its mount point, with no record on the
// network-folders API.
type netfolderHostFixture struct {
	*harness
	t     *testing.T
	mod   *Module
	root  string
	admin string
	units map[string]NetfolderHostStatus
}

func newNetfolderHostFixture(t *testing.T) *netfolderHostFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &netfolderHostFixture{t: t, root: root, units: map[string]NetfolderHostStatus{}}
	f.mod = New(WithNetfolderMountRoot(root), WithNetfolderStatus(func(context.Context) (map[string]NetfolderHostStatus, error) {
		return f.units, nil
	}))
	f.harness = newHarness(t, f.mod, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	f.admin = f.adminLogin()
	return f
}

// add does what `olivares netfolder add` leaves behind and returns the folder's reference.
func (f *netfolderHostFixture) add(tenant model.TenantID, name, protocol, source, owner string) string {
	f.t.Helper()
	f.units[name] = NetfolderHostStatus{Name: name, State: "mounted", Protocol: protocol, Source: source}
	body := map[string]any{"mount_mode": "rw", "backup": false}
	if owner != "" {
		body["owner"] = owner
	}
	return f.register(tenant, name, body)
}

// register registers <mount root>/<at> as a folder.
func (f *netfolderHostFixture) register(tenant model.TenantID, at string, body map[string]any) string {
	f.t.Helper()
	where := filepath.Join(f.root, at)
	if err := os.MkdirAll(where, 0o755); err != nil {
		f.t.Fatal(err)
	}
	body["root_path"], body["name"] = where, strings.ReplaceAll(at, "/", "-")
	r := f.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", f.admin, body, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		f.t.Fatalf("register %s = %d %s", at, r.code, r.raw)
	}
	return r.body["workspace_ref"].(string)
}

// run stores a session in state that works in the folder ref.
func (f *netfolderHostFixture) run(tenant model.TenantID, name, ref, state string) {
	f.t.Helper()
	if err := f.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(context.Background(), model.Record{
			colRunRef: name, colRunName: name, colWorkspaceRef: ref, colTransport: string(TransportStreamJSON),
			colPermissionMode: "default", colIsolation: string(IsolationNative), colState: state, colLastEventSeq: int64(0),
		})
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *netfolderHostFixture) list(tenant model.TenantID, token string) []map[string]any {
	f.t.Helper()
	r := f.do(http.MethodGet, netfolderPath, token, tenantHdr(tenant))
	if r.code != http.StatusOK {
		f.t.Fatalf("list = %d %s", r.code, r.raw)
	}
	items, _ := r.body["items"].([]any)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, it.(map[string]any))
	}
	return out
}

func (f *netfolderHostFixture) remove(tenant model.TenantID, name, query string) resp {
	return f.do(http.MethodDelete, netfolderPath+"/"+name+"?host_handled=true"+query, f.admin, tenantHdr(tenant))
}

func (f *netfolderHostFixture) registered(tenant model.TenantID, ref string) bool {
	return f.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref, f.admin, tenantHdr(tenant)).code == http.StatusOK
}

func refusalCode(r resp) any {
	e, _ := r.body["error"].(map[string]any)
	return e["code"]
}

// The folders `olivares netfolder add` made were in everyone's folder list and never in the list
// of network folders, which said there were none.
func TestNetworkFoldersListThoseTheHostCommandAdded(t *testing.T) {
	f := newNetfolderHostFixture(t)
	tenant := f.createOrg(f.admin, "nf-listed")
	other := f.createOrg(f.admin, "nf-listed-other")
	team := f.add(tenant, "team", "nfs4", "nas.lan:/team", "")
	f.register(tenant, "team/app", map[string]any{})                                           // a folder inside the share is not another one
	f.units["nobodys"] = NetfolderHostStatus{Name: "nobodys", Source: "nas.lan:/confidential"} // mounted, registered by nobody here

	items := f.list(tenant, f.admin)
	if len(items) != 1 {
		t.Fatalf("network folders = %v, want team alone", items)
	}
	for key, want := range map[string]any{
		"name": "team", "protocol": "nfs4", "source": "nas.lan:/team", "state": "mounted", "workspace_ref": team,
		"mount_point": filepath.Join(f.root, "team"), "mount_mode": "rw", "include_backup": false,
	} {
		if items[0][key] != want {
			t.Errorf("%s = %v, want %v", key, items[0][key], want)
		}
	}
	if items[0]["id"] == "" {
		t.Error("the folder has no id")
	}
	if got := f.list(other, f.admin); len(got) != 0 {
		t.Errorf("another organization lists %v", got)
	}

	f.run(tenant, "run-app", f.registeredRef(tenant, "team/app"), stateRunning)
	r := f.do(http.MethodGet, netfolderPath+"/team", f.admin, tenantHdr(tenant))
	if r.code != http.StatusOK || r.body["active_session_count"] != float64(1) {
		t.Errorf("GET team = %d %s, want one active session", r.code, r.raw)
	}

	// What 1.0.5 left behind: the unit is gone and the folder is still registered.
	delete(f.units, "team")
	if items := f.list(tenant, f.admin); len(items) != 1 || items[0]["state"] != "unit_missing" {
		t.Errorf("a folder with no mount = %v, want unit_missing", items)
	}
}

func (f *netfolderHostFixture) registeredRef(tenant model.TenantID, at string) string {
	f.t.Helper()
	folders, err := f.mod.registeredFolders(tenant, true)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, folder := range folders {
		if folder.root == filepath.Join(f.root, at) {
			return folder.ref
		}
	}
	f.t.Fatalf("no folder at %s", at)
	return ""
}

// A network folder that is one person's own is named to whoever the folder list names it.
func TestNetworkFoldersLeaveOutAFolderTheCallerMayNotRead(t *testing.T) {
	f := newNetfolderHostFixture(t)
	tenant := f.createOrg(f.admin, "nf-private")
	viewer := f.viewerToken(f.admin, tenant, "viewer@nf-private.test")
	owner := model.NewID().String()
	f.add(tenant, "ann", "cifs", "//nas.lan/ann", owner)
	f.add(tenant, "shared", "nfs4", "nas.lan:/shared", "")

	if items := f.list(tenant, viewer); len(items) != 1 || items[0]["name"] != "shared" {
		t.Errorf("a viewer lists %v, want shared alone", items)
	}
	if r := f.do(http.MethodGet, netfolderPath+"/ann", viewer, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Errorf("a viewer reads another person's folder: %d %s", r.code, r.raw)
	}
	items := f.list(tenant, f.admin)
	if len(items) != 2 || items[0]["name"] != "ann" || items[0]["owner_user_id"] != owner {
		t.Errorf("an administrator lists %v, want ann with its owner, and shared", items)
	}
}

// `olivares netfolder rm` asks this route before it unmounts. It answered 404 for a folder that
// `olivares netfolder add` made, so the folder stayed in everyone's list with nothing behind it,
// and a session working in it was not a reason to refuse.
func TestRemovingANetworkFolderTakesItOutOfEveryonesList(t *testing.T) {
	f := newNetfolderHostFixture(t)
	tenant := f.createOrg(f.admin, "nf-removed")
	team := f.add(tenant, "team", "nfs4", "nas.lan:/team", "")
	inside := f.register(tenant, "team/app", map[string]any{})
	kept := f.add(tenant, "team2", "nfs4", "nas.lan:/team2", "")
	f.run(tenant, "run-ended", team, stateStopped)
	f.run(tenant, "run-live", inside, stateRunning)
	id, _ := f.do(http.MethodGet, "/v1/m/sessions/workspaces/"+team, f.admin, tenantHdr(tenant)).body["resource_id"].(string)

	r := f.remove(tenant, "team", "")
	if r.code != http.StatusConflict || refusalCode(r) != "active_sessions" || !strings.Contains(r.raw, "1 active session") {
		t.Fatalf("removal under a live session = %d %s, want 409 active_sessions", r.code, r.raw)
	}
	if !f.registered(tenant, team) || !f.registered(tenant, inside) {
		t.Fatal("a refused removal removed a folder")
	}

	if r := f.remove(tenant, "team", "&force=true"); r.code != http.StatusOK || r.body["deleted"] != true {
		t.Fatalf("forced removal = %d %s", r.code, r.raw)
	}
	if f.registered(tenant, team) || f.registered(tenant, inside) {
		t.Error("a folder on the removed share is still registered")
	}
	if !f.registered(tenant, kept) {
		t.Error("the removal took another network folder with it")
	}
	if items := f.list(tenant, f.admin); len(items) != 1 || items[0]["name"] != "team2" {
		t.Errorf("network folders after the removal = %v, want team2 alone", items)
	}
	if r := f.remove(tenant, "team", ""); r.code != http.StatusNotFound {
		t.Errorf("a second removal = %d %s, want 404", r.code, r.raw)
	}
	assertNetfolderDeleteAudited(t, f, tenant, id)
}

// assertNetfolderDeleteAudited wants one audited removal, of the network folder id: a read audit
// event carries no details.
func assertNetfolderDeleteAudited(t *testing.T, f *netfolderHostFixture, tenant model.TenantID, id string) {
	t.Helper()
	var removed []string
	if err := f.st.View(context.Background(), tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(context.Background(), 0, func(ev model.AuditEvent) error {
			if ev.Action == "sessions.netfolder.delete" {
				removed = append(removed, ev.TargetID.String())
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || id == "" || removed[0] != id {
		t.Errorf("audited removals = %v, want the one of %q", removed, id)
	}
}

func TestRemovingANetworkFolderCanKeepItsRegistration(t *testing.T) {
	f := newNetfolderHostFixture(t)
	tenant := f.createOrg(f.admin, "nf-kept")
	team := f.add(tenant, "team", "nfs4", "nas.lan:/team", "")
	if r := f.remove(tenant, "team", "&keep_workspace=true"); r.code != http.StatusOK || r.body["deleted"] != false {
		t.Fatalf("removal that keeps the folder = %d %s", r.code, r.raw)
	}
	if !f.registered(tenant, team) {
		t.Error("keep_workspace removed the folder")
	}
}

// The mount is one for the whole server: an administrator of one organization is not told
// «not found» and left to unmount the folder of another.
func TestRemovingANetworkFolderOfAnotherOrganizationIsRefused(t *testing.T) {
	f := newNetfolderHostFixture(t)
	tenant := f.createOrg(f.admin, "nf-owner")
	other := f.createOrg(f.admin, "nf-stranger")
	f.mod.RegisteredFolderTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{tenant, other}, nil
	}
	team := f.add(tenant, "team", "nfs4", "nas.lan:/team", "")

	for _, query := range []string{"", "&force=true"} {
		r := f.remove(other, "team", query)
		if r.code != http.StatusConflict || refusalCode(r) != "network_folder_in_use_elsewhere" {
			t.Errorf("removal from another organization (%q) = %d %s, want 409", query, r.code, r.raw)
		}
	}
	// Nothing is unmounted by a removal that only deregisters, and there is nothing of theirs.
	if r := f.do(http.MethodDelete, netfolderPath+"/team", f.admin, tenantHdr(other)); r.code != http.StatusNotFound {
		t.Errorf("deregistration from another organization = %d %s, want 404", r.code, r.raw)
	}
	if !f.registered(tenant, team) {
		t.Error("another organization removed the folder")
	}
}

// A session that reads the share from a folder elsewhere uses it too.
func TestRemovingANetworkFolderCountsSessionsThatOnlyReadIt(t *testing.T) {
	f := newNetfolderHostFixture(t)
	tenant := f.createOrg(f.admin, "nf-readers")
	f.add(tenant, "docs", "nfs4", "nas.lan:/docs", "")
	elsewhere := t.TempDir()
	r := f.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", f.admin, map[string]any{
		"root_path": elsewhere, "name": "app", "read_only_folders": []string{filepath.Join(f.root, "docs")},
	}, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("register a folder that reads the share = %d %s", r.code, r.raw)
	}
	app := r.body["workspace_ref"].(string)
	f.run(tenant, "run-reads", app, stateRunning)

	if r := f.remove(tenant, "docs", ""); r.code != http.StatusConflict || refusalCode(r) != "active_sessions" {
		t.Fatalf("removal under a session that reads the share = %d %s, want 409", r.code, r.raw)
	}
	if r := f.remove(tenant, "docs", "&force=true"); r.code != http.StatusOK {
		t.Fatalf("forced removal = %d %s", r.code, r.raw)
	}
	if !f.registered(tenant, app) {
		t.Error("the removal took a folder that is not on the share")
	}
}
