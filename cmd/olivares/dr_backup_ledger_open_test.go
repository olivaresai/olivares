// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A backup with the engine stopped opens the store to write its entry. Only a store another
// edition wrote names the edition step; a store another process holds, or a damaged one, names
// its own step.
func TestDROfflineBackupNamesTheStepOfWhyTheStoreDidNotOpen(t *testing.T) {
	const editionStep = "run the backup with the olivares of the edition that wrote this store"
	t.Run("another process holds the store", func(t *testing.T) {
		dir := t.TempDir()
		seedDataDir(t, dir)
		db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "olivares.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		for _, stmt := range []string{"PRAGMA journal_mode=DELETE", "BEGIN EXCLUSIVE"} {
			if _, err := conn.ExecContext(context.Background(), stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
		defer func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK") }()
		out, err := runDR(t, "backup", "--data-dir", dir, "--out", filepath.Join(t.TempDir(), "b.drbundle"), "--passphrase-file", l3Passphrase(t))
		if err == nil {
			t.Fatalf("a backup of a store another process holds was not refused:\n%s", out)
		}
		if msg := err.Error(); !strings.Contains(msg, "another olivares is using this store: stop it") || strings.Contains(msg, editionStep) {
			t.Fatalf("the refusal = %v, want the step to stop the other olivares, and not the edition step", err)
		}
	})
	t.Run("the store is damaged", func(t *testing.T) {
		dir := t.TempDir()
		seedDataDir(t, dir)
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			_ = os.Remove(filepath.Join(dir, "olivares.db"+suffix))
		}
		if err := os.WriteFile(filepath.Join(dir, "olivares.db"), []byte(strings.Repeat("not a database ", 512)), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := runDR(t, "backup", "--data-dir", dir, "--out", filepath.Join(t.TempDir(), "b.drbundle"), "--passphrase-file", l3Passphrase(t))
		if err == nil {
			t.Fatalf("a backup of a damaged store was not refused:\n%s", out)
		}
		if msg := err.Error(); !strings.Contains(msg, "olivares dr restore") || strings.Contains(msg, editionStep) {
			t.Fatalf("the refusal = %v, want the restore step, and not the edition step", err)
		}
	})
}
