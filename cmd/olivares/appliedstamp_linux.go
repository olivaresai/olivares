// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// fileIdentity names a file as the filesystem knows it: device, inode, size, mtime and ctime. A
// replacement of the file changes it, and the ctime is not one a process can set back (size and
// mtime are: `cp -p` and `touch -r` do). It does not prove the bytes: the ctime moves with the
// filesystem's clock, which is coarse on many kernels, so a write or chmod within the same tick as
// the identification keeps it (observed on a CI runner on kernel 6.8). Whoever must know the bytes hashes
// them. It trusts the filesystem's attributes: a network filesystem that serves stale ones weakens
// it. "" means the file cannot be identified.
func fileIdentity(fi os.FileInfo) string {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d.%d:%d.%d", st.Dev, st.Ino, st.Size, st.Mtim.Sec, st.Mtim.Nsec, st.Ctim.Sec, st.Ctim.Nsec)
}

// ownedPrivately reports a file owned by this process's user that no one else can read or write.
func ownedPrivately(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid() && fi.Mode().Perm()&0o077 == 0
}

// appliedOwner is the account that owns a file or directory of the data volume, by its inode and the
// user id the filesystem gives. A variable so a test can stand another account in without being root.
var appliedOwner = func(_ uint64, uid uint32) uint32 { return uid }

// ownedByEngine reports uid as the account this process runs as. Root, which a person can run a
// command as inside the container, also takes the server's account olivares.
func ownedByEngine(uid uint32) bool {
	euid := uint32(os.Geteuid())
	if uid == euid || euid != 0 {
		return uid == euid
	}
	server, ok := serverAccountUID()
	return ok && uid == server
}

// slotIsPrivate reports an applied binary that is the engine's own file and that neither its group
// nor others may write. One that is not may have been written, or still be open for writing, by
// another account: it is rewritten as a new file, never made private in place.
func slotIsPrivate(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && ownedByEngine(appliedOwner(st.Ino, st.Uid)) && fi.Mode().Perm()&0o022 == 0
}

// leaseSlot has the kernel keep the open file f as it is, whatever becomes of its mode: while this
// descriptor holds a read lease, nobody can open the file for writing, and the lease is not given
// where somebody has it open for writing already (free is then false). An exec of f ends the lease
// only once the kernel refuses writes to the file because it runs.
//
// A filesystem without leases (NFS, SMB and some network and FUSE ones), and a file that root runs
// but another account owns, get none: there the owner and mode looked at after the hash are what
// protects the bytes until the exec.
func leaseSlot(f *os.File) (leased, free bool) {
	// A writer that has to wait makes the kernel signal the holder. SIGIO, its default, would end the
	// program just started; SIGURG is ignored.
	if _, err := unix.FcntlInt(f.Fd(), unix.F_SETSIG, int(unix.SIGURG)); err != nil {
		return false, true
	}
	_, err := unix.FcntlInt(f.Fd(), unix.F_SETLEASE, unix.F_RDLCK)
	if errors.Is(err, unix.EAGAIN) {
		// NFS and SMB also answer so for a lease the server did not delegate.
		var fs unix.Statfs_t
		if unix.Fstatfs(int(f.Fd()), &fs) == nil {
			switch uint32(fs.Type) {
			case unix.NFS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC:
				return false, true
			}
		}
		return false, false
	}
	return err == nil, true
}

// slotLeaseHolds reports that no writer waits for the file leaseSlot leased.
func slotLeaseHolds(f *os.File) bool {
	kind, err := unix.FcntlInt(f.Fd(), unix.F_GETLEASE, 0)
	return err == nil && kind == unix.F_RDLCK
}

// openFilePath names the open file f itself, so an exec of it resolves no path.
func openFilePath(f *os.File) string { return "/proc/self/fd/" + strconv.Itoa(int(f.Fd())) }

// probeOpenFile makes cmd run the open file f. The child gets it as descriptor 3, open across the
// exec, so a script's interpreter finds it too.
func probeOpenFile(cmd *exec.Cmd, f *os.File) {
	cmd.ExtraFiles = []*os.File{f}
	cmd.Path = "/proc/self/fd/3"
}
