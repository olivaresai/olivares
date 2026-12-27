//go:build linux

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// openSkillDir opens the folder at the absolute path following no link in any part of it. The folders
// above it are only passed through: O_PATH asks the kernel and SELinux for search on them, never to
// read them, so a home under /var/lib is found where the policy lets the engine search /var (var_t)
// and not list it. Only the folder itself is opened for reading.
func openSkillDir(path string) (*os.Root, error) {
	const flags = unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" {
			continue
		}
		next, err := unix.Openat(fd, part, flags, 0)
		_ = unix.Close(fd)
		if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) { // a link, or no folder
			return nil, errClaudeStateSpecial
		}
		if err != nil {
			return nil, err
		}
		fd = next
	}
	defer func() { _ = unix.Close(fd) }()
	return os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", fd))
}
