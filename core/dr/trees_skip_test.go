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

// A folder the tree's source skips (TreeSource.Skip) is not walked: none of its files, and not
// the folder itself, is in the tree or its bundle, and it is named once, by its path and the
// reason, among what the bundle does not include. A folder of the same name deeper in the tree
// is carried: Skip names a path from the tree's root. A skipped folder the tree does not have
// is not named.
func TestPackTreeLeavesASkippedFolderOutAndNamesIt(t *testing.T) {
	tools := t.TempDir()
	for name, body := range map[string]string{
		".git-guard/abc/bin/git":  "the engine's binary",
		".git-guard/abc/real-git": "",
		"claude/bin/claude":       "a tool",
		"claude/.git-guard/kept":  "a tool's own file of that name",
	} {
		p := filepath.Join(tools, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(tools, ".git-guard/abc/bin/git"), filepath.Join(tools, ".git-guard/abc/bin/git-upload-pack")); err != nil {
		t.Fatal(err)
	}
	c, err := NewRawKeyCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	src := TreeSource{Kind: TreeKindData, Name: "tools", Path: tools,
		Skip: map[string]string{".git-guard": "made again by the engine", "absent": "never there"}}
	packed, left, err := CollectTrees(c, []TreeSource{src}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer packed[0].Remove()
	var paths []string
	for _, f := range packed[0].Tree.Files {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, ",") != "claude/.git-guard/kept,claude/bin/claude" {
		t.Fatalf("the tree carries %v, want the tool's files only", paths)
	}
	if len(left) != 1 || left[0].Path != filepath.Join(tools, ".git-guard") || left[0].Reason != "made again by the engine" ||
		left[0].Kind != TreeKindData || left[0].Name != "tools" {
		t.Fatalf("not included = %+v, want the skipped folder once, with its reason", left)
	}

	work := t.TempDir()
	member := filepath.Join(work, filepath.FromSlash(packed[0].Tree.Member))
	if err := os.MkdirAll(filepath.Dir(member), 0o700); err != nil {
		t.Fatal(err)
	}
	sealed, err := os.ReadFile(packed[0].sealed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(member, sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyTreeMember(c, work, packed[0].Tree); err != nil {
		t.Fatalf("the tree with a skipped folder does not verify: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "tools")
	if _, err := RestoreTrees(c, work, []TreeTarget{{Tree: packed[0].Tree, Dest: dest}}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, ".git-guard")); !os.IsNotExist(err) {
		t.Fatalf("the restore made the skipped folder (%v)", err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "claude", ".git-guard", "kept")); err != nil || string(got) != "a tool's own file of that name" {
		t.Fatalf("the deeper folder of the same name was not carried: %q (%v)", got, err)
	}
}
