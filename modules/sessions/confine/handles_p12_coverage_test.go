// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestConfineHandlesGrantsFolderAndGitDirsP12(t *testing.T) {
	t.Parallel()

	// grantsFolder checks ReadWrite, noDelete, and ReadOnly
	p := Policy{
		ReadWrite: []string{"/work/rw"},
		ReadOnly:  []string{"/work/ro"},
	}
	noDel := []string{"/work/nodel"}
	if !grantsFolder(p, noDel, "/work/rw") {
		t.Fatal("grantsFolder(ReadWrite) = false, want true")
	}
	if !grantsFolder(p, noDel, "/work/nodel") {
		t.Fatal("grantsFolder(noDelete) = false, want true")
	}
	if !grantsFolder(p, noDel, "/work/ro") {
		t.Fatal("grantsFolder(ReadOnly) = false, want true")
	}
	if grantsFolder(p, noDel, "/work/other") {
		t.Fatal("grantsFolder(other) = true, want false")
	}

	// gitDirs returns .git directory only for plain repositories
	base := t.TempDir()
	plainRepo := filepath.Join(base, "plain-repo")
	if err := os.MkdirAll(filepath.Join(plainRepo, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir plain repo: %v", err)
	}
	nonRepo := filepath.Join(base, "not-a-repo")
	if err := os.MkdirAll(nonRepo, 0o755); err != nil {
		t.Fatalf("mkdir non-repo: %v", err)
	}

	resolvedPlain, err := filepath.EvalSymlinks(plainRepo)
	if err != nil {
		t.Fatalf("EvalSymlinks(plainRepo): %v", err)
	}
	got := gitDirs([]string{plainRepo, nonRepo, filepath.Join(base, "missing")})
	wantGitDir := filepath.Join(resolvedPlain, ".git")
	if len(got) != 1 || got[0] != wantGitDir {
		t.Fatalf("gitDirs = %v, want [%s]", got, wantGitDir)
	}
}

func TestConfineHandlesReadFileOfAndSharedMemoryP12(t *testing.T) {
	t.Parallel()

	// ReadFileOf preserves path and populates inode/dev on Linux
	dir := t.TempDir()
	fpath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(fpath, []byte("ok"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	info, err := os.Lstat(fpath)
	if err != nil {
		t.Fatalf("lstat file: %v", err)
	}
	rf := ReadFileOf(fpath, info)
	if rf.Path != fpath {
		t.Fatalf("ReadFileOf.Path = %q, want %q", rf.Path, fpath)
	}
	if runtime.GOOS == "linux" && rf.Ino == 0 {
		t.Fatalf("ReadFileOf.Ino = 0 on linux, want non-zero")
	}

	// KeepsHostSharedMemory returns false for ordinary temp directories
	if KeepsHostSharedMemory(dir, t.TempDir()) {
		t.Fatal("KeepsHostSharedMemory(temp dirs) = true, want false")
	}

	// NewOwnTempSource returns distinct non-empty names
	s1, err := NewOwnTempSource()
	if err != nil || s1 == "" {
		t.Fatalf("NewOwnTempSource(1) = (%q, %v), want non-empty, nil", s1, err)
	}
	s2, err := NewOwnTempSource()
	if err != nil || s2 == "" || s1 == s2 {
		t.Fatalf("NewOwnTempSource(2) = (%q, %v), want distinct from %q", s2, err, s1)
	}

	// UserBusDirs returns a slice without panicking
	_ = UserBusDirs()
}

func TestConfineHandlesOpenDirectoryAndGuardsP12(t *testing.T) {
	t.Parallel()

	// OpenDirectory on missing path returns an error
	if f, err := OpenDirectory(filepath.Join(t.TempDir(), "does-not-exist")); err == nil {
		_ = f.Close()
		t.Fatal("OpenDirectory(missing) = nil error, want error")
	}

	// OpenDirectory on existing dir succeeds on Linux
	dir := t.TempDir()
	f, err := OpenDirectory(dir)
	if runtime.GOOS == "linux" {
		if err != nil {
			t.Fatalf("OpenDirectory(valid dir) unexpected error: %v", err)
		}
		_ = f.Close()
	} else if f != nil {
		_ = f.Close()
	}

	// Plain exec.Command has no private processes
	cmd := exec.Command("true")
	if HasPrivateProcesses(cmd) {
		t.Fatal("HasPrivateProcesses(plain cmd) = true, want false")
	}

	// TruncateProtectionUnavailable returns nil or *HostLimitError
	if err := TruncateProtectionUnavailable(); err != nil {
		var hle *HostLimitError
		if !errors.As(err, &hle) {
			t.Fatalf("TruncateProtectionUnavailable returned unexpected error type %T: %v", err, err)
		}
	}
}
