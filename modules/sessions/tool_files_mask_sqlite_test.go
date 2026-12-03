// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite" // the engine's own SQLite driver
)

// copyFile copies src to dst, as a tool's files are when its process is killed: whatever the
// operating system holds at that moment, with no close and no checkpoint.
func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

// A tool that keeps its store in SQLite with a write-ahead log (OpenCode's opencode.db) and is
// stopped leaves its last commits in the log, each frame under a checksum chained over the
// frames before it. A value in an uncheckpointed frame is masked without breaking the log:
// the log goes into the database first, so after the mask no form of the value is in the
// database or beside it, the database is whole, and every commit is still there, the ones
// after the value's included.
func TestMaskToolFilesKeepsEveryCommitOfAWriteAheadLogDatabase(t *testing.T) {
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: maskFixture}})
	needles := r.maskNeedles()
	since := time.Now().Add(-time.Minute)

	// The tool's live store: a commit that holds the value, then one that does not, both
	// still in the log.
	live := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(live, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA wal_autocheckpoint = 0",
		"CREATE TABLE message (id INTEGER PRIMARY KEY, session TEXT NOT NULL, body TEXT NOT NULL)",
		"CREATE INDEX message_session ON message (session)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if _, err := db.Exec("INSERT INTO message (session, body) VALUES ('ses_1', ?)", `{"tool":"bash","output":"GITHUB_TOKEN=`+maskFixture+`"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO message (session, body) VALUES ('ses_1', 'the later commit')"); err != nil {
		t.Fatal(err)
	}

	// The process is killed: the database and its log are what remains, uncheckpointed.
	home := filepath.Join(t.TempDir(), "opencode")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	stored := filepath.Join(home, "opencode.db")
	copyFile(t, filepath.Join(live, "opencode.db"), stored)
	copyFile(t, filepath.Join(live, "opencode.db-wal"), stored+"-wal")
	_ = db.Close()
	if wal, err := os.ReadFile(stored + "-wal"); err != nil || !bytes.Contains(wal, []byte(maskFixture)) {
		t.Fatalf("the log the tool left does not hold the value (%v): the case is not made", err)
	}

	if _, err := maskToolFiles(context.Background(), toolFiles{roots: []string{home}, homes: []string{home}, since: since}, needles); err != nil {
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
	check, err := sql.Open("sqlite", "file:"+stored)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var integrity string
	if err := check.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity_check = %q, %v; want ok", integrity, err)
	}
	var later, masked int
	if err := check.QueryRow("SELECT count(*) FROM message WHERE body = 'the later commit'").Scan(&later); err != nil || later != 1 {
		t.Fatalf("the commit after the value's is gone (%d rows, %v)", later, err)
	}
	if err := check.QueryRow("SELECT count(*) FROM message WHERE body LIKE '%GITHUB_TOKEN=*%'").Scan(&masked); err != nil || masked != 1 {
		t.Fatalf("the value's own commit is gone, or not masked in place (%d rows, %v)", masked, err)
	}
}
