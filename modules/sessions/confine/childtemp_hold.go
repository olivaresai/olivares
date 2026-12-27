// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// ErrRootLockUnsupported is what TryHoldRoot answers when the storage under a child temporary root keeps
// no file locks: no engine can hold the root there, and none can tell that another one uses it.
var ErrRootLockUnsupported = errors.New("the storage of the data directory keeps no file locks")

// ChildTempRoot is the root UseChildTempRoot set for this process, "" when it set none.
func ChildTempRoot() string { return childRoot() }

// RootHold is an engine's hold of a child temporary root that it gives back before it ends
// (TryHoldRoot). Servers that share one data directory take it in turn: whoever holds it is the one
// whose sessions use that directory.
type RootHold struct {
	root string
	f    *os.File
}

// TryHoldRoot takes root's lock, the one HoldChildTemp takes for the life of the process, and does
// not wait for it. ErrChildTempHeld means that another engine holds it, in another process or in
// this one, and ErrRootLockUnsupported that nobody can.
func TryHoldRoot(root string) (*RootHold, error) {
	held.Lock()
	defer held.Unlock()
	if _, mine := held.locks[root]; mine || held.waiting[root] {
		return nil, ErrChildTempHeld
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		return nil, err
	}
	// The lock belongs to the file, not to its name: a lock file somebody removed while its engine
	// ran (the way out when a storage server keeps a dead client's lock) leaves the next one a new file.
	for range 3 {
		f, err := lockChildTemp(root + ".lock")
		if err != nil {
			if f != nil {
				_ = f.Close()
			}
			return nil, err
		}
		if f != nil && !namesFile(root+".lock", f) {
			_ = f.Close()
			continue
		}
		held.locks[root] = f
		return &RootHold{root: root, f: f}, nil
	}
	return nil, errors.New("the lock file of the child temporary root is being replaced")
}

// namesFile reports whether path still leads to the open file f.
func namesFile(path string, f *os.File) bool {
	named, err := os.Lstat(path)
	if err != nil {
		return false
	}
	opened, err := f.Stat()
	return err == nil && os.SameFile(named, opened)
}

// Release gives the root back. It is a no-op once it did, and on a nil hold.
func (h *RootHold) Release() {
	if h == nil {
		return
	}
	held.Lock()
	defer held.Unlock()
	if f, mine := held.locks[h.root]; !mine || f != h.f {
		return
	}
	delete(held.locks, h.root)
	unlockChildTemp(h.f)
}

// LockNote is what the lock file of a root says of the engine that wrote it last: the one that took
// the root, or a newer leader that waits for it. An engine of 1.0.5 or earlier writes none.
type LockNote struct {
	Server string `json:"server"`
	// Epoch is the store's leadership epoch the engine leads in (store.LeaderElector).
	Epoch uint64 `json:"epoch"`
}

// lockNoteLimit bounds what is read of a lock file.
const lockNoteLimit = 4 << 10

// ReadLockNote reads the note in root's lock file; false when there is none.
func ReadLockNote(root string) (LockNote, bool) {
	f, err := os.OpenFile(root+".lock", os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return LockNote{}, false
	}
	defer f.Close()
	var note LockNote
	// The first value only: a shorter note may leave the tail of a longer one behind for a moment.
	err = json.NewDecoder(io.LimitReader(f, lockNoteLimit)).Decode(&note)
	return note, err == nil && note.Server != ""
}

// WriteLockNote puts note in root's lock file, for whoever reads it from another machine too: it is
// on the storage when it returns. Neither writing nor reading it needs the lock.
func WriteLockNote(root string, note LockNote) error {
	b, err := json.Marshal(note)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	f, err := os.OpenFile(root+".lock", os.O_WRONLY|os.O_CREATE|openNoFollow, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(b, 0)
	if err == nil {
		err = f.Truncate(int64(len(b)))
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}
