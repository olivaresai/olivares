// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"database/sql"
	"encoding/pem"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// drEntriesPassphrase writes a passphrase file for a test's bundle.
func drEntriesPassphrase(t *testing.T) string {
	t.Helper()
	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return pf
}

// withDeclaredStoreEdition makes this build an edition that keeps entry in the data directory
// and declares a module's store there (store.OutsidePresence.SQLiteEntry), as the Business
// overlay declares the session cockpit's, for the rest of the test.
func withDeclaredStoreEdition(t *testing.T, entry, file string) {
	t.Helper()
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.serverDataEntries = append(slices.Clone(previous.serverDataEntries), entry)
	thisEdition.censusContributions = func() []store.CompositionContribution {
		return append(previous.censusContributions.get(), store.CompositionContribution{Edition: "synthetic", Modules: []string{"declared-module"},
			Presence: []store.OutsidePresence{{Module: "declared-module", SQLiteEntry: entry, SQLiteFile: file, PostgresSchema: "olivares_declared_module"}}})
	}
}

// Every name this build keeps in the data directory has a backup rule: carried, or left out
// with the reason; every store the census declares is carried. So what a backup finds in the
// data directory is carried, left out by a rule, or named as unknown, and an edition that adds
// a name, or a module that declares a store, without a rule fails here.
func TestEveryNameOfTheDataDirectoryHasABackupRule(t *testing.T) {
	if problems := drRuleProblems(); len(problems) > 0 {
		t.Fatalf("names of the data directory without a backup rule (cmd/olivares/dr_entries.go drFileRules, or the edition's drEntryRules):\n%s", strings.Join(problems, "\n"))
	}
	for _, name := range drCensusTrees() {
		if !slices.Contains(drCarriedTrees(), name) {
			t.Errorf("the census declares a store in %s and the backup does not carry it", name)
		}
	}
	for _, name := range drDataTrees {
		if !drKnownName(name) {
			t.Errorf("the backup carries %s, which is no server data entry", name)
		}
	}
}

// The guard itself: an edition that keeps a name with no rule, or leaves out a declared store,
// is named; a declared store is carried whatever the edition says.
func TestTheBackupRuleGuardNamesANameWithoutARule(t *testing.T) {
	withDeclaredStoreEdition(t, "declared-store", "declared.db")
	thisEdition.serverDataEntries = append(thisEdition.serverDataEntries, "unruled-entry")
	thisEdition.drEntryRules = map[string]drEntryRule{"declared-store": {leftOut: "a reason"}}
	problems := strings.Join(drRuleProblems(), "\n")
	for _, want := range []string{"unruled-entry: no rule", "declared-store: the census declares a store in it, and its rule leaves it out"} {
		if !strings.Contains(problems, want) {
			t.Errorf("the guard does not name %q:\n%s", want, problems)
		}
	}
	if !slices.Contains(drCarriedTrees(), "declared-store") {
		t.Fatal("a store the census declares is not carried")
	}
}

// A store the census declares in the edition's own entry of the data directory comes back
// from a restore on a clean directory with every row, rows still in its write-ahead log
// while the backup ran included, beside the entry's other files. Until 1.0.5 a backup
// carried no such entry: the restore said nothing and the store was gone.
func TestABackupCarriesEveryStoreTheCensusDeclares(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)
	withDeclaredStoreEdition(t, "declared-store", "declared.db")

	dbPath := filepath.Join(src, "declared-store", "declared.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	live, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = live.Close() }()
	live.SetMaxOpenConns(1)
	for _, q := range []string{
		`PRAGMA journal_mode = WAL`, `PRAGMA wal_autocheckpoint = 0`,
		`CREATE TABLE settings (name TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	} {
		if _, err := live.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const rows = 200
	for i := range rows {
		if _, err := live.Exec(`INSERT INTO settings (name, value) VALUES (?, ?)`, "setting-"+strconv.Itoa(i), "value "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if info, err := os.Stat(dbPath + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("the rows are not in the write-ahead log, so the test does not prove the snapshot reads it: %v", err)
	}
	nodeKey := filepath.Join(src, "declared-store", "node.key")
	if err := os.WriteFile(nodeKey, []byte("a node's private key"), 0o600); err != nil {
		t.Fatal(err)
	}

	pf := drEntriesPassphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	// The store's connection stays open while the backup runs: the server keeps it open.
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	dst := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files"), "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	restored := filepath.Join(dst, "declared-store", "declared.db")
	rdb, err := sql.Open("sqlite", restored+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rdb.Close() }()
	var n int
	if err := rdb.QueryRow(`SELECT count(*) FROM settings`).Scan(&n); err != nil || n != rows {
		t.Fatalf("the declared store came back with %d of %d rows: %v", n, rows, err)
	}
	for _, side := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(restored + side); err == nil {
			t.Errorf("the restore wrote %s beside the store: the bundle carries the store as one snapshot", side)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dst, "declared-store", "node.key")); err != nil || !bytes.Equal(got, []byte("a node's private key")) {
		t.Fatalf("the entry's other file did not come back: %v %q", err, got)
	}
	if info, err := os.Stat(filepath.Join(dst, "declared-store", "node.key")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the node's key came back with mode %v: %v", info, err)
	}
}

// Content of the data directory no rule names is never passed over in silence: the backup
// writes its bundle, names each path and exits 7, and a verify of that bundle does not pass.
func TestABackupNamesContentNoRuleNamesAndExitsSeven(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)
	strayFile := filepath.Join(src, "stray-notes.txt")
	strayDir := filepath.Join(src, "stray-folder")
	if err := os.WriteFile(strayFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(strayDir, 0o700); err != nil {
		t.Fatal(err)
	}

	pf := drEntriesPassphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if code := exitcode.From(err); code != exitcode.Degraded {
		t.Fatalf("backup with unknown content: exit %d (%v), want %d\n%s", code, err, exitcode.Degraded, out)
	}
	for _, p := range []string{strayFile, strayDir} {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("the backup's error does not name %s: %v", p, err)
		}
	}
	if _, statErr := os.Stat(bundle); statErr != nil {
		t.Fatalf("the backup did not keep its bundle: %v", statErr)
	}

	out, err = runDR(t, "verify", "--in", bundle, "--passphrase-file", pf)
	if code := exitcode.From(err); code != exitcode.Degraded {
		t.Fatalf("verify of a bundle that names unknown content: exit %d (%v), want %d\n%s", code, err, exitcode.Degraded, out)
	}
	if strings.Contains(out, "DR drill PASSED") {
		t.Fatalf("verify said PASSED for a bundle that does not hold the whole server:\n%s", out)
	}

	if !strings.Contains(err.Error(), "OLIVARES_DR_LEAVE_OUT=stray-folder,stray-notes.txt") && !strings.Contains(err.Error(), "OLIVARES_DR_LEAVE_OUT=stray-notes.txt,stray-folder") {
		t.Errorf("the backup's error does not give the value that leaves its content out: %v", err)
	}

	// What a filesystem or a snapshot tool keeps at a mount point is no unknown content, and
	// what the administrator names as their own is left out and recorded: the backup exits 0.
	for _, dir := range []string{"lost+found", ".snapshots"} {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "aquota.user"), []byte("q"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(drLeaveOutVariable, " stray-notes.txt, stray-folder ,sessions/x")
	clean := filepath.Join(t.TempDir(), "clean.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", clean, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup with the stray content named as the administrator's own: %v\n%s", err, out)
	}
	if out, err := runDR(t, "verify", "--in", clean, "--passphrase-file", pf); err != nil || !strings.Contains(out, "DR drill PASSED") {
		t.Fatalf("verify of a bundle with nothing unknown: %v\n%s", err, out)
	}
	reasons := map[string]dr.NotIncluded{}
	left, err := drSkippedDataTrees(src, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range left {
		reasons[n.Name] = n
	}
	for name, want := range map[string]string{
		"stray-notes.txt": "a file the administrator keeps in the data directory, left out by OLIVARES_DR_LEAVE_OUT",
		"stray-folder":    "a folder the administrator keeps in the data directory, left out by OLIVARES_DR_LEAVE_OUT",
		"lost+found":      "fsck",
		".snapshots":      "snapper",
		"aquota.user":     "disk quota",
	} {
		n, ok := reasons[name]
		if !ok || n.Kind == dr.NotIncludedUnknown || !strings.Contains(n.Reason, want) {
			t.Errorf("%s is listed as %+v (listed: %v), want a reason with %q", name, n, ok, want)
		}
	}
}

// The operator's sealed signing keys (CMEK) lie in the data directory under the names they
// chose, as the guides show: the variables that name them say what they are, so a backup leaves
// them out by a rule, says to keep them with the bundles, and exits 0. A file no variable names
// is still unknown. A Community command refuses these variables, so the test reads the rules;
// TestABackupLeavesOutTheOperatorsOwnSigningKeyFiles runs the command.
func TestABackupLeavesOutTheSealedSigningKeysItsVariablesName(t *testing.T) {
	variables := []string{envAuditWrapped, envCatalogWrapped, envPolicyWrapped}
	leftOut := func(t *testing.T, dir string) (map[string]dr.NotIncluded, error) {
		t.Helper()
		left, err := drSkippedDataTrees(dir, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]dr.NotIncluded{}
		for _, n := range left {
			byName[n.Name] = n
		}
		return byName, drUnknownContentVerdict(&dr.Manifest{NotIncluded: left})
	}
	for _, c := range []struct {
		name  string
		files []string // the audit, catalog and policy envelopes, under the data directory
		// listed are the entries the backup leaves out.
		listed []string
	}{
		{name: "short names", files: []string{"audit.sealed", "catalog.sealed", "policy.sealed"}, listed: []string{"audit.sealed", "catalog.sealed", "policy.sealed"}},
		{name: "the guides' names", files: []string{"audit-signing.key.sealed", "catalog-signing.key.sealed", "policy-signing.key.sealed"},
			listed: []string{"audit-signing.key.sealed", "catalog-signing.key.sealed", "policy-signing.key.sealed"}},
		{name: "names of the customer's own", files: []string{"corp-ledger-2026.bin", "Catalog envelope", "policy"}, listed: []string{"corp-ledger-2026.bin", "Catalog envelope", "policy"}},
		{name: "a folder of the customer's own", files: []string{"custody/audit.sealed", "custody/catalog.sealed", "custody/more/policy.sealed"}, listed: []string{"custody"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			clearSigningKeyEnvVars(t)
			dir := t.TempDir()
			for _, file := range c.files {
				path := filepath.Join(dir, file)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("sealed "+file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := leftOut(t, dir); exitcode.From(err) != exitcode.Degraded {
				t.Fatalf("files no variable names: verdict %v, want exit %d", err, exitcode.Degraded)
			}

			// The variables reach the files through a link to the data directory, as a server
			// whose data directory was moved to another disk does.
			linked := filepath.Join(t.TempDir(), "olivares")
			if err := os.Symlink(dir, linked); err != nil {
				t.Fatal(err)
			}
			for _, base := range []string{dir, linked} {
				for i, file := range c.files {
					t.Setenv(variables[i], filepath.Join(base, file))
				}
				left, err := leftOut(t, dir)
				if err != nil {
					t.Fatalf("the variables name every file, and the backup would exit 7: %v", err)
				}
				for i, name := range c.listed {
					n, ok := left[name]
					if !ok || n.Kind != dr.TreeKindData || !strings.Contains(n.Reason, "keep it with the bundles") {
						t.Errorf("%s is listed as %+v (listed: %v), want it left out and kept with the bundles", name, n, ok)
					}
					if len(c.listed) == len(variables) && !strings.Contains(n.Reason, variables[i]) {
						t.Errorf("the reason for %s does not name %s: %s", name, variables[i], n.Reason)
					}
				}
			}

			stray := filepath.Join(filepath.Dir(filepath.Join(dir, c.files[0])), "stray.sealed")
			if err := os.WriteFile(stray, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := leftOut(t, dir); exitcode.From(err) != exitcode.Degraded {
				t.Fatalf("a sealed file no variable names is beside them: verdict %v, want exit %d", err, exitcode.Degraded)
			}
		})
	}
}

// The same for the keys an operator provides unsealed (OLIVARES_*_SIGNING_KEY_FILE), through the
// command: the backup exits 0, names each file and says to keep it with the bundles.
func TestABackupLeavesOutTheOperatorsOwnSigningKeyFiles(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSigningKeyEnvVars(t)
	src := t.TempDir()
	files := map[string]string{envAuditKeyFile: "corp-ledger", envCatalogKeyFile: "corp-catalog.pem", envPolicyKeyFile: "corp-policy.key"}
	for env, name := range files {
		path := filepath.Join(src, name)
		if _, _, err := secure.LoadOrCreateSigningKey(path); err != nil {
			t.Fatal(err)
		}
		t.Setenv(env, path)
	}
	seedDataDir(t, src)

	out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", filepath.Join(t.TempDir(), "estate.drbundle"), "--passphrase-file", drEntriesPassphrase(t))
	if err != nil {
		t.Fatalf("backup of a server whose operator keeps the signing keys in the data directory: exit %d (%v)\n%s", exitcode.From(err), err, out)
	}
	for env, name := range files {
		if want := filepath.Join(src, name) + " (the signing key file " + env + " names, which the operator holds: keep it with the bundles"; !strings.Contains(out, want) {
			t.Errorf("the backup does not say %q:\n%s", want, out)
		}
	}
}

// A bundle taken by a version that did not carry a declared store (1.0.0 to 1.0.5) restores
// as before and says, before writing anything, that it does not carry the store.
func TestARestoreOfABundleWithoutADeclaredStoreSaysSo(t *testing.T) {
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
	pf := drEntriesPassphrase(t)
	// Simulate a 1.0.0-1.0.5 bundle (no Edition recorded): restore must warn truthfully.
	oldBundle := filepath.Join(t.TempDir(), "old-105.drbundle")
	prevEdition := thisEdition.name
	thisEdition.name = ""
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", oldBundle, "--passphrase-file", pf); err != nil {
		thisEdition.name = prevEdition
		t.Fatalf("1.0.5-shape backup: %v\n%s", err, out)
	}
	thisEdition.name = prevEdition

	// A 1.0.6+ Community bundle (Edition == "community") restored on a build declaring a store
	// MUST NOT emit a false warning about a store that server never had.
	thisEdition.name = "community"
	commBundle := filepath.Join(t.TempDir(), "comm-106.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", commBundle, "--passphrase-file", pf); err != nil {
		thisEdition.name = prevEdition
		t.Fatalf("community backup: %v\n%s", err, out)
	}
	thisEdition.name = prevEdition

	withDeclaredStoreEdition(t, "declared-store", "declared.db")
	dst := t.TempDir()
	out, err := runDR(t, "restore", "--in", oldBundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files"), "--force")
	if err != nil {
		t.Fatalf("restore of a 1.0.0-1.0.5 bundle without the declared store: %v\n%s", err, out)
	}
	if !strings.Contains(out, "declared-store") || !strings.Contains(out, filepath.Join(dst, "declared-store")) || !strings.Contains(out, "does not record which edition took it") {
		t.Fatalf("the restore does not warn truthfully about the ambiguous 1.0.0-1.0.5 bundle:\n%s", out)
	}
	if got, err := os.ReadFile(filepath.Join(dst, toolLoginsDir, "acme", "claude", ".credentials.json")); err != nil || !bytes.Equal(got, []byte(`{"token":"sign-in"}`)) {
		t.Fatalf("the rest of the bundle did not come back: %v %q", err, got)
	}
	if _, err := os.Stat(filepath.Join(dst, "olivares.db")); err != nil {
		t.Fatalf("the store did not come back: %v", err)
	}

	// Restoring the 1.0.6+ Community bundle on a build with a declared store must NOT warn.
	commDst := t.TempDir()
	commOut, err := runDR(t, "restore", "--in", commBundle, "--data-dir", commDst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files"), "--force")
	if err != nil {
		t.Fatalf("restore of 1.0.6+ community bundle: %v\n%s", err, commOut)
	}
	if strings.Contains(commOut, "declared-store") {
		t.Fatalf("false warning when restoring a 1.0.6+ Community bundle:\n%s", commOut)
	}

	// A real 1.0.0 to 1.0.5 Engineer or Business SQLite bundle recorded an existing
	// declared-store folder in NotIncluded as "a folder of the data directory a backup does not
	// know": drMissingStoreTrees must still warn for it, while a store deliberately left out for
	// lack of a store key (DataTreesLeftOut) already carries its own explanation.
	oldWithNotIncluded := &dr.Manifest{
		EngineKind: string(store.EngineSQLite),
		NotIncluded: []dr.NotIncluded{{
			Kind:   dr.TreeKindData,
			Name:   "declared-store",
			Path:   filepath.Join(src, "declared-store"),
			Reason: "a folder of the data directory a backup does not know; a backup does not carry it",
		}},
	}
	if lines := drMissingStoreTrees(oldWithNotIncluded, dst); !strings.Contains(strings.Join(lines, "\n"), "this bundle does not carry declared-store") {
		t.Fatalf("1.0.0-1.0.5 bundle with declared-store in NotIncluded: got %v, want warning for declared-store", lines)
	}
	// A 1.0.0-1.0.5 PostgreSQL bundle (Edition == "") warns before writing about a node's key
	// and certificate in the declared store folder, whereas a 1.0.6+ PostgreSQL bundle without
	// that folder on disk does not emit a spurious warning.
	oldPG := &dr.Manifest{EngineKind: string(store.EnginePostgres)}
	if lines := drMissingStoreTrees(oldPG, dst); !strings.Contains(strings.Join(lines, "\n"), "PostgreSQL bundle was made before declared-store was carried") {
		t.Fatalf("1.0.0-1.0.5 PostgreSQL bundle: got %v, want node-key warning for declared-store", lines)
	}
	newPG := &dr.Manifest{EngineKind: string(store.EnginePostgres), Edition: "business"}
	if lines := drMissingStoreTrees(newPG, dst); strings.Contains(strings.Join(lines, "\n"), "declared-store") {
		t.Fatalf("1.0.6+ PostgreSQL bundle without folder: got %v, want no spurious warning", lines)
	}
	noKeyBundle := &dr.Manifest{
		EngineKind: string(store.EngineSQLite),
		Masking:    &dr.Masking{DataTreesLeftOut: []string{"declared-store"}},
	}
	if lines := drMissingStoreTrees(noKeyBundle, dst); strings.Contains(strings.Join(lines, "\n"), "this bundle does not carry declared-store") {
		t.Fatalf("bundle that left declared-store out for missing store key: got %v, want no warning for declared-store", lines)
	}

	// An older binary (1.0.5) trying to restore a bundle written by a newer release (1.0.6)
	// refuses before writing anything into the target directory.
	version = "1.0.6"
	newerBundle := filepath.Join(t.TempDir(), "new-106.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", newerBundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("1.0.6 backup: %v\n%s", err, out)
	}
	version = "1.0.5"
	olderDst := filepath.Join(t.TempDir(), "older-target")
	if out, err := runDR(t, "restore", "--in", newerBundle, "--data-dir", olderDst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files"), "--force"); err == nil || !strings.Contains(err.Error(), "newer engine 1.0.6") {
		t.Fatalf("1.0.5 restoring a 1.0.6 bundle: err=%v, want newer-engine refusal\n%s", err, out)
	}
	if entries, err := os.ReadDir(olderDst); err == nil && len(entries) > 0 {
		t.Fatalf("refused restore wrote into target dir: %v", entries)
	}
}

// The ACME settings beside the certificate, the SFTP listener's host key and the activation
// audit journal travel sealed in the bundle and come back as they were: before, a restored
// server renewed no certificate, showed its SFTP clients another host key, and lost the audit
// records a command made with the server stopped.
func TestABackupCarriesTheServersOwnStateFiles(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)
	files := map[string][]byte{
		"acme.json":                 []byte(`{"directory":"https://acme.invalid/directory","email":"ops@example.invalid"}`),
		"acme-account.key":          pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: []byte("fixture-acme-account")}),
		"acme-credential-namespace": []byte("01JDRFIXTURE000000000000000\n"),
		sessionSFTPHostKeyFile:      pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: []byte("fixture-sftp-host")}),
		activationAuditJournalFile:  []byte(`{"id":"a1","at":"2026-12-21T00:00:00Z","actor":"cli","actor_kind":"system","action":"activation.fixture"}` + "\n"),
		activationAuditDrainingFile: []byte(`{"id":"a0","at":"2026-12-20T00:00:00Z","actor":"cli","actor_kind":"system","action":"activation.fixture"}` + "\n"),
		upgradeAuditLogFile:         []byte("2026-12-21T00:00:00Z\tforce-rollback\tfrom=1.0.6\tto=1.0.5\ttarget=olivares\tby=root\n"),
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(src, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pf := drEntriesPassphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	dst := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files"), "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	for name, body := range files {
		got, err := os.ReadFile(filepath.Join(dst, name))
		if err != nil || !bytes.Equal(got, body) {
			t.Errorf("%s did not come back as it was: %v %q", name, err, got)
			continue
		}
		if info, err := os.Stat(filepath.Join(dst, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s came back with mode %v, want 0600: %v", name, info, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dst, dr.RestoreInProgressMarker)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("completed restore left %s behind: %v", dr.RestoreInProgressMarker, err)
	}
	t.Run("interrupted_restore_refuses_serve_and_backup_until_completed", func(t *testing.T) {
		half := t.TempDir()
		if err := dr.MarkRestoreInProgress(half, "estate.drbundle"); err != nil {
			t.Fatal(err)
		}
		if _, err := boot(t.Context(), bootConfig{
			DataDir: half, Engine: "sqlite", Version: version, Logger: slog.Default(), ServeMode: true,
		}); err == nil || !strings.Contains(err.Error(), dr.RestoreInProgressMarker) {
			t.Fatalf("boot(ServeMode) on interrupted restore dir = %v, want refusal naming %s", err, dr.RestoreInProgressMarker)
		}
		if out, err := runDR(t, "backup", "--data-dir", half, "--engine", "sqlite", "--out", filepath.Join(t.TempDir(), "half.drbundle"), "--passphrase-file", pf); err == nil {
			t.Fatalf("dr backup on interrupted restore dir succeeded:\n%s", out)
		}
		if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", half, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files")); err == nil || !strings.Contains(err.Error(), dr.RestoreInProgressMarker) {
			t.Fatalf("non-forced restore on interrupted dir = %v, want refusal naming %s\n%s", err, dr.RestoreInProgressMarker, out)
		}
		if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", half, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files"), "--force"); err != nil {
			t.Fatalf("forced recovery restore on interrupted dir: %v\n%s", err, out)
		}
		if _, err := os.Lstat(filepath.Join(half, dr.RestoreInProgressMarker)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("recovery restore left %s behind: %v", dr.RestoreInProgressMarker, err)
		}
	})
	// A restore that fails puts the state before it back. The marker goes only when that worked: a
	// directory that holds part of both estates must refuse to start.
	for _, c := range []struct {
		name                       string
		incomplete, marked, stands bool
	}{
		{name: "undone_restore_leaves_no_marker"},
		{name: "undo_that_failed_leaves_the_marker", incomplete: true, stands: true},
		{name: "undone_restore_over_an_interrupted_one_stays_marked", marked: true, stands: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, outside := t.TempDir(), filepath.Join(t.TempDir(), "olivares.db")
			key := filepath.Join(dir, "audit-signing.key")
			for _, f := range []string{key, outside} {
				if err := os.WriteFile(f, []byte("before"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if c.marked {
				if err := dr.MarkRestoreInProgress(dir, "earlier.drbundle"); err != nil {
					t.Fatal(err)
				}
			}
			before, err := takeRestoreBefore(dir, outside)
			if err != nil {
				t.Fatal(err)
			}
			if err := dr.MarkRestoreInProgress(dir, "estate.drbundle"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(key, []byte("restored"), 0o600); err != nil {
				t.Fatal(err)
			}
			before.storeWritten = c.incomplete // the restore keeps no copy of a store outside
			if _, err := before.putBack("20261221T000000Z", dr.TreeRestoreReport{}); (err != nil) != c.incomplete {
				t.Fatalf("putBack = %v, want an error: %v", err, c.incomplete)
			}
			if got, err := os.ReadFile(key); err != nil || string(got) != "before" {
				t.Errorf("the key holds %q (%v), want it put back", got, err)
			}
			if err := dr.CheckRestoreInProgress(dir); (err != nil) != c.stands {
				t.Errorf("the marker check = %v, want a refusal: %v", err, c.stands)
			}
		})
	}
}

// What an unknown entry is: the backup names it with its own kind, which a verify reads.
func TestUnknownContentIsItsOwnKindInTheManifest(t *testing.T) {
	m := &dr.Manifest{NotIncluded: []dr.NotIncluded{
		{Kind: dr.TreeKindData, Name: "ollama", Path: "/d/ollama", Reason: "model files"},
		{Kind: dr.NotIncludedUnknown, Name: "stray", Path: "/d/stray", Reason: "unknown"},
	}}
	if got := drPaths(m.UnknownContent()); len(got) != 1 || got[0] != "/d/stray" {
		t.Fatalf("UnknownContent = %v, want only the unknown entry", got)
	}
	if err := drUnknownContentVerdict(m); exitcode.From(err) != exitcode.Degraded || !strings.Contains(err.Error(), "/d/stray") {
		t.Fatalf("the verdict on unknown content = %v, want exit 7 naming the path", err)
	}
	if err := drUnknownContentVerdict(&dr.Manifest{}); err != nil {
		t.Fatalf("a bundle with nothing unknown gets %v", err)
	}
}

// Every name the lab found in the data directory of installed servers (testdata, names only) has
// a backup rule here: carried and how, or left out and why, with what a person notices on a
// server restored from the bundle. So none of them makes a backup exit 7 on a healthy server,
// and a name a release adds without a rule fails here once the census holds it.
func TestEveryNameTheCensusFoundHasABackupRule(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "dr-datadir-census.txt"))
	if err != nil {
		t.Fatal(err)
	}
	carried := map[string]bool{"tools.jobs": true, "session-cockpit": true, "sftp-host-key": true, "olivares.db": true,
		"communication-content-keyring.json": true, "communication-cursor-keyring.json": true, "execution-environment-id": true,
		"upgrade-audit.log": true}
	leftOut := map[string]bool{"terminal-history": true, "olivares.db.pre-restore-*": true, ".gitignore": true,
		"olivares.db.dr-control.lock": true, "dr-recovery.key": true, "tls.crt.ca.uncovered": true, "host-metrics.jsonl": true,
		"secret-store.key.lost": true, "secret-store.key.unusable-*": true}
	// The same names on disk, with what an in-place restore sets aside and what the engine writes
	// under another name first, go through the backup's own reading below.
	dir, sealed := t.TempDir(), []dr.KeyRef(nil)
	place := func(line string) {
		name, folder := strings.CutSuffix(strings.ReplaceAll(line, "*", "20261221T101500Z"), "/")
		path := filepath.Join(dir, name)
		if folder {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
			return
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if drIsCustodyFile(dir, name) {
			sealed = append(sealed, dr.KeyRef{Name: name})
		}
	}
	for _, name := range drCarriedTrees() {
		place(name + ".pre-restore-*/")
	}
	for _, line := range []string{"olivares.db.dr-control", ".dr-staging-123/", "." + erasureTombstoneKeyFile + ".tmp-1", "dr-restore.in-progress",
		"module-profile.json.tmp", "estate.drbundle", ".bashrc", ".cache/", "restored-postgres-1/", "tls.key.local"} {
		place(line)
	}
	names := 0
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		names++
		place(line)
		name, folder := strings.CutSuffix(line, "/")
		if !drKnownName(name) {
			t.Errorf("%s: a backup names it as content no version of the server declares and exits 7", name)
			continue
		}
		pattern, rule, ok := drNameRule(name)
		switch {
		case !ok:
			t.Errorf("%s: no backup rule", name)
			continue
		case (rule.carried == "") == (rule.leftOut == ""):
			t.Errorf("%s (%s): its rule must say either how a backup carries it or why it leaves it out", name, pattern)
			continue
		}
		if carried[name] && rule.carried == "" || leftOut[name] && rule.leftOut == "" {
			t.Errorf("%s (%s): rule %+v, want it %s", name, pattern, rule, map[bool]string{true: "carried", false: "left out"}[carried[name]])
		}
		if rule.carried != "" {
			t.Logf("%-50s carried: %s", line, rule.carried)
			continue
		}
		noticed, ok := drLeftOutNoticed[pattern]
		if !ok {
			t.Errorf("%s (%s): left out (%s), and no line says what a person notices on a restored server", name, pattern, rule.leftOut)
			continue
		}
		if folder && pattern != ".*" {
			if got, _ := drLeftOutRule(dir, name, true); got != rule.leftOut {
				t.Errorf("%s: a backup gives the folder the reason %q, its rule says %q", name, got, rule.leftOut)
			}
		}
		t.Logf("%-50s left out: %s. A restored server: %s", line, rule.leftOut, noticed)
	}
	if names < 80 {
		t.Fatalf("the census holds %d names: the fixture did not read", names)
	}
	left, err := drSkippedDataTrees(dir, nil, nil, drCarriedFileSet(dir, store.EngineSQLite, "", sealed, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range left {
		if n.Kind == dr.NotIncludedUnknown {
			t.Errorf("a healthy server's backup would exit 7 for %s: %s", n.Name, n.Reason)
		}
	}
}

// Docker copies what the container image keeps in its data directory (packaging/container/data-dir)
// into every new volume, so each of those files is in the data directory of a container install:
// a backup leaves it out by a rule and does not exit 7 for it.
func TestEveryFileTheImagePutsInANewVolumeHasABackupRule(t *testing.T) {
	seed := filepath.Join("..", "..", "packaging", "container", "data-dir")
	entries, err := os.ReadDir(seed)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatalf("%s is empty: the fixture did not read", seed)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(seed)); err != nil {
		t.Fatal(err)
	}
	left, err := drSkippedDataTrees(dir, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != len(entries) {
		t.Errorf("the backup lists %d of the image's %d files", len(left), len(entries))
	}
	for _, n := range left {
		if n.Kind == dr.NotIncludedUnknown {
			t.Errorf("a container install's backup would exit 7 for %s: %s", n.Name, n.Reason)
		}
	}
}
