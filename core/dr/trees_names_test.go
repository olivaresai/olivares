// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"archive/tar"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// A tree entry carries its owner's numeric ids and no names. Given a plain FileInfo,
// tar.FileInfoHeader looks every owner up in /etc/passwd and /etc/group, which the
// backup trees' SELinux domain does not read: on the Server each backup left two
// denials for nothing, since the names were dropped. A backup gives tar the names
// itself, none, so no lookup happens.
func TestPackedTreeHeadersAskForNoOwnerNames(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "a", "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a", "home", "notes.txt"), []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("notes.txt", filepath.Join(src, "a", "home", "latest")); err != nil {
		t.Fatal(err)
	}

	prev := treeFileInfoHeader
	t.Cleanup(func() { treeFileInfoHeader = prev })
	var headers int
	var looked []string
	treeFileInfoHeader = func(fi fs.FileInfo, link string) (*tar.Header, error) {
		headers++
		names, ok := fi.(tar.FileInfoNames)
		if !ok {
			looked = append(looked, fi.Name())
		} else if u, err := names.Uname(); err != nil || u != "" {
			t.Errorf("%s: Uname() = %q, %v; want no name", fi.Name(), u, err)
		} else if g, err := names.Gname(); err != nil || g != "" {
			t.Errorf("%s: Gname() = %q, %v; want no name", fi.Name(), g, err)
		}
		return prev(fi, link)
	}

	c, err := NewRawKeyCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PackTree(c, TreeSource{Kind: TreeKindData, Name: "accounts", Path: src}, t.TempDir()); err != nil {
		t.Fatalf("pack: %v", err)
	}
	if headers == 0 {
		t.Fatal("the pack made no header; the test would pass on an empty tree")
	}
	if len(looked) > 0 {
		t.Fatalf("the pack let tar look up the owners' names of %v (/etc/passwd, /etc/group)", looked)
	}
}
