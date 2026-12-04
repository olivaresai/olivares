// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // the engine's own SQLite driver
)

// rowsFixture is a value made of letters and digits only: one token to a full-text index.
const rowsFixture = "ghpHANDEDtoTHISsessionONLY0123456789abcd"

// SQLite does not keep a value as one run of bytes everywhere: a long row spills into
// overflow pages, each beginning with a 4-byte pointer, so a value can lie across two of them;
// an index and a full-text index keep it split and prefix-compressed in their b-trees. A raw
// sweep of the file's bytes misses those. The tool's database is masked through SQL first:
// every value of every table changed in place, the full-text indexes rebuilt from it, the
// indexes rebuilt, the file rewritten (VACUUM, secure_delete on); the raw sweep stays as the
// last check. After it no form of the value is in any file, the database is whole (and so are
// its full-text indexes), and every commit is kept.
func TestMaskToolFilesMasksAValueSQLiteSplitAcrossPagesAndIndexes(t *testing.T) {
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: rowsFixture}})
	needles := r.maskNeedles()
	home := t.TempDir()
	store := filepath.Join(home, "opencode.db")
	db, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	// The value at every offset of a long row: some occurrence lies across the 4-byte pointer
	// that begins each overflow page.
	long := strings.Repeat(rowsFixture+"_", 1200)
	for _, stmt := range []string{
		"PRAGMA journal_mode = WAL",
		"CREATE TABLE part (id INTEGER PRIMARY KEY, session TEXT NOT NULL, data BLOB, body TEXT NOT NULL)",
		"CREATE INDEX part_body ON part (body)",
		"CREATE VIRTUAL TABLE part_search USING fts5 (body)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for _, row := range []struct {
		body string
		data []byte
	}{
		{"the tool printed " + rowsFixture, []byte("blob " + rowsFixture)},
		{long, nil},
		{"the later commit", nil},
	} {
		if _, err := db.Exec("INSERT INTO part (session, data, body) VALUES ('ses_1', ?, ?)", row.data, row.body); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO part_search (body) VALUES (?)", row.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := maskToolFiles(context.Background(), toolFiles{roots: []string{home}, homes: []string{home}, since: time.Now().Add(-time.Hour)}, needles); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"opencode.db", "opencode.db-wal", "opencode.db-shm", "opencode.db-journal"} {
		raw, err := os.ReadFile(filepath.Join(home, name))
		if err != nil {
			continue
		}
		for _, n := range needles {
			if bytes.Contains(raw, n) {
				t.Fatalf("%s still holds a form of the value", name)
			}
		}
	}
	check, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var integrity string
	if err := check.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity_check = %q, %v; want ok", integrity, err)
	}
	if _, err := check.Exec("INSERT INTO part_search (part_search) VALUES ('integrity-check')"); err != nil {
		t.Fatalf("the full-text index is not whole: %v", err)
	}
	var holding, found, rows, later int
	if err := check.QueryRow("SELECT count(*) FROM part WHERE instr(body, ?) > 0 OR instr(CAST(data AS TEXT), ?) > 0", rowsFixture, rowsFixture).Scan(&holding); err != nil || holding != 0 {
		t.Fatalf("%d rows still hold the value (%v): SQLite kept it where the raw bytes were split", holding, err)
	}
	if err := check.QueryRow("SELECT count(*) FROM part_search WHERE part_search MATCH ?", `"`+rowsFixture+`"`).Scan(&found); err != nil || found != 0 {
		t.Fatalf("the full-text index still finds the value in %d rows (%v)", found, err)
	}
	if err := check.QueryRow("SELECT count(*), sum(body = 'the later commit') FROM part").Scan(&rows, &later); err != nil || rows != 3 || later != 1 {
		t.Fatalf("the table holds %d rows (%d later) after the mask (%v), want every commit", rows, later, err)
	}
}

// A tool's own trigger can copy a row's old value elsewhere when the mask changes the row: a
// history table written by an UPDATE trigger, created before the table it watches, receives
// the value after its own turn has passed. The mask goes over the tables again until a pass
// changes nothing, so the copy is masked too.
func TestMaskToolFilesMasksAValueATriggerCopiesDuringTheMask(t *testing.T) {
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: rowsFixture}})
	needles := r.maskNeedles()
	home := t.TempDir()
	store := filepath.Join(home, "state.db")
	db, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	long := strings.Repeat(rowsFixture+"_", 1200)
	for _, stmt := range []string{
		"CREATE TABLE history (id INTEGER PRIMARY KEY, old TEXT NOT NULL)",
		"CREATE TABLE message (id INTEGER PRIMARY KEY, body TEXT NOT NULL)",
		"CREATE TRIGGER message_history AFTER UPDATE OF body ON message BEGIN INSERT INTO history (old) VALUES (old.body); END",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if _, err := db.Exec("INSERT INTO message (body) VALUES (?)", long); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := maskToolFiles(context.Background(), toolFiles{roots: []string{home}, homes: []string{home}, since: time.Now().Add(-time.Hour)}, needles); err != nil {
		t.Fatal(err)
	}

	check, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var holding, copies int
	if err := check.QueryRow("SELECT (SELECT count(*) FROM message WHERE instr(body, ?1) > 0) + (SELECT count(*) FROM history WHERE instr(old, ?1) > 0), (SELECT count(*) FROM history)", rowsFixture).Scan(&holding, &copies); err != nil {
		t.Fatal(err)
	}
	if holding != 0 {
		t.Fatalf("%d rows still hold the value after the mask (%d copies the trigger wrote)", holding, copies)
	}
	if copies == 0 {
		t.Fatal("the tool's trigger wrote no copy: the case is not exercised")
	}
}
