// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite" // the engine's own SQLite driver

	"github.com/olivaresai/olivares/core/dr"
)

// A backup taken while a session runs: what it carries of the
// tool's own files is a copy, masked of every value the launch handed, and the live files are
// never written. The tool's transcript is copied and masked; its SQLite store, held open and
// committing in WAL mode, is carried as a consistent copy, masked, in the place of the database
// and its log. After the backup the live files are byte-identical and the tool writes on; the
// copies hold no form of the value, and the database's copy is whole, with every commit.
func TestABackupDuringASessionCarriesMaskedCopiesAndLeavesTheLiveFiles(t *testing.T) {
	config := runningToolConfigDir(t)

	// The running tool's files: its transcript, and its store with the value in a frame of the
	// log and a later commit, held open as the tool holds it.
	transcript := filepath.Join(config, "projects", "-work", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte(`{"type":"user","message":{"content":[{"type":"tool_result","content":"GITHUB_TOKEN=`+secretCanary+`"}]}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(config, "store.db")
	tool, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	defer tool.Close()
	tool.SetMaxOpenConns(1)
	for _, stmt := range []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA wal_autocheckpoint = 0",
		"CREATE TABLE message (id INTEGER PRIMARY KEY, body TEXT NOT NULL)",
	} {
		if _, err := tool.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if _, err := tool.Exec("INSERT INTO message (body) VALUES (?)", `{"output":"GITHUB_TOKEN=`+secretCanary+`"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Exec("INSERT INTO message (body) VALUES ('the later commit')"); err != nil {
		t.Fatal(err)
	}
	live := map[string][]byte{}
	for _, path := range []string{transcript, store, store + "-wal"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		live[path] = raw
	}
	if !bytes.Contains(live[store+"-wal"], []byte(secretCanary)) {
		t.Fatal("the store's log does not hold the value: the case is not made")
	}

	needles := newSecretRedactor([]SecretEnvRef{{Env: "GITHUB_TOKEN", Secret: "env/github"}}, []EnvVar{{Name: "GITHUB_TOKEN", Value: secretCanary}}).maskNeedles()
	scratch := t.TempDir()
	// One masker for the whole backup, as the backup has: it knows which databases it copied.
	masker := NewBackupMasker([][]byte{[]byte(secretCanary)})
	judged := func(path string) dr.TreeSubstitute {
		t.Helper()
		held, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		sub, err := masker.Copy(path, folderRoot(t, path), filepath.Base(path), held, scratch)
		if err != nil {
			t.Fatalf("what the backup carries of %s: %v", filepath.Base(path), err)
		}
		return sub
	}
	carried := func(path string) (string, bool) {
		t.Helper()
		sub := judged(path)
		return sub.File, sub.Omit
	}

	// The transcript is masked as it streams into the bundle: no copy, at its own length.
	sub := judged(transcript)
	if sub.Omit || sub.File != "" || sub.Through == nil {
		t.Fatal("the backup does not mask the running tool's transcript as it streams")
	}
	held, err := os.Open(transcript)
	if err != nil {
		t.Fatal(err)
	}
	var streamed bytes.Buffer
	if _, err := sub.Through(held, int64(len(live[transcript])), &streamed); err != nil {
		t.Fatal(err)
	}
	_ = held.Close()
	raw := streamed.Bytes()
	for _, n := range needles {
		if bytes.Contains(raw, n) {
			t.Fatal("the transcript as the backup carries it holds a form of the value")
		}
	}
	if len(raw) != len(live[transcript]) || !json.Valid(bytes.TrimSpace(raw)) {
		t.Fatal("the transcript as the backup carries it is not the transcript masked in place")
	}
	copied, omitted := carried(store)
	if omitted || copied == "" {
		t.Fatal("the backup carries the running tool's store as it is, not a consistent masked copy")
	}
	// The walk meets the store before its log (sorted names): the log is then left out.
	if _, omitted := carried(store + "-wal"); !omitted {
		t.Fatal("the backup carries the store's log beside the store's copy")
	}
	raw, err = os.ReadFile(copied)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range needles {
		if bytes.Contains(raw, n) {
			t.Fatal("the store's copy holds a form of the value")
		}
	}
	restored, err := sql.Open("sqlite", "file:"+copied+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var integrity string
	var rows, later int
	if err := restored.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("the store's copy: integrity_check = %q, %v", integrity, err)
	}
	if err := restored.QueryRow("SELECT count(*), sum(body = 'the later commit') FROM message").Scan(&rows, &later); err != nil || rows != 2 || later != 1 {
		t.Fatalf("the store's copy holds %d rows (%d later), %v; want both commits", rows, later, err)
	}

	// The live files were never written, and the tool writes on.
	for path, before := range live {
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(after, before) {
			t.Fatalf("the backup changed the running tool's %s (%v)", filepath.Base(path), err)
		}
	}
	if _, err := tool.Exec("INSERT INTO message (body) VALUES ('written after the backup')"); err != nil {
		t.Fatalf("the tool cannot write on after the backup: %v", err)
	}
	if err := tool.QueryRow("SELECT count(*) FROM message").Scan(&rows); err != nil || rows != 3 {
		t.Fatalf("the tool's store holds %d rows after its next commit (%v), want 3", rows, err)
	}
}

// The backup's copy of a running session's store is masked as an ended session's store is
// (maskSQLiteRows): a value SQLite split across overflow pages of a long row, or kept in an
// index or a full-text index, is masked too. The copy holds no form of it, is whole (and so
// is its full-text index), and keeps every commit; the live store is never written.
func TestABackupCopyOfARunningSessionsStoreMasksWhatSQLiteSplit(t *testing.T) {
	config := runningToolConfigDir(t)
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(config, "opencode.db")
	tool, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	defer tool.Close()
	tool.SetMaxOpenConns(1)
	for _, stmt := range []string{
		"PRAGMA journal_mode = WAL",
		"CREATE TABLE part (id INTEGER PRIMARY KEY, body TEXT NOT NULL)",
		"CREATE INDEX part_body ON part (body)",
		"CREATE VIRTUAL TABLE part_search USING fts5 (body)",
	} {
		if _, err := tool.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for _, body := range []string{strings.Repeat(rowsFixture+"_", 1200), "the later commit"} {
		if _, err := tool.Exec("INSERT INTO part (body) VALUES (?)", body); err != nil {
			t.Fatal(err)
		}
		if _, err := tool.Exec("INSERT INTO part_search (body) VALUES (?)", body); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(store)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	sub, err := NewBackupMasker([][]byte{[]byte(rowsFixture)}).Copy(store, folderRoot(t, store), filepath.Base(store), held, t.TempDir())
	if err != nil || sub.File == "" {
		t.Fatalf("the backup carries the running tool's store as it is (%v)", err)
	}
	raw, err := os.ReadFile(sub.File)
	if err != nil {
		t.Fatal(err)
	}
	needles := newSecretRedactor([]SecretEnvRef{{Env: "GITHUB_TOKEN", Secret: "env/github"}}, []EnvVar{{Name: "GITHUB_TOKEN", Value: rowsFixture}}).maskNeedles()
	for _, n := range needles {
		if bytes.Contains(raw, n) {
			t.Fatal("the store's copy holds a form of the value")
		}
	}
	copied, err := sql.Open("sqlite", "file:"+sub.File)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	var integrity string
	var holding, found, rows int
	if err := copied.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("the store's copy: integrity_check = %q, %v", integrity, err)
	}
	if _, err := copied.Exec("INSERT INTO part_search (part_search) VALUES ('integrity-check')"); err != nil {
		t.Fatalf("the copy's full-text index is not whole: %v", err)
	}
	if err := copied.QueryRow("SELECT count(*) FROM part WHERE instr(body, ?) > 0", rowsFixture).Scan(&holding); err != nil || holding != 0 {
		t.Fatalf("%d rows of the copy still hold the value (%v)", holding, err)
	}
	if err := copied.QueryRow("SELECT count(*) FROM part_search WHERE part_search MATCH ?", `"`+rowsFixture+`"`).Scan(&found); err != nil || found != 0 {
		t.Fatalf("the copy's full-text index still finds the value in %d rows (%v)", found, err)
	}
	if err := copied.QueryRow("SELECT count(*) FROM part").Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("the copy holds %d rows (%v), want every commit", rows, err)
	}
	if after, err := os.ReadFile(store); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("the backup wrote the running tool's store (%v)", err)
	}
}

// runningToolConfigDir starts a session using only Community-shipped test harnesses and returns
// its CLAUDE_CONFIG_DIR so the backup tests run identically in both dev and Community exports.
func runningToolConfigDir(t *testing.T) string {
	t.Helper()
	fr := &fakeRunner{}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()))
	stopModuleAtCleanup(t, m)
	if _, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
		Actor: actorU, ActorKind: actorKindU,
	}); err != nil {
		t.Fatal(err)
	}
	config, ok := specEnvValue(fr.lastSpec(), "CLAUDE_CONFIG_DIR")
	if !ok || config == "" {
		t.Fatal("the launch names no configuration home")
	}
	return config
}

// folderRoot is the backup walk's handle on the folder of path.
func folderRoot(t *testing.T, path string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}
