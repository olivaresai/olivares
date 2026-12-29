// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"errors"
	"net/netip"
)

func processStart(int) (uint64, bool) { return 0, false }

// connectionFromRun refuses: only Linux tells this engine which process holds a connection.
func connectionFromRun(netip.AddrPort, netip.AddrPort, int, uint64, string) error {
	return errors.New("this system cannot tell which process holds a connection")
}

// containerGroupOf refuses: a container's control group is read on Linux only.
func containerGroupOf(string, string, []string) (string, error) {
	return "", errors.New("this system cannot name a container's control group")
}
