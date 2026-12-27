// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// readEvents drains the inotify events queued on fd within wait, returning counts by mask bit.
func readEvents(t *testing.T, fd int, wait time.Duration) (closeWrite, dirNoise int) {
	t.Helper()
	buf := make([]byte, 64*(syscall.SizeofInotifyEvent+syscall.NAME_MAX+1))
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		got, err := syscall.Read(fd, buf)
		if err == syscall.EAGAIN {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for off := 0; off+syscall.SizeofInotifyEvent <= got; {
			ev := (*syscall.InotifyEvent)(unsafe.Pointer(&buf[off]))
			if ev.Mask&syscall.IN_CLOSE_WRITE != 0 {
				closeWrite++
			}
			if ev.Mask&(syscall.IN_ATTRIB|syscall.IN_CREATE|syscall.IN_MOVED_TO) != 0 {
				dirNoise++
			}
			off += syscall.SizeofInotifyEvent + int(ev.Len)
		}
	}
	return closeWrite, dirNoise
}

// An existing doorbell is rung in place: every ring closes the inode a path unit watches after
// writing it, stays the same file, and emits no IN_ATTRIB/IN_CREATE/IN_MOVED_TO on the parent
// directory (events that make systemd re-arm watches for an absent sibling PathChanged= spec and
// drop the ring, as measured on Ubuntu 24.04 / systemd 255).
func TestDoorbellRingsTheWatchedInodeEveryTime(t *testing.T) {
	for _, ring := range []struct {
		name string
		file string
		mode os.FileMode
		fn   func(string, time.Time) error
	}{
		{"license.changed", LicenseChangedFile, 0o600, TouchLicenseChanged},
	} {
		t.Run(ring.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := ring.fn(dir, time.Now()); err != nil { // absent: created atomically
				t.Fatal(err)
			}
			pubDir := filepath.Join(dir, PublicSubdir)
			path := filepath.Join(pubDir, ring.file)
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(fd)
			if _, err := syscall.InotifyAddWatch(fd, path, syscall.IN_CLOSE_WRITE|syscall.IN_DELETE_SELF|syscall.IN_MOVE_SELF); err != nil {
				t.Fatal(err)
			}
			dirFD, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(dirFD)
			if _, err := syscall.InotifyAddWatch(dirFD, pubDir, syscall.IN_ATTRIB|syscall.IN_CREATE|syscall.IN_MOVED_TO); err != nil {
				t.Fatal(err)
			}
			// The kernel merges identical events that wait unread at the queue's tail, so each ring
			// is read before the next, as systemd reads them.
			const rings = 5
			for i := 0; i < rings; i++ {
				if err := ring.fn(dir, time.Now()); err != nil {
					t.Fatal(err)
				}
				if got, _ := readEvents(t, fd, 100*time.Millisecond); got != 1 {
					t.Fatalf("ring %d closed the watched inode %d times, want once", i+1, got)
				}
				if _, noise := readEvents(t, dirFD, 50*time.Millisecond); noise != 0 {
					t.Fatalf("ring %d emitted %d parent-directory attrib/create/move event(s), want 0", i+1, noise)
				}
			}
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, after) || after.Mode().Perm() != ring.mode {
				t.Fatalf("the doorbell was not rung in place: same file %v, mode %v (want %v)", os.SameFile(before, after), after.Mode(), ring.mode)
			}
			if raw, err := os.ReadFile(path); err != nil || validTimestamp(string(raw)) != nil {
				t.Fatalf("doorbell content %q: %v", raw, err)
			}
		})
	}
}

// Starting from a 0644 license.changed (as published releases up to 1.0.5 leave it), the first
// ring changes the mode to 0600 and rings once more without fchmod so a path unit that dropped the
// first IN_CLOSE_WRITE during IN_ATTRIB watch re-arm still receives a clean IN_CLOSE_WRITE.
func TestDoorbellRingsCleanlyAfterModeChange(t *testing.T) {
	dir := t.TempDir()
	pubDir := filepath.Join(dir, PublicSubdir)
	if err := os.Mkdir(pubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(pubDir, LicenseChangedFile)
	if err := os.WriteFile(path, []byte("2026-01-01T00:00:00Z\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if _, err := syscall.InotifyAddWatch(fd, path, syscall.IN_CLOSE_WRITE|syscall.IN_ATTRIB); err != nil {
		t.Fatal(err)
	}
	dirFD, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(dirFD)
	if _, err := syscall.InotifyAddWatch(dirFD, pubDir, syscall.IN_ATTRIB|syscall.IN_CREATE|syscall.IN_MOVED_TO); err != nil {
		t.Fatal(err)
	}

	// Read events live while TouchLicenseChanged runs (matching systemd's epoll loop), because
	// Linux coalesces consecutive identical IN_CLOSE_WRITE events sitting unread at the tail of
	// an inotify queue.
	type evRec struct {
		closeWrite bool
		attrib     bool
	}
	stop := make(chan struct{})
	done := make(chan []evRec, 1)
	go func() {
		var seq []evRec
		buf := make([]byte, 64*(syscall.SizeofInotifyEvent+syscall.NAME_MAX+1))
		for {
			got, rerr := syscall.Read(fd, buf)
			if rerr == syscall.EAGAIN {
				select {
				case <-stop:
					done <- seq
					return
				default:
					time.Sleep(5 * time.Millisecond)
					continue
				}
			}
			if rerr != nil {
				done <- seq
				return
			}
			for off := 0; off+syscall.SizeofInotifyEvent <= got; {
				ev := (*syscall.InotifyEvent)(unsafe.Pointer(&buf[off]))
				seq = append(seq, evRec{
					closeWrite: ev.Mask&syscall.IN_CLOSE_WRITE != 0,
					attrib:     ev.Mask&syscall.IN_ATTRIB != 0,
				})
				off += syscall.SizeofInotifyEvent + int(ev.Len)
			}
		}
	}()

	if err := TouchLicenseChanged(dir, time.Now()); err != nil {
		close(stop)
		<-done
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	close(stop)
	seq := <-done

	gotClose := 0
	lastAttrib := -1
	lastClose := -1
	for i, e := range seq {
		if e.attrib {
			lastAttrib = i
		}
		if e.closeWrite {
			gotClose++
			lastClose = i
		}
	}
	if gotClose < 2 || lastClose <= lastAttrib {
		t.Fatalf("mode-change ring events=%+v: want >=2 IN_CLOSE_WRITE with the final IN_CLOSE_WRITE after IN_ATTRIB", seq)
	}
	_, _ = readEvents(t, dirFD, 50*time.Millisecond)

	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || after.Mode().Perm() != 0o600 {
		t.Fatalf("after mode-change ring: same file=%v mode=%v (want 0600)", os.SameFile(before, after), after.Mode().Perm())
	}

	// Next ring has mode already 0600: single IN_CLOSE_WRITE and zero parent-directory noise.
	if err := TouchLicenseChanged(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := readEvents(t, fd, 100*time.Millisecond); got != 1 {
		t.Fatalf("follow-up ring emitted %d IN_CLOSE_WRITE events, want 1", got)
	}
	if _, noise := readEvents(t, dirFD, 50*time.Millisecond); noise != 0 {
		t.Fatalf("follow-up ring emitted %d parent-directory events, want 0", noise)
	}
}

func validTimestamp(s string) error {
	if len(s) == 0 || s[len(s)-1] != '\n' {
		return os.ErrInvalid
	}
	_, err := time.Parse(time.RFC3339Nano, s[:len(s)-1])
	return err
}

// Only the doorbell itself is written: a symlink, a second hard link or a FIFO at its name is
// replaced, never written through, and a FIFO does not block the ring.
func TestDoorbellNeverWritesThroughALinkOrAFIFO(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			pub := filepath.Join(dir, PublicSubdir)
			if err := os.Mkdir(pub, 0o755); err != nil {
				t.Fatal(err)
			}
			private := filepath.Join(dir, "private.key")
			if err := os.WriteFile(private, []byte("private"), 0o600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(pub, LicenseChangedFile)
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(private, path)
			case "hardlink":
				err = os.Link(private, path)
			case "fifo":
				err = syscall.Mkfifo(path, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- TouchLicenseChanged(dir, time.Now()) }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the ring blocked")
			}
			if raw, err := os.ReadFile(private); err != nil || string(raw) != "private" {
				t.Fatalf("the ring wrote through the %s: %q %v", kind, raw, err)
			}
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				t.Fatalf("the %s was not replaced by a regular doorbell: %v %v", kind, info, err)
			}
			if kind == "hardlink" {
				if p, _ := os.Stat(private); os.SameFile(p, info) {
					t.Fatal("the doorbell is still the private file")
				}
			}
		})
	}
}
