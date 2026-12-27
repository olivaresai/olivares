// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const stNoexec = 0x0008 // Linux MS_NOEXEC / ST_NOEXEC

func probeNoexecStatfs(dir string) error {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return nil
	}
	return noexecRefusal(st, dir)
}

func noexecRefusal(st unix.Statfs_t, dir string) error {
	if st.Flags&stNoexec != 0 {
		return fmt.Errorf("%w: data volume %s is mounted noexec; remount without noexec or pull the licensed container image", errOTAVolumeNoexec, dir)
	}
	return nil
}

// probeVolumeExec checks whether `<dataDir>/ota` allows executing programs: on a volume
// mounted `noexec`, executing a probe fails, and the caller says to remount without
// `noexec` or to switch to the licensed container image.
//
// `sudo olivares activate` runs it as root in a directory the server's own account owns,
// so it works through descriptors, never through a path that account could change under
// it: the data directory is opened once (a symbolic link to it, an administrator's
// choice, is followed there and nowhere below), ota is created and opened beside it
// without following a link, and each must belong to root, to the account running this
// command or to the server's account, and be writable by nobody else. In a container or a
// pod the data directory itself is the mount point, whose owner and mode the runtime gives
// (0777 from a local-path provisioner or an emptyDir, group-writable with an fsGroup) and a
// non-root engine cannot change: there the build is kept safe by ota, which must be the
// engine's own (openAppliedDir). The probe is a new
// file of this account, created exclusively under a random name, and it runs through
// its own descriptor, so what runs is what was written.
func probeVolumeExecOS(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("prepare %s: %w", dataDir, err)
	}
	dirFD, err := unix.Open(dataDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", dataDir, err)
	}
	defer func() { _ = unix.Close(dirFD) }()
	if !holdsAppliedRelease() {
		if err := safeProbeDirectory(dirFD, dataDir); err != nil {
			return err
		}
	}
	otaDir := filepath.Join(dataDir, appliedDirName)
	if err := unix.Mkdirat(dirFD, appliedDirName, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("prepare %s: %w", otaDir, err)
	}
	otaFD, err := openAppliedDir(dirFD, otaDir)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(otaFD) }()
	var fs unix.Statfs_t
	if err := unix.Fstatfs(otaFD, &fs); err == nil {
		if err := noexecRefusal(fs, otaDir); err != nil {
			return err
		}
	}
	if _, err := os.Stat("/bin/sh"); err != nil {
		// No shell to run a probe (a distroless image): the mount flags read above are the answer.
		return nil
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	name := ".exec-probe-" + hex.EncodeToString(suffix[:])
	wfd, err := unix.Openat(otaFD, name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o700)
	if err != nil {
		return fmt.Errorf("create exec probe in %s: %w", otaDir, err)
	}
	defer func() { _ = unix.Unlinkat(otaFD, name, 0) }()
	if _, err := unix.Write(wfd, []byte("#!/bin/sh\nexit 0\n")); err != nil {
		_ = unix.Close(wfd)
		return err
	}
	if err := unix.Fchmod(wfd, 0o700); err != nil {
		_ = unix.Close(wfd)
		return err
	}
	// The probe runs from a read-only descriptor of the very file written: a writable
	// one still open would make the kernel refuse to run it (ETXTBSY).
	rfd, err := unix.Open("/proc/self/fd/"+strconv.Itoa(wfd), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	_ = unix.Close(wfd)
	if err != nil {
		return fmt.Errorf("reopen the exec probe in %s: %w", otaDir, err)
	}
	probe := os.NewFile(uintptr(rfd), filepath.Join(otaDir, name))
	defer func() { _ = probe.Close() }()
	// The child receives the probe as its descriptor 3 and runs it by that descriptor.
	cmd := exec.Command("/proc/self/fd/3")
	cmd.ExtraFiles = []*os.File{probe}
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if err := cmd.Run(); err != nil {
		if errors.Is(err, os.ErrPermission) || strings.Contains(strings.ToLower(err.Error()), "permission denied") {
			return fmt.Errorf("%w: data volume %s is mounted noexec; remount without noexec or pull the licensed container image", errOTAVolumeNoexec, otaDir)
		}
		return probeNoexecStatfs(otaDir)
	}
	return nil
}

// openAppliedDir opens the ota directory of the data directory dirFD without following a link.
// On a host it refuses one safeProbeDirectory refuses. In a container or a pod ota must be the
// engine's own (ownedByEngine); write access its group or others have there, which a volume
// mounted with an fsGroup gives to everything in it, is taken back first.
func openAppliedDir(dirFD int, otaDir string) (int, error) {
	again := "run the command again"
	if holdsAppliedRelease() {
		again = "start the container again"
	}
	fd, err := unix.Openat(dirFD, appliedDirName, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			return -1, otaVolumeRefusal{errOTAVolumeUnsafe, fmt.Sprintf("refusing %s: it is not a directory (a symbolic link is refused); remove it and %s", otaDir, again)}
		}
		return -1, fmt.Errorf("open %s: %w", otaDir, err)
	}
	judge := safeProbeDirectory
	if holdsAppliedRelease() {
		judge = keepAppliedDirPrivate
	}
	if err := judge(fd, otaDir); err != nil {
		_ = unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

// keepAppliedDirPrivate is openAppliedDir's judgment in a container or a pod.
func keepAppliedDirPrivate(fd int, shown string) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("inspect %s: %w", shown, err)
	}
	if uid := appliedOwner(st.Ino, st.Uid); !ownedByEngine(uid) {
		return otaVolumeRefusal{errOTAVolumeUnsafe, fmt.Sprintf("refusing %s: it belongs to user id %d and Olivares AI runs as user id %d here; remove it, or give it to that account, and start the container again", shown, uid, os.Geteuid())}
	}
	if st.Mode&0o022 == 0 {
		return nil
	}
	_ = unix.Fchmod(fd, st.Mode&0o7700) // what it did is read below
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("inspect %s: %w", shown, err)
	}
	if st.Mode&0o022 != 0 {
		return otaVolumeRefusal{errOTAVolumeUnsafe, fmt.Sprintf("refusing %s: it is writable by its group or by others (mode %04o) and Olivares AI could not change that; use a data volume that keeps file modes", shown, st.Mode&0o7777)}
	}
	return nil
}

// pinAppliedDir names <dataDir>/ota by a descriptor of it, in a container or a pod, where others
// may write in dataDir and so put another directory in its place: what is read, written and proved
// under that name stays in the directory openAppliedDir accepted. The error is why it accepted
// none. The name is good until done is called. On a host it is the path.
func pinAppliedDir(dataDir string) (dir string, done func(), err error) {
	path := filepath.Join(dataDir, appliedDirName)
	if !holdsAppliedRelease() {
		return path, func() {}, nil
	}
	dirFD, err := unix.Open(dataDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", nil, fmt.Errorf("open %s: %w", dataDir, err)
	}
	defer func() { _ = unix.Close(dirFD) }()
	fd, err := openAppliedDir(dirFD, path)
	if err != nil {
		return "", nil, err
	}
	return "/proc/self/fd/" + strconv.Itoa(fd), func() { _ = unix.Close(fd) }, nil
}

// safeProbeDirectory refuses a directory the probe must not create and run a file in: one
// owned by an account other than root, the account running this command and the server's
// account, or writable by its group or by others.
func safeProbeDirectory(fd int, shown string) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("inspect %s: %w", shown, err)
	}
	return probeDirectoryRefusal(st.Mode, st.Uid, uint32(os.Geteuid()), serverAccountUID, shown)
}

// serverAccountUID is the user id of the server's account olivares, when it exists.
func serverAccountUID() (uint32, bool) {
	u, err := user.Lookup("olivares")
	if err != nil {
		return 0, false
	}
	id, err := strconv.ParseUint(u.Uid, 10, 32)
	return uint32(id), err == nil
}

// probeDirectoryRefusal is safeProbeDirectory's judgment of a directory of mode and owner
// uid, for a command running as euid; each refusal names its own remedy.
func probeDirectoryRefusal(mode, uid, euid uint32, server func() (uint32, bool), shown string) error {
	if mode&0o022 != 0 {
		return otaVolumeRefusal{errOTAVolumeUnsafe, fmt.Sprintf("refusing %s: it is writable by its group or by others (mode %04o); run `chmod go-w %s` and run the command again", shown, mode&0o7777, shellQuote(shown))}
	}
	if uid == 0 || uid == euid {
		return nil
	}
	if id, ok := server(); ok && id == uid {
		return nil
	}
	return otaVolumeRefusal{errOTAVolumeUnsafe, fmt.Sprintf("refusing %s: it belongs to user id %d, which is neither root, this account nor the server's account olivares; give it to the account that runs Olivares AI (`chown olivares %s`) and run the command again", shown, uid, shellQuote(shown))}
}
