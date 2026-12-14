// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// backupLeg is a store a backup test runs on: estate seeds a data directory as a server of that
// store and gives the arguments its backup takes; restore gives those of a restore into a fresh
// target.
type backupLeg struct {
	estate  func(t *testing.T, dataDir string) []string
	restore func(t *testing.T) []string
}

// onBackupStores runs fn on SQLite, then on PostgreSQL when the lab provides one: a real
// pg_dump of a real estate, restored with pg_restore into a target of its own.
func onBackupStores(t *testing.T, fn func(t *testing.T, leg backupLeg)) {
	t.Helper()
	sqlite := []string{"--engine", "sqlite"}
	t.Run("sqlite", func(t *testing.T) {
		fn(t, backupLeg{
			estate:  func(t *testing.T, dataDir string) []string { seedDataDir(t, dataDir); return sqlite },
			restore: func(*testing.T) []string { return sqlite },
		})
	})
	t.Run("postgresql", func(t *testing.T) {
		if strings.TrimSpace(os.Getenv(pgProbeDSN)) == "" {
			t.Skipf("%s unset: PostgreSQL NOT exercised", pgProbeDSN)
		}
		fn(t, backupLeg{
			estate: func(t *testing.T, dataDir string) []string {
				src := newPGSplitFixture(t, "src", false)
				src.seed(t, dataDir)
				return append(src.drArgs(), "--pg-dump", src.bin("pg_dump"))
			},
			restore: func(t *testing.T) []string {
				dst := newPGSplitFixture(t, "dst", false)
				return append(dst.drArgs(), "--pg-restore", dst.bin("pg_restore"))
			},
		})
	})
}

// backupAndRestore takes a backup of src with backupArgs, and restores it on leg into a fresh
// data directory and target: the backup's output, and the restored data directory.
func backupAndRestore(t *testing.T, leg backupLeg, src string, backupArgs []string) (string, string) {
	t.Helper()
	pf := passphraseFile(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	out, err := runDR(t, append(append([]string{"backup", "--data-dir", src}, backupArgs...), "--out", bundle, "--passphrase-file", pf)...)
	if err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	restored := t.TempDir()
	rout, err := runDR(t, append(append([]string{"restore", "--in", bundle, "--data-dir", restored}, leg.restore(t)...), "--passphrase-file", pf)...)
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, rout)
	}
	return out, restored
}

// stampBackupVersion gives the DR manifest an orderable version, as a restore needs.
func stampBackupVersion(t *testing.T) {
	t.Helper()
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
}

// A file listed as unproven never makes a backup refuse, whatever run lists it: a session's own
// run, and the two names the sessions module lists under when no run is to blame (the sessions of
// an engine before this version, and the variables an administrator forwarded by hand). The
// backup completes, carries the file whole, and names the file and the session on its notes; it
// never tells anyone to delete or move a person's file.
func TestABackupNeverRefusesForAListedToolFile(t *testing.T) {
	onBackupStores(t, func(t *testing.T, leg backupLeg) {
		for _, run := range []string{"run-7", "sessions-before-this-version", "variables-forwarded-by-hand"} {
			t.Run(run, func(t *testing.T) {
				stampBackupVersion(t)
				src := t.TempDir()
				backupArgs := leg.estate(t, src)
				rel := filepath.Join("profile-homes", "p1", "opencode", "opencode.db")
				store := filepath.Join(src, rel)
				if err := os.MkdirAll(filepath.Dir(store), 0o700); err != nil {
					t.Fatal(err)
				}
				db, err := sql.Open("sqlite", "file:"+store)
				if err != nil {
					t.Fatal(err)
				}
				for _, stmt := range []string{"CREATE TABLE part (id INTEGER PRIMARY KEY, body TEXT)", "INSERT INTO part (body) VALUES ('the person''s conversation')"} {
					if _, err := db.Exec(stmt); err != nil {
						t.Fatal(err)
					}
				}
				_ = db.Close()
				content, err := os.ReadFile(store)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(sessions.UnprovenToolFile{Path: store, Run: run, Reason: "another connection holds the SQLite database", At: time.Now()})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(src, "mask-unproven"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(src, "mask-unproven", "entry.json"), raw, 0o600); err != nil {
					t.Fatal(err)
				}

				out, restored := backupAndRestore(t, leg, src, backupArgs)
				if !strings.Contains(out, store) || !strings.Contains(out, "session "+run) || !strings.Contains(out, "olivares session give-up-mask <session>") {
					t.Fatalf("backup output does not name the unproven file, its session and how its listing ends:\n%s", out)
				}
				for _, banned := range []string{"delete it", "Move each file", "refused", "refuses"} {
					if strings.Contains(out, banned) {
						t.Fatalf("backup output says %q:\n%s", banned, out)
					}
				}
				if got, err := os.ReadFile(store); err != nil || !bytes.Equal(got, content) {
					t.Fatalf("the backup changed the person's file on disk (%v)", err)
				}
				if got, err := os.ReadFile(filepath.Join(restored, rel)); err != nil || !bytes.Equal(got, content) {
					t.Fatalf("the person's file did not come back whole from the bundle (%v)\nbackup:\n%s", err, out)
				}
			})
		}
	})
}

// A value a session was handed reaches no bundle, whatever became of it on the server since: a
// backup masks the copies it carries of the tools' files of every value a run keeps sealed in its
// account (sessions.KeptRunValues), besides every value the store holds. Here the value is a
// variable of the server's environment forwarded to the session, which no store holds and which
// the server's environment no longer has; the person's file on disk is left as it is.
func TestABackupMasksTheValueASessionKeepsSealedOutOfTheToolsFiles(t *testing.T) {
	onBackupStores(t, func(t *testing.T, leg backupLeg) {
		stampBackupVersion(t)
		src := t.TempDir()
		backupArgs := leg.estate(t, src)
		const forwarded = "fwd-Kq7Zr2mVx9Lp4Hs8Tb3Nc6Wd" // a variable's value, in no store
		home := filepath.Join(src, "profile-homes", "p1")
		rel := filepath.Join(".local", "share", "opencode", "log", "session.log")
		transcript := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
			t.Fatal(err)
		}
		logged := []byte("$ deploy --token " + forwarded + "\nok\n")
		if err := os.WriteFile(transcript, logged, 0o600); err != nil {
			t.Fatal(err)
		}
		keptSealedAccount(t, src, "t1", model.NewID().String(), home, forwarded)

		out, restored := backupAndRestore(t, leg, src, backupArgs)
		if strings.Contains(out, forwarded) {
			t.Fatalf("the backup's output carries the value:\n%s", out)
		}
		if got, err := os.ReadFile(transcript); err != nil || !bytes.Equal(got, logged) {
			t.Fatalf("the backup changed the person's file on disk (%v)", err)
		}
		got, err := os.ReadFile(filepath.Join(restored, "profile-homes", "p1", rel))
		if err != nil {
			t.Fatalf("the tool's file did not come back: %v", err)
		}
		if bytes.Contains(got, []byte(forwarded)) || len(got) != len(logged) || !bytes.HasPrefix(got, []byte("$ deploy --token ")) {
			t.Fatalf("the restored file = %q; want the value masked in place, the rest as it was", got)
		}
		if _, err := os.Stat(filepath.Join(restored, "run")); !os.IsNotExist(err) {
			t.Fatalf("the bundle carried the runs' accounts (%v)", err)
		}
	})
}

// keptSealedAccount writes the account a launch leaves in its run's directory when it hands its
// session values, as the sessions module writes it (tool_files_kept.go): the values sealed under
// the store's key, bound to the organization and the run.
func keptSealedAccount(t *testing.T, dataDir, tenant, run, home string, values ...string) {
	t.Helper()
	key, _, err := dr.SealerKeyInEffect(dataDir, secretStoreKeyFile, secretStoreKeyEnv, osGetenv)
	if err != nil || key == nil {
		t.Fatalf("the seeded data directory has no store key in effect (%v)", err)
	}
	sealer, err := secretSealerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string][]string{"values": values})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := sealer.Seal(context.Background(), model.TenantID("\x00run-handed-values|"+tenant+"|"+run), raw)
	if err != nil {
		t.Fatal(err)
	}
	account, err := json.Marshal(map[string]any{"tenant": tenant, "run": run, "roots": []string{home}, "since": time.Now().Add(-time.Hour), "forwarded": []string{"DEPLOY_TOKEN"}, "sealed": sealed})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dataDir, "run", run)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tool-files.json"), account, 0o600); err != nil {
		t.Fatal(err)
	}
}
