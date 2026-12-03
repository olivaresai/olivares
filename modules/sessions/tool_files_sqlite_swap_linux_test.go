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
)

// A store swapped, once it is opened through its folder's root and before its private copy is
// taken, for a link to another tool's store or for another file: neither is written nor
// replaced. The name no longer names the database the copy was taken from, so nothing is put
// in its place, and the store is refused, named.
func TestMaskToolFilesNeverWritesAStoreSwappedInAfterItIsOpened(t *testing.T) {
	const value = "ghpHANDEDtoTHISsessionONLY0123456789abcd"
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: value}})
	makeStore := func(t *testing.T, path string) {
		t.Helper()
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, stmt := range []string{"PRAGMA journal_mode = WAL", "CREATE TABLE part (id INTEGER PRIMARY KEY, body TEXT)", "INSERT INTO part (body) VALUES ('" + value + "')"} {
			if _, err := db.Exec(stmt); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, swap := range []string{"for a link to another tool's store", "for another file"} {
		t.Run(strings.ReplaceAll(swap, " ", "_"), func(t *testing.T) {
			home, outside, work := t.TempDir(), t.TempDir(), t.TempDir()
			folder := filepath.Join(home, ".local", "share", "opencode")
			if err := os.MkdirAll(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			store := filepath.Join(folder, "opencode.db")
			makeStore(t, store)
			other := filepath.Join(outside, "opencode.db")
			makeStore(t, other)
			before, err := os.ReadFile(other)
			if err != nil {
				t.Fatal(err)
			}
			beforeSQLiteOpen = func() {
				if err := os.Rename(store, store+".aside"); err != nil {
					t.Error(err)
				}
				if swap == "for another file" {
					if err := os.Rename(other, store); err != nil {
						t.Error(err)
					}
					other = store
					return
				}
				if err := os.Symlink(other, store); err != nil {
					t.Error(err)
				}
			}
			t.Cleanup(func() { beforeSQLiteOpen = nil })

			tf := toolFilesOf(providerDriverOpenCode, LaunchSpec{Dir: work, Env: []EnvVar{{Name: "HOME", Value: home}}}, time.Now().Add(-time.Hour))
			_, maskErr := maskToolFiles(context.Background(), tf, r.maskNeedles())

			if after, err := os.ReadFile(other); err != nil || !bytes.Equal(after, before) {
				t.Fatalf("SQLite wrote the file swapped in %s (%v)", swap, err)
			}
			if maskErr == nil || !strings.Contains(maskErr.Error(), store) {
				t.Fatalf("mask error = %v, want the swapped store refused and named", maskErr)
			}
		})
	}
}
