// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux && amd64

package confine

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func rawInt80Getpid() int64

// TestOfflineReadOnlyKillsForeignABIOnAMD64 proves that the offline seccomp arch check
// kills both x32 (__X32_SYSCALL_BIT) and i386 int 0x80 syscalls with SIGSYS so syscall
// numbering from another ABI cannot walk around the read-only filter.
func TestOfflineReadOnlyKillsForeignABIOnAMD64(t *testing.T) {
	RequireLandlock(t, 1)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	runConfined := func(t *testing.T, mode string) (*exec.ExitError, []byte) {
		t.Helper()
		cmd := exec.Command(self, "-test.run=^TestOfflineForeignABIChild$")
		cmd.Env = append(os.Environ(), "OLV_FOREIGN_ABI_MODE="+mode)
		cmd.Dir = "/"
		policy := Policy{
			Offline:  true,
			ReadOnly: []string{"/usr", "/lib", "/lib64", filepath.Dir(self)},
		}
		if _, err := Wrap(cmd, policy); err != nil {
			t.Fatalf("Wrap(%s): %v", mode, err)
		}
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("%s under offline confinement: err=%v (want SIGSYS exit)\n%s", mode, err, out)
		}
		return exitErr, out
	}

	t.Run("x32", func(t *testing.T) {
		// Control: unconfined x32 getpid does not kill the process (returns ENOSYS or pid).
		ctrl := exec.Command(self, "-test.run=^TestOfflineForeignABIChild$")
		ctrl.Env = append(os.Environ(), "OLV_FOREIGN_ABI_MODE=x32")
		if out, err := ctrl.CombinedOutput(); err != nil {
			t.Fatalf("unconfined x32 control failed: %v\n%s", err, out)
		}
		exitErr, out := runConfined(t, "x32")
		ws, ok := exitErr.Sys().(syscall.WaitStatus)
		if !ok || !ws.Signaled() || ws.Signal() != syscall.SIGSYS {
			t.Fatalf("x32 under offline confinement: status=%v (signal=%v), want SIGSYS\n%s", ws, ws.Signal(), out)
		}
	})

	t.Run("i386_int80", func(t *testing.T) {
		// Control: check whether this kernel has IA32 emulation enabled for int 0x80.
		ctrl := exec.Command(self, "-test.run=^TestOfflineForeignABIChild$")
		ctrl.Env = append(os.Environ(), "OLV_FOREIGN_ABI_MODE=int80")
		ctrlOut, ctrlErr := ctrl.CombinedOutput()
		if ctrlErr != nil {
			var exitErr *exec.ExitError
			if errors.As(ctrlErr, &exitErr) {
				if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGSEGV {
					t.Logf("kernel has IA32 emulation disabled (unconfined int 0x80 raised SIGSEGV); i386 syscall path cannot enter kernel")
					return
				}
			}
			t.Fatalf("unconfined int 0x80 control returned unexpected error: %v\n%s", ctrlErr, ctrlOut)
		}
		exitErr, out := runConfined(t, "int80")
		ws, ok := exitErr.Sys().(syscall.WaitStatus)
		if !ok || !ws.Signaled() || ws.Signal() != syscall.SIGSYS {
			t.Fatalf("i386 int 0x80 under offline confinement: status=%v (signal=%v), want SIGSYS\n%s", ws, ws.Signal(), out)
		}
	})
}

func TestOfflineForeignABIChild(t *testing.T) {
	switch os.Getenv("OLV_FOREIGN_ABI_MODE") {
	case "x32":
		r, _, errno := unix.Syscall(0x40000000|unix.SYS_GETPID, 0, 0, 0)
		fmt.Printf("x32-returned r=%d errno=%v\n", r, errno)
	case "int80":
		pid := rawInt80Getpid()
		fmt.Printf("int80-returned pid=%d\n", pid)
	}
}
