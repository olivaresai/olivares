// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build darwin

package sessions

import (
	"fmt"
	"io/fs"
	"syscall"
)

// fileChangeStamp is what tells a file that was replaced or rewritten from the one a
// snapshot read, beyond its size and the time it says it was written: when the system last
// changed it, and which file it is.
func fileChangeStamp(info fs.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d.%d:%d:%d", st.Ctimespec.Sec, st.Ctimespec.Nsec, st.Dev, st.Ino)
}
