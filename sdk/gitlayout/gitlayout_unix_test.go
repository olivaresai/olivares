// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package gitlayout

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestReadNeverBlocksOnAFIFO: the session can write its .git and its worktree
// entry, so a FIFO at any pointer file, with or without a writer holding it
// open, is refused at once instead of holding the engine.
func TestReadNeverBlocksOnAFIFO(t *testing.T) {
	for _, name := range []string{".git", "commondir", "gitdir"} {
		for _, held := range []bool{false, true} {
			label := name
			if held {
				label += " held open"
			}
			t.Run(label, func(t *testing.T) {
				f := newFixture(t)
				path := filepath.Join(f.entry, name)
				if name == ".git" {
					path = filepath.Join(f.wt, ".git")
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := syscall.Mkfifo(path, 0o600); err != nil {
					t.Fatal(err)
				}
				if held {
					w, err := os.OpenFile(path, os.O_RDWR, 0)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { w.Close() })
				}
				done := make(chan bool, 1)
				go func() { _, ok := Read(f.wt); done <- ok }()
				select {
				case ok := <-done:
					if ok {
						t.Fatal("Read admitted a FIFO pointer")
					}
				case <-time.After(20 * time.Second):
					// End a blocked open or read.
					if w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
						w.Close()
					}
					t.Fatal("Read blocked on a FIFO pointer")
				}
			})
		}
	}
}

// TestNamesItselfNeverBlocksOnSwappedFIFO verifies that NamesItself opens
// commondir with O_NONBLOCK so a FIFO swapped in between Lstat and open is
// refused immediately instead of blocking waiting for a writer.
func TestNamesItselfNeverBlocksOnSwappedFIFO(t *testing.T) {
	base := t.TempDir()
	gitDir := filepath.Join(base, "gitdir")
	srcDir := filepath.Join(base, "src")
	if err := os.MkdirAll(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	regSrc := filepath.Join(srcDir, "reg")
	if err := os.WriteFile(regSrc, []byte(".\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fifoSrc := filepath.Join(srcDir, "fifo")
	if err := syscall.Mkfifo(fifoSrc, 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(gitDir, "commondir")
	tmp := filepath.Join(gitDir, ".commondir.swap")

	// Static FIFO must return false immediately.
	if err := os.Link(fifoSrc, target); err != nil {
		t.Fatal(err)
	}
	staticDone := make(chan bool, 1)
	go func() { staticDone <- NamesItself(gitDir) }()
	select {
	case ok := <-staticDone:
		if ok {
			t.Fatal("NamesItself admitted a FIFO")
		}
	case <-time.After(3 * time.Second):
		if w, err := os.OpenFile(fifoSrc, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			w.Close()
		}
		t.Fatal("NamesItself blocked >3s on a FIFO")
	}

	// Swap a regular "." file and a FIFO onto commondir continuously for a bounded
	// window (1.5 s) so any blocking open between Lstat and open hits reliably.
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for flip := 0; !stop.Load(); flip++ {
			src := regSrc
			if flip%2 == 1 {
				src = fifoSrc
			}
			if err := os.Link(src, tmp); err != nil {
				_ = os.Remove(tmp)
				continue
			}
			if err := os.Rename(tmp, target); err != nil {
				_ = os.Remove(tmp)
			}
		}
	}()
	defer func() {
		stop.Store(true)
		wg.Wait()
	}()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for attempt := 1; time.Now().Before(deadline); attempt++ {
		done := make(chan bool, 1)
		go func() { done <- NamesItself(gitDir) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			stop.Store(true)
			if w, err := os.OpenFile(fifoSrc, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				w.Close()
			}
			wg.Wait()
			t.Fatalf("NamesItself blocked >3s on a FIFO swapped in after Lstat (attempt %d)", attempt)
		}
	}
}

// TestNamesItselfNeverFollowsSwappedSymlink proves that NamesItself opens commondir
// with O_NOFOLLOW: even when a regular file ("no\n") is atomically swapped with a
// symbolic link to an external file containing ".\n" between Lstat and open,
// NamesItself must never follow the symlink and return true.
func TestNamesItselfNeverFollowsSwappedSymlink(t *testing.T) {
	base := t.TempDir()
	gitDir := filepath.Join(base, "gitdir")
	srcDir := filepath.Join(base, "src")
	if err := os.MkdirAll(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	regNo := filepath.Join(srcDir, "reg-no")
	if err := os.WriteFile(regNo, []byte("no\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideDot := filepath.Join(srcDir, "outside-dot")
	if err := os.WriteFile(outsideDot, []byte(".\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(gitDir, "commondir")
	tmp := filepath.Join(gitDir, ".commondir.swap")

	// Static symlink must be refused.
	if err := os.Symlink(outsideDot, target); err != nil {
		t.Fatal(err)
	}
	if NamesItself(gitDir) {
		t.Fatal("NamesItself followed a static symlink to an outside '.' file")
	}

	// Swap regular "no\n" (passes Lstat size<=4) and symlink -> outside "." file.
	// Without O_NOFOLLOW, hitting the window between Lstat and OpenFile follows the
	// symlink, reads ".", and returns true.
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for flip := 0; !stop.Load(); flip++ {
			_ = os.Remove(tmp)
			var err error
			if flip%2 == 0 {
				err = os.Link(regNo, tmp)
			} else {
				err = os.Symlink(outsideDot, tmp)
			}
			if err == nil {
				if rerr := os.Rename(tmp, target); rerr != nil {
					_ = os.Remove(tmp)
				}
			}
		}
	}()
	defer func() {
		stop.Store(true)
		wg.Wait()
	}()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for attempt := 1; time.Now().Before(deadline); attempt++ {
		if NamesItself(gitDir) {
			stop.Store(true)
			wg.Wait()
			t.Fatalf("NamesItself followed a symlink swapped in after Lstat (attempt %d)", attempt)
		}
	}
}

// TestReadPointerNeverFollowsSymlink verifies that readPointer opens git pointer
// files (.git, commondir, gitdir) with O_NOFOLLOW so a symlink pointer is refused.
func TestReadPointerNeverFollowsSymlink(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prefix string
	}{
		{name: ".git", prefix: "gitdir: "},
		{name: "commondir", prefix: ""},
		{name: "gitdir", prefix: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			path := filepath.Join(f.entry, tc.name)
			if tc.name == ".git" {
				path = filepath.Join(f.wt, ".git")
			}
			moved := filepath.Join(t.TempDir(), "target-pointer")
			if err := os.Rename(path, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, path); err != nil {
				t.Fatal(err)
			}
			if got := readPointer(path, tc.prefix); got != "" {
				t.Fatalf("readPointer(%s) followed symlink and returned %q", tc.name, got)
			}
			if _, ok := Read(f.wt); ok {
				t.Fatalf("Read admitted linked worktree whose %s is a symlink", tc.name)
			}
		})
	}
}
