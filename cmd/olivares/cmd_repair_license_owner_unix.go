// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// repairLicenseOwnership repairs root-owned product license, state, and lock files in dataDir
// to dataDir's non-root account (uid:gid) using strictly fd-safe operations (openat with O_NOFOLLOW on
// every component, fstat checking S_ISREG + uid == 0 + nlink == 1, content/size validation on the
// open descriptor, then fchown, optional fchmod(0644) for activation locks, and fsync of both the
// file and its parent directory). It never touches symlinks, hardlinks, unrecognized files, or
// install-manifest.json, and returns nil when not running as root or when dataDir is absent or
// root-owned.
func repairLicenseOwnership(dataDir string, stderr io.Writer) error {
	if os.Geteuid() != 0 || dataDir == "" {
		return nil
	}
	rootFD, err := unix.Open(dataDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
			return nil
		}
		if stderr != nil {
			fmt.Fprintf(stderr, "olivares __repair-license-owner: skip %s: %v\n", dataDir, err)
		}
		return nil
	}
	defer func() { _ = unix.Close(rootFD) }()

	var rootSt unix.Stat_t
	if err := unix.Fstat(rootFD, &rootSt); err != nil {
		return nil
	}
	if rootSt.Mode&unix.S_IFMT != unix.S_IFDIR || rootSt.Uid == 0 {
		return nil
	}
	targetUID, targetGID := int(rootSt.Uid), int(rootSt.Gid)

	dirFDs := map[string]int{"": rootFD}
	defer func() {
		for k, fd := range dirFDs {
			if k != "" && fd >= 0 {
				_ = unix.Close(fd)
			}
		}
	}()
	openSubdir := func(sub string) (int, bool) {
		if fd, ok := dirFDs[sub]; ok {
			return fd, fd >= 0
		}
		fd, oerr := unix.Openat(rootFD, sub, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if oerr != nil {
			dirFDs[sub] = -1
			return -1, false
		}
		var subSt unix.Stat_t
		if ferr := unix.Fstat(fd, &subSt); ferr != nil || subSt.Mode&unix.S_IFMT != unix.S_IFDIR {
			_ = unix.Close(fd)
			dirFDs[sub] = -1
			return -1, false
		}
		dirFDs[sub] = fd
		return fd, true
	}

	dirtyDirs := map[string]bool{}
	for _, entry := range repairLicenseEntries {
		parentFD, ok := openSubdir(entry.subdir)
		if !ok {
			continue
		}
		if repairOneLicenseEntry(parentFD, entry, targetUID, targetGID, stderr) {
			dirtyDirs[entry.subdir] = true
		}
	}
	for sub := range dirtyDirs {
		if fd, ok := dirFDs[sub]; ok && fd >= 0 {
			_ = unix.Fsync(fd)
		}
	}
	return nil
}

func repairOneLicenseEntry(parentFD int, entry repairLicenseEntry, targetUID, targetGID int, stderr io.Writer) bool {
	fd, err := unix.Openat(parentFD, entry.name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	rel := entry.name
	if entry.subdir != "" {
		rel = filepath.Join(entry.subdir, entry.name)
	}
	f := os.NewFile(uintptr(fd), rel)
	defer func() { _ = f.Close() }()

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return false
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return false
	}
	if st.Uid != 0 {
		return false
	}
	if st.Nlink != 1 {
		if stderr != nil {
			fmt.Fprintf(stderr, "olivares __repair-license-owner: skipping %s (nlink=%d, want 1)\n", rel, st.Nlink)
		}
		return false
	}
	if entry.emptyOnly {
		if st.Size != 0 {
			if stderr != nil {
				fmt.Fprintf(stderr, "olivares __repair-license-owner: skipping %s (size=%d, want 0)\n", rel, st.Size)
			}
			return false
		}
	} else {
		if st.Size < 0 || st.Size > entry.maxBytes {
			if stderr != nil {
				fmt.Fprintf(stderr, "olivares __repair-license-owner: skipping %s (size=%d exceeds %d)\n", rel, st.Size, entry.maxBytes)
			}
			return false
		}
		data, ok := readBoundedFD(f, entry.maxBytes)
		if !ok || entry.validate == nil || !entry.validate(data) {
			if stderr != nil {
				fmt.Fprintf(stderr, "olivares __repair-license-owner: skipping %s (content failed format validation)\n", rel)
			}
			return false
		}
	}
	if err := unix.Fchown(fd, targetUID, targetGID); err != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "olivares __repair-license-owner: fchown %s: %v\n", rel, err)
		}
		return false
	}
	if entry.chmod0644 {
		if err := unix.Fchmod(fd, 0o644); err != nil {
			if stderr != nil {
				fmt.Fprintf(stderr, "olivares __repair-license-owner: fchmod %s: %v\n", rel, err)
			}
			return false
		}
	}
	_ = unix.Fsync(fd)
	return true
}
