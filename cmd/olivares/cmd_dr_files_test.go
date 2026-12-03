// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// registerFolder inserts a registered-folder row into the data dir's store, the row
// the sessions module writes when a person registers a folder.
func registerFolder(t *testing.T, dir, ref, root, mount string, backup *bool) {
	t.Helper()
	registerFolderIn(t, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test"}, ref, root, mount, backup)
}

// registerFolderIn is registerFolder for the store cfg boots, on either engine.
func registerFolderIn(t *testing.T, cfg bootConfig, ref, root, mount string, backup *bool) {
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
	row := model.Record{
		"workspace_ref": ref, "root_path": root, "mount_mode": mount,
		"dlp_mode": "off", "state": "active", "name": ref,
	}
	if backup != nil {
		row["backup"] = *backup
	}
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

// TestDRBackupCarriesFilesAndSignIns is issue 3029: a restore on another host must
// return the files of the registered folders and the tools' sign-ins, byte for byte
// with their modes; a folder with backup:false stays out and is listed; a folder
// registered read-only is copied without a write to its source. A declared module's own
// store in the outside-stores directory comes back with its rows.
func TestDRBackupCarriesFilesAndSignIns(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)

	signIn := filepath.Join(src, toolLoginsDir, "acme", "claude", ".credentials.json")
	if err := os.MkdirAll(filepath.Dir(signIn), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(signIn, []byte(`{"token":"sign-in"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// A declared module's own store outside the registry, where the census looks for it: a
	// SQLite file in the outside-stores directory, holding a person's row.
	outsideStore := filepath.Join(src, "outside-stores", "outside", "outside.db")
	if err := os.MkdirAll(filepath.Dir(outsideStore), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := execOnClosedStore(outsideStore, `CREATE TABLE notes (person TEXT NOT NULL, body TEXT NOT NULL)`,
		`INSERT INTO notes (person, body) VALUES ('ada', 'a note only this store holds')`); err != nil {
		t.Fatal(err)
	}

	work := t.TempDir()
	files := map[string]os.FileMode{"report.md": 0o640, "run.sh": 0o755, "sub/notes.txt": 0o600}
	for rel, mode := range files {
		p := filepath.Join(work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("content of "+rel), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	scratch := t.TempDir()
	if err := os.WriteFile(filepath.Join(scratch, "tmp.bin"), []byte("purgeable"), 0o600); err != nil {
		t.Fatal(err)
	}
	shared := t.TempDir()
	sharedFile := filepath.Join(shared, "data.csv")
	if err := os.WriteFile(sharedFile, []byte("a,b\n1,2\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shared, 0o755) })
	before, err := os.Stat(shared)
	if err != nil {
		t.Fatal(err)
	}

	off := false
	registerFolder(t, src, "work-folder", work, "rw", nil)
	registerFolder(t, src, "scratch-folder", scratch, "rw", &off)
	registerFolder(t, src, "shared-ro", shared, "ro", nil)

	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	out, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, out)
	}
	if !strings.Contains(out, "not_included") || !strings.Contains(out, "scratch-folder") {
		t.Fatalf("the manifest does not list the folder left out:\n%s", out)
	}

	dst, froot := t.TempDir(), filepath.Join(t.TempDir(), "files")
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", froot, "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}

	restoredShared := filepath.Join(froot, "folder-shared-ro")
	t.Cleanup(func() { _ = os.Chmod(restoredShared, 0o755) })
	if info, err := os.Stat(restoredShared); err != nil || info.Mode().Perm() != 0o555 {
		t.Fatalf("the read-only folder came back with mode %v: %v", info, err)
	}
	got, err := os.ReadFile(filepath.Join(dst, toolLoginsDir, "acme", "claude", ".credentials.json"))
	if err != nil || !bytes.Equal(got, []byte(`{"token":"sign-in"}`)) {
		t.Fatalf("the tool sign-in did not come back: %v %q", err, got)
	}
	restoredStore := filepath.Join(dst, "outside-stores", "outside", "outside.db")
	if _, err := os.Stat(restoredStore); err != nil {
		t.Fatalf("the declared module's outside store did not come back: %v", err)
	}
	rdb, err := sql.Open("sqlite", restoredStore)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rdb.Close() }()
	var note string
	if err := rdb.QueryRow(`SELECT body FROM notes WHERE person = 'ada'`).Scan(&note); err != nil || note != "a note only this store holds" {
		t.Fatalf("the outside store came back without its row: %v %q", err, note)
	}
	for rel, mode := range files {
		p := filepath.Join(froot, "folder-work-folder", filepath.FromSlash(rel))
		body, err := os.ReadFile(p)
		if err != nil || string(body) != "content of "+rel {
			t.Fatalf("%s did not come back byte for byte: %v %q", rel, err, body)
		}
		if info, _ := os.Stat(p); info.Mode().Perm() != mode {
			t.Fatalf("%s mode = %v, want %v", rel, info.Mode().Perm(), mode)
		}
	}
	if _, err := os.Stat(filepath.Join(froot, "folder-scratch-folder")); err == nil {
		t.Fatal("a folder with backup:false was copied")
	}
	if body, err := os.ReadFile(filepath.Join(froot, "folder-shared-ro", "data.csv")); err != nil || string(body) != "a,b\n1,2\n" {
		t.Fatalf("the read-only folder did not come back: %v %q", err, body)
	}
	after, err := os.Stat(shared)
	if err != nil || !after.ModTime().Equal(before.ModTime()) || after.Mode() != before.Mode() {
		t.Fatalf("the backup touched the read-only source: %v", err)
	}
}

// Restored activation must read only the carried configuration, even after the
// original data directory is unavailable on the destination host.
func TestDRBackupRestoresActivationConfigurationAtTheNewDataPath(t *testing.T) {
	previousVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = previousVersion })
	ctx := context.Background()
	estate := t.TempDir()
	src := filepath.Join(estate, "source")
	seedDataDir(t, src)
	managed := filepath.Join(src, "enterprise-activation.d", "published-configuration")
	if err := os.MkdirAll(managed, 0700); err != nil {
		t.Fatal(err)
	}
	credentialPath := filepath.Join(managed, "credentials_file")
	credential := []byte("credential fixture for restoration")
	if err := os.WriteFile(credentialPath, credential, 0600); err != nil {
		t.Fatal(err)
	}
	externalPath := filepath.Join(t.TempDir(), "operator-managed.pem")
	if err := os.WriteFile(externalPath, []byte("external fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(managed, "config.json")
	configuration, err := json.Marshal(map[string]string{
		"credentials_file": credentialPath, "tls_ca_file": externalPath, "description": credentialPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, configuration, 0600); err != nil {
		t.Fatal(err)
	}
	eng, err := drBoot(ctx, drFlags{dataDir: src, engineKind: "sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	activation := activationWith(
		ActivationEntry{Addon: "configuration-fixture", Env: "OLIVARES_CONFIGURATION_FIXTURE", Value: configPath, State: ActivationActive},
		ActivationEntry{Addon: "external-fixture", Env: "OLIVARES_EXTERNAL_FIXTURE", Value: externalPath, State: ActivationActive},
	)
	if err := newProductSettings(eng.store, src).SaveActivation(ctx, operator(t), activation, nil); err != nil {
		_ = eng.Close()
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	passphrase := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passphrase, []byte("a strong restoration passphrase\n"), 0600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "configuration.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", passphrase); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	if err := os.Rename(src, filepath.Join(estate, "unavailable-source")); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(estate, "restored")
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", passphrase, "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	restoredCredential := filepath.Join(dst, "enterprise-activation.d", "published-configuration", "credentials_file")
	got, err := os.ReadFile(restoredCredential)
	if err != nil || !bytes.Equal(got, credential) {
		t.Fatalf("the carried activation credential was not restored: %v", err)
	}
	restoredConfig := filepath.Join(filepath.Dir(restoredCredential), "config.json")
	got, err = os.ReadFile(restoredConfig)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]string
	if err := json.Unmarshal(got, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["credentials_file"] != restoredCredential {
		t.Fatal("the configuration still points to the unavailable source credential")
	}
	if fields["tls_ca_file"] != externalPath || fields["description"] != credentialPath {
		t.Fatal("restore rewrote an external path or unrelated configuration text")
	}
	for _, path := range []string{restoredCredential, restoredConfig} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("restored activation secrets did not retain their private mode")
		}
	}
	eng, err = drBoot(ctx, drFlags{dataDir: dst, engineKind: "sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if eng != nil {
			_ = eng.Close()
		}
	}()
	restored, err := newProductSettings(eng.store, dst).Activation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Entries[0].Value != restoredConfig || restored.Entries[1].Value != externalPath {
		t.Fatal("restored product settings did not relocate only the carried configuration")
	}
	local, err := LoadActivationManifest(dst)
	if err != nil {
		t.Fatal(err)
	}
	if local.activeOverlay()["OLIVARES_CONFIGURATION_FIXTURE"] != restoredConfig {
		t.Fatal("the restored node cannot boot from its relocated activation configuration")
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	eng = nil

	// Rollback in the same directory must replace a newer node cache too: a
	// later boot otherwise imports that cache over the restored database.
	samePathBundle := filepath.Join(t.TempDir(), "same-path.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", dst, "--engine", "sqlite", "--out", samePathBundle, "--passphrase-file", passphrase); err != nil {
		t.Fatalf("same-path backup: %v\n%s", err, out)
	}
	local.Entries[0].Value = filepath.Join(filepath.Dir(restoredConfig), "newer.json")
	if err := SaveActivationManifest(dst, local, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, "restore", "--in", samePathBundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", passphrase, "--in-place", "--operator", "fixture@example.test", "--reason", "configuration rollback"); err != nil {
		t.Fatalf("same-path rollback: %v\n%s", err, out)
	}
	rolledBack, err := LoadActivationManifest(dst)
	if err != nil {
		t.Fatal(err)
	}
	if rolledBack.Entries[0].Value != restoredConfig {
		t.Fatal("same-path rollback kept the newer node cache instead of the backed-up configuration")
	}

	// A later cache-preservation refusal must put an already-moved database
	// back before returning. Use a fixed suffix so this failure is deterministic.
	work := t.TempDir()
	manifest, cipher, err := openVerifiedBundle(samePathBundle, work, kekFlags{passphraseFile: passphrase}, false)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := classifyDRPayload(ctx, "sqlite", manifest.Store.Method, filepath.Join(work, manifest.Store.File), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ActivationManifestPath(dst)+".pre-restore-occupied", 0700); err != nil {
		t.Fatal(err)
	}
	cmd := newDRCmd()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetErr(&output)
	err = restoreInPlaceSQLite(ctx, cmd, work, dst, manifest, cipher, "occupied", declaredRestore{}, proof)
	if err == nil || !strings.Contains(err.Error(), "preserve current state") {
		t.Fatalf("fixture did not reach the cache preservation refusal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "olivares.db")); err != nil {
		t.Fatal("failed cache preservation removed the live store instead of restoring it")
	}
}
