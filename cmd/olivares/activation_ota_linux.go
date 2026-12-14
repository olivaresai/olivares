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
// command or to the server's account, and be writable by nobody else. The probe is a new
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
	if err := safeProbeDirectory(dirFD, dataDir); err != nil {
		return err
	}
	otaDir := filepath.Join(dataDir, appliedDirName)
	if err := unix.Mkdirat(dirFD, appliedDirName, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("prepare %s: %w", otaDir, err)
	}
	otaFD, err := unix.Openat(dirFD, appliedDirName, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			return otaVolumeRefusal{errOTAVolumeUnsafe, fmt.Sprintf("refusing %s: it is not a directory (a symbolic link is refused); remove it and run the command again", otaDir)}
		}
		return fmt.Errorf("open %s: %w", otaDir, err)
	}
	defer func() { _ = unix.Close(otaFD) }()
	if err := safeProbeDirectory(otaFD, otaDir); err != nil {
		return err
	}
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
		return otaVolumeRefusal{errOTAVolumeUnsafe, fmt.Sprintf("refusing %s: it is writable by its group or by others (mode %04o); run `chmod go-w %s` and run the command again", shown, mode&0o7777, shown)}
	}
	if uid == 0 || uid == euid {
		return nil
	}
	if id, ok := server(); ok && id == uid {
		return nil
	}
	return otaVolumeRefusal{errOTAVolumeUnsafe, fmt.Sprintf("refusing %s: it belongs to user id %d, which is neither root, this account nor the server's account olivares; give it to the account that runs Olivares AI (`chown olivares %s`) and run the command again", shown, uid, shown)}
}
