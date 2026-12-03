// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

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

// writeACL sets one ACL attribute named by a PAX record, and refuses any other
// attribute: a bundle restores ACLs, never arbitrary extended attributes.
func writeACL(path, attr string, value []byte) error {
	if attr != aclAttributes[0] && attr != aclAttributes[1] {
		return unix.EINVAL
	}
	return unix.Setxattr(path, attr, value, 0)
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
