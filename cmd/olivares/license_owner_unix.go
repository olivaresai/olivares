// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

func inspectFileOwner(path string) (ownerDesc, permStr string) {
	info, err := os.Lstat(path)
	if err != nil {
		return "owner unavailable", "unknown"
	}
	permStr = fmt.Sprintf("%04o", info.Mode().Perm())
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "owner unavailable", permStr
	}
	name := ""
	if u, err := user.LookupId(strconv.FormatUint(uint64(st.Uid), 10)); err == nil && u.Username != "" {
		name = u.Username
	} else if st.Uid == 0 {
		name = "root"
	}
	if name != "" {
		return fmt.Sprintf("owned by %s (uid %d, gid %d)", name, st.Uid, st.Gid), permStr
	}
	return fmt.Sprintf("owned by uid %d, gid %d", st.Uid, st.Gid), permStr
}

func accountSpecForDir(dir string) string {
	if dir == "" {
		return "olivares:olivares"
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "olivares:olivares"
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "olivares:olivares"
	}
	uStr := strconv.FormatUint(uint64(st.Uid), 10)
	gStr := strconv.FormatUint(uint64(st.Gid), 10)
	if u, err := user.LookupId(uStr); err == nil && u.Username != "" {
		uStr = u.Username
	}
	if g, err := user.LookupGroupId(gStr); err == nil && g.Name != "" {
		gStr = g.Name
	}
	return uStr + ":" + gStr
}
