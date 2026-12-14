// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// ownTempMounted reports whether the directory held by fd, named path, is the root of a tmpfs
// named source in this process's mount namespace, mounted at path, with no mount under it. It
// reads the mount of the descriptor itself (statx), then that mount's line of
// /proc/self/mountinfo; a kernel that does not report mount identifiers answers false.
func ownTempMounted(fd int, path, source string) (bool, error) {
	var stx unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &stx); err != nil {
		return false, err
	}
	if stx.Mask&unix.STATX_MNT_ID == 0 || stx.Attributes_mask&unix.STATX_ATTR_MOUNT_ROOT == 0 || stx.Attributes&unix.STATX_ATTR_MOUNT_ROOT == 0 {
		return false, nil
	}
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false, err
	}
	id := strconv.FormatUint(stx.Mnt_id, 10)
	found := false
	for _, line := range strings.Split(string(raw), "\n") {
		// "id parent major:minor root mount-point options ... - type source super-options"
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if fields[1] == id {
			return false, nil // something is mounted under it
		}
		if fields[0] != id {
			continue
		}
		sep := -1
		for i := 6; i < len(fields); i++ {
			if fields[i] == "-" {
				sep = i
				break
			}
		}
		if sep < 0 || len(fields) < sep+3 {
			return false, nil
		}
		found = fields[3] == "/" && unescapeMountPath(fields[4]) == path && fields[sep+1] == "tmpfs" && fields[sep+2] == source
		if !found {
			return false, nil
		}
	}
	return found, nil
}
