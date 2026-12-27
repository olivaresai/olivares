// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package secure

import (
	"io/fs"
	"syscall"
)

// openNoFollow makes an open refuse a symbolic link at the end of its path.
const openNoFollow = syscall.O_NOFOLLOW

// markerOwner is the account that owns the directory the setup-complete marker goes in.
func markerOwner(dir fs.FileInfo) (uid, gid int, ok bool) {
	st, ok := dir.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}
