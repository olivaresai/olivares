// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// parentsRestore packs the registered folder <base>/srv/larkspur/platform-api, removes the folders above it as a clean
// machine has none, and restores the folder where it was, as root for an account whose ids differ from the source's.
// It returns base and the owners the restore gave.
func parentsRestore(t *testing.T) (string, map[string][2]int) {
	t.Helper()
	c := seamCipher(t)
	base := t.TempDir()
	srv := filepath.Join(base, "srv")
	parent := filepath.Join(srv, "larkspur")
	folder := filepath.Join(parent, "platform-api")
	seamWrite(t, filepath.Join(folder, "plan.md"), "Q1 rate engine migration plan", 0o640)
	for path, mode := range map[string]os.FileMode{srv: 0o755, parent: 0o751, folder: 0o755} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	packed, err := PackTree(c, TreeSource{Kind: TreeKindFolder, Name: "platform-api", Path: folder}, t.TempDir())
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, treeMemberDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(packed.sealed, filepath.Join(work, packed.Tree.Member)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(srv); err != nil {
		t.Fatal(err)
	}

	prevRoot, prevChown, prevFchown := treeRestoreAsRoot, treeLchown, treeFchown
	t.Cleanup(func() { treeRestoreAsRoot, treeLchown, treeFchown = prevRoot, prevChown, prevFchown })
	treeRestoreAsRoot = func() bool { return true }
	given := map[string][2]int{}
	treeLchown = func(path string, uid, gid int) error {
		given[path] = [2]int{uid, gid}
		return nil
	}
	treeFchown = func(f *os.File, uid, gid int) error {
		given[f.Name()] = [2]int{uid, gid}
		return nil
	}
	account := &TreeAccount{UID: 4242, GID: 4343}
	if _, err := RestoreTrees(c, work, []TreeTarget{{Tree: packed.Tree, Dest: folder, Account: account}}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	return base, given
}

// On a clean machine a registered folder's parents do not exist. The restore makes them with the mode the backup found
// them with, and a parent the engine's account owned where the backup was taken takes the account's ids on this
// machine, as the folder's own entries do: the account reaches its folder. A parent made root's with mode 0700 locked
// the engine's account out of every restored shared folder.
func TestARestoreMakesARegisteredFoldersMissingParentsAsTheBackupFoundThem(t *testing.T) {
	base, given := parentsRestore(t)
	for rel, want := range map[string]os.FileMode{"srv": 0o755, "srv/larkspur": 0o751} {
		info, err := os.Stat(filepath.Join(base, rel))
		if err != nil {
			t.Fatalf("%s was not made: %v", rel, err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s was made with mode %#o, want %#o as the backup found it", rel, got, want)
		}
	}
	if got, want := given[filepath.Join(base, "srv", "larkspur")], [2]int{4242, 4343}; got != want {
		t.Errorf("the folder above the registered folder was given %v, want the account's %v", got, want)
	}
}

// A bundle that recorded no folder above a tree (one taken before backups did), or a tree restored somewhere else:
// a folder the restore makes above it is 0755, never 0700, and the restore names every folder it made.
func TestARestoreMakesAParentItHasNoRecordOfTraversable(t *testing.T) {
	c := seamCipher(t)
	base := t.TempDir()
	folder := filepath.Join(base, "srv", "larkspur", "platform-api")
	seamWrite(t, filepath.Join(folder, "plan.md"), "a plan", 0o640)
	packed, err := PackTree(c, TreeSource{Kind: TreeKindFolder, Name: "platform-api", Path: folder}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(packed.Tree.Parents) == 0 || packed.Tree.Parents[len(packed.Tree.Parents)-1].Path != filepath.Dir(folder) {
		t.Fatalf("the backup recorded %+v as the folders above the tree", packed.Tree.Parents)
	}
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, treeMemberDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(packed.sealed, filepath.Join(work, packed.Tree.Member)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(base, "srv")); err != nil {
		t.Fatal(err)
	}
	unrecorded := packed.Tree
	unrecorded.Parents = nil
	rep, err := RestoreTrees(c, work, []TreeTarget{{Tree: unrecorded, Dest: folder}})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(base, "srv"), filepath.Join(base, "srv", "larkspur")} {
		if info, err := os.Stat(d); err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("%s: %v, %v; want a folder made 0755", d, info, err)
		}
	}
	want := []TreeParentMade{{Path: filepath.Join(base, "srv"), Mode: 0o755}, {Path: filepath.Join(base, "srv", "larkspur"), Mode: 0o755}}
	if len(rep.ParentsMade) != 2 || rep.ParentsMade[0] != want[0] || rep.ParentsMade[1] != want[1] || len(rep.ParentsSkipped) != 0 {
		t.Fatalf("the restore reports %+v made and %v skipped, want %+v made, none skipped", rep.ParentsMade, rep.ParentsSkipped, want)
	}
}

// A manifest that names as a folder above a tree anything but the tree's own ancestors, in order, with permission bits
// only, is refused: a restore makes and chowns nothing else.
func TestATreeNamesOnlyItsOwnAncestorsAsParents(t *testing.T) {
	good := Tree{ID: "folder-f", Kind: TreeKindFolder, Name: "f", Path: "/srv/larkspur/f", Member: treeMemberDir + "folder-f" + treeMemberExt,
		Parents: []TreeDir{{Path: "/srv", Mode: 0o755}, {Path: "/srv/larkspur", Mode: 0o755, UID: 999, GID: 989}}}
	if err := good.validate(); err != nil {
		t.Fatalf("a tree naming its own ancestors: %v", err)
	}
	for name, parents := range map[string][]TreeDir{
		"another folder":     {{Path: "/etc", Mode: 0o755}},
		"out of order":       {{Path: "/srv/larkspur", Mode: 0o755}, {Path: "/srv", Mode: 0o755}},
		"the tree itself":    {{Path: "/srv/larkspur/f", Mode: 0o755}},
		"a setuid bit":       {{Path: "/srv", Mode: 0o755}, {Path: "/srv/larkspur", Mode: 0o4755}},
		"a gap above a tree": {{Path: "/srv", Mode: 0o755}, {Path: "/srv/larkspur/x", Mode: 0o755}},
	} {
		bad := good
		bad.Parents = parents
		if err := bad.validate(); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	data := good
	data.Kind, data.ID, data.Member = TreeKindData, "data-f", treeMemberDir+"data-f"+treeMemberExt
	if err := data.validate(); err == nil {
		t.Error("a data tree naming folders above it: taken")
	}
}

// The folders a restore makes above a tree are root's until the restore gives them their owner. While root still has
// to act on another of them, a folder handed to another account would let that account swap the next one for a link,
// and root would then chmod whatever the link names. Here the account swaps the other made folder for a link to a file
// the moment the restore gives the first one its owner: the file keeps its mode.
func TestARestoreGivesNoFolderAboveATreeThroughALink(t *testing.T) {
	c := seamCipher(t)
	base := t.TempDir()
	srv := filepath.Join(base, "srv")
	parent := filepath.Join(srv, "larkspur")
	folder := filepath.Join(parent, "platform-api")
	seamWrite(t, filepath.Join(folder, "plan.md"), "a plan", 0o640)
	for path, mode := range map[string]os.FileMode{srv: 0o755, parent: 0o751, folder: 0o755} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	packed, err := PackTree(c, TreeSource{Kind: TreeKindFolder, Name: "platform-api", Path: folder}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, treeMemberDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(packed.sealed, filepath.Join(work, packed.Tree.Member)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(srv); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "shadow")
	if err := os.WriteFile(target, []byte("root's own file"), 0o600); err != nil {
		t.Fatal(err)
	}

	prevRoot, prevFchown := treeRestoreAsRoot, treeFchown
	t.Cleanup(func() { treeRestoreAsRoot, treeFchown = prevRoot, prevFchown })
	treeRestoreAsRoot = func() bool { return true }
	swapped := false
	treeFchown = func(f *os.File, uid, gid int) error {
		path := f.Name()
		if swapped || (path != srv && path != parent) {
			return nil
		}
		other := srv
		if path == srv {
			other = parent
		}
		swapped = true
		if err := os.Rename(other, other+".moved"); err != nil {
			t.Fatal(err)
		}
		return os.Symlink(target, other)
	}
	rep, _ := RestoreTrees(c, work, []TreeTarget{{Tree: packed.Tree, Dest: folder, Account: &TreeAccount{UID: 4242, GID: 4343}}})
	if !swapped {
		t.Fatal("the restore gave no made folder an owner: the case is not made")
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file a link named got mode %v (%v): root chmodded through the link", info.Mode().Perm(), err)
	}
	// Innermost first: the folder given its owner first is the inner one; the outer one, replaced by a link, is left as
	// made and named.
	if len(rep.ParentsSkipped) != 1 || !strings.HasPrefix(rep.ParentsSkipped[0], srv+": it was replaced") {
		t.Fatalf("the restore names %v as left as made, want %s", rep.ParentsSkipped, srv)
	}
}

// What a restore says it gave each folder it made is what it gave: the recorded mode and the owner only when the
// restore runs as root and the tree goes back where it was taken; the recorded mode with the restoring account as
// owner when it does not run as root; and the default mode when the tree goes elsewhere, said as such, not as a bundle
// with no record of the folder.
func TestARestoreSaysWhatItGaveEachFolderItMade(t *testing.T) {
	c := seamCipher(t)
	base := t.TempDir()
	folder := filepath.Join(base, "srv", "larkspur", "platform-api")
	seamWrite(t, filepath.Join(folder, "plan.md"), "a plan", 0o640)
	if err := os.Chmod(filepath.Join(base, "srv", "larkspur"), 0o751); err != nil {
		t.Fatal(err)
	}
	packed, err := PackTree(c, TreeSource{Kind: TreeKindFolder, Name: "platform-api", Path: folder}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := os.ReadFile(packed.sealed)
	if err != nil {
		t.Fatal(err)
	}
	restore := func(t *testing.T, dest string, asRoot bool) TreeParentMade {
		t.Helper()
		work := t.TempDir()
		if err := os.MkdirAll(filepath.Join(work, treeMemberDir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, packed.Tree.Member), sealed, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(base, "srv")); err != nil {
			t.Fatal(err)
		}
		prevRoot, prevFchown := treeRestoreAsRoot, treeFchown
		t.Cleanup(func() { treeRestoreAsRoot, treeFchown = prevRoot, prevFchown })
		treeRestoreAsRoot = func() bool { return asRoot }
		treeFchown = func(*os.File, int, int) error { return nil }
		rep, err := RestoreTrees(c, work, []TreeTarget{{Tree: packed.Tree, Dest: dest}})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range rep.ParentsMade {
			if filepath.Base(m.Path) == "larkspur" {
				return m
			}
		}
		t.Fatalf("the restore made no larkspur: %+v", rep.ParentsMade)
		return TreeParentMade{}
	}
	if m := restore(t, folder, true); !m.AsRecorded || !m.OwnerGiven || m.Mode != 0o751 {
		t.Errorf("in place, as root: %+v, want the recorded mode 0751 and the owner given", m)
	}
	if m := restore(t, folder, false); !m.AsRecorded || m.OwnerGiven {
		t.Errorf("in place, not as root: %+v, want the recorded mode and no owner given", m)
	}
	elsewhere := filepath.Join(base, "srv", "larkspur-restored", "platform-api")
	if err := os.RemoveAll(filepath.Join(base, "srv")); err != nil {
		t.Fatal(err)
	}
	if m := func() TreeParentMade {
		work := t.TempDir()
		if err := os.MkdirAll(filepath.Join(work, treeMemberDir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, packed.Tree.Member), sealed, 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := RestoreTrees(c, work, []TreeTarget{{Tree: packed.Tree, Dest: elsewhere}})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range rep.ParentsMade {
			if filepath.Base(m.Path) == "larkspur-restored" {
				return m
			}
		}
		t.Fatalf("the restore made no larkspur-restored: %+v", rep.ParentsMade)
		return TreeParentMade{}
	}(); m.AsRecorded || !m.Elsewhere || m.Mode != 0o755 {
		t.Errorf("elsewhere: %+v, want the default mode 0755, said as elsewhere", m)
	}
}
