// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// treeState is every entry under dir with its content (a file), its target (a link) or nothing (a
// folder), one per line, sorted.
func treeState(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			to, err := os.Readlink(p)
			if err != nil {
				return err
			}
			lines = append(lines, rel+" -> "+to)
		case d.IsDir():
			lines = append(lines, rel+"/")
		default:
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			lines = append(lines, rel+" = "+string(b))
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return "(none)"
	}
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// A restore that cannot finish changes nothing. A restore over a registered folder used to remove
// each file of the same name before it wrote the bundle's copy, so a restore that stopped part way
// (a disk another program filled while it wrote) could not give the folder back as it was. With
// TreeTarget.Keep it renames what it replaces aside instead and reports every entry it made:
// UndoTreeRestore gives the folder back as it was, byte for byte, folders it made removed, and
// CommitTreeRestore removes the copies it kept once the restore is complete.
func TestARestoreThatStopsGivesItsFolderBackAsItWas(t *testing.T) {
	c := seamCipher(t)
	src := t.TempDir()
	seamWrite(t, filepath.Join(src, "notes.txt"), "the backup's notes\n", 0o600)
	seamWrite(t, filepath.Join(src, "new", "deep", "plan.txt"), "a file the folder does not have yet\n", 0o600)
	if err := os.Symlink("notes.txt", filepath.Join(src, "latest")); err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	p, err := PackTree(c, TreeSource{Kind: TreeKindFolder, Name: "docs", Path: src}, scratch)
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	sealed, err := os.ReadFile(p.sealed)
	if err != nil {
		t.Fatal(err)
	}
	seamWrite(t, filepath.Join(work, filepath.FromSlash(p.Tree.Member)), string(sealed), 0o600)

	for _, keep := range []string{".pre-restore-test", ""} {
		parent := t.TempDir()
		dest := filepath.Join(parent, "srv", "docs")
		seamWrite(t, filepath.Join(dest, "notes.txt"), "the live notes\n", 0o600)
		seamWrite(t, filepath.Join(dest, "own.txt"), "a file only the live folder has\n", 0o600)
		if err := os.Symlink("own.txt", filepath.Join(dest, "latest")); err != nil {
			t.Fatal(err)
		}
		before := treeState(t, parent)
		tg := TreeTarget{Tree: p.Tree, Dest: dest, Keep: keep}
		rep, err := RestoreTree(c, work, tg)
		if err != nil {
			t.Fatalf("keep %q: %v", keep, err)
		}
		if got, _ := os.ReadFile(filepath.Join(dest, "notes.txt")); string(got) != "the backup's notes\n" {
			t.Fatalf("keep %q: the restored notes: %q", keep, got)
		}
		if keep == "" {
			// Without Keep the restore replaces as it did: nothing of the live notes is left.
			if len(rep.Kept) != 0 {
				t.Fatalf("a restore without Keep kept %v", rep.Kept)
			}
			continue
		}
		if len(rep.Kept) != 2 {
			t.Fatalf("kept %v, want the notes and the link", rep.Kept)
		}
		if err := UndoTreeRestore(rep, keep); err != nil {
			t.Fatal(err)
		}
		if after := treeState(t, parent); after != before {
			t.Fatalf("the folder after the restore was taken back:\n%s\nbefore it:\n%s", after, before)
		}

		// A restore that completes removes the copies it kept, and nothing else.
		if rep, err = RestoreTree(c, work, tg); err != nil {
			t.Fatal(err)
		}
		if err := CommitTreeRestore(rep, keep); err != nil {
			t.Fatal(err)
		}
		want := strings.Join([]string{"srv/", "srv/docs/", "srv/docs/latest -> notes.txt", "srv/docs/new/", "srv/docs/new/deep/",
			"srv/docs/new/deep/plan.txt = a file the folder does not have yet\n", "srv/docs/notes.txt = the backup's notes\n",
			"srv/docs/own.txt = a file only the live folder has\n", "./"}, "\n")
		got := treeState(t, parent)
		gotLines, wantLines := strings.Split(got, "\n"), strings.Split(want, "\n")
		sort.Strings(gotLines)
		sort.Strings(wantLines)
		if strings.Join(gotLines, "\n") != strings.Join(wantLines, "\n") {
			t.Fatalf("the folder after a complete restore:\n%s\nwant:\n%s", got, strings.Join(wantLines, "\n"))
		}
	}

	// A folder that was not there is removed with everything the restore made in it, the folders
	// above it that the restore made included.
	parent := t.TempDir()
	dest := filepath.Join(parent, "a", "b", "docs")
	rep, err := RestoreTree(c, work, TreeTarget{Tree: p.Tree, Dest: dest, Keep: ".pre-restore-test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := UndoTreeRestore(rep, ".pre-restore-test"); err != nil {
		t.Fatal(err)
	}
	if after := treeState(t, parent); after != "./" {
		t.Fatalf("what a restore into a new folder left after it was taken back:\n%s", after)
	}
}

// What a restore keeps until it completes holds its room: the room check does not count a replaced
// file's room as given back when the restore keeps it (TreeTarget.Keep).
func TestTheRoomOfWhatARestoreKeepsIsNotGivenBack(t *testing.T) {
	tg := TreeTarget{Tree: Tree{Kind: TreeKindFolder, Name: "docs"}, Dest: "/srv/docs"}
	if !TreeRoomNeeds([]TreeTarget{tg}, false)[0].Replaces {
		t.Fatal("a restore that removes what it replaces does not count its room as given back")
	}
	tg.Keep = ".pre-restore-test"
	if TreeRoomNeeds([]TreeTarget{tg}, false)[0].Replaces {
		t.Fatal("a restore that keeps what it replaces counts its room as given back")
	}
}
