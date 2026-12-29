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

// asRoot makes the restores of t set owners as root does, but through give: it gets the path and the ids of each
// entry that would get an owner, and what holds the entry open (nil for a link).
func asRoot(t *testing.T, give func(path string, f *os.File, uid, gid int) error) {
	t.Helper()
	prevRoot, prevChown, prevFchown := treeRestoreAsRoot, treeLchown, treeFchown
	t.Cleanup(func() { treeRestoreAsRoot, treeLchown, treeFchown = prevRoot, prevChown, prevFchown })
	treeRestoreAsRoot = func() bool { return true }
	treeLchown = func(in heldDir, name string, uid, gid int) error { return give(in.at(name), nil, uid, gid) }
	treeFchown = func(f *os.File, uid, gid int) error { return give(f.Name(), f, uid, gid) }
}

// A backup records numeric ids, and the engine's account has other ids on another
// machine: 999 for the package on one distribution, 998 on another, 65532 in the
// container. A tree restored for an account gives it what the engine owned where the
// backup was taken (the ids of the tree's own top directory) and keeps every other id.
func TestTreeTargetOwnerGivesTheAccountWhatTheEngineOwned(t *testing.T) {
	top := &tar.Header{Uid: 999, Gid: 998}
	account := &TreeAccount{UID: 4242, GID: 4343}
	for _, c := range []struct {
		name     string
		tg       TreeTarget
		top      *tar.Header
		uid, gid int
		want     [2]int
	}{
		{"the engine's entry", TreeTarget{Account: account}, top, 999, 998, [2]int{4242, 4343}},
		{"root's entry stays root's", TreeTarget{Account: account}, top, 0, 0, [2]int{0, 0}},
		{"an engine that ran as root", TreeTarget{Account: account}, &tar.Header{}, 0, 0, [2]int{4242, 4343}},
		{"another owner in the engine's group", TreeTarget{Account: account}, top, 100100, 998, [2]int{100100, 4343}},
		{"no account: as recorded", TreeTarget{}, top, 999, 998, [2]int{999, 998}},
		{"top not read yet: as recorded", TreeTarget{Account: account}, nil, 999, 998, [2]int{999, 998}},
	} {
		uid, gid := c.tg.owner(c.top, &tar.Header{Uid: c.uid, Gid: c.gid})
		if [2]int{uid, gid} != c.want {
			t.Errorf("%s: owner %d:%d, want %d:%d", c.name, uid, gid, c.want[0], c.want[1])
		}
	}
}

// Restored by root for an account, every entry of a tree the engine owned (its top
// directory, its directories, files and links) is the account's; without an account
// each keeps the ids the backup recorded.
func TestRestoreTreesByRootGivesTheAccountTheEnginesEntries(t *testing.T) {
	src := t.TempDir()
	for name, body := range map[string]string{
		"claude/bin/claude":     "#!/bin/sh\n",
		"claude/settings.json":  "{}\n",
		"codex/config/auth.ini": "[auth]\n",
	} {
		path := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("bin/claude", filepath.Join(src, "claude", "current")); err != nil {
		t.Fatal(err)
	}
	c, err := NewRawKeyCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	packed, err := PackTree(c, TreeSource{Kind: TreeKindData, Name: "tools", Path: src}, t.TempDir())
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

	var given map[string][2]int
	asRoot(t, func(path string, _ *os.File, uid, gid int) error {
		given[path] = [2]int{uid, gid}
		return nil
	})

	for _, c2 := range []struct {
		name    string
		account *TreeAccount
		want    [2]int
	}{
		{"for the account", &TreeAccount{UID: 4242, GID: 4343}, [2]int{4242, 4343}},
		{"as recorded", nil, [2]int{os.Geteuid(), os.Getegid()}},
		{"for root", &TreeAccount{UID: 0, GID: 0}, [2]int{0, 0}},
	} {
		given = map[string][2]int{}
		dest := filepath.Join(t.TempDir(), "tools")
		rep, err := RestoreTrees(c, work, []TreeTarget{{Tree: packed.Tree, Dest: dest, Account: c2.account}})
		if err != nil {
			t.Fatalf("%s: restore: %v", c2.name, err)
		}
		if rep.OwnerSkipped != 0 {
			t.Errorf("%s: %d owners skipped", c2.name, rep.OwnerSkipped)
		}
		walked := 0
		err = filepath.WalkDir(dest, func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			walked++
			owner, ok := given[path]
			switch {
			case !ok:
				t.Errorf("%s: %s was restored without an owner", c2.name, path)
			case owner != c2.want:
				t.Errorf("%s: %s is %d:%d, want %d:%d", c2.name, path, owner[0], owner[1], c2.want[0], c2.want[1])
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if walked != len(given) {
			t.Errorf("%s: %d entries restored, %d given an owner", c2.name, walked, len(given))
		}
		// What it gave root is listed, so the caller that gives root's new files to
		// the engine's account leaves those root's.
		wantRoot := 0
		if c2.want[0] == 0 {
			wantRoot = walked
		}
		if len(rep.RootOwned) != wantRoot {
			t.Errorf("%s: %d entries listed as root's, want %d", c2.name, len(rep.RootOwned), wantRoot)
		}
	}
}
