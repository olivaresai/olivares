// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitlayout

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p42WriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLayoutLinkedMethodP42(t *testing.T) {
	if (Layout{}).Linked() {
		t.Fatal("zero Layout.Linked() = true, want false")
	}
	mainRepo := Layout{GitDir: "/repo/.git", CommonDir: "/repo/.git"}
	if mainRepo.Linked() {
		t.Fatal("main repo Layout.Linked() = true, want false")
	}
	linkedWT := Layout{GitDir: "/repo/.git/worktrees/wt1", CommonDir: "/repo/.git"}
	if !linkedWT.Linked() {
		t.Fatal("linked worktree Layout.Linked() = false, want true")
	}
}

func TestWithinBoundaryChecksP42(t *testing.T) {
	sep := string(filepath.Separator)
	base := filepath.Join(sep, "tmp", "workspace", "repo")

	cases := []struct {
		name string
		path string
		dir  string
		want bool
	}{
		{"identical path", base, base, true},
		{"direct child", filepath.Join(base, ".git"), base, true},
		{"deeply nested child", filepath.Join(base, "a", "b", "c"), base, true},
		{"sibling with shared prefix", base + "2", base, false},
		{"parent directory", filepath.Dir(base), base, false},
		{"disjoint directory", filepath.Join(sep, "var", "lib", "other"), base, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := within(tc.path, tc.dir); got != tc.want {
				t.Fatalf("within(%q, %q) = %v, want %v", tc.path, tc.dir, got, tc.want)
			}
		})
	}
}

func TestNamesItselfEdgeCasesP42(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    bool
	}{
		{"dot only", ".", true},
		{"dot with LF", ".\n", true},
		{"dot with CRLF", ".\r\n", true},
		{"dot with CRLF and LF within 4 bytes", ".\r\n\n", true},
		{"oversized 5 bytes", ".\r\n\r\n", false},
		{"parent directory", "..\n", false},
		{"dot slash", "./\n", false},
		{"empty file", "", false},
		{"whitespace before dot", " .\n", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p42WriteFile(t, filepath.Join(dir, "commondir"), tc.content)
			if got := NamesItself(dir); got != tc.want {
				t.Fatalf("NamesItself(%q) = %v, want %v", tc.content, got, tc.want)
			}
		})
	}

	// Missing commondir returns false.
	if NamesItself(t.TempDir()) {
		t.Fatal("NamesItself on missing commondir = true, want false")
	}

	// Directory named commondir returns false.
	dirWithSubdir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirWithSubdir, "commondir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if NamesItself(dirWithSubdir) {
		t.Fatal("NamesItself on directory commondir = true, want false")
	}

	// Symlink named commondir returns false.
	dirWithLink := t.TempDir()
	target := filepath.Join(dirWithLink, "dotfile")
	p42WriteFile(t, target, ".\n")
	if err := os.Symlink(target, filepath.Join(dirWithLink, "commondir")); err != nil {
		t.Fatal(err)
	}
	if NamesItself(dirWithLink) {
		t.Fatal("NamesItself on symlink commondir = true, want false")
	}
}

func TestReadPointerRejectionsP42(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	validTarget := filepath.Join(root, "target")
	if err := os.Mkdir(validTarget, 0o700); err != nil {
		t.Fatal(err)
	}

	// Missing file.
	if got := readPointer(filepath.Join(root, "absent"), "gitdir: "); got != "" {
		t.Fatalf("missing file readPointer = %q, want empty", got)
	}

	// Directory instead of regular file.
	if got := readPointer(validTarget, "gitdir: "); got != "" {
		t.Fatalf("directory readPointer = %q, want empty", got)
	}

	// Missing required prefix.
	badPrefix := filepath.Join(root, "bad-prefix")
	p42WriteFile(t, badPrefix, validTarget+"\n")
	if got := readPointer(badPrefix, "gitdir: "); got != "" {
		t.Fatalf("missing prefix readPointer = %q, want empty", got)
	}

	// Empty path after prefix.
	emptyAfter := filepath.Join(root, "empty-after")
	p42WriteFile(t, emptyAfter, "gitdir: \n")
	if got := readPointer(emptyAfter, "gitdir: "); got != "" {
		t.Fatalf("empty target readPointer = %q, want empty", got)
	}

	// Embedded NUL byte.
	nulFile := filepath.Join(root, "nul-byte")
	p42WriteFile(t, nulFile, "gitdir: "+validTarget+"\x00extra\n")
	if got := readPointer(nulFile, "gitdir: "); got != "" {
		t.Fatalf("NUL byte readPointer = %q, want empty", got)
	}

	// Multi-line pointer file.
	multiLine := filepath.Join(root, "multi-line")
	p42WriteFile(t, multiLine, "gitdir: "+validTarget+"\nsecond-line\n")
	if got := readPointer(multiLine, "gitdir: "); got != "" {
		t.Fatalf("multi-line readPointer = %q, want empty", got)
	}

	// Oversized file (> 8192 bytes).
	oversized := filepath.Join(root, "oversized")
	p42WriteFile(t, oversized, "gitdir: "+strings.Repeat("/", 8200)+validTarget+"\n")
	if got := readPointer(oversized, "gitdir: "); got != "" {
		t.Fatalf("oversized readPointer = %q, want empty", got)
	}

	// Valid pointer resolves cleanly.
	goodFile := filepath.Join(root, "good")
	p42WriteFile(t, goodFile, "gitdir: "+validTarget+"\r\n")
	if got := readPointer(goodFile, "gitdir: "); got != validTarget {
		t.Fatalf("valid readPointer = %q, want %q", got, validTarget)
	}
}

func TestReadRealRejectsForgedAndOverlappingLayoutsP42(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// 1. Nonexistent folder returns false.
	if _, ok := Read(filepath.Join(root, "does-not-exist")); ok {
		t.Fatal("Read on nonexistent folder = true, want false")
	}

	// 2. Main repo with commondir="." is accepted and not linked.
	selfRepo := filepath.Join(root, "self-repo")
	p42WriteFile(t, filepath.Join(selfRepo, ".git", "commondir"), ".\n")
	layout, ok := ReadReal(selfRepo)
	if !ok || layout.Linked() || layout.GitDir != filepath.Join(selfRepo, ".git") {
		t.Fatalf("ReadReal(self-repo) = (%+v, %v), want unlinked layout", layout, ok)
	}

	// 3. Main repo with external commondir is rejected.
	redirectRepo := filepath.Join(root, "redirect-repo")
	p42WriteFile(t, filepath.Join(redirectRepo, ".git", "commondir"), "../../other\n")
	if _, ok := ReadReal(redirectRepo); ok {
		t.Fatal("ReadReal with external commondir = true, want false")
	}

	// 4. .git symlink is rejected.
	symRepo := filepath.Join(root, "sym-repo")
	if err := os.MkdirAll(symRepo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(selfRepo, ".git"), filepath.Join(symRepo, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadReal(symRepo); ok {
		t.Fatal("ReadReal with .git symlink = true, want false")
	}

	// 5. Forged worktree entry placed inside the worktree itself is rejected by within().
	forgedWT := filepath.Join(root, "forged-wt")
	forgedEntry := filepath.Join(forgedWT, "fake-common", "worktrees", "wt")
	p42WriteFile(t, filepath.Join(forgedEntry, "commondir"), "../..\n")
	p42WriteFile(t, filepath.Join(forgedEntry, "gitdir"), filepath.Join(forgedWT, ".git")+"\n")
	p42WriteFile(t, filepath.Join(forgedWT, ".git"), "gitdir: "+forgedEntry+"\n")
	if _, ok := ReadReal(forgedWT); ok {
		t.Fatal("ReadReal with overlapping worktree entry = true, want false")
	}
}
