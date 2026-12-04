// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// DirNoExec reports whether path (or its nearest existing ancestor directory)
// sits on a filesystem mounted with ST_NOEXEC. Self-unpacking archives (.par)
// extract native shared libraries into TMPDIR and fail with EPERM on dlopen
// when that filesystem is mounted noexec.
func DirNoExec(path string) (bool, error) {
	p := filepath.Clean(path)
	if !filepath.IsAbs(p) {
		var err error
		if p, err = filepath.Abs(p); err != nil {
			return false, err
		}
	}
	for {
		var st unix.Statfs_t
		err := unix.Statfs(p, &st)
		if err == nil {
			return st.Flags&unix.ST_NOEXEC != 0, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false, err
		}
		p = parent
	}
}

// ChildTempRootNoExec reports the configured child temporary root (or os.TempDir)
// and whether its underlying mount sets ST_NOEXEC.
func ChildTempRootNoExec() (string, bool, error) {
	root := childRoot()
	if root == "" {
		root = os.TempDir()
	}
	noexec, err := DirNoExec(root)
	return root, noexec, err
}
