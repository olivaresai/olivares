// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

// Package securetest models what a power cut leaves of the files the engine writes, for
// tests. It stands in for the disk behind the secure package's two flushes: a file's bytes
// are on the disk as they were at its last flush, and a directory's names as they were at
// its last flush. Nothing else is: ext4 commits names on its own timer and the bytes of an
// unflushed file later, so after a cut a name can stand over no bytes (measured on 1.0.5:
// four 0-byte sealer keys) or be gone.
package securetest

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/core/secure"
)

type inode struct{ dev, ino uint64 }

// Disk is what reached the disk since Watch.
type Disk struct {
	mu    sync.Mutex
	bytes map[inode][]byte
	names map[inode]map[string]inode // by the directory itself: a rename of it keeps what it names
}

// Watch records every flush of the secure package's durable writes until the test ends. The
// flushes are recorded, not made: the test's files are on a scratch filesystem nobody cuts. The
// flushes are the package's own, so a test that watches them must not run in parallel with
// others: t.Setenv refuses one that does.
func Watch(t testing.TB) *Disk {
	t.Helper()
	t.Setenv("OLIVARES_TEST_SECURE_DISK", "watched")
	d := &Disk{bytes: map[inode][]byte{}, names: map[inode]map[string]inode{}}
	t.Cleanup(secure.SetSyncHooksForTest(d.flushFile, d.flushDir))
	return d
}

func inodeOf(path string) (inode, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		return inode{}, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return inode{}, false
	}
	return inode{uint64(st.Dev), uint64(st.Ino)}, true //nolint:unconvert // Dev's width differs by platform
}

func (d *Disk) flushFile(f *os.File) error {
	b, err := os.ReadFile(f.Name())
	if err != nil {
		return err
	}
	in, ok := inodeOf(f.Name())
	if !ok {
		return os.ErrInvalid
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.bytes[in] = b
	return nil
}

func (d *Disk) flushDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	names := map[string]inode{}
	for _, e := range entries {
		if in, ok := inodeOf(filepath.Join(dir, e.Name())); ok {
			names[e.Name()] = in
		}
	}
	in, ok := inodeOf(dir + "/.")
	if !ok {
		return os.ErrInvalid
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.names[in] = names
	return nil
}

// AfterPowerCut is what a power cut now leaves at path, in the worst case: present reports
// whether the name is on the disk, and content the bytes behind it. A name that was never
// flushed is counted gone; a file whose bytes were never flushed is counted empty.
func (d *Disk) AfterPowerCut(path string) (present bool, content []byte) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, nil
	}
	dir, ok := inodeOf(filepath.Dir(abs) + "/.")
	if !ok {
		return false, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	in, ok := d.names[dir][filepath.Base(abs)]
	if !ok {
		return false, nil
	}
	return true, d.bytes[in]
}

// MustSurvive fails the test unless a power cut now leaves path exactly as it reads now.
func (d *Disk) MustSurvive(t testing.TB, path string) {
	t.Helper()
	now, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	present, content := d.AfterPowerCut(path)
	switch {
	case !present:
		t.Fatalf("a power cut now loses %s: its name was never flushed to the disk", path)
	case !bytes.Equal(content, now):
		t.Fatalf("a power cut now leaves %s with %d of its %d bytes: they were never flushed to the disk", path, len(content), len(now))
	}
}
