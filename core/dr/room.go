// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// A restore either completes or changes nothing. A restore whose registered folder lands on a
// filesystem without room for it replaced the store and its keys, then stopped with «no space left on
// device» while it wrote the folder. CheckRestoreRoom adds up, before anything is written, what the
// restore writes on each filesystem it writes to, and refuses when a filesystem cannot take it.

// RestoreHeadroomBytes and RestoreHeadroomEntries are what a restore writes in the data directory
// beside the store and the trees it counts file by file: the signing keys, the markers of the erasure
// replay and of the restored sessions, the TLS files a bundle carries, the restore's journal, and the
// journal SQLite keeps while the restored store boots, verifies and seals. A bound, not a measure:
// each of these is kilobytes, and SQLite checkpoints its journal every thousand pages.
const (
	RestoreHeadroomBytes   = 32 << 20
	RestoreHeadroomEntries = 64
)

// RoomNeed is what a restore writes under one path.
type RoomNeed struct {
	// What names it to a person: «folder docs», «the store».
	What string
	// Path is where it is written: the tree's destination, or the store file's directory.
	Path string
	// Files are the regular files written there, by their path under Path and their size.
	Files []TreeFile
	// Dirs is the number of folders the files need, Path's own included.
	Dirs int64
	// Replaces says a file of the same name already there is removed before its new copy is
	// written (a tree restored over its folder with --force), so the room it holds counts.
	Replaces bool
	// Bytes and Entries are written there beside Files, as given.
	Bytes, Entries int64
}

// TreeRoomNeeds is what restoring targets writes, tree by tree. A data tree that is moved aside
// before it is restored (an in-place restore keeps the live one as *.pre-restore-*) keeps the room
// it holds, and so does a tree that keeps what it replaces until the restore completes
// (TreeTarget.Keep); any other tree replaces the files of the same name it finds.
func TreeRoomNeeds(targets []TreeTarget, dataTreesMovedAside bool) []RoomNeed {
	out := make([]RoomNeed, 0, len(targets))
	for _, tg := range targets {
		dirs := map[string]bool{".": true}
		for _, f := range tg.Tree.Files {
			for d := path.Dir(f.Path); d != "." && d != "/" && !dirs[d]; d = path.Dir(d) {
				dirs[d] = true
			}
		}
		out = append(out, RoomNeed{
			What:     treeRoomName(tg.Tree),
			Path:     tg.Dest,
			Files:    tg.Tree.Files,
			Dirs:     int64(len(dirs)),
			Replaces: tg.Keep == "" && (!dataTreesMovedAside || tg.Tree.Kind != TreeKindData),
		})
	}
	return out
}

func treeRoomName(t Tree) string {
	if t.Kind == TreeKindFolder {
		return "folder " + t.Name
	}
	return "the data directory's " + t.Name + " files"
}

// RoomFilesystem is a filesystem a restore writes to, as statfs reports it at the nearest folder that
// exists above what is written.
type RoomFilesystem struct {
	// ID tells filesystems apart (the device), MountPoint names one to a person.
	ID         uint64
	MountPoint string
	// BlockSize is the unit of allocation; Avail is the bytes this process can write there (root
	// counts the blocks reserved for root, another account does not),
	// FreeEntries the inodes left (HasEntries false when the filesystem keeps no count: btrfs).
	BlockSize   int64
	Avail       uint64
	FreeEntries uint64
	HasEntries  bool
	// Memory says the filesystem is held in memory (tmpfs, ramfs): what is written there takes
	// the host's memory.
	Memory bool
}

// roomProbe is the filesystem of path (or of the nearest folder above it that exists), and, for a
// regular file at path, what it holds there: its allocated bytes. A variable so a test can stand for
// a host's filesystems.
var roomProbe = probeRoom

// NoRoomError is a restore refused, before anything was written, because a filesystem it writes to
// cannot take what it writes there.
type NoRoomError struct {
	Short []RoomShortfall
}

// RoomShortfall is one filesystem without room: what lands there, what it needs and what it has.
type RoomShortfall struct {
	FS RoomFilesystem
	// What names each thing written there, with its path.
	What []string
	// NeedBytes and NeedEntries are what the restore writes there (less what it replaces);
	// BytesShort and EntriesShort say which of the two the filesystem cannot take.
	NeedBytes, NeedEntries   uint64
	BytesShort, EntriesShort bool
}

func (e *NoRoomError) Error() string {
	var b strings.Builder
	b.WriteString("nothing was restored: a filesystem this restore writes to has no room for what it writes there")
	for _, s := range e.Short {
		fmt.Fprintf(&b, "\n  the filesystem mounted at %s:", s.FS.MountPoint)
		if s.BytesShort {
			fmt.Fprintf(&b, " this restore writes %d bytes there and %d bytes are free;", s.NeedBytes, s.FS.Avail)
		}
		if s.EntriesShort {
			fmt.Fprintf(&b, " this restore makes %d files and folders there and %d inodes are free;", s.NeedEntries, s.FS.FreeEntries)
		}
		fmt.Fprintf(&b, " it holds %s", strings.Join(s.What, ", "))
	}
	return b.String()
}

// CheckRestoreRoom refuses with a *NoRoomError when, on any filesystem, what needs write there is
// more than it can take: the bytes, each file rounded up to the filesystem's block, and a block for
// each folder, against the space this process can write there (root's reserve included for root);
// the files and folders against the inodes left, where the filesystem counts them. A file of the same name that a need replaces gives
// back what it holds. Filesystems statfs cannot read are not checked (nil).
func CheckRestoreRoom(needs []RoomNeed) error {
	type tally struct {
		fs        RoomFilesystem
		what      []string
		need, ent uint64
		back      uint64
		backEnts  uint64
	}
	byFS := map[uint64]*tally{}
	var order []uint64
	for _, n := range needs {
		fsys, missing, ok := roomProbe(n.Path)
		if !ok {
			continue
		}
		t := byFS[fsys.ID]
		if t == nil {
			t = &tally{fs: fsys}
			byFS[fsys.ID] = t
			order = append(order, fsys.ID)
		}
		label := fmt.Sprintf("%s (%s)", n.What, n.Path)
		t.what = append(t.what, label)
		blk := uint64(fsys.BlockSize)
		if blk == 0 {
			blk = 4096
		}
		roundUp := func(size int64) uint64 {
			if size <= 0 {
				return 0
			}
			return (uint64(size) + blk - 1) / blk * blk
		}
		// The folders the restore makes above Path count like the tree's own.
		dirs := uint64(n.Dirs) + uint64(missing)
		t.need += dirs * blk
		t.ent += dirs
		for _, f := range n.Files {
			t.need += roundUp(f.SizeBytes)
			t.ent++
			if n.Replaces && missing == 0 {
				if held, ok := roomHeldBy(filepath.Join(n.Path, filepath.FromSlash(f.Path)), fsys.ID); ok {
					t.back += held
					t.backEnts++
				}
			}
		}
		if n.Bytes > 0 {
			t.need += uint64(n.Bytes)
		}
		if n.Entries > 0 {
			t.ent += uint64(n.Entries)
		}
	}
	var short []RoomShortfall
	for _, id := range order {
		t := byFS[id]
		need, ent := t.need, t.ent
		if t.back >= need {
			need = 0
		} else {
			need -= t.back
		}
		if t.backEnts >= ent {
			ent = 0
		} else {
			ent -= t.backEnts
		}
		s := RoomShortfall{FS: t.fs, What: t.what, NeedBytes: need, NeedEntries: ent}
		s.BytesShort = need > t.fs.Avail
		s.EntriesShort = t.fs.HasEntries && ent > t.fs.FreeEntries
		if s.BytesShort || s.EntriesShort {
			short = append(short, s)
		}
	}
	if len(short) == 0 {
		return nil
	}
	sort.SliceStable(short, func(i, j int) bool { return short[i].FS.MountPoint < short[j].FS.MountPoint })
	return &NoRoomError{Short: short}
}

// roomHeldBy is what the regular file at p holds on the filesystem id, if it is one there. A variable
// so a test can stand for a host's files.
var roomHeldBy = heldBy
