// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// drStoreContent is every row of every table of the SQLite database at path, as a program that
// opens it reads it, with the log beside it if there is one.
func drStoreContent(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	column := func(q string) []string {
		rows, err := db.Query(q)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		defer func() { _ = rows.Close() }()
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for rows.Next() {
			values, ptrs := make([]any, len(cols)), make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%q", values))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		slices.Sort(out)
		return out
	}
	var out []string
	tables, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var names []string
	for tables.Next() {
		var name string
		if err := tables.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := tables.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		out = append(out, name)
		out = append(out, column(`SELECT * FROM "`+strings.ReplaceAll(name, `"`, `""`)+`"`)...)
	}
	return strings.Join(out, "\n")
}

// leaveHotJournal starts a transaction on the database at path, which keeps the default rollback
// journal, and leaves it open until the test ends with the pages it changed already on disk: a copy of
// the files is what a server killed there leaves, and SQLite writes the journal's pages back over
// whatever database it finds beside it. update is one statement that changes rows, with a big value.
func leaveHotJournal(t *testing.T, path, update string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{`PRAGMA cache_size = 1`, `BEGIN IMMEDIATE`, update} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	magic := make([]byte, 8)
	f, err := os.Open(path + "-journal")
	if err != nil {
		t.Fatalf("the open transaction left no journal: %v", err)
	}
	defer func() { _ = f.Close() }()
	if _, err := io.ReadFull(f, magic); err != nil || string(magic) != "\xd9\xd5\x05\xf9\x20\xa1\x63\xd7" {
		t.Fatalf("the journal of the open transaction is not hot: %x, %v", magic, err)
	}
}

// checkForcedRestoreOverACrashedStore backs up a server whose data directory holds the store file of
// entry, and restores it with --force over a server that was killed with a store of its own there, its
// changes still in the log beside it (a write-ahead log, or the journal of an unfinished transaction,
// as the store's own mode leaves it); and once more over what a restore killed after it set that log
// aside leaves. Either way the store holds the backup's rows alone. seed writes the store under a data
// directory, with rows that name label, and keeps it open until the test ends; for "crashed" it must
// leave a log beside it.
func checkForcedRestoreOverACrashedStore(t *testing.T, entry, file string, seed func(t *testing.T, dataDir, label string)) {
	t.Helper()
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	rel := filepath.Join(entry, filepath.FromSlash(file))
	src := t.TempDir()
	seedDataDir(t, src)
	seed(t, src, "backup")
	want := drStoreContent(t, filepath.Join(src, rel))
	pf := drEntriesPassphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	for _, killed := range []bool{false, true} {
		t.Run(fmt.Sprintf("%s after a killed restore %v", entry, killed), func(t *testing.T) {
			running, dst := t.TempDir(), t.TempDir()
			seed(t, running, "crashed")
			seedDataDir(t, dst)
			if err := os.RemoveAll(filepath.Join(dst, entry)); err != nil {
				t.Fatal(err)
			}
			if err := os.CopyFS(filepath.Join(dst, entry), os.DirFS(filepath.Join(running, entry))); err != nil {
				t.Fatal(err)
			}
			db := filepath.Join(dst, rel)
			var logs []string
			for _, side := range []string{"-wal", "-shm", "-journal"} {
				if info, err := os.Stat(db + side); err == nil && info.Size() > 0 {
					logs = append(logs, side)
				}
			}
			if !slices.Contains(logs, "-wal") && !slices.Contains(logs, "-journal") {
				t.Fatalf("the killed server left no log beside its store, so the test proves nothing: %v", logs)
			}
			if killed {
				if err := dr.MarkRestoreInProgress(dst, filepath.Base(bundle)); err != nil {
					t.Fatal(err)
				}
				for _, side := range logs {
					if err := os.Rename(db+side, db+side+".pre-restore-20260101-000000"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
				"--files-root", filepath.Join(t.TempDir(), "files"), "--force", "--operator", "IT", "--reason", "restore over a crashed server"); err != nil {
				t.Fatalf("restore: %v\n%s", err, out)
			}
			for _, side := range []string{"-wal", "-shm", "-journal"} {
				if _, err := os.Lstat(db + side); err == nil {
					t.Errorf("%s%s of the crashed server is beside the restored store", rel, side)
				}
			}
			if got := drStoreContent(t, db); got != want {
				t.Errorf("%s does not hold the backup's rows alone (it holds the crashed server's: %v)", rel, strings.Contains(got, "crashed"))
			}
			if err := dr.CheckRestoreInProgress(dst); err != nil {
				t.Errorf("the completed restore left its marker: %v", err)
			}
		})
	}
}

// seedSettingsStore is a seed of checkForcedRestoreOverACrashedStore for the store file of entry, in
// SQLite's journal mode mode: WAL, or DELETE, its default.
func seedSettingsStore(entry, file, mode string) func(*testing.T, string, string) {
	return func(t *testing.T, dataDir, label string) {
		t.Helper()
		path := filepath.Join(dataDir, entry, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		db.SetMaxOpenConns(1)
		for _, q := range []string{`PRAGMA journal_mode = ` + mode, `PRAGMA wal_autocheckpoint = 0`,
			`CREATE TABLE settings (id INTEGER PRIMARY KEY, value TEXT NOT NULL)`} {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		for i := range 50 {
			if _, err := db.Exec(`INSERT INTO settings (value) VALUES (?)`, fmt.Sprintf("%s %d", label, i)); err != nil {
				t.Fatal(err)
			}
		}
		if mode != "WAL" && label == "crashed" {
			leaveHotJournal(t, path, `UPDATE settings SET value = 'unfinished ' || hex(randomblob(20000))`)
		}
	}
}

// A server that was killed left its stores' logs in the data directory, and a restore with --force
// left them beside the stores it restored: SQLite replayed them at the next start, so nodes, tokens
// and settings were not the backup's, and nothing said so. The store an edition declares
// (store.OutsidePresence) and a tool's own database are both covered.
func TestAForcedRestoreIsNotReadWithACrashedServersLog(t *testing.T) {
	t.Run("a store the census declares", func(t *testing.T) {
		withDeclaredStoreEdition(t, "declared-store", "declared.db")
		checkForcedRestoreOverACrashedStore(t, "declared-store", "declared.db", seedSettingsStore("declared-store", "declared.db", "WAL"))
	})
	t.Run("a declared store with a rollback journal", func(t *testing.T) {
		withDeclaredStoreEdition(t, "declared-store", "declared.db")
		checkForcedRestoreOverACrashedStore(t, "declared-store", "declared.db", seedSettingsStore("declared-store", "declared.db", "DELETE"))
	})
	t.Run("a tool's own database", func(t *testing.T) {
		const file = "person-1/.local/share/opencode/opencode.db"
		checkForcedRestoreOverACrashedStore(t, "profile-homes", file, seedSettingsStore("profile-homes", file, "WAL"))
	})
}
