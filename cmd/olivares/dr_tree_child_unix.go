// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"os"
	"syscall"
)

// drTreeFilesNamed: the engine names the sealed tree's file to its child (drTreeFileOf).
const drTreeFilesNamed = true

// drTreeFileOf is the device and inode of an open file: the engine names the sealed
// tree's file in its child's request, and the child uses its descriptor 3 only when it
// is that file.
func drTreeFileOf(info os.FileInfo) (drTreeFile, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return drTreeFile{}, false
	}
	return drTreeFile{Dev: uint64(st.Dev), Ino: uint64(st.Ino)}, true // Dev is an int32 on darwin
}
