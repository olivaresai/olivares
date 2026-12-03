// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"fmt"
	"os"
	"syscall"
)

// containerFolderFixture is the tool stand-in in the container (TestMain runs it): it says
// which folder's marker its working directory holds and the device and inode it sees there.
func containerFolderFixture() int {
	for _, marker := range []string{"held", "other"} {
		if _, err := os.Stat("marker-" + marker); err == nil {
			fmt.Println("where=" + marker)
		}
	}
	var st syscall.Stat_t
	if err := syscall.Stat(".", &st); err != nil {
		fmt.Println("stat:", err)
		return 1
	}
	fmt.Printf("inside=%d:%d\n", st.Dev, st.Ino)
	fmt.Println("done")
	return 0
}
