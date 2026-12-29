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
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
)

// fakeFolderBackups holds one backup of every folder: a file deleted since. The bundle, its
// passphrase and the copy itself are core/api's and core/dr's tests; here is who may ask, for
// which folder, and what is recorded.
type fakeFolderBackups struct {
	fail  error // after the entry is recorded
	wrote []string
}

const yesterdaysBackup = "nightly.drbundle"

func (b *fakeFolderBackups) FolderBackups(context.Context, string) ([]api.FolderBackup, error) {
	return []api.FolderBackup{{ID: yesterdaysBackup, CreatedAt: "2026-07-01T02:00:00Z", Files: 1, SizeBytes: 9}}, nil
}

func (b *fakeFolderBackups) RestoreFolderBackup(_ context.Context, req api.FolderRestore) (dr.FolderCopyReport, error) {
	var none dr.FolderCopyReport
	if req.Backup != yesterdaysBackup {
		return none, api.ErrFolderBackupNotFound
	}
	dest, err := dr.PlanFolderCopy(req.Folder, req.Parent, req.To, time.Date(2026, 7, 2, 9, 0, 0, 0, time.UTC))
	if err != nil {
		return none, err
	}
	if err := req.Record(dest, dr.Tree{Name: req.Ref, SHA256: "aa11"}, "2026-07-01T02:00:00Z"); err != nil {
		return none, err
	}
	if b.fail != nil {
		return none, b.fail
	}
	if err := req.Folder.Mkdir(dest, 0o700); err != nil {
		return none, err
	}
	if err := req.Folder.WriteFile(dest+"/deleted.txt", []byte("yesterday"), 0o600); err != nil {
		return none, err
	}
	b.wrote = append(b.wrote, filepath.Join(req.Path, dest))
	return dr.FolderCopyReport{Dest: dest, Files: 1, Bytes: 9, LinksLeftOut: 1, Links: []dr.FolderCopyLink{{Path: "cfg", Target: "/etc"}}}, nil
}

var (
	listFolderBackups = folderRefRoute{http.MethodGet, "/backups", nil}
	restoreFolderCopy = folderRefRoute{http.MethodPost, "/restore", map[string]any{"backup": yesterdaysBackup}}
)

func TestAPersonRestoresTheirOwnFolderAndNobodyElses(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	backups := &fakeFolderBackups{}
	d.m.UseFolderBackups(backups)

	list := d.call("noah", d.homes["noah"], listFolderBackups)
	if list.code != http.StatusOK || list.body["can_restore"] != true || !strings.Contains(list.raw, yesterdaysBackup) || strings.Contains(list.raw, "deleted.txt") {
		t.Fatalf("the owner lists their backups = %d %s", list.code, list.raw)
	}
	got := d.call("noah", d.homes["noah"], restoreFolderCopy)
	if got.code != http.StatusCreated || !strings.Contains(got.raw, "/etc") || got.body["path"] != "restored-20260702" || got.body["files"] != float64(1) || got.body["links_left_out"] != float64(1) {
		t.Fatalf("the owner restores their folder = %d %s", got.code, got.raw)
	}
	if b, err := os.ReadFile(filepath.Join(backups.wrote[0], "deleted.txt")); err != nil || string(b) != "yesterday" {
		t.Fatalf("the copy holds %q, %v", b, err)
	}
	entries := acctAuditsOf(t, d.m, d.tenant, "sessions.workspace.folder-restore")
	if len(entries) != 1 {
		t.Fatalf("the ledger holds %d restores, want 1", len(entries))
	}
	meta := fmt.Sprint(entries[0].meta)
	if !strings.Contains(meta, yesterdaysBackup) || !strings.Contains(meta, "restored-20260702") || !strings.Contains(meta, d.homes["noah"]) {
		t.Errorf("the restore is recorded as %s; want the backup, the folder and the new subfolder", meta)
	}

	// Who may not see the folder is answered as for one that does not exist.
	for _, who := range []string{"emma", "ava", "leo", "mia", "ned", "vic", "lex", "xena"} {
		for _, rc := range []folderRefRoute{listFolderBackups, restoreFolderCopy} {
			sameAnswer(t, rc.String()+" by "+who, d.call(who, d.homes["noah"], rc), d.call(who, "ws_never_issued", rc))
		}
	}
	for _, rc := range []folderRefRoute{listFolderBackups, restoreFolderCopy} {
		if r := d.call("ned", d.homes["noah"], rc); r.code != http.StatusNotFound {
			t.Errorf("%s by another editor = %d %s, want 404", rc, r.code, r.raw)
		}
	}
	if len(backups.wrote) != 1 {
		t.Fatalf("a refused restore wrote: %v", backups.wrote)
	}
}

func TestASuperadministratorRestoresAnyFolder(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	d.m.UseFolderBackups(&fakeFolderBackups{})
	d.tokens["root"] = d.adminToken(t)
	for _, ref := range []string{d.homes["noah"], d.legalShared} {
		if r := d.call("root", ref, listFolderBackups); r.code != http.StatusOK || r.body["can_restore"] != true {
			t.Errorf("the superadministrator lists %s = %d %s", ref, r.code, r.raw)
		}
		r := d.call("root", ref, restoreFolderCopy)
		if r.code != http.StatusCreated || r.body["links_left_out"] != float64(1) {
			t.Errorf("the superadministrator restores %s = %d %s", ref, r.code, r.raw)
		}
		// Where a link of a person's own folder leads is that person's; a shared one's is told.
		if named := strings.Contains(r.raw, "/etc"); named != (ref == d.legalShared) {
			t.Errorf("the superadministrator is told of the links of %s: %s", ref, r.raw)
		}
	}
	// The restore of a person's folder gives nobody else its files.
	if r := d.call("root", d.homes["noah"], folderRefRoute{http.MethodGet, "/files", nil}); r.code != http.StatusNotFound {
		t.Errorf("the superadministrator reads another person's folder = %d %s, want 404", r.code, r.raw)
	}
}

// A shared folder of no department is the organization's: its administrators restore it, and
// neither an editor nor the administrator of a department does.
func TestAnAdministratorRestoresTheOrganizationsFolders(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	backups := &fakeFolderBackups{}
	d.m.UseFolderBackups(backups)
	r := d.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", d.tokens["emma"], map[string]any{"name": "everyone", "root_path": t.TempDir()}, tenantHdr(d.tenant))
	everyones, _ := r.body["workspace_ref"].(string)
	if r.code != http.StatusCreated || everyones == "" {
		t.Fatalf("register a folder of no department = %d %s", r.code, r.raw)
	}
	for _, who := range []string{"ned", "lex"} {
		for _, rc := range []folderRefRoute{listFolderBackups, restoreFolderCopy} {
			r := d.call(who, everyones, rc)
			if r.code != http.StatusForbidden && (who == "ned" || r.code != http.StatusNotFound) {
				t.Errorf("%s by %s = %d %s, want a refusal", rc, who, r.code, r.raw)
			}
		}
	}
	if len(backups.wrote) != 0 {
		t.Fatalf("a refused restore wrote: %v", backups.wrote)
	}
	if r := d.call("emma", everyones, listFolderBackups); r.code != http.StatusOK || r.body["can_restore"] != true {
		t.Errorf("the organization's owner lists its backups = %d %s", r.code, r.raw)
	}
	if r := d.call("emma", everyones, restoreFolderCopy); r.code != http.StatusCreated {
		t.Errorf("the organization's owner restores it = %d %s", r.code, r.raw)
	}
}

func TestAFolderRestoreStaysInsideTheFolder(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	backups := &fakeFolderBackups{}
	d.m.UseFolderBackups(backups)
	home := d.homes["noah"]
	if r := d.call("noah", home, folderRefRoute{http.MethodPost, "/files/dir?path=kept", nil}); r.code/100 != 2 {
		t.Fatalf("mkdir = %d %s", r.code, r.raw)
	}
	for name, c := range map[string]struct {
		body map[string]any
		want int
	}{
		"a parent":            {map[string]any{"backup": yesterdaysBackup, "to": "../out"}, 0},
		"an absolute path":    {map[string]any{"backup": yesterdaysBackup, "to": "/etc/out"}, 0},
		"git's own":           {map[string]any{"backup": yesterdaysBackup, "to": ".git"}, http.StatusBadRequest},
		"git's hooks":         {map[string]any{"backup": yesterdaysBackup, "to": ".git/hooks"}, http.StatusBadRequest},
		"a repository's own":  {map[string]any{"backup": yesterdaysBackup, "to": "kept/.git/hooks/copy"}, http.StatusBadRequest},
		"what is there":       {map[string]any{"backup": yesterdaysBackup, "to": "kept"}, http.StatusConflict},
		"no backup named":     {map[string]any{}, http.StatusBadRequest},
		"a backup not there":  {map[string]any{"backup": "other.drbundle"}, http.StatusNotFound},
		"a field not offered": {map[string]any{"backup": yesterdaysBackup, "overwrite": true}, http.StatusBadRequest},
	} {
		r := d.call("noah", home, folderRefRoute{http.MethodPost, "/restore", c.body})
		if r.code/100 != 4 || c.want != 0 && r.code != c.want {
			t.Errorf("restore into %s = %d %s, want a refusal (%d)", name, r.code, r.raw, c.want)
		}
	}
	if len(backups.wrote) != 0 {
		t.Fatalf("a refused restore wrote %v", backups.wrote)
	}
	if n := len(acctAuditsOf(t, d.m, d.tenant, "sessions.workspace.folder-restore")); n != 0 {
		t.Errorf("a refused restore left %d entries", n)
	}
	if r := d.call("noah", home, folderRefRoute{http.MethodPost, "/restore", map[string]any{"backup": yesterdaysBackup, "to": "kept/july"}}); r.code != http.StatusCreated || r.body["path"] != "kept/july" {
		t.Errorf("restore into a named new subfolder = %d %s", r.code, r.raw)
	}
}

func TestAFailedFolderRestoreIsRecordedAsOne(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	d.m.UseFolderBackups(&fakeFolderBackups{fail: os.ErrInvalid})
	if r := d.call("noah", d.homes["noah"], restoreFolderCopy); r.code != http.StatusInternalServerError {
		t.Fatalf("a restore that fails = %d %s, want 500", r.code, r.raw)
	}
	if n := len(acctAuditsOf(t, d.m, d.tenant, "sessions.workspace.folder-restore-failed")); n != 1 {
		t.Errorf("the ledger holds %d failed restores, want 1", n)
	}
}

func TestAServerWithoutBackupsSaysSo(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	for _, rc := range []folderRefRoute{listFolderBackups, restoreFolderCopy} {
		if r := d.call("noah", d.homes["noah"], rc); r.code != http.StatusNotImplemented {
			t.Errorf("%s = %d %s, want 501", rc, r.code, r.raw)
		}
	}
}
