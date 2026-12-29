// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/modules/sessions"
)

type singleFolderFixture struct {
	dataDir string
	alpha   string
	beta    string
	bundle  string
	pass    string
}

func newSingleFolderFixture(t *testing.T) singleFolderFixture {
	t.Helper()
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })

	dataDir := t.TempDir()
	seedDataDir(t, dataDir)

	root := t.TempDir()
	alpha := filepath.Join(root, "alpha")
	beta := filepath.Join(root, "beta")
	if err := os.MkdirAll(alpha, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(beta, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(alpha, "doc.txt"), []byte("alpha backup v1\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beta, "doc.txt"), []byte("beta backup v1\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	registerFolder(t, dataDir, "alpha", alpha, "rw", nil)
	registerFolder(t, dataDir, "beta", beta, "rw", nil)

	pass := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pass, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", dataDir, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pass); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	return singleFolderFixture{
		dataDir: dataDir,
		alpha:   alpha,
		beta:    beta,
		bundle:  bundle,
		pass:    pass,
	}
}

func TestDRRestoreFolderRejectsConflictingFlags(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "unused.drbundle")
	cases := [][]string{
		{"restore", "--in", bundle, "--folder", "alpha", "--in-place"},
		{"restore", "--in", bundle, "--folder", "alpha", "--pg-restore", "/bin/true"},
		{"restore", "--in", bundle, "--folder", "alpha", "--pg-dump", "/bin/true"},
		{"restore", "--in", bundle, "--folder", "alpha", "--superuser-dsn", "env:PG_SUPER"},
	}
	for _, args := range cases {
		_, err := runDR(t, args...)
		if err == nil {
			t.Fatalf("args %v unexpectedly succeeded", args)
		}
		if got := exitcode.From(err); got != exitcode.Usage {
			t.Fatalf("args %v: exit code = %d, want %d (err: %v)", args, got, exitcode.Usage, err)
		}
	}
}

func TestDRRestoreFolderDoesNotClobberUnrelatedWorkspacesOrDB(t *testing.T) {
	f := newSingleFolderFixture(t)

	dbPath := filepath.Join(f.dataDir, "olivares.db")
	dbBefore, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	// Mutate both live folders after backup.
	if err := os.WriteFile(filepath.Join(f.alpha, "doc.txt"), []byte("alpha live mutated\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.alpha, "extra.txt"), []byte("alpha live extra\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.beta, "doc.txt"), []byte("beta live untouched\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Restore only alpha into --files-root.
	filesRoot := filepath.Join(t.TempDir(), "recovered")
	out, err := runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
		"--folder", "alpha", "--files-root", filesRoot)
	if err != nil {
		t.Fatalf("restore --folder --files-root: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(filesRoot, "folder-alpha", "doc.txt")); string(got) != "alpha backup v1\n" {
		t.Fatalf("recovered alpha doc.txt = %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(filesRoot, "folder-beta")); !os.IsNotExist(statErr) {
		t.Fatalf("unrelated folder beta was restored under --files-root")
	}

	// 2. In-place restore without --force is refused and leaves live alpha untouched.
	if _, err := runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
		"--folder", "alpha"); err == nil {
		t.Fatal("in-place single-folder restore without --force unexpectedly succeeded")
	}
	if got, _ := os.ReadFile(filepath.Join(f.alpha, "doc.txt")); string(got) != "alpha live mutated\n" {
		t.Fatalf("refused restore modified alpha: %q", got)
	}

	// 3. In-place restore with --force but without --operator/--reason is refused.
	if _, err := runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
		"--folder", "alpha", "--force"); err == nil || !strings.Contains(err.Error(), "--operator") {
		t.Fatalf("expected operator declaration refusal, got %v", err)
	}

	// 4. In-place restore with --force + --operator + --reason swaps atomically and preserves pre-restore copy.
	out, err = runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
		"--folder", f.alpha, "--force", "--operator", "alice", "--reason", "recover corrupted alpha")
	if err != nil {
		t.Fatalf("in-place --folder --force: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(f.alpha, "doc.txt")); string(got) != "alpha backup v1\n" {
		t.Fatalf("restored live alpha doc.txt = %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(f.alpha, "extra.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("atomic swap left stray live file in alpha")
	}

	// Verify .pre-restore-* sibling copy exists and holds previous live content.
	parentEntries, err := os.ReadDir(filepath.Dir(f.alpha))
	if err != nil {
		t.Fatal(err)
	}
	foundPre := ""
	for _, e := range parentEntries {
		if strings.HasPrefix(e.Name(), "alpha.pre-restore-") {
			foundPre = filepath.Join(filepath.Dir(f.alpha), e.Name())
			break
		}
	}
	if foundPre == "" {
		t.Fatalf("expected alpha.pre-restore-* backup directory beside %s", f.alpha)
	}
	if got, _ := os.ReadFile(filepath.Join(foundPre, "doc.txt")); string(got) != "alpha live mutated\n" {
		t.Fatalf("preserved pre-restore alpha doc.txt = %q", got)
	}

	// Verify sibling beta and DB store were never touched.
	if got, _ := os.ReadFile(filepath.Join(f.beta, "doc.txt")); string(got) != "beta live untouched\n" {
		t.Fatalf("unrelated workspace beta was modified: %q", got)
	}
	dbAfter, err := os.ReadFile(dbPath)
	if err != nil || !bytes.Equal(dbBefore, dbAfter) {
		t.Fatalf("single-folder restore modified store database: err=%v", err)
	}
}

func TestDRRestoreFolderPrecheckUnwritableAndSELinuxRefusal(t *testing.T) {
	f := newSingleFolderFixture(t)

	// 1. Non-root on an SELinux host without fcontext rule refuses with exit 5 before writing.
	filesRoot := filepath.Join(t.TempDir(), "selinux-out")
	wantDest := filepath.Join(filesRoot, "folder-alpha")
	standSELinuxHost(t, 994)
	_, err := runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
		"--folder", "alpha", "--files-root", filesRoot)
	if err == nil {
		t.Fatal("expected SELinux fcontext pre-check refusal")
	}
	if got := exitcode.From(err); got != exitcode.Conflict {
		t.Fatalf("SELinux refusal exit code = %d, want %d (err: %v)", got, exitcode.Conflict, err)
	}
	if !strings.Contains(err.Error(), sessions.FolderLabelRuleCommand(wantDest)) {
		t.Fatalf("SELinux refusal missing remediation command %q:\n%s", sessions.FolderLabelRuleCommand(wantDest), err)
	}
	if _, statErr := os.Lstat(wantDest); !os.IsNotExist(statErr) {
		t.Fatalf("SELinux-refused restore created %s", wantDest)
	}

	// 2. Root on an SELinux host labels and relabels ONLY the restored folder, never dataDir.
	standSELinuxHost(t, 0)
	prevLabel, prevRestore := labelRestoredFolders, restoreSELinuxLabels
	t.Cleanup(func() { labelRestoredFolders, restoreSELinuxLabels = prevLabel, prevRestore })
	var labeledFolders, relabeledPaths []string
	labelRestoredFolders = func(folders []string) (bool, error) {
		labeledFolders = append([]string(nil), folders...)
		return true, nil
	}
	restoreSELinuxLabels = func(_ string, paths []string) (bool, dr.LabelsLeft, error) {
		relabeledPaths = append([]string(nil), paths...)
		return true, dr.LabelsLeft{}, nil
	}
	if out, err := runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
		"--folder", "alpha", "--files-root", filesRoot); err != nil {
		t.Fatalf("root SELinux single-folder restore: %v\n%s", err, out)
	}
	if len(labeledFolders) != 1 || labeledFolders[0] != wantDest {
		t.Fatalf("labelRestoredFolders called with %v, want [%s]", labeledFolders, wantDest)
	}
	if len(relabeledPaths) != 1 || relabeledPaths[0] != wantDest {
		t.Fatalf("restoreSELinuxLabels called with %v, want [%s] (must never include dataDir)", relabeledPaths, wantDest)
	}

	// A --files-root that is a link: the rule and the labels are for the place it leads to.
	disk, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "files-root")
	if err := os.Symlink(disk, link); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
		"--folder", "alpha", "--files-root", link); err != nil {
		t.Fatalf("root SELinux single-folder restore behind a link: %v\n%s", err, out)
	}
	wantReal := filepath.Join(disk, "folder-alpha")
	if len(labeledFolders) != 1 || labeledFolders[0] != wantReal || len(relabeledPaths) != 1 || relabeledPaths[0] != wantReal {
		t.Fatalf("behind a link the rule is for %v and the labels for %v, want %s", labeledFolders, relabeledPaths, wantReal)
	}

	// 3. Unwritable destination parent fails closed with exit 5 and exact sudo install -d command.
	if os.Geteuid() > 0 {
		standSELinuxHost(t, 994)
		restoreSELinuxOn = func() bool { return false }
		roRoot := filepath.Join(t.TempDir(), "ro-root")
		if err := os.Mkdir(roRoot, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roRoot, 0o755) })
		_, err := runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
			"--folder", "alpha", "--files-root", roRoot)
		if err == nil || exitcode.From(err) != exitcode.Conflict {
			t.Fatalf("expected exit %d for unwritable parent, got %v", exitcode.Conflict, err)
		}
		if !strings.Contains(err.Error(), "sudo install -d -o ") {
			t.Fatalf("unwritable refusal missing sudo install -d command:\n%s", err)
		}
	}
}

func TestDRRestoreFolderRefusesLiveOverwriteAllowsFilesRoot(t *testing.T) {
	f := newSingleFolderFixture(t)

	// Mutate live alpha so replacing it in place would overwrite live data.
	if err := os.WriteFile(filepath.Join(f.alpha, "doc.txt"), []byte("live serving data\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	if err := writeConsoleState(f.dataDir, consoleState{
		Version: consoleStateVersion, BootedAt: time.Now().UTC(),
		Browse: "https://" + listener.Addr().String(), Listen: listener.Addr().String(),
	}); err != nil {
		t.Fatal(err)
	}

	// In-place overwrite while engine is serving must fail closed (exit 5).
	_, err = runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
		"--folder", "alpha", "--force", "--operator", "alice", "--reason", "live replace")
	if err == nil || exitcode.From(err) != exitcode.Conflict {
		t.Fatalf("expected exit %d while engine serves dataDir, got %v", exitcode.Conflict, err)
	}
	if got, _ := os.ReadFile(filepath.Join(f.alpha, "doc.txt")); string(got) != "live serving data\n" {
		t.Fatalf("refused live overwrite modified alpha: %q", got)
	}

	// Restoring into a clean --files-root directory is allowed while engine is serving.
	filesRoot := filepath.Join(t.TempDir(), "clean-recovery")
	out, err := runDR(t, "restore", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass,
		"--folder", "alpha", "--files-root", filesRoot)
	if err != nil {
		t.Fatalf("--files-root restore while serving failed: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(filesRoot, "folder-alpha", "doc.txt")); string(got) != "alpha backup v1\n" {
		t.Fatalf("recovered alpha doc.txt = %q", got)
	}
}
