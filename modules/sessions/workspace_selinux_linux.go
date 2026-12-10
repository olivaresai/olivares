// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/binary"
	"errors"
	"os"
	"slices"

	"golang.org/x/sys/unix"
)

// Linux POSIX.1e access ACL xattr constants (uapi/linux/posix_acl_xattr.h).
const (
	posixACLVersion  = 2
	posixACLUserObj  = 0x01
	posixACLUser     = 0x02
	posixACLGroupObj = 0x04
	posixACLGroup    = 0x08
	posixACLMask     = 0x10
	posixACLOther    = 0x20
)

// isSELinuxDenialErrno reports whether err carries EACCES. SELinux inode access denials return
// EACCES; EPERM comes from immutable files (chattr +i) or capability checks, never an inode label
// mismatch, and must not blame SELinux.
func isSELinuxDenialErrno(err error) bool {
	return errors.Is(err, unix.EACCES)
}

// readFolderLabel reads path's own SELinux label (security.selinux), not a link's target's.
func readFolderLabel(path string) (string, error) {
	buf := make([]byte, 256)
	for {
		n, err := unix.Lgetxattr(path, "security.selinux", buf)
		if err == unix.ERANGE {
			buf = make([]byte, 2*len(buf))
			continue
		}
		if err != nil {
			return "", &os.PathError{Op: "lgetxattr", Path: path, Err: err}
		}
		return string(buf[:n]), nil
	}
}

func readPOSIXAccessACL(path string) ([]byte, bool, error) {
	buf := make([]byte, 256)
	for {
		n, err := unix.Getxattr(path, "system.posix_acl_access", buf)
		if err == unix.ERANGE {
			buf = make([]byte, 2*len(buf))
			continue
		}
		if err == unix.ENODATA || err == unix.EOPNOTSUPP || err == unix.ENOTSUP {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		return buf[:n], true, nil
	}
}

// posixACLAllows evaluates a Linux POSIX.1e binary access ACL (system.posix_acl_access) using the
// kernel's posix_acl_permission precedence: owner -> named user & mask -> matching group(s) & mask
// -> other. Malformed ACLs return false conservatively so we never falsely blame SELinux.
func posixACLAllows(raw []byte, uid, fileUID, fileGID uint32, memberOf func(uint32) bool, want uint32) bool {
	if len(raw) < 4 || (len(raw)-4)%8 != 0 {
		return false
	}
	if binary.NativeEndian.Uint32(raw[:4]) != posixACLVersion {
		return false
	}
	var (
		hasUserObj  bool
		userObjPerm uint32
		hasOther    bool
		otherPerm   uint32
		hasMask     bool
		maskPerm    uint32 = 0o7
		hasNamedU   bool
		namedUPerm  uint32
		hasGroupObj bool
		groupObjP   uint32
		namedGroups []uint32
	)
	for off := 4; off < len(raw); off += 8 {
		tag := binary.NativeEndian.Uint16(raw[off : off+2])
		perm := uint32(binary.NativeEndian.Uint16(raw[off+2 : off+4]))
		id := binary.NativeEndian.Uint32(raw[off+4 : off+8])
		switch tag {
		case posixACLUserObj:
			hasUserObj, userObjPerm = true, perm
		case posixACLUser:
			if id == uid {
				hasNamedU, namedUPerm = true, perm
			}
		case posixACLGroupObj:
			hasGroupObj, groupObjP = true, perm
		case posixACLGroup:
			if memberOf(id) {
				namedGroups = append(namedGroups, perm)
			}
		case posixACLMask:
			hasMask, maskPerm = true, perm
		case posixACLOther:
			hasOther, otherPerm = true, perm
		default:
			return false
		}
	}
	if !hasUserObj || !hasOther {
		return false
	}
	if uid == fileUID {
		return userObjPerm&want == want
	}
	if hasNamedU {
		if !hasMask {
			return false
		}
		return (namedUPerm&maskPerm)&want == want
	}
	matchedGroup := false
	if hasGroupObj && memberOf(fileGID) {
		matchedGroup = true
		if (groupObjP&maskPerm)&want == want {
			return true
		}
	}
	if len(namedGroups) > 0 {
		if !hasMask {
			return false
		}
		matchedGroup = true
		for _, perm := range namedGroups {
			if (perm&maskPerm)&want == want {
				return true
			}
		}
	}
	if matchedGroup {
		return false
	}
	return otherPerm&want == want
}

// modeAllows reports whether path's owner, group, mode bits and any POSIX access ACL let the
// engine's user list it (read and search) or, with write, add and remove names in it (write and
// search). If a restrictive POSIX ACL denies access (for example setfacl -m u:olivares:---), or if
// an ACL xattr cannot be read or decoded, it returns false so SELinux is never falsely blamed.
func modeAllows(path string, write bool) bool {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return false
	}
	uid := uint32(os.Geteuid())
	if uid == 0 {
		return true
	}
	want := uint32(0o5)
	if write {
		want = 0o3
	}
	if acl, present, err := readPOSIXAccessACL(path); err != nil {
		return false
	} else if present {
		return posixACLAllows(acl, uid, st.Uid, st.Gid, inGroup, want)
	}
	shift := uint(0)
	switch {
	case st.Uid == uid:
		shift = 6
	case inGroup(st.Gid):
		shift = 3
	}
	return (st.Mode>>shift)&want == want
}

func inGroup(gid uint32) bool {
	if uint32(os.Getegid()) == gid {
		return true
	}
	groups, err := os.Getgroups()
	return err == nil && slices.Contains(groups, int(gid))
}
