// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
)

// pgFolderEstate seeds a PostgreSQL estate with two registered folders: one that is
// backed up, holding files, and one registered with backup: false. The backed-up
// folder's path has a space, a non-ASCII letter, a backslash and a tab, so a reader
// of the dump must decode it, not just split it.
func pgFolderEstate(t *testing.T, src *pgSplitFixture, dataDir string) (work, scratch string, files map[string]os.FileMode) {
	t.Helper()
	src.seed(t, dataDir)
	work = filepath.Join(t.TempDir(), "Reports Ω\\2026\tQ4")
	files = map[string]os.FileMode{"report.md": 0o640, "sub/notes.txt": 0o600}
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
	scratch = t.TempDir()
	if err := os.WriteFile(filepath.Join(scratch, "tmp.bin"), []byte("purgeable"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := bootConfig{DataDir: dataDir, Engine: "postgres", DSN: src.appDSN, OwnerDSN: src.ownerDSN, AdminDSN: src.adminDSN, Version: "test"}
	off := false
	registerFolderIn(t, cfg, "work-folder", work, "rw", nil)
	registerFolderIn(t, cfg, "scratch-folder", scratch, "rw", &off)
	return work, scratch, files
}

// pgRegistry reads the folder registry of f's database as the superuser (so row
// security does not limit what an assertion sees): one "ref<TAB>root" per row.
func pgRegistry(t *testing.T, f *pgSplitFixture) []string {
	t.Helper()
	db, err := sql.Open("pgx", roleDSNKeepUser(t, strings.TrimSpace(os.Getenv(pgProbeDSN)), f.db))
	if err != nil {
		t.Fatalf("open %s as superuser: %v", f.db, err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(t.Context(), `SELECT workspace_ref, root_path FROM sessions_workspace ORDER BY workspace_ref`)
	if err != nil {
		t.Fatalf("read the folder registry of %s: %v", f.db, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var ref, root string
		if err := rows.Scan(&ref, &root); err != nil {
			t.Fatal(err)
		}
		out = append(out, ref+"\t"+root)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestDRPostgresBackupCarriesRegisteredFolders pins a defect: on PostgreSQL a backup
// carried none of the registered folders, while SQLite carried them all. A backup
// of a PostgreSQL estate with a folder holding files, restored on a clean
// PostgreSQL target, must give the files back byte for byte, and leave out only the
// folder registered with backup: false. The same holds for a finished dump on a server
// that has no PostgreSQL programs, as the scheduled backup of the Helm chart has it, and
// for one with every name in quotes, as pg_dump --quote-all-identifiers writes it.
func TestDRPostgresBackupCarriesRegisteredFolders(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		finished, quoted, noPrograms bool
	}{
		{name: "pg_dump run by the backup"},
		{name: "a finished dump, no PostgreSQL programs", finished: true, noPrograms: true},
		{name: "a finished dump with quoted names", finished: true, quoted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testDRPostgresBackupCarriesRegisteredFolders(t, tc.finished, tc.quoted, tc.noPrograms)
		})
	}
}

func testDRPostgresBackupCarriesRegisteredFolders(t *testing.T, finished, quoted, noPrograms bool) {
	stampVersion(t)
	src := newPGSplitFixture(t, "fsrc", false)
	dataDir := t.TempDir()
	_, _, files := pgFolderEstate(t, src, dataDir)

	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	pf := passphraseFile(t)
	args := append([]string{"backup", "--data-dir", dataDir}, src.drArgs()...)
	args = append(args, "--out", bundle, "--passphrase-file", pf)
	path := os.Getenv("PATH")
	if finished {
		pgDump := src.bin("pg_dump")
		if quoted {
			script := "#!/bin/sh\nexec '" + pgDump + "' --quote-all-identifiers \"$@\"\n"
			pgDump = filepath.Join(t.TempDir(), "pg_dump")
			if err := os.WriteFile(pgDump, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		dump := filepath.Join(t.TempDir(), "dump.pgcustom")
		if err := runPgDump(t.Context(), pgDump, src.adminDSN, dump); err != nil {
			t.Fatal(err)
		}
		// Without its last byte it is refused, also where pg_restore is, which lists it and gives no error.
		whole, err := os.ReadFile(dump)
		if err != nil {
			t.Fatal(err)
		}
		short := append(slices.Clone(args), "--pg-dump", src.bin("pg_dump"), "--snapshot-file", damaged(t, whole[:len(whole)-1]))
		if out, err := runDR(t, short...); err == nil || !strings.Contains(err.Error(), "cut short") {
			t.Fatalf("dr backup of a dump without its last byte: %v\n%s", err, out)
		}
		if _, err := os.Stat(bundle); !os.IsNotExist(err) {
			t.Fatalf("the refused backup left a bundle: %v", err)
		}
		args = append(args, "--snapshot-file", dump)
	}
	if noPrograms {
		t.Setenv("PATH", t.TempDir())
	} else {
		args = append(args, "--pg-dump", src.bin("pg_dump"))
	}
	if out, err := runDR(t, args...); err != nil {
		t.Fatalf("dr backup: %v\n%s", err, out)
	}
	t.Setenv("PATH", path)
	out, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, out)
	}
	if strings.Contains(out, "registered-folders") {
		t.Fatalf("the PostgreSQL backup left the whole folder registry out:\n%s", out)
	}
	if !strings.Contains(out, "scratch-folder") {
		t.Fatalf("the manifest does not list the folder registered with backup: false:\n%s", out)
	}

	dst := newPGSplitFixture(t, "fdst", false)
	restoreDir, froot := t.TempDir(), filepath.Join(t.TempDir(), "files")
	rargs := append([]string{"restore", "--data-dir", restoreDir}, dst.drArgs()...)
	rargs = append(rargs, "--pg-restore", dst.bin("pg_restore"), "--in", bundle, "--passphrase-file", pf, "--files-root", froot)
	if out, err := runDR(t, rargs...); err != nil {
		t.Fatalf("dr restore into a clean PostgreSQL target: %v\n%s", err, out)
	}
	for rel, mode := range files {
		p := filepath.Join(froot, "folder-work-folder", filepath.FromSlash(rel))
		body, err := os.ReadFile(p)
		if err != nil || string(body) != "content of "+rel {
			t.Fatalf("%s of the registered folder did not come back from the PostgreSQL backup: %v %q", rel, err, body)
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Fatalf("%s came back with mode %v, want %v", rel, info.Mode().Perm(), mode)
		}
	}
	if _, err := os.Stat(filepath.Join(froot, "folder-scratch-folder")); err == nil {
		t.Fatal("a folder registered with backup: false was carried")
	}
	// The restored database lists the same folders at the same paths as the source.
	want, got := pgRegistry(t, src), pgRegistry(t, dst)
	if len(want) != 2 || !reflect.DeepEqual(got, want) {
		t.Fatalf("the restored folder registry = %q, want the source's %q (work-folder and scratch-folder)", got, want)
	}
}

// TestDRPostgresBackupOfASQLASCIIDump is the review of: a dump in SQL_ASCII
// (a C-locale cluster, or PGCLIENTENCODING=SQL_ASCII, which pg_dump inherits) must
// not refuse the backup. With no folder registered there is nothing to decode; with
// one, its path is the bytes the engine wrote.
func TestDRPostgresBackupOfASQLASCIIDump(t *testing.T) {
	for _, withFolder := range []bool{false, true} {
		name := "no folder registered"
		if withFolder {
			name = "a folder with a non-ASCII path"
		}
		t.Run(name, func(t *testing.T) {
			stampVersion(t)
			src := newPGSplitFixture(t, "fascii", false)
			dataDir := t.TempDir()
			if withFolder {
				pgFolderEstate(t, src, dataDir)
			} else {
				src.seed(t, dataDir)
			}
			dump := filepath.Join(t.TempDir(), "sql_ascii.pgcustom")
			t.Setenv("PGCLIENTENCODING", "SQL_ASCII")
			err := runPgDump(t.Context(), src.bin("pg_dump"), src.adminDSN, dump)
			if uerr := os.Unsetenv("PGCLIENTENCODING"); uerr != nil {
				t.Fatal(uerr)
			}
			if err != nil {
				t.Fatalf("pg_dump in SQL_ASCII: %v", err)
			}
			bundle := filepath.Join(t.TempDir(), "estate.drbundle")
			args := append([]string{"backup", "--data-dir", dataDir}, src.drArgs()...)
			args = append(args, "--pg-dump", src.bin("pg_dump"), "--snapshot-file", dump, "--out", bundle, "--passphrase-file", passphraseFile(t))
			if out, err := runDR(t, args...); err != nil {
				t.Fatalf("dr backup of a SQL_ASCII dump: %v\n%s", err, out)
			}
			out, err := runDR(t, "inspect", "--in", bundle)
			if err != nil {
				t.Fatalf("inspect: %v\n%s", err, out)
			}
			if strings.Contains(out, "registered-folders") {
				t.Fatalf("the backup left the folder registry out:\n%s", out)
			}
			if withFolder && !strings.Contains(out, "folder-work-folder") {
				t.Fatalf("the backup of a SQL_ASCII dump does not carry the registered folder:\n%s", out)
			}
		})
	}
}

// TestDRConsolePostgresBackupListsTheRegisteredFolders is the console's half of
// that defect: the console backup lists its files through the same composition, over
// the dump it has just taken, so a PostgreSQL console backup must list the
// registered folder as a source and not leave the registry out.
func TestDRConsolePostgresBackupListsTheRegisteredFolders(t *testing.T) {
	src := newPGSplitFixture(t, "fcon", false)
	dataDir := t.TempDir()
	work, scratch, _ := pgFolderEstate(t, src, dataDir)

	// The console finds pg_restore beside the pg_dump on PATH, as a server does.
	if src.binDir != "" {
		t.Setenv("PATH", src.binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	dump := filepath.Join(t.TempDir(), "snapshot.pgcustom")
	cmd := exec.Command(src.bin("pg_dump"), "--format=custom", "--no-owner", "--no-privileges", "--file", dump, "--dbname", src.adminDSN) // #nosec G204 -- test-only, fixture-owned operands
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pg_dump: %v\n%s", err, out)
	}

	cfg := consoleDRConfig(bootConfig{DataDir: dataDir}, store.EnginePostgres, nil, nil, nil, nil)
	sources, left, _, err := cfg.TreeSources(t.Context(), dump, nil, nil)
	if err != nil {
		t.Fatalf("TreeSources: %v", err)
	}
	carried := false
	for _, s := range sources {
		if s.Kind == dr.TreeKindFolder && s.Name == "work-folder" && s.Path == work {
			carried = true
		}
		if s.Kind == dr.TreeKindFolder && s.Name == "scratch-folder" {
			t.Fatal("a folder registered with backup: false is listed to be carried")
		}
	}
	if !carried {
		t.Fatalf("the console PostgreSQL backup does not carry the registered folder %q; sources %+v, left out %+v", work, sources, left)
	}
	listed := false
	for _, n := range left {
		if n.Name == "registered-folders" {
			t.Fatalf("the console PostgreSQL backup leaves the whole registry out: %+v", n)
		}
		if n.Kind == dr.TreeKindFolder && n.Name == "scratch-folder" && n.Path == scratch {
			listed = true
		}
	}
	if !listed {
		t.Fatalf("the folder registered with backup: false is not listed as left out: %+v", left)
	}
}
