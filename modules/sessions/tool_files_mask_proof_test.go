// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // the engine's own SQLite driver
)

// A mask that cannot be proven refuses rather than ships. A statement SQLite refuses leaves a
// value where the SQL pass did not reach it, and a byte sweep after it edits a table without its
// index copy, which breaks the database and still leaves a split copy readable. So a store whose
// SQL pass fails, or whose proof fails (integrity_check, each full-text table's integrity check,
// no form of a value found through SQL or full-text search, none left in its bytes), keeps what
// SQLite accepted and is named as unproven; nothing sweeps its bytes, so it stays whole.

// proofFixture is a store with one table, made by stmts, the tool's.
func proofFixture(t *testing.T, stmts ...string) (home, store string) {
	t.Helper()
	home = t.TempDir()
	store = filepath.Join(home, "opencode.db")
	db, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	return home, store
}

// proofOutcome masks home of rowsFixture and returns the error and the store's integrity_check.
func proofOutcome(t *testing.T, home, store string) (string, error) {
	t.Helper()
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: rowsFixture}})
	_, maskErr := maskToolFiles(context.Background(), toolFiles{roots: []string{home}, homes: []string{home}, since: time.Now().Add(-time.Hour)}, r.maskNeedles())
	check, err := sql.Open("sqlite", "file:"+store+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var integrity string
	if err := check.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		t.Fatal(err)
	}
	return integrity, maskErr
}

// A store whose own trigger refuses the UPDATE keeps what SQLite accepted, and no byte sweep
// follows: it is named unproven. (Two values of one length no longer mask to the same bytes, so a
// UNIQUE index takes the mask: TestTwoValuesOfOneLengthNeverMaskToTheSameBytes.)
func TestMaskToolFilesRefusesAStoreThatRefusesTheMask(t *testing.T) {
	home, store := proofFixture(t,
		"CREATE TABLE kv (id INTEGER PRIMARY KEY, k TEXT NOT NULL UNIQUE, body TEXT)",
		"INSERT INTO kv (k, body) VALUES ('key-"+rowsFixture+"', '"+strings.Repeat(rowsFixture+" ", 300)+"')",
		"CREATE TRIGGER kv_kept BEFORE UPDATE ON kv BEGIN SELECT RAISE(ABORT, 'kept as it is'); END",
	)
	integrity, err := proofOutcome(t, home, store)
	if integrity != "ok" {
		t.Fatalf("integrity_check = %q after the mask: a refused SQL pass was followed by a byte sweep", integrity)
	}
	if err == nil || !strings.Contains(err.Error(), "could not be proven") || !strings.Contains(err.Error(), store) {
		t.Fatalf("mask error = %v, want the store named as unproven", err)
	}
}

// A contentless full-text table keeps its tokens only in its index, which no rebuild can redo:
// the value stays searchable, so the store is unproven.
func TestMaskToolFilesRefusesAContentlessFullTextStore(t *testing.T) {
	home, store := proofFixture(t,
		"CREATE VIRTUAL TABLE part_search USING fts5 (body, content='')",
		"INSERT INTO part_search (rowid, body) VALUES (1, 'the tool printed "+rowsFixture+"')",
	)
	integrity, err := proofOutcome(t, home, store)
	if integrity != "ok" {
		t.Fatalf("integrity_check = %q after the mask", integrity)
	}
	if err == nil || !strings.Contains(err.Error(), "could not be proven") || !strings.Contains(err.Error(), store) {
		t.Fatalf("mask error = %v, want the store named as unproven", err)
	}
}

// An unproven store is listed under the engine's data directory for the backup to refuse, with
// no value in the entry; the entry ends when its file is moved out or deleted.
func TestAnUnprovenStoreIsListedUntilItsFileIsGone(t *testing.T) {
	home, store := proofFixture(t,
		"CREATE TABLE kv (id INTEGER PRIMARY KEY, k TEXT NOT NULL UNIQUE)",
		"INSERT INTO kv (k) VALUES ('key-"+rowsFixture+"')",
		"CREATE TRIGGER kv_kept BEFORE UPDATE ON kv BEGIN SELECT RAISE(ABORT, 'kept as it is'); END",
	)
	_, maskErr := proofOutcome(t, home, store)
	dataDir := t.TempDir()
	if failed, err := noteUnprovenMasks(dataDir, "run-7", maskErr, time.Now()); err != nil || failed != 0 {
		t.Fatalf("listing the unproven store: %d not listed, %v", failed, err)
	}
	listed, err := UnprovenToolFiles(dataDir)
	if err != nil || len(listed) != 1 || listed[0].Path != store || listed[0].Run != "run-7" || listed[0].Reason == "" {
		t.Fatalf("listed = %+v, %v; want the store, its session and why", listed, err)
	}
	entries, err := filepath.Glob(filepath.Join(dataDir, unprovenDir, "*"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, %v", entries, err)
	}
	raw, err := os.ReadFile(entries[0])
	if err != nil || strings.Contains(string(raw), rowsFixture) {
		t.Fatalf("the entry holds the value (%v)", err)
	}
	if info, err := os.Stat(entries[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the entry is not private: %v", err)
	}
	if err := os.Remove(store); err != nil {
		t.Fatal(err)
	}
	if listed, err := UnprovenToolFiles(dataDir); err != nil || len(listed) != 0 {
		t.Fatalf("a store that is gone is still listed: %+v, %v", listed, err)
	}
}

// A full-text search's error can repeat a malformed MATCH (FTS3 and FTS4 do), and a value with
// a NUL byte is one: the first part of the value would reach the error, the log and the
// backup's refusal. The engine's SQLite has FTS5 only (a tool's FTS3 or FTS4 table cannot be
// rebuilt here, so its store is unproven before any search). An error of the scan for values
// names the file and the table, never SQLite's text.
func TestTheProofOfAMaskNeverRepeatsAValueInItsError(t *testing.T) {
	const lead = "ghpNULLEADPART0123456789"
	value := lead + "\x00" + "TAILPART9876543210"
	home, store := proofFixture(t, "CREATE VIRTUAL TABLE notes USING fts5 (body)")
	db, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO notes (body) VALUES (?)", "the tool printed "+value); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: value}})
	_, maskErr := maskToolFiles(context.Background(), toolFiles{roots: []string{home}, homes: []string{home}, since: time.Now().Add(-time.Hour)}, r.maskNeedles())
	if maskErr != nil && (strings.Contains(maskErr.Error(), lead[:12]) || strings.Contains(maskErr.Error(), "TAILPART")) {
		t.Fatalf("the error of the mask repeats a part of the value: %q", maskErr.Error())
	}
	for _, u := range unprovenMasks(maskErr) {
		if strings.Contains(u.Error(), lead[:12]) {
			t.Fatalf("the unproven entry's reason repeats a part of the value")
		}
	}
}

// A folder past a link the session made out of its home is not masked (openToolDir): it is
// unproven, listed, and a backup refuses while it is there.
func TestAFolderPastALinkOutOfTheHomeIsListedUnproven(t *testing.T) {
	home, outside, work := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(home, ".local")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "share", "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: rowsFixture}})
	tf := toolFilesOf(providerDriverOpenCode, LaunchSpec{Dir: work, Env: []EnvVar{{Name: "HOME", Value: home}}}, time.Now().Add(-time.Hour))
	_, maskErr := maskToolFiles(context.Background(), tf, r.maskNeedles())
	dataDir := t.TempDir()
	if _, err := noteUnprovenMasks(dataDir, "run-9", maskErr, time.Now()); err != nil {
		t.Fatal(err)
	}
	listed, err := UnprovenToolFiles(dataDir)
	want := filepath.Join(home, ".local", "share", "opencode")
	found := false
	for _, u := range listed {
		found = found || (u.Path == want && u.Run == "run-9")
	}
	if err != nil || !found {
		t.Fatalf("listed = %+v, %v; want %s of run-9 among them", listed, err, want)
	}
}
