// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dataowner

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A file system gives the number of an inode that is gone to a file it creates later:
// ext4 and XFS hand out the lowest free one. Begin knows what was there by number, so a
// file the command writes after it removed an entry that was there could be taken for
// that entry and left root's. A restore did exactly that: it retired the setup token,
// which replaced the public/setup.complete marker root's `first-boot --new-token` had
// left, then wrote the node's activation file, which took the marker's number, kept
// root's owner and stopped the engine from starting.

func fileNumber(t *testing.T, path string) fileID {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	return fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}
}

// heldOpen reports whether a descriptor of this process names the inode id.
func heldOpen(t *testing.T, id fileID) bool {
	t.Helper()
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		info, err := os.Stat(filepath.Join("/proc/self/fd", fd.Name()))
		if err != nil {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && (fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}) == id {
			return true
		}
	}
	return false
}

// What Begin found, and what Keep names, keeps its inode until Finish, removed or not: no
// file the command writes in the meantime can be given its number.
func TestWhatBeginFoundKeepsItsNumberUntilFinish(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "public", "setup.complete")
	write(t, marker)
	asRootOver(t, dir)
	h, err := Begin(dir, "olivares x")
	if err != nil || h == nil {
		t.Fatalf("Begin = %v, %v", h, err)
	}
	kept := filepath.Join(dir, "tools", "bin")
	write(t, kept)
	h.Keep(kept)
	ids := map[string]fileID{marker: fileNumber(t, marker), kept: fileNumber(t, kept)}
	for path := range ids {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for path, id := range ids {
		if !heldOpen(t, id) {
			t.Errorf("%s was removed during the run and its number is free again: the next file the run writes may take it", filepath.Base(path))
		}
	}
	if err := h.Finish(nil, nil); err != nil {
		t.Fatal(err)
	}
	for path, id := range ids {
		if heldOpen(t, id) {
			t.Errorf("%s is still held after Finish", filepath.Base(path))
		}
	}
}

// The case itself: files the run writes after it removed what was there are given, whatever
// numbers the file system hands them. On a file system that never reuses a number (tmpfs,
// btrfs) it cannot arise; the log says how many numbers were handed out again.
func TestFinishGivesAFileThatTookTheNumberOfAnEntryThatIsGone(t *testing.T) {
	dir := t.TempDir()
	const n = 64
	var found []string
	for i := range n {
		p := filepath.Join(dir, fmt.Sprintf("found-%02d", i))
		write(t, p)
		found = append(found, p)
	}
	given := asRootOver(t, dir)
	h, err := Begin(dir, "olivares x")
	if err != nil || h == nil {
		t.Fatalf("Begin = %v, %v", h, err)
	}
	numbers := map[fileID]bool{}
	for _, p := range found {
		numbers[fileNumber(t, p)] = true
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	var wrote []string
	reused := 0
	for i := range n {
		p := filepath.Join(dir, fmt.Sprintf("wrote-%02d", i))
		write(t, p)
		wrote = append(wrote, p)
		if numbers[fileNumber(t, p)] {
			reused++
		}
	}
	var sfs syscall.Statfs_t
	_ = syscall.Statfs(dir, &sfs)
	t.Logf("file system type 0x%x: %d of the %d files written took the number of a removed one", sfs.Type, reused, n)
	if err := h.Finish(nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range wrote {
		if _, ok := given[p]; !ok {
			t.Errorf("%s, written by the run, was left to root", filepath.Base(p))
		}
	}
}

func TestBeginNamesGivesReplacedFileEvenWhenPreviousAndTempWereRoots(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "install-manifest.json")
	target := filepath.Join(dir, "enterprise-activation.json")
	staleTmp := target + ".tmp"
	for _, p := range []string{keep, target, staleTmp} {
		write(t, p)
	}
	given := asRootOver(t, dir)

	h, err := BeginNames(dir, "olivares …", "enterprise-activation.json", "enterprise-activation.json.tmp")
	if err != nil || h == nil {
		t.Fatalf("BeginNames = %v, %v", h, err)
	}
	_ = os.Remove(staleTmp)
	if err := os.WriteFile(staleTmp, []byte("{\"version\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staleTmp, target); err != nil {
		t.Fatal(err)
	}
	if err := h.Finish(nil, nil); err != nil {
		t.Fatal(err)
	}
	if given[target] != [2]int{64042, 64043} {
		t.Fatalf("enterprise-activation.json given = %v, want [64042 64043]", given[target])
	}
	if _, ok := given[keep]; ok {
		t.Fatalf("unrelated root-owned file %s was given away", keep)
	}
}
