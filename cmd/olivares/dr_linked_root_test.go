// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Found by a round-3 review of the canonical-root rule (its probe
// TestRv3BackupOfAFolderWhoseRootIsALink, ported here to the backup's folder list):
// a registered folder whose stored path became a link was backed up under its own
// reference with the link target's files, another organisation's in the probe, and
// a restore wrote them at the registered path. Such a folder is now named under
// not_included and the backup goes on; a folder whose path is real is still carried.

// linkedRootSaid is the part of the not_included sentence the tests look for.
const linkedRootSaid = "no longer resolves to itself"

// linkedRootEstate makes the probe's layout: teamA/b is a link to another
// organisation's folder, which holds plan.txt; team is a real folder with team.txt.
func linkedRootEstate(t *testing.T) (linked, team string) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	linked = filepath.Join(parent, "teamA", "b")
	other := filepath.Join(parent, "org-b-project")
	team = filepath.Join(parent, "team")
	for _, dir := range []string{filepath.Dir(linked), other, team} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(other, "plan.txt"), []byte("org-b-plan"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(team, "team.txt"), []byte("team-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, linked); err != nil {
		t.Fatal(err)
	}
	return linked, team
}

// registerFolderRowAt inserts a registered-folder row, backed up, into the store cfg
// boots, on either engine: the row the sessions module writes, with the stored path
// as given (the registration's own canonical check is not the subject here).
func registerFolderRowAt(t *testing.T, cfg bootConfig, ref, root string) {
	t.Helper()
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	ctx := context.Background()
	eng, err := boot(ctx, cfg)
	if err != nil {
		t.Fatalf("boot for folder row: %v", err)
	}
	defer func() { _ = eng.Close() }()
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		orgs, err := sys.ListOrgs(ctx)
		if err == nil && len(orgs) > 0 {
			tenant = orgs[0].TenantID
		}
		return err
	}); err != nil || tenant.IsZero() {
		t.Fatalf("find the tenant: %v", err)
	}
	row := model.Record{"workspace_ref": ref, "root_path": root, "mount_mode": "rw", "dlp_mode": "off", "state": "active", "name": ref}
	if err := eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(model.Kind("sessions.workspace"))
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, row)
		return err
	}); err != nil {
		t.Fatalf("insert folder row: %v", err)
	}
}

// assertLinkedRootLeftOut reads what `dr backup` printed and what `dr inspect` shows.
func assertLinkedRootLeftOut(t *testing.T, backup, inspect, linked string) {
	t.Helper()
	if !strings.Contains(backup, "not included in this bundle") || !strings.Contains(backup, linked) || !strings.Contains(backup, linkedRootSaid) {
		t.Fatalf("dr backup does not say it left out the folder whose root is a link:\n%s", backup)
	}
	if strings.Contains(inspect, "folder-folder-of-org-a") || strings.Contains(inspect, "plan.txt") {
		t.Fatalf("the bundle carries the link target's files under the folder's own reference:\n%s", inspect)
	}
	if !strings.Contains(inspect, "folder-of-org-a") || !strings.Contains(inspect, linkedRootSaid) {
		t.Fatalf("dr inspect does not name the folder whose root is a link under not_included:\n%s", inspect)
	}
	if !strings.Contains(inspect, "folder-team-folder") || !strings.Contains(inspect, "team.txt") {
		t.Fatalf("the folder whose root is real is not carried:\n%s", inspect)
	}
}

func TestDRBackupLeavesOutAFolderWhoseRootIsALink(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)
	linked, team := linkedRootEstate(t)
	registerFolder(t, src, "folder-of-org-a", linked, "rw", nil)
	registerFolder(t, src, "team-folder", team, "rw", nil)

	pf := passphraseFile(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	backup, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if err != nil {
		t.Fatalf("a folder whose root is a link must not fail the backup: %v\n%s", err, backup)
	}
	inspect, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, inspect)
	}
	assertLinkedRootLeftOut(t, backup, inspect, linked)

	// The console backup lists its files through the same composition, and its
	// inspect sheet shows the manifest's not_included entries as they are.
	ctx := context.Background()
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	if err := dr.SnapshotSQLite(ctx, filepath.Join(src, "olivares.db"), snapshot); err != nil {
		t.Fatal(err)
	}
	sources, left, _, err := consoleDRConfig(bootConfig{DataDir: src}, store.EngineSQLite, nil, nil, nil, nil).TreeSources(ctx, snapshot, nil, nil)
	if err != nil {
		t.Fatalf("console TreeSources: %v", err)
	}
	carriedTeam := false
	for _, s := range sources {
		if s.Kind == dr.TreeKindFolder && s.Name == "folder-of-org-a" {
			t.Fatalf("the console backup lists the folder whose root is a link to be carried: %+v", s)
		}
		carriedTeam = carriedTeam || (s.Kind == dr.TreeKindFolder && s.Name == "team-folder")
	}
	named := false
	for _, n := range left {
		named = named || (n.Kind == dr.TreeKindFolder && n.Name == "folder-of-org-a" && n.Path == linked && strings.Contains(n.Reason, linkedRootSaid))
	}
	if !carriedTeam || !named {
		t.Fatalf("console sources %+v, left out %+v; want team-folder carried and folder-of-org-a named", sources, left)
	}
}

func TestDRPostgresBackupLeavesOutAFolderWhoseRootIsALink(t *testing.T) {
	stampVersion(t)
	src := newPGSplitFixture(t, "flink", false)
	dataDir := t.TempDir()
	src.seed(t, dataDir)
	linked, team := linkedRootEstate(t)
	cfg := bootConfig{DataDir: dataDir, Engine: "postgres", DSN: src.appDSN, OwnerDSN: src.ownerDSN, AdminDSN: src.adminDSN, Version: "test"}
	registerFolderRowAt(t, cfg, "folder-of-org-a", linked)
	registerFolderRowAt(t, cfg, "team-folder", team)

	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	args := append([]string{"backup", "--data-dir", dataDir}, src.drArgs()...)
	args = append(args, "--pg-dump", src.bin("pg_dump"), "--out", bundle, "--passphrase-file", passphraseFile(t))
	backup, err := runDR(t, args...)
	if err != nil {
		t.Fatalf("a folder whose root is a link must not fail the backup: %v\n%s", err, backup)
	}
	inspect, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, inspect)
	}
	assertLinkedRootLeftOut(t, backup, inspect, linked)
}
