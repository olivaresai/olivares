// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// treeDirSearch opens a directory to reach what is in it, which takes the right to search it, not to read
// it: an SELinux domain may search the directories on its way and not read them.
const treeDirSearch = unix.O_PATH

// aclRecordPrefix is how GNU tar and bsdtar carry an extended attribute in a PAX
// record, so a tree opens with the stock tools too.
const aclRecordPrefix = "SCHILY.xattr."

// aclAttributes are the POSIX ACLs of a file or directory.
var aclAttributes = []string{"system.posix_acl_access", "system.posix_acl_default"}

// readACLs returns the PAX records for the ACLs on the open file or directory f, or nil
// when it has none or the filesystem has no ACLs.
func readACLs(f *os.File) map[string]string {
	fd := int(f.Fd())
	var records map[string]string
	for _, attr := range aclAttributes {
		size, err := unix.Fgetxattr(fd, attr, nil)
		if err != nil || size <= 0 {
			continue
		}
		buf := make([]byte, size)
		n, err := unix.Fgetxattr(fd, attr, buf)
		if err != nil {
			continue
		}
		if records == nil {
			records = map[string]string{}
		}
		records[aclRecordPrefix+attr] = string(buf[:n])
	}
	return records
}

// throughHandle names what f holds for a call that takes no O_PATH handle: the kernel resolves it to the
// file f holds, not to a path. The caller keeps f open past the call (runtime.KeepAlive).
func throughHandle(f *os.File) string { return "/proc/self/fd/" + strconv.Itoa(int(f.Fd())) }

// chownHandle gives what f holds another owner: a file, a folder or, held with O_PATH, a link.
func chownHandle(f *os.File, uid, gid int) error {
	if err := f.Chown(uid, gid); !errors.Is(err, unix.EBADF) {
		return err
	}
	defer runtime.KeepAlive(f)
	return unix.Fchownat(int(f.Fd()), "", uid, gid, unix.AT_EMPTY_PATH)
}

// chownLink gives the link name of d, which the restore just made, its owner, and nothing to a file that took
// its place since.
func (d heldDir) chownLink(name string, uid, gid int) error {
	f, err := d.open(name, unix.O_PATH)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil {
		return err
	} else if info.Mode()&fs.ModeSymlink == 0 {
		return fmt.Errorf("%s is not the link that the restore made", d.at(name))
	}
	return chownHandle(f, uid, gid)
}

// chmodDir gives the folder name of d a mode.
func (d heldDir) chmodDir(name string, mode fs.FileMode) error {
	in, err := d.openDir(name)
	if err != nil {
		return err
	}
	defer in.close()
	f, done := in.forMeta()
	defer done()
	return treeFchmod(f, mode)
}

func treeFchmod(f *os.File, mode fs.FileMode) error {
	if err := f.Chmod(mode); !errors.Is(err, unix.EBADF) {
		return err
	}
	err := os.Chmod(throughHandle(f), mode)
	runtime.KeepAlive(f)
	return err
}

func treeFtimes(f *os.File, t time.Time) error {
	defer runtime.KeepAlive(f)
	ts := unix.NsecToTimespec(t.UnixNano())
	both := []unix.Timespec{ts, ts}
	// AT_EMPTY_PATH here needs Linux 5.8.
	if err := unix.UtimesNanoAt(int(f.Fd()), "", both, unix.AT_EMPTY_PATH); err == nil {
		return nil
	}
	return unix.UtimesNanoAt(unix.AT_FDCWD, throughHandle(f), both, 0)
}

// writeACL sets one ACL attribute named by a PAX record on the open file or directory f, and refuses any
// other attribute: a bundle restores ACLs, never arbitrary extended attributes.
func writeACL(f *os.File, attr string, value []byte) error {
	if attr != aclAttributes[0] && attr != aclAttributes[1] {
		return unix.EINVAL
	}
	defer runtime.KeepAlive(f)
	if err := unix.Fsetxattr(int(f.Fd()), attr, value, 0); !errors.Is(err, unix.EBADF) {
		return err
	}
	return unix.Setxattr(throughHandle(f), attr, value, 0)
}

// restorecons are where a host keeps restorecon.
var restorecons = []string{"/usr/sbin/restorecon", "/sbin/restorecon"}

// restoreDefaultLabels gives each of paths, folders a restore made, the SELinux label the
// host's policy names for it, as restorecon does, when the host runs SELinux: a label the
// bundle carries is never written. Without SELinux, or without restorecon, it does nothing
// and the folders keep the label they were made with.
func restoreDefaultLabels(paths []string) {
	if len(paths) == 0 {
		return
	}
	if _, err := os.Stat("/sys/fs/selinux/enforce"); err != nil {
		return
	}
	for _, bin := range restorecons {
		if _, err := os.Stat(bin); err == nil {
			// #nosec G204 -- bin is the host's restorecon at a fixed path; paths are the folders
			// this restore made, after "--".
			_ = exec.Command(bin, append([]string{"--"}, paths...)...).Run()
			return
		}
	}
}
