// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions"
)

// A mask that cannot be proven refuses rather than ships: while a file of a tool whose mask is
// unproven is in the data directory, `dr backup` writes nothing and names the file, the session
// and the step; once the file is moved out or deleted, the backup goes on.
func TestABackupRefusesWhileAToolFileIsUnproven(t *testing.T) {
	src := t.TempDir()
	seedDataDir(t, src)
	store := filepath.Join(src, "profile-homes", "p1", "opencode", "opencode.db")
	if err := os.MkdirAll(filepath.Dir(store), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store, []byte("SQLite format 3\x00 a store whose mask was refused"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The entry as the sessions module lists it when a session's end could not prove the mask.
	raw, err := json.Marshal(sessions.UnprovenToolFile{Path: store, Run: "run-7", Reason: "table kv, column k: UNIQUE constraint failed: kv.k", At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "mask-unproven"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "mask-unproven", "entry.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	pf := passphraseFile(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if err == nil || !strings.Contains(err.Error(), store) || !strings.Contains(err.Error(), "run-7") || !strings.Contains(err.Error(), "Move each file out of the data directory or delete it") {
		t.Fatalf("backup with an unproven tool store = %v\n%s; want refused naming the store, the session and the step", err, out)
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("a refused backup wrote its bundle (%v)", err)
	}

	if err := os.Remove(store); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup once the unproven store is gone: %v\n%s", err, out)
	}
	if left, _ := os.ReadDir(filepath.Join(src, "mask-unproven")); len(left) != 0 {
		t.Fatalf("the entry of a file that is gone was kept: %d entries", len(left))
	}
}
