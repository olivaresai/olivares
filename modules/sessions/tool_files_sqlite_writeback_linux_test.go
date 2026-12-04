// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A crash while the masked store is put in place loses nothing: stopped after any step of the
// write-back, the tool's store opens whole (integrity_check ok, every row there) and is either
// the old store, with the commits its log still held, or the masked one, never a torn one.
func TestAWriteBackStoppedAtAnyStepLeavesTheOldStoreOrTheMaskedOne(t *testing.T) {
	const value = "ghpHANDEDtoTHISsessionONLY0123456789abcd"
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: value}})
	for _, c := range []struct {
		stop   string
		masked bool
	}{
		{"settled written", false},
		{"settled in place", false},
		{"sidecars removed", false},
		{"masked written", false},
		{"masked in place", true},
	} {
		t.Run(strings.ReplaceAll(c.stop, " ", "_"), func(t *testing.T) {
			home, work, scratch := t.TempDir(), t.TempDir(), t.TempDir()
			folder := filepath.Join(home, ".local", "share", "opencode")
			if err := os.MkdirAll(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			store := filepath.Join(folder, "opencode.db")
			// The tool's store as it ended: commits still in its log, the last one the value's.
			live, err := sql.Open("sqlite", "file:"+filepath.Join(scratch, "live.db"))
			if err != nil {
				t.Fatal(err)
			}
			live.SetMaxOpenConns(1)
			for _, stmt := range []string{"PRAGMA journal_mode = WAL", "PRAGMA wal_autocheckpoint = 0",
				"CREATE TABLE part (id INTEGER PRIMARY KEY, body TEXT)", "INSERT INTO part (body) VALUES ('first')",
				"INSERT INTO part (body) VALUES ('second')", "INSERT INTO part (body) VALUES ('printed " + value + "')"} {
				if _, err := live.Exec(stmt); err != nil {
					t.Fatal(err)
				}
			}
			for _, suffix := range []string{"", "-wal"} {
				raw, err := os.ReadFile(filepath.Join(scratch, "live.db"+suffix))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(store+suffix, raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_ = live.Close()
			stopped := errors.New("stopped as by a crash")
			writeBackStep = func(step string) error {
				if step == c.stop {
					return stopped
				}
				return nil
			}
			t.Cleanup(func() { writeBackStep = nil })

			tf := toolFilesOf(providerDriverOpenCode, LaunchSpec{Dir: work, Env: []EnvVar{{Name: "HOME", Value: home}}}, time.Now().Add(-time.Hour))
			_, maskErr := maskToolFiles(context.Background(), tf, r.maskNeedles())
			writeBackStep = nil
			if !errors.Is(maskErr, stopped) {
				t.Fatalf("mask error = %v, want the write-back stopped at %q", maskErr, c.stop)
			}

			db, err := sql.Open("sqlite", "file:"+store)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var integrity string
			if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
				t.Fatalf("stopped at %q, the store is torn: integrity_check = %q, %v", c.stop, integrity, err)
			}
			var rows, holding int
			if err := db.QueryRow("SELECT count(*), coalesce(sum(instr(body, ?) > 0), 0) FROM part", value).Scan(&rows, &holding); err != nil || rows != 3 {
				t.Fatalf("stopped at %q, the store holds %d rows (%v), want all 3", c.stop, rows, err)
			}
			if got := holding == 0; got != c.masked {
				t.Fatalf("stopped at %q, the store is masked = %v, want %v (the old store before the last rename, the masked one after)", c.stop, got, c.masked)
			}
		})
	}
}
