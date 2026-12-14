// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package dr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A restore that cannot make a registered folder (its parent is not writable by the account the
// restore runs as) is refused before anything is written, and the refusal names both ways out:
// make the folder for that account, or restore the folders elsewhere with --files-root. It used
// to stop halfway, the store restored and its files not, naming neither.
func TestATreeRestoreIntoAFolderItCannotWriteIsRefusedBeforeWriting(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes every folder; the refusal is for an account that cannot")
	}
	parent := filepath.Join(t.TempDir(), "srv")
	if err := os.Mkdir(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
	dest := filepath.Join(parent, "projects")
	tree := Tree{Kind: TreeKindFolder, Name: "projects", ID: treeID(TreeKindFolder, "projects"),
		Member: treeMemberDir + treeID(TreeKindFolder, "projects") + treeMemberExt, Path: dest}
	m := &Manifest{Trees: []Tree{tree}}

	_, err := PlanTreeRestore(m, t.TempDir(), "", true, false)
	if err == nil {
		t.Fatal("a restore into a folder it cannot write was planned")
	}
	for _, want := range []string{dest, parent + " is not writable by ", "nothing has been restored yet", "sudo install -d -o ", " " + dest + ";", "--files-root <directory>"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal lacks %q: %v", want, err)
		}
	}
	if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
		t.Fatalf("the refused plan made %s", dest)
	}

	// Either way out is then accepted: the folder made for the account, or another root.
	if _, err := PlanTreeRestore(m, t.TempDir(), t.TempDir(), true, false); err != nil {
		t.Fatalf("--files-root under a writable directory: %v", err)
	}
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	if _, err := PlanTreeRestore(m, t.TempDir(), "", true, false); err != nil {
		t.Fatalf("a folder made first for the account: %v", err)
	}
}

// Every folder the restore cannot make is named at once, with the whole plan, so that the command
// can say everything to run first in one refusal.
func TestATreeRestorePlanNamesEveryFolderItCannotWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes every folder; the refusal is for an account that cannot")
	}
	parent := filepath.Join(t.TempDir(), "srv")
	if err := os.Mkdir(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
	var trees []Tree
	for _, name := range []string{"docs", "repo"} {
		trees = append(trees, Tree{Kind: TreeKindFolder, Name: name, ID: treeID(TreeKindFolder, name),
			Member: treeMemberDir + treeID(TreeKindFolder, name) + treeMemberExt, Path: filepath.Join(parent, "data", name)})
	}
	targets, err := PlanTreeRestore(&Manifest{Trees: trees}, t.TempDir(), "", true, false)
	var unwritable *UnwritableFoldersError
	if !errors.As(err, &unwritable) || len(unwritable.Folders) != 2 {
		t.Fatalf("err = %v, want both folders named", err)
	}
	if len(targets) != 2 {
		t.Fatalf("the plan came back with %d targets, want 2", len(targets))
	}
	for i, f := range unwritable.Folders {
		if f.Dest != trees[i].Path || f.At != parent {
			t.Fatalf("folder %d = %+v, want %s kept out by %s", i, f, trees[i].Path, parent)
		}
	}
}
