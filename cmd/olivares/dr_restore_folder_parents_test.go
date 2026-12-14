// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// Journey 1 on a clean machine: IT made the company folders under /srv/larkspur and registered them, backed the server
// up and restored it on a second machine that has no /srv/larkspur. The restore brings each folder back where it was,
// and makes the folders above it as the backup found them: a parent made with mode 0700 left every restored shared
// folder unreachable to the engine's account (424 workspace root path is unavailable).
func TestARestoreOnACleanMachineLeavesARegisteredFolderReachable(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)
	base := t.TempDir()
	parent := filepath.Join(base, "srv", "larkspur")
	folder := filepath.Join(parent, "platform-api")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "plan.md"), []byte("Q1 rate engine migration plan"), 0o640); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(base, "srv"), parent, folder} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	registerFolder(t, src, "platform-api", folder, "rw", nil)
	pf := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	// The second machine has no /srv/larkspur.
	if err := os.RemoveAll(filepath.Join(base, "srv")); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	for _, d := range []string{filepath.Join(base, "srv"), parent} {
		info, err := os.Stat(d)
		if err != nil {
			t.Fatalf("%s was not made: %v", d, err)
		}
		if got := info.Mode().Perm(); got != 0o755 {
			t.Fatalf("%s was made with mode %#o, want 0755 as the backup found it: the folder below is unreachable", d, got)
		}
	}
	if b, err := os.ReadFile(filepath.Join(folder, "plan.md")); err != nil || string(b) != "Q1 rate engine migration plan" {
		t.Fatalf("the restored folder's file: %q, %v", b, err)
	}
}

// A restore either completes or changes nothing. Run as the service account on a second machine where
// the folders above the registered ones are root's, `olivares dr restore` replaced the store and its
// keys and then stopped, exit 1, «the store is restored but its files are not: … permission denied»
// (measured on Community 1.0.1, Debian 13 and AlmaLinux 10). It now stops before it writes anything,
// exit 5, the estate untouched, naming the command that makes each folder for this account, one per
// line; after them the same restore completes.
func TestARestoreThatCannotMakeAFolderChangesNothingAndNamesTheCommands(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root makes every folder; the refusal is for an account that cannot")
	}
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)
	base := t.TempDir()
	docs := filepath.Join(base, "srv", "data", "docs")
	repo := filepath.Join(base, "srv", "repo")
	for _, folder := range []string{docs, repo} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "plan.md"), []byte("plan of "+filepath.Base(folder)), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	registerFolder(t, src, "docs", docs, "rw", nil)
	registerFolder(t, src, "repo", repo, "rw", nil)
	pf := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	// The second machine: /srv is root's (this account cannot write it), and it has an estate of
	// its own, which a restore that stops must leave as it was.
	srv := filepath.Join(base, "srv")
	if err := os.RemoveAll(srv); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(srv, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(srv, 0o755) })
	dst := t.TempDir()
	seedDataDir(t, dst)
	before := dataDirState(t, dst)

	args := []string{"restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force",
		"--operator", "ops@example.test", "--reason", "restore drill"}
	out, err := runDR(t, args...)
	if err == nil {
		t.Fatalf("a restore that cannot make its folders completed:\n%s", out)
	}
	if got := exitcode.From(err); got != exitcode.Conflict {
		t.Fatalf("exit %d, want %d: %v\n%s", got, exitcode.Conflict, err, out)
	}
	account, group := restoreAccount()
	msg := err.Error()
	for _, want := range []string{
		"nothing was restored",
		"\n  sudo install -d -o " + account + " -g " + group + " " + docs + "\n",
		"\n  sudo install -d -o " + account + " -g " + group + " " + repo + "\n",
		"then run this restore again",
		"--files-root <directory>",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the refusal lacks %q:\n%s", want, msg)
		}
	}
	if after := dataDirState(t, dst); after != before {
		t.Fatalf("a restore that stopped changed the target:\nbefore %s\nafter  %s", before, after)
	}

	// What the refusal says, done (here by this account, which root's commands make the owner).
	if err := os.Chmod(srv, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{docs, repo} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(srv, 0o555); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, args...); err != nil {
		t.Fatalf("the restore after the commands it named: %v\n%s", err, out)
	}
	for _, folder := range []string{docs, repo} {
		if b, err := os.ReadFile(filepath.Join(folder, "plan.md")); err != nil || string(b) != "plan of "+filepath.Base(folder) {
			t.Fatalf("%s after the restore: %q, %v", folder, b, err)
		}
	}
}

// dataDirState is the names in dir, with the size and hash of each regular file: what a restore that
// changes nothing leaves the same. SQLite's own -wal and -shm files are named and not hashed: a restore
// that stops opens no store, so none appears, while what SQLite keeps in one it holds changes as it reads.
func dataDirState(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if strings.HasSuffix(rel, "-wal") || strings.HasSuffix(rel, "-shm") {
			fmt.Fprintf(&b, "%s; ", rel)
			return nil
		}
		if d.Type().IsRegular() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, "%s %x; ", rel, sha256.Sum256(raw))
			return nil
		}
		fmt.Fprintf(&b, "%s/; ", rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}
