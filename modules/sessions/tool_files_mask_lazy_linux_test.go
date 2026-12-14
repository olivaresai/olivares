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
	"testing"
	"time"
)

// SQLite opens a store's -wal, -shm and -journal lazily, by path, at its first read: a folder
// swapped for a link between the store's open and that read carried the checkpoint, which
// truncates the -wal, to another tool's log outside the session's home. SQLite never opens a
// path in the tool's folder: the store is settled and masked on a private copy taken through
// the folder's root, and written back through the same descriptors. What lies past such a
// link stays byte-identical.
func TestMaskToolFilesNeverFollowsAFolderSwappedBeforeSQLiteReads(t *testing.T) {
	const value = "ghpHANDEDtoTHISsessionONLY0123456789abcd"
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: value}})
	home, outside, work, scratch := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	folder := filepath.Join(home, ".local", "share", "opencode")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	walStore := func(t *testing.T, path string, keep func()) {
		t.Helper()
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		for _, stmt := range []string{"PRAGMA journal_mode = WAL", "PRAGMA wal_autocheckpoint = 0",
			"CREATE TABLE part (id INTEGER PRIMARY KEY, body TEXT)", "INSERT INTO part (body) VALUES ('" + value + "')"} {
			if _, err := db.Exec(stmt); err != nil {
				t.Fatal(err)
			}
		}
		if keep != nil {
			keep()
		}
	}
	walStore(t, filepath.Join(folder, "opencode.db"), nil)
	// Another tool's live store outside: the database, its log, with commits not yet
	// checkpointed, and its shared-memory index, taken while its connection is open.
	walStore(t, filepath.Join(scratch, "other.db"), func() {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			raw, err := os.ReadFile(filepath.Join(scratch, "other.db"+suffix))
			if err != nil || len(raw) == 0 {
				t.Fatalf("the other store's file %q holds nothing (%v)", suffix, err)
			}
			if err := os.WriteFile(filepath.Join(outside, "opencode.db"+suffix), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	})
	snapshot := func() map[string][]byte {
		files := map[string][]byte{}
		entries, _ := os.ReadDir(outside)
		for _, e := range entries {
			files[e.Name()], _ = os.ReadFile(filepath.Join(outside, e.Name()))
		}
		return files
	}
	before := snapshot()
	ran := false
	beforeSQLiteRead = func() {
		// One swap: the moved folder lies in the XDG home, which the mask reads after, and is
		// masked there (where it now is) without another swap.
		if ran {
			return
		}
		ran = true
		if err := os.Rename(folder, folder+".moved"); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(outside, folder); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { beforeSQLiteRead = nil })

	tf := toolFilesOf(providerDriverOpenCode, LaunchSpec{Dir: work, Env: []EnvVar{{Name: "HOME", Value: home}}}, time.Now().Add(-time.Hour))
	_, maskErr := maskToolFiles(context.Background(), tf, r.maskNeedles())
	t.Logf("mask error: %v", maskErr)
	if !ran {
		t.Fatal("the swap never ran: SQLite never opened the store")
	}

	after := snapshot()
	if len(after) != len(before) {
		t.Fatalf("files past the swapped folder: %d before, %d after: SQLite created one there", len(before), len(after))
	}
	for name, raw := range before {
		if !bytes.Equal(after[name], raw) {
			t.Fatalf("%s past the swapped folder changed (%d bytes, was %d)", name, len(after[name]), len(raw))
		}
	}
}
