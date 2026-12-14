// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// standFilesystems makes this test a host whose paths lie on the filesystems given by prefix, and
// whose existing files hold what held gives them.
func standFilesystems(t *testing.T, fss map[string]RoomFilesystem, held map[string]uint64) {
	t.Helper()
	prevProbe, prevHeld := roomProbe, roomHeldBy
	t.Cleanup(func() { roomProbe, roomHeldBy = prevProbe, prevHeld })
	roomProbe = func(p string) (RoomFilesystem, int, bool) {
		best := ""
		for prefix := range fss {
			if (p == prefix || strings.HasPrefix(p, prefix+"/")) && len(prefix) > len(best) {
				best = prefix
			}
		}
		if best == "" {
			return RoomFilesystem{}, 0, false
		}
		return fss[best], 0, true
	}
	roomHeldBy = func(p string, _ uint64) (uint64, bool) {
		n, ok := held[p]
		return n, ok
	}
}

func folderTree(name string, sizes ...int64) Tree {
	t := Tree{ID: treeID(TreeKindFolder, name), Kind: TreeKindFolder, Name: name}
	for i, size := range sizes {
		t.Files = append(t.Files, TreeFile{Path: filepath.ToSlash(filepath.Join("sub", string(rune('a'+i)))), SizeBytes: size})
	}
	return t
}

// The restore adds up what lands on each filesystem, the data directory's and the folders' together
// when they share one, and refuses naming the filesystem, every folder that lands there, the bytes it
// needs and the bytes free; a filesystem with room for its share is not named.
func TestARestoreAddsUpWhatLandsOnEachFilesystem(t *testing.T) {
	const blk = 4096
	standFilesystems(t, map[string]RoomFilesystem{
		"/":    {ID: 1, MountPoint: "/", BlockSize: blk, Avail: 1 << 30, FreeEntries: 1 << 20, HasEntries: true},
		"/srv": {ID: 2, MountPoint: "/srv", BlockSize: blk, Avail: 10 * blk, FreeEntries: 1 << 20, HasEntries: true},
	}, nil)
	// Each fits alone in /srv's ten blocks; together they do not.
	docs := TreeTarget{Tree: folderTree("docs", 3*blk, 1), Dest: "/srv/docs"}   // 2 folders + 4 blocks
	repo := TreeTarget{Tree: folderTree("repo", 2*blk, 100), Dest: "/srv/repo"} // 2 folders + 3 blocks
	home := TreeTarget{Tree: folderTree("home", 5*blk), Dest: "/home/docs"}
	err := CheckRestoreRoom(TreeRoomNeeds([]TreeTarget{docs, home}, false))
	if err != nil {
		t.Fatalf("one folder that fits was refused: %v", err)
	}
	err = CheckRestoreRoom(TreeRoomNeeds([]TreeTarget{docs, repo, home}, false))
	var short *NoRoomError
	if !errors.As(err, &short) || len(short.Short) != 1 {
		t.Fatalf("two folders that do not fit together: %v", err)
	}
	s := short.Short[0]
	if s.FS.MountPoint != "/srv" || s.NeedBytes != 11*blk || !s.BytesShort || s.EntriesShort {
		t.Fatalf("the shortfall: %+v", s)
	}
	msg := err.Error()
	for _, want := range []string{"nothing was restored", "the filesystem mounted at /srv", "writes 45056 bytes there and 40960 bytes are free",
		"folder docs (/srv/docs)", "folder repo (/srv/repo)"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the refusal lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "/home") {
		t.Fatalf("the refusal names a filesystem with room:\n%s", msg)
	}
}

// The inodes count where the filesystem keeps a count (a quota statfs reports, or a disk of small
// files), and are not checked where it keeps none (btrfs reports zero).
func TestARestoreCountsTheFilesAndFoldersItMakes(t *testing.T) {
	many := make([]int64, 50)
	tg := TreeTarget{Tree: folderTree("docs", many...), Dest: "/srv/docs"}
	standFilesystems(t, map[string]RoomFilesystem{
		"/srv": {ID: 2, MountPoint: "/srv", BlockSize: 4096, Avail: 1 << 30, FreeEntries: 40, HasEntries: true},
	}, nil)
	var short *NoRoomError
	if err := CheckRestoreRoom(TreeRoomNeeds([]TreeTarget{tg}, false)); !errors.As(err, &short) || !short.Short[0].EntriesShort ||
		short.Short[0].NeedEntries != 52 || !strings.Contains(err.Error(), "makes 52 files and folders there and 40 inodes are free") {
		t.Fatalf("52 entries on a filesystem with 40 inodes left: %v", err)
	}
	standFilesystems(t, map[string]RoomFilesystem{
		"/srv": {ID: 2, MountPoint: "/srv", BlockSize: 4096, Avail: 1 << 30},
	}, nil)
	if err := CheckRestoreRoom(TreeRoomNeeds([]TreeTarget{tg}, false)); err != nil {
		t.Fatalf("a filesystem that keeps no inode count: %v", err)
	}
}

// A forced restore over its own folder replaces the files of the same name: the room they hold comes
// back. A data tree an in-place restore moves aside keeps its room, so it gives nothing back.
func TestARestoreOverItsFolderCountsTheRoomOfWhatItReplaces(t *testing.T) {
	const blk = 4096
	tg := TreeTarget{Tree: folderTree("docs", 8*blk), Dest: "/srv/docs"}
	standFilesystems(t, map[string]RoomFilesystem{
		"/srv": {ID: 2, MountPoint: "/srv", BlockSize: blk, Avail: 4 * blk},
	}, map[string]uint64{"/srv/docs/sub/a": 8 * blk})
	if err := CheckRestoreRoom(TreeRoomNeeds([]TreeTarget{tg}, false)); err != nil {
		t.Fatalf("a restore over the same files: %v", err)
	}
	data := TreeTarget{Tree: Tree{ID: treeID(TreeKindData, "accounts"), Kind: TreeKindData, Name: "accounts",
		Files: []TreeFile{{Path: "sub/a", SizeBytes: 8 * blk}}}, Dest: "/srv/docs"}
	var short *NoRoomError
	if err := CheckRestoreRoom(TreeRoomNeeds([]TreeTarget{data}, true)); !errors.As(err, &short) {
		t.Fatalf("a data tree moved aside was given back its room: %v", err)
	}
}

// A bundle of 1.0.0 or 1.0.1 has the same tree description as today's: every tree records its
// files and their sizes, which the restore checks byte for byte as it writes them, and its own size,
// which the bundle's integrity check verifies before this plan runs. The plan counts the files; a
// tree whose own size is absent or zero is planned by them alone, and an empty tree needs its folder.
func TestARestorePlansATreeByItsFilesWhateverItsRecordedSize(t *testing.T) {
	const blk = 4096
	standFilesystems(t, map[string]RoomFilesystem{
		"/srv": {ID: 2, MountPoint: "/srv", BlockSize: blk, Avail: 3 * blk},
	}, nil)
	tree := folderTree("docs", 4*blk)
	tree.SizeBytes = 0
	var short *NoRoomError
	if err := CheckRestoreRoom(TreeRoomNeeds([]TreeTarget{{Tree: tree, Dest: "/srv/docs"}}, false)); !errors.As(err, &short) ||
		short.Short[0].NeedBytes != 6*blk {
		t.Fatalf("a tree with no recorded size: %v", err)
	}
	empty := folderTree("empty")
	if err := CheckRestoreRoom(TreeRoomNeeds([]TreeTarget{{Tree: empty, Dest: "/srv/empty"}}, false)); err != nil {
		t.Fatalf("an empty tree: %v", err)
	}
}

// A path statfs cannot read is not checked: the restore goes on as before and reports what it could
// not write as it goes.
func TestARestoreDoesNotRefuseWhatItCannotMeasure(t *testing.T) {
	standFilesystems(t, map[string]RoomFilesystem{}, nil)
	if err := CheckRestoreRoom(TreeRoomNeeds([]TreeTarget{{Tree: folderTree("docs", 1<<40), Dest: "/srv/docs"}}, false)); err != nil {
		t.Fatalf("an unreadable filesystem: %v", err)
	}
}
