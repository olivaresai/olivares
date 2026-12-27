// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWrapClosesAllUnexpectedFileDescriptorsOnExec(t *testing.T) {
	RequireLandlock(t, 0)

	// Prepare two leaked non-CLOEXEC descriptors via cmd.ExtraFiles: a regular
	// pipe/file (which a name-based filter would miss) and /proc/self/uid_map
	// when readable.
	leakFile, err := os.CreateTemp(t.TempDir(), "leaked-fd-")
	if err != nil {
		t.Fatal(err)
	}
	defer leakFile.Close()

	leaked := []*os.File{leakFile}
	if uidMap, err := os.Open("/proc/self/uid_map"); err == nil {
		defer uidMap.Close()
		leaked = append(leaked, uidMap)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A caller that hands the program a file of its own says so, and only that one is left open.
	for handed, want := range []string{"FDS=0,1,2", "FDS=0,1,2,3"} {
		cmd := exec.Command(self, "__owned_list_open_fds")
		cmd.ExtraFiles = leaked
		if _, err := Wrap(cmd, Policy{
			ReadOnly:    []string{filepath.Dir(self), "/proc", "/lib", "/lib64", "/usr/lib", "/etc/ld.so.cache"},
			HandedFiles: handed,
		}); err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("confined child failed: %v\noutput: %s", err, out)
		}
		if got := strings.TrimSpace(string(out)); got != want {
			t.Fatalf("with %d files handed the confined child has %q open, want %q", handed, got, want)
		}
	}
}

func TestCloseExtraFDsOnExecRespectsPreservedSet(t *testing.T) {
	f1, err := os.CreateTemp(t.TempDir(), "fd-keep-")
	if err != nil {
		t.Fatal(err)
	}
	defer f1.Close()
	f2, err := os.CreateTemp(t.TempDir(), "fd-close-")
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()

	fd1, fd2 := int(f1.Fd()), int(f2.Fd())
	// Clear FD_CLOEXEC on both so we can observe CloseExtraFDsOnExec setting it.
	if _, err := unix.FcntlInt(uintptr(fd1), unix.F_SETFD, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := unix.FcntlInt(uintptr(fd2), unix.F_SETFD, 0); err != nil {
		t.Fatal(err)
	}
	if err := CloseExtraFDsOnExec(fd1); err != nil {
		t.Fatalf("CloseExtraFDsOnExec: %v", err)
	}
	flags1, err := unix.FcntlInt(uintptr(fd1), unix.F_GETFD, 0)
	if err != nil {
		t.Fatal(err)
	}
	flags2, err := unix.FcntlInt(uintptr(fd2), unix.F_GETFD, 0)
	if err != nil {
		t.Fatal(err)
	}
	if flags1&unix.FD_CLOEXEC != 0 {
		t.Fatalf("preserved fd %d unexpectedly got FD_CLOEXEC", fd1)
	}
	if flags2&unix.FD_CLOEXEC == 0 {
		t.Fatalf("unlisted fd %d did not get FD_CLOEXEC", fd2)
	}
	// Restore FD_CLOEXEC on fd1 so nothing leaks into other tests.
	unix.CloseOnExec(fd1)
}
