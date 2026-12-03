// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A backup packs a registered folder for minutes on a large server, and a
// session writing in the folder can change it meanwhile. A directory of the folder that
// becomes a link to another place after the backup checked the folder must not make the
// backup carry what the link leads to: the walk reads every name through the directory
// it holds, never by its path.
func TestPackTreeDoesNotFollowADirectorySwappedForALinkDuringTheWalk(t *testing.T) {
	folder, outside := t.TempDir(), t.TempDir()
	for name, body := range map[string]string{
		filepath.Join(outside, "payroll.txt"):    "another person's payroll",
		filepath.Join(folder, "top.txt"):         "the folder's own file",
		filepath.Join(folder, "work", "own.txt"): "the folder's own work",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Just before the walk reads work, it becomes a link to the other place.
	treeDirEntered = func(name string) {
		if name != "work" {
			return
		}
		if err := os.RemoveAll(filepath.Join(folder, "work")); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(outside, filepath.Join(folder, "work")); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { treeDirEntered = func(string) {} })

	c, err := NewRawKeyCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	packed, err := PackTree(c, TreeSource{Kind: TreeKindFolder, Name: "team", Path: folder}, t.TempDir())
	if err != nil {
		t.Fatalf("pack the folder: %v", err)
	}
	defer packed.Remove()
	carried := map[string]bool{}
	for _, f := range packed.Tree.Files {
		carried[f.Path] = true
		if strings.Contains(f.Path, "payroll") {
			t.Errorf("the backup carries %s, a file of the place the link leads to, under the folder", f.Path)
		}
	}
	if !carried["top.txt"] {
		t.Errorf("the backup does not carry the folder's own file: %v", carried)
	}
}

// The backup checks its registered folders when it lists them, then packs them
// one after another, which takes minutes on a large server. A folder whose root a session
// replaced with a link after that check (it can write the folder's parent, often its own
// home) must not be packed from where the link leads: a folder is held only at the path it
// was registered at, and the backup lists it as not included.
func TestCollectTreesLeavesOutAFolderWhoseRootBecameALinkAfterTheCheck(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "payroll.txt"), []byte("another person's payroll"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The listing checked base/team; it is now a link to the other place.
	folder := filepath.Join(base, "team")
	if err := os.Symlink(outside, folder); err != nil {
		t.Fatal(err)
	}
	c, err := NewRawKeyCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	packed, left, err := CollectTrees(c, []TreeSource{{Kind: TreeKindFolder, Name: "team", Path: folder}}, t.TempDir())
	if err != nil {
		t.Fatalf("collect the folder: %v", err)
	}
	for _, p := range packed {
		t.Errorf("the backup packed %s from where its link leads: %v", p.Tree.Name, p.Tree.Files)
		p.Remove()
	}
	if len(left) != 1 || left[0].Name != "team" || left[0].Path != folder || left[0].Reason == "" {
		t.Errorf("not included = %+v, want the folder team with its reason", left)
	}
}
