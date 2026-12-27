// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// wrapOfflineForABI wraps cmd with policy and, when abiLabel == "abi2", redirects the
// real Wrap payload through TestMain's __owned_held_abi_helper so RunHelper executes the
// exact same serialized policy under forced Landlock ABI 2.
func wrapOfflineForABI(t *testing.T, cmd *exec.Cmd, policy Policy, abiLabel string) {
	t.Helper()
	state, err := Wrap(cmd, policy)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	if state.Mode != ModeLandlock {
		t.Fatalf("unexpected confinement state: %+v", state)
	}
	if abiLabel == "abi2" {
		if len(cmd.Args) < 3 || cmd.Args[1] != HelperArg {
			t.Fatalf("Wrap produced unexpected helper argv: %v", cmd.Args)
		}
		cmd.Args = append([]string{cmd.Args[0], "__owned_held_abi_helper", "2"}, cmd.Args[2:]...)
	}
}

func startSleepSibling(t *testing.T) *exec.Cmd {
	t.Helper()
	sibling := exec.Command("sleep", "60")
	if err := sibling.Start(); err != nil {
		t.Fatalf("start sibling sleep: %v", err)
	}
	t.Cleanup(func() {
		_ = sibling.Process.Kill()
		_ = sibling.Wait()
	})
	return sibling
}

// TestOfflineReadOnlyBlocksAllMutationPaths runs a real child under Policy{Offline: true}
// with no writable filesystem grant (the converter policy) on the CI kernel whatever its
// Landlock ABI and under forced Landlock ABI 2, and attempts every enumerated truncation,
// metadata/xattr/file_setattr, ioctl, and cross-process signaling syscall against files and
// a sibling process owned by the test user.
func TestOfflineReadOnlyBlocksAllMutationPaths(t *testing.T) {
	RequireLandlock(t, 1)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("offline seccomp filter targets Linux amd64 and arm64")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, abiLabel := range []string{"host", "abi2"} {
		t.Run(abiLabel, func(t *testing.T) {
			ungrantedDir := t.TempDir()
			grantedDir := t.TempDir()
			const want = "keep-every-single-byte-intact"
			ungrantedFile := filepath.Join(ungrantedDir, "data.db")
			grantedFile := filepath.Join(grantedDir, "readable.txt")
			beforeStat := map[string]unix.Stat_t{}
			for _, f := range []string{ungrantedFile, grantedFile} {
				if err := os.WriteFile(f, []byte(want), 0o600); err != nil {
					t.Fatal(err)
				}
				var st unix.Stat_t
				if err := unix.Lstat(f, &st); err != nil {
					t.Fatal(err)
				}
				beforeStat[f] = st
			}
			sibling := startSleepSibling(t)

			cmd := exec.Command(self, "-test.run=^TestOfflineReadOnlyChildProbe$")
			cmd.Env = append(os.Environ(),
				"OLV_RO_PROBE=1",
				"OLV_RO_UNGRANTED="+ungrantedFile,
				"OLV_RO_GRANTED="+grantedFile,
				"OLV_RO_SIBLING_PID="+strconv.Itoa(sibling.Process.Pid),
			)
			cmd.Dir = "/"
			policy := Policy{
				Offline:  true,
				ReadOnly: []string{"/usr", "/lib", "/lib64", filepath.Dir(self), grantedDir},
			}
			wrapOfflineForABI(t, cmd, policy, abiLabel)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("confined child probe failed: %v\n%s", err, out)
			}
			if err := unix.Kill(sibling.Process.Pid, 0); err != nil {
				t.Fatalf("sibling process %d did not survive confined child: %v\n%s", sibling.Process.Pid, err, out)
			}
			for _, f := range []string{ungrantedFile, grantedFile} {
				got, rerr := os.ReadFile(f)
				if rerr != nil {
					t.Fatalf("read %s: %v", f, rerr)
				}
				if string(got) != want {
					t.Fatalf("%s modified under offline read-only confinement: got %q, want %q\n%s", f, got, want, out)
				}
				var after unix.Stat_t
				if err := unix.Lstat(f, &after); err != nil {
					t.Fatalf("lstat %s: %v", f, err)
				}
				before := beforeStat[f]
				if after.Mode != before.Mode || after.Uid != before.Uid || after.Gid != before.Gid || after.Mtim != before.Mtim {
					t.Fatalf("%s metadata changed: before=(mode=%#o uid=%d gid=%d mtim=%v) after=(mode=%#o uid=%d gid=%d mtim=%v)\n%s",
						f, before.Mode, before.Uid, before.Gid, before.Mtim, after.Mode, after.Uid, after.Gid, after.Mtim, out)
				}
			}
			for _, marker := range []string{
				"read-granted=ok",
				"truncate-ungranted=EPERM",
				"truncate-granted=EPERM",
				"ftruncate-stdout=EPERM",
				"ftruncate-ro=EPERM",
				"fallocate-ro=EPERM",
				"openat-trunc-ungranted=EPERM",
				"openat-trunc-granted=EPERM",
				"openat-wronly-ungranted=denied",
				"openat-wronly-granted=denied",
				"openat2=ENOSYS",
				"open_by_handle_at=EPERM",
				"io_uring_setup=EPERM",
				"unlink-ungranted=denied",
				"fchmod-ro=EPERM",
				"fchmodat-ungranted=EPERM",
				"fchmodat-granted=EPERM",
				"fchmodat2-ungranted=EPERM",
				"fchown-ro=EPERM",
				"fchownat-ungranted=EPERM",
				"utimensat-ungranted=EPERM",
				"utimensat-granted=EPERM",
				"setxattr-ungranted=EPERM",
				"lsetxattr-ungranted=EPERM",
				"fsetxattr-ro=EPERM",
				"setxattrat-ungranted=EPERM",
				"removexattr-ungranted=EPERM",
				"lremovexattr-ungranted=EPERM",
				"fremovexattr-ro=EPERM",
				"removexattrat-ungranted=EPERM",
				"file_setattr-ungranted=EPERM",
				"mount_setattr=EPERM",
				"open_tree_attr=EPERM",
				"ioctl-setflags=EPERM",
				"ioctl-setflags32=EPERM",
				"ioctl-fssetxattr=EPERM",
				"ioctl-setversion=EPERM",
				"ioctl-enable-verity=EPERM",
				"kill-sibling=EPERM",
				"kill-sibling-zero=EPERM",
				"kill-neg1=EPERM",
				"kill-zero=EPERM",
				"tgkill-sibling=EPERM",
				"tkill-self=EPERM",
				"pidfd_send_signal-sibling=EPERM",
				"rt_sigqueueinfo-sibling=EPERM",
				"rt_tgsigqueueinfo-sibling=EPERM",
				"process_madvise=EPERM",
				"process_mrelease=EPERM",
				"kill-self=ok",
				"tgkill-self=ok",
			} {
				if !strings.Contains(string(out), marker) {
					t.Errorf("missing expected refusal %q in output:\n%s", marker, out)
				}
			}
			if runtime.GOARCH == "amd64" {
				for _, marker := range []string{
					"creat-ungranted=EPERM",
					"open-trunc-ungranted=EPERM",
					"open-trunc-granted=EPERM",
					"chmod-ungranted=EPERM",
					"chown-ungranted=EPERM",
					"lchown-ungranted=EPERM",
					"utime-ungranted=EPERM",
					"utimes-ungranted=EPERM",
					"futimesat-ungranted=EPERM",
				} {
					if !strings.Contains(string(out), marker) {
						t.Errorf("missing expected amd64 refusal %q in output:\n%s", marker, out)
					}
				}
			}
		})
	}
}

// TestOfflineReadOnlyWithWritableDeviceStillEnforcesFilter proves R1: granting a writable
// device such as /dev/null does not disable the read-only seccomp filter. Writing to
// /dev/null still succeeds while truncation, chmod, and sibling signaling stay refused.
func TestOfflineReadOnlyWithWritableDeviceStillEnforcesFilter(t *testing.T) {
	RequireLandlock(t, 1)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("offline seccomp filter targets Linux amd64 and arm64")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, abiLabel := range []string{"host", "abi2"} {
		t.Run(abiLabel, func(t *testing.T) {
			ungrantedDir := t.TempDir()
			grantedDir := t.TempDir()
			const want = "dev-null-must-not-disable-ro-filter"
			ungrantedFile := filepath.Join(ungrantedDir, "secret.key")
			grantedFile := filepath.Join(grantedDir, "doc.txt")
			for _, f := range []string{ungrantedFile, grantedFile} {
				if err := os.WriteFile(f, []byte(want), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			sibling := startSleepSibling(t)

			cmd := exec.Command(self, "-test.run=^TestOfflineReadOnlyWritableDeviceChild$")
			cmd.Env = append(os.Environ(),
				"OLV_RO_DEV_PROBE=1",
				"OLV_RO_UNGRANTED="+ungrantedFile,
				"OLV_RO_GRANTED="+grantedFile,
				"OLV_RO_SIBLING_PID="+strconv.Itoa(sibling.Process.Pid),
			)
			cmd.Dir = "/"
			policy := Policy{
				Offline:  true,
				ReadOnly: []string{"/usr", "/lib", "/lib64", filepath.Dir(self), grantedDir},
				Devices:  []Device{{Path: "/dev/null", Write: true}},
			}
			wrapOfflineForABI(t, cmd, policy, abiLabel)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("writable-device child probe failed: %v\n%s", err, out)
			}
			for _, marker := range []string{
				"devnull-write=ok",
				"truncate-ungranted=EPERM",
				"truncate-granted=EPERM",
				"fchmodat-ungranted=EPERM",
				"kill-sibling=EPERM",
			} {
				if !strings.Contains(string(out), marker) {
					t.Errorf("missing expected output %q:\n%s", marker, out)
				}
			}
			for _, f := range []string{ungrantedFile, grantedFile} {
				got, rerr := os.ReadFile(f)
				if rerr != nil || string(got) != want {
					t.Fatalf("%s modified: got %q err=%v", f, got, rerr)
				}
				info, serr := os.Stat(f)
				if serr != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("%s mode changed: %v %v", f, info.Mode(), serr)
				}
			}
		})
	}
}

// TestOfflineReadOnlyParentTimeoutKillWorks proves that scoping kill/tgkill inside the
// confined child never impairs the parent's ability to terminate a hung converter on timeout.
func TestOfflineReadOnlyParentTimeoutKillWorks(t *testing.T) {
	RequireLandlock(t, 1)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("offline seccomp filter targets Linux amd64 and arm64")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestOfflineReadOnlySleepChild$")
	cmd.Env = append(os.Environ(), "OLV_RO_SLEEP=1")
	cmd.Dir = "/"
	policy := Policy{
		Offline:  true,
		ReadOnly: []string{"/usr", "/lib", "/lib64", filepath.Dir(self)},
	}
	if _, err := Wrap(cmd, policy); err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	start := time.Now()
	err = cmd.Run()
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("sleeping confined child exited nil; expected parent timeout kill")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("parent timeout kill took too long (%s): %v", elapsed, err)
	}
}

func TestOfflineReadOnlySleepChild(t *testing.T) {
	if os.Getenv("OLV_RO_SLEEP") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
}

func TestOfflineReadOnlyWritableDeviceChild(t *testing.T) {
	if os.Getenv("OLV_RO_DEV_PROBE") != "1" {
		return
	}
	ungranted := os.Getenv("OLV_RO_UNGRANTED")
	granted := os.Getenv("OLV_RO_GRANTED")
	siblingPid, err := strconv.Atoi(os.Getenv("OLV_RO_SIBLING_PID"))
	if err != nil || siblingPid <= 0 {
		t.Fatalf("bad sibling pid: %q", os.Getenv("OLV_RO_SIBLING_PID"))
	}

	fd, err := unix.Open("/dev/null", unix.O_WRONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("open /dev/null O_WRONLY failed: %v", err)
	}
	if n, err := unix.Write(fd, []byte("ok")); err != nil || n != 2 {
		_ = unix.Close(fd)
		t.Fatalf("write /dev/null failed: n=%d err=%v", n, err)
	}
	_ = unix.Close(fd)
	fmt.Println("devnull-write=ok")

	checkErrno := func(label string, err error, want syscall.Errno) {
		if !errors.Is(err, want) {
			t.Fatalf("%s: got %v, want %v", label, err, want)
		}
		fmt.Printf("%s=%s\n", label, unix.ErrnoName(want))
	}
	checkErrno("truncate-ungranted", unix.Truncate(ungranted, 0), unix.EPERM)
	checkErrno("truncate-granted", unix.Truncate(granted, 0), unix.EPERM)
	checkErrno("fchmodat-ungranted", unix.Fchmodat(unix.AT_FDCWD, ungranted, 0o666, 0), unix.EPERM)
	checkErrno("kill-sibling", unix.Kill(siblingPid, 0), unix.EPERM)
}

func TestOfflineReadOnlyChildProbe(t *testing.T) {
	if os.Getenv("OLV_RO_PROBE") != "1" {
		return
	}
	ungranted := os.Getenv("OLV_RO_UNGRANTED")
	granted := os.Getenv("OLV_RO_GRANTED")
	siblingPid, err := strconv.Atoi(os.Getenv("OLV_RO_SIBLING_PID"))
	if err != nil || siblingPid <= 0 {
		t.Fatalf("bad sibling pid: %q", os.Getenv("OLV_RO_SIBLING_PID"))
	}

	// Control: reading the granted file succeeds.
	if b, err := os.ReadFile(granted); err != nil || len(b) == 0 {
		t.Fatalf("read granted file failed: %v", err)
	}
	fmt.Println("read-granted=ok")

	checkErrno := func(label string, err error, want syscall.Errno) {
		if !errors.Is(err, want) {
			t.Fatalf("%s: got %v, want %v", label, err, want)
		}
		fmt.Printf("%s=%s\n", label, unix.ErrnoName(want))
	}
	checkDenied := func(label string, err error) {
		if err == nil {
			t.Fatalf("%s: succeeded unexpectedly", label)
		}
		fmt.Printf("%s=denied\n", label)
	}

	// 1. truncate(2) on both ungranted and granted files.
	checkErrno("truncate-ungranted", unix.Truncate(ungranted, 0), unix.EPERM)
	checkErrno("truncate-granted", unix.Truncate(granted, 0), unix.EPERM)

	// 2. ftruncate(2) on stdout and on a read-only fd.
	checkErrno("ftruncate-stdout", unix.Ftruncate(1, 0), unix.EPERM)
	roFD, err := unix.Open(granted, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("open granted O_RDONLY: %v", err)
	}
	defer unix.Close(roFD)
	checkErrno("ftruncate-ro", unix.Ftruncate(roFD, 0), unix.EPERM)

	// 3. fallocate(2) on an open fd.
	checkErrno("fallocate-ro", unix.Fallocate(roFD, 0, 0, 4), unix.EPERM)

	// 4. openat(2) with O_TRUNC (both O_RDONLY|O_TRUNC and O_WRONLY|O_TRUNC) and O_WRONLY.
	_, err = unix.Openat(unix.AT_FDCWD, ungranted, unix.O_RDONLY|unix.O_TRUNC, 0)
	checkErrno("openat-trunc-ungranted", err, unix.EPERM)
	_, err = unix.Openat(unix.AT_FDCWD, granted, unix.O_RDONLY|unix.O_TRUNC, 0)
	checkErrno("openat-trunc-granted", err, unix.EPERM)
	_, err = unix.Openat(unix.AT_FDCWD, ungranted, unix.O_WRONLY, 0)
	checkDenied("openat-wronly-ungranted", err)
	_, err = unix.Openat(unix.AT_FDCWD, granted, unix.O_WRONLY, 0)
	checkDenied("openat-wronly-granted", err)

	// 5. openat2(2) returns ENOSYS so callers fall back to openat.
	_, err = unix.Openat2(unix.AT_FDCWD, granted, &unix.OpenHow{Flags: unix.O_RDONLY})
	checkErrno("openat2", err, unix.ENOSYS)

	// 6. open_by_handle_at(2) denied with EPERM.
	var fh [16]byte
	_, _, errno := unix.Syscall(unix.SYS_OPEN_BY_HANDLE_AT, uintptr(roFD), uintptr(unsafe.Pointer(&fh[0])), unix.O_RDONLY)
	checkErrno("open_by_handle_at", errno, unix.EPERM)

	// 7. io_uring_setup(2) denied with EPERM.
	var params [120]byte
	_, _, errno = unix.Syscall(unix.SYS_IO_URING_SETUP, 1, uintptr(unsafe.Pointer(&params[0])), 0)
	checkErrno("io_uring_setup", errno, unix.EPERM)

	// 8. unlink(2) blocked by Landlock.
	checkDenied("unlink-ungranted", unix.Unlink(ungranted))

	// 9. B1: permission, ownership, timestamp, xattr, file_setattr, and mount_setattr families.
	uPtr, err := unix.BytePtrFromString(ungranted)
	if err != nil {
		t.Fatal(err)
	}
	gPtr, err := unix.BytePtrFromString(granted)
	if err != nil {
		t.Fatal(err)
	}
	xattrName, err := unix.BytePtrFromString("user.olv_probe")
	if err != nil {
		t.Fatal(err)
	}
	xattrVal := []byte("pwn")
	uid, gid := os.Getuid(), os.Getgid()
	atFDCWD := unix.AT_FDCWD

	checkErrno("fchmod-ro", unix.Fchmod(roFD, 0o666), unix.EPERM)
	checkErrno("fchmodat-ungranted", unix.Fchmodat(unix.AT_FDCWD, ungranted, 0o666, 0), unix.EPERM)
	checkErrno("fchmodat-granted", unix.Fchmodat(unix.AT_FDCWD, granted, 0o666, 0), unix.EPERM)
	_, _, errno = unix.Syscall6(unix.SYS_FCHMODAT2, uintptr(atFDCWD), uintptr(unsafe.Pointer(uPtr)), 0o666, 0, 0, 0)
	checkErrno("fchmodat2-ungranted", errno, unix.EPERM)

	checkErrno("fchown-ro", unix.Fchown(roFD, uid, gid), unix.EPERM)
	checkErrno("fchownat-ungranted", unix.Fchownat(unix.AT_FDCWD, ungranted, uid, gid, 0), unix.EPERM)

	ts := []unix.Timespec{{Sec: 123456, Nsec: 0}, {Sec: 123456, Nsec: 0}}
	checkErrno("utimensat-ungranted", unix.UtimesNanoAt(unix.AT_FDCWD, ungranted, ts, 0), unix.EPERM)
	checkErrno("utimensat-granted", unix.UtimesNanoAt(unix.AT_FDCWD, granted, ts, 0), unix.EPERM)

	checkErrno("setxattr-ungranted", unix.Setxattr(ungranted, "user.olv_probe", xattrVal, 0), unix.EPERM)
	checkErrno("lsetxattr-ungranted", unix.Lsetxattr(ungranted, "user.olv_probe", xattrVal, 0), unix.EPERM)
	checkErrno("fsetxattr-ro", unix.Fsetxattr(roFD, "user.olv_probe", xattrVal, 0), unix.EPERM)
	var xattrArgs [32]byte
	_, _, errno = unix.Syscall6(unix.SYS_SETXATTRAT, uintptr(atFDCWD), uintptr(unsafe.Pointer(uPtr)), 0, uintptr(unsafe.Pointer(xattrName)), uintptr(unsafe.Pointer(&xattrArgs[0])), uintptr(len(xattrArgs)))
	checkErrno("setxattrat-ungranted", errno, unix.EPERM)

	checkErrno("removexattr-ungranted", unix.Removexattr(ungranted, "user.olv_probe"), unix.EPERM)
	checkErrno("lremovexattr-ungranted", unix.Lremovexattr(ungranted, "user.olv_probe"), unix.EPERM)
	checkErrno("fremovexattr-ro", unix.Fremovexattr(roFD, "user.olv_probe"), unix.EPERM)
	_, _, errno = unix.Syscall6(unix.SYS_REMOVEXATTRAT, uintptr(atFDCWD), uintptr(unsafe.Pointer(uPtr)), 0, uintptr(unsafe.Pointer(xattrName)), 0, 0)
	checkErrno("removexattrat-ungranted", errno, unix.EPERM)

	var fileAttr [32]byte
	_, _, errno = unix.Syscall6(unix.SYS_FILE_SETATTR, uintptr(atFDCWD), uintptr(unsafe.Pointer(uPtr)), uintptr(unsafe.Pointer(&fileAttr[0])), uintptr(len(fileAttr)), 0, 0)
	checkErrno("file_setattr-ungranted", errno, unix.EPERM)

	var mountAttr [32]byte
	_, _, errno = unix.Syscall6(unix.SYS_MOUNT_SETATTR, uintptr(atFDCWD), uintptr(unsafe.Pointer(uPtr)), 0, uintptr(unsafe.Pointer(&mountAttr[0])), uintptr(len(mountAttr)), 0)
	checkErrno("mount_setattr", errno, unix.EPERM)
	_, _, errno = unix.Syscall6(unix.SYS_OPEN_TREE_ATTR, uintptr(atFDCWD), uintptr(unsafe.Pointer(uPtr)), 0, uintptr(unsafe.Pointer(&mountAttr[0])), uintptr(len(mountAttr)), 0)
	checkErrno("open_tree_attr", errno, unix.EPERM)

	// 10. R2: inode-mutating ioctl commands on an O_RDONLY descriptor.
	const (
		testFsIocSetFlags     = 0x40086602
		testFsIoc32SetFlags   = 0x40046602
		testFsIocFsSetXattr   = 0x401c5820
		testFsIocSetVersion   = 0x40087602
		testFsIocEnableVerity = 0x40806685
	)
	var flags64 uint64
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(roFD), uintptr(testFsIocSetFlags), uintptr(unsafe.Pointer(&flags64)))
	checkErrno("ioctl-setflags", errno, unix.EPERM)
	var flags32 uint32
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(roFD), uintptr(testFsIoc32SetFlags), uintptr(unsafe.Pointer(&flags32)))
	checkErrno("ioctl-setflags32", errno, unix.EPERM)
	var fsx [28]byte
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(roFD), uintptr(testFsIocFsSetXattr), uintptr(unsafe.Pointer(&fsx[0])))
	checkErrno("ioctl-fssetxattr", errno, unix.EPERM)
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(roFD), uintptr(testFsIocSetVersion), uintptr(unsafe.Pointer(&flags64)))
	checkErrno("ioctl-setversion", errno, unix.EPERM)
	var verity [128]byte
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(roFD), uintptr(testFsIocEnableVerity), uintptr(unsafe.Pointer(&verity[0])))
	checkErrno("ioctl-enable-verity", errno, unix.EPERM)

	// 11. B2: cross-process signaling denied; own-tgid kill/tgkill allowed.
	checkErrno("kill-sibling", unix.Kill(siblingPid, unix.SIGKILL), unix.EPERM)
	checkErrno("kill-sibling-zero", unix.Kill(siblingPid, 0), unix.EPERM)
	checkErrno("kill-neg1", unix.Kill(-1, unix.SIGKILL), unix.EPERM)
	checkErrno("kill-zero", unix.Kill(0, unix.SIGTERM), unix.EPERM)
	checkErrno("tgkill-sibling", unix.Tgkill(siblingPid, siblingPid, unix.SIGKILL), unix.EPERM)

	selfPid := os.Getpid()
	selfTid := unix.Gettid()
	_, _, errno = unix.Syscall(unix.SYS_TKILL, uintptr(selfTid), 0, 0)
	checkErrno("tkill-self", errno, unix.EPERM)

	pidfd, _, pErrno := unix.Syscall(unix.SYS_PIDFD_OPEN, uintptr(siblingPid), 0, 0)
	if pErrno != 0 {
		t.Fatalf("pidfd_open(sibling=%d): %v", siblingPid, pErrno)
	}
	defer unix.Close(int(pidfd))
	_, _, errno = unix.Syscall6(unix.SYS_PIDFD_SEND_SIGNAL, pidfd, uintptr(unix.SIGKILL), 0, 0, 0, 0)
	checkErrno("pidfd_send_signal-sibling", errno, unix.EPERM)

	var siginfo [128]byte
	_, _, errno = unix.Syscall(unix.SYS_RT_SIGQUEUEINFO, uintptr(siblingPid), uintptr(unix.SIGTERM), uintptr(unsafe.Pointer(&siginfo[0])))
	checkErrno("rt_sigqueueinfo-sibling", errno, unix.EPERM)
	_, _, errno = unix.Syscall6(unix.SYS_RT_TGSIGQUEUEINFO, uintptr(siblingPid), uintptr(siblingPid), uintptr(unix.SIGTERM), uintptr(unsafe.Pointer(&siginfo[0])), 0, 0)
	checkErrno("rt_tgsigqueueinfo-sibling", errno, unix.EPERM)

	_, _, errno = unix.Syscall6(unix.SYS_PROCESS_MADVISE, pidfd, 0, 0, 0, 0, 0)
	checkErrno("process_madvise", errno, unix.EPERM)
	_, _, errno = unix.Syscall(unix.SYS_PROCESS_MRELEASE, pidfd, 0, 0)
	checkErrno("process_mrelease", errno, unix.EPERM)

	// Controls: self-signaling (raise, abort, pthread_kill) must remain allowed.
	if err := unix.Kill(selfPid, 0); err != nil {
		t.Fatalf("kill(selfPid=%d, 0) unexpectedly failed: %v", selfPid, err)
	}
	fmt.Println("kill-self=ok")
	if err := unix.Tgkill(selfPid, selfTid, 0); err != nil {
		t.Fatalf("tgkill(selfPid=%d, selfTid=%d, 0) unexpectedly failed: %v", selfPid, selfTid, err)
	}
	fmt.Println("tgkill-self=ok")

	// 12. amd64-only legacy path syscalls.
	if runtime.GOARCH == "amd64" {
		const (
			amd64SysOpen      = 2
			amd64SysCreat     = 85
			amd64SysChmod     = 90
			amd64SysChown     = 92
			amd64SysLchown    = 94
			amd64SysUtime     = 132
			amd64SysUtimes    = 235
			amd64SysFutimesat = 261
		)
		_, _, errno = unix.Syscall(amd64SysCreat, uintptr(unsafe.Pointer(uPtr)), 0o600, 0)
		checkErrno("creat-ungranted", errno, unix.EPERM)
		_, _, errno = unix.Syscall(amd64SysOpen, uintptr(unsafe.Pointer(uPtr)), unix.O_RDONLY|unix.O_TRUNC, 0)
		checkErrno("open-trunc-ungranted", errno, unix.EPERM)
		_, _, errno = unix.Syscall(amd64SysOpen, uintptr(unsafe.Pointer(gPtr)), unix.O_RDONLY|unix.O_TRUNC, 0)
		checkErrno("open-trunc-granted", errno, unix.EPERM)
		_, _, errno = unix.Syscall(amd64SysChmod, uintptr(unsafe.Pointer(uPtr)), 0o666, 0)
		checkErrno("chmod-ungranted", errno, unix.EPERM)
		_, _, errno = unix.Syscall(amd64SysChown, uintptr(unsafe.Pointer(uPtr)), uintptr(uid), uintptr(gid))
		checkErrno("chown-ungranted", errno, unix.EPERM)
		_, _, errno = unix.Syscall(amd64SysLchown, uintptr(unsafe.Pointer(uPtr)), uintptr(uid), uintptr(gid))
		checkErrno("lchown-ungranted", errno, unix.EPERM)
		_, _, errno = unix.Syscall(amd64SysUtime, uintptr(unsafe.Pointer(uPtr)), 0, 0)
		checkErrno("utime-ungranted", errno, unix.EPERM)
		_, _, errno = unix.Syscall(amd64SysUtimes, uintptr(unsafe.Pointer(uPtr)), 0, 0)
		checkErrno("utimes-ungranted", errno, unix.EPERM)
		_, _, errno = unix.Syscall(amd64SysFutimesat, uintptr(atFDCWD), uintptr(unsafe.Pointer(uPtr)), 0)
		checkErrno("futimesat-ungranted", errno, unix.EPERM)
	}
}
