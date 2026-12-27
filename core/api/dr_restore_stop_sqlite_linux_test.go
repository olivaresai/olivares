// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// settingsDatabase writes a closed SQLite database at path with 40 rows of label.
func settingsDatabase(t *testing.T, path, label string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE settings (id INTEGER PRIMARY KEY, value TEXT NOT NULL, pad BLOB NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	for range 40 {
		if _, err := db.Exec("INSERT INTO settings (value, pad) VALUES (?, randomblob(5000))", label); err != nil {
			t.Fatal(err)
		}
	}
}

// killedProgramsDatabase replaces the database at path with what a program killed there leaves: 40 rows
// of «live», which only the database and the log beside it (side) hold together. With a write-ahead
// log, some rows are in the log alone; with the rollback journal, the database is half overwritten.
func killedProgramsDatabase(t *testing.T, path, side string) {
	t.Helper()
	work := filepath.Join(t.TempDir(), "live.db")
	settingsDatabase(t, work, "live")
	db, err := sql.Open("sqlite", work)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	steps := []string{"PRAGMA cache_size = 1", "BEGIN IMMEDIATE", "UPDATE settings SET value = 'unfinished', pad = randomblob(9000)"}
	if side == "-wal" {
		steps = []string{"PRAGMA journal_mode = WAL", "PRAGMA wal_autocheckpoint = 0", "DELETE FROM settings WHERE id > 15", "PRAGMA wal_checkpoint(TRUNCATE)",
			"INSERT INTO settings (value, pad) WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 25) SELECT 'live', randomblob(5000) FROM n"}
	}
	for _, q := range steps {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, s := range append([]string{""}, dr.SQLiteSides...) {
		b, err := os.ReadFile(work + s)
		if (s == "" || s == side) && (err != nil || len(b) == 0) {
			t.Fatalf("the killed program left no %q file: %v", s, err)
		}
		if err != nil {
			continue
		}
		if err := os.WriteFile(path+s, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// settingsRows is the rows of the database at path for label, and of any other, as the next program
// that opens it reads them.
func settingsRows(t *testing.T, path, label string) (of, others int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var check string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&check); err != nil || check != "ok" {
		t.Errorf("%s is damaged: %q %v", filepath.Base(path), check, err)
	}
	if err := db.QueryRow("SELECT count(*) FILTER (WHERE value = ?1), count(*) FILTER (WHERE value <> ?1) FROM settings", label).Scan(&of, &others); err != nil {
		t.Errorf("read %s: %v", filepath.Base(path), err)
	}
	return of, others
}

// A console restore writes over a registered folder file by file, and sets a database aside with the
// log a killed program left beside it. When the restore was cut short, the next start put the database
// back and not its log: the rows only the log held were lost, or the database was left half written,
// and the start said that the state before the restore was back. The log may also be written after the
// restore noted what the folder held, and the bundle may bring one of the same name.
func TestTheStartAfterACutConsoleRestorePutsADatabaseBackWithItsLog(t *testing.T) {
	for _, side := range []string{"-wal", "-journal"} {
		for _, tc := range []struct {
			name           string
			late, bringsIt bool
		}{{name: "there before"}, {name: "written after the journal", late: true}, {name: "and one in the bundle", bringsIt: true}} {
			t.Run(side[1:]+" "+tc.name, func(t *testing.T) {
				folder := filepath.Join(t.TempDir(), "docs")
				if err := os.MkdirAll(folder, 0o755); err != nil {
					t.Fatal(err)
				}
				db := filepath.Join(folder, "app.db")
				settingsDatabase(t, db, "backup")
				if tc.bringsIt {
					if err := os.WriteFile(db+side, []byte("the bundle's own"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				bundle, _ := buildTestBundleWithTrees(t, "correct horse battery staple",
					[]dr.TreeSource{{Kind: dr.TreeKindFolder, Name: "docs", Path: folder}})
				crash := func() {
					for _, s := range append([]string{""}, dr.SQLiteSides...) {
						if err := os.RemoveAll(db + s); err != nil {
							t.Fatal(err)
						}
					}
					killedProgramsDatabase(t, db, side)
				}
				var before string
				if !tc.late {
					crash()
					before = folderState(t, folder)
				}
				dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", func(at string) {
					if tc.late && at == "journaled" {
						crash()
						before = folderState(t, folder)
					}
				})
				if !reached || before == "" {
					t.Fatalf("the restore never reached the files_restored boundary (%t)", reached)
				}
				if folderState(t, folder) == before {
					t.Fatal("the restore wrote nothing in the folder, so the test proves nothing")
				}
				if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
					t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
				}
				if after := folderState(t, folder); after != before {
					t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
				}
				if live, others := settingsRows(t, db, "live"); live != 40 || others != 0 {
					t.Errorf("the database holds %d rows of this server's and %d others, want its 40", live, others)
				}
			})
		}
	}
}
