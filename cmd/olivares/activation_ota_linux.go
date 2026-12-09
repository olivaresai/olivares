// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"fmt"
	"syscall"
)

const stNoexec = 0x0008 // Linux MS_NOEXEC / ST_NOEXEC

func probeNoexecStatfs(dir string) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return nil
	}
	if st.Flags&stNoexec != 0 {
		return fmt.Errorf("%w: data volume %s is mounted noexec; remount without noexec or pull the licensed container image", errOTAVolumeNoexec, dir)
	}
	return nil
}
