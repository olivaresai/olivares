// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"strconv"

	"github.com/olivaresai/olivares/core/hostcmd"
)

// ForeignOwner reports a file that another account owns, which this process cannot give itself
// back. Root, which can, owns every file it opens as far as this asks.
func ForeignOwner(info fs.FileInfo) bool {
	uid, _, known := markerOwner(info)
	return known && os.Geteuid() > 0 && uid != os.Geteuid()
}

// RepairCommand is what an administrator runs so that the engine's account alone owns path, with
// mode: the end of every refusal of a private file.
func RepairCommand(path string, mode fs.FileMode) string {
	command := fmt.Sprintf("chmod %04o %s", mode, hostcmd.Word(path))
	if info, err := os.Lstat(path); err == nil && ForeignOwner(info) {
		owner := strconv.Itoa(os.Geteuid())
		if account, err := user.LookupId(owner); err == nil {
			owner = account.Username
		}
		command = fmt.Sprintf("chown %s: %s && %s", hostcmd.Word(owner), hostcmd.Word(path), command)
	}
	return command
}
