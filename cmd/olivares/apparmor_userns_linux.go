// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// rootAlonePath says why an account other than root could change what runs at path, as
// AppArmor resolves it, or nil when none can: its directory exists, and the binary (when it is
// there) and every directory up to / belong to root, with no write for their group, for others
// or through an access control list. scripts/install.sh's userns_grantable is the same rule.
func rootAlonePath(path string) error {
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("%s does not exist", filepath.Dir(path))
	}
	file := filepath.Join(dir, filepath.Base(path))
	var st unix.Stat_t
	switch err := unix.Lstat(file, &st); {
	case err == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK:
		return fmt.Errorf("%s is a symbolic link", file)
	case err == nil:
		if err := rootAlone(file, &st); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s cannot be read: %w", file, err)
	}
	for p := dir; ; p = filepath.Dir(p) {
		if err := unix.Lstat(p, &st); err != nil {
			return fmt.Errorf("%s cannot be read: %w", p, err)
		}
		if err := rootAlone(p, &st); err != nil {
			return err
		}
		if p == "/" {
			return nil
		}
	}
}

// aclAccess reads the size of a path's access control list; tests stand in for it.
var aclAccess = func(path string) (int, error) { return unix.Lgetxattr(path, "system.posix_acl_access", nil) }

// rootAlone says why an account other than root could change path, or nil when none can: root
// owns it, and neither its group, nor others, nor an access control list may write it. Only no
// such attribute, or a filesystem without them, is taken for no access control list: one that
// cannot be read is not taken for root's alone.
func rootAlone(path string, st *unix.Stat_t) error {
	if st.Uid != 0 || st.Mode&0o022 != 0 {
		return fmt.Errorf("%s can be changed by an account other than root", path)
	}
	switch n, err := aclAccess(path); {
	case errors.Is(err, unix.ENODATA) || errors.Is(err, unix.ENOTSUP):
		return nil
	case err != nil:
		return fmt.Errorf("%s: its access control list cannot be read (%v), so it is not taken for root's alone", path, err)
	case n > 0:
		return fmt.Errorf("%s carries an access control list, which may let another account change it", path)
	}
	return nil
}
