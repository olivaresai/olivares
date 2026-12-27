// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/cmd/olivares/internal/netfolderunits"
	"github.com/olivaresai/olivares/modules/sessions"
)

// netfolderLiveState says how the mount at a network folder's mount point is now. The editions
// that mount network folders set it (cmd_netfolder.go); without it a stored folder is listed as
// registered, with no state of its mount.
var netfolderLiveState func(mountPoint string) string

// readNetfolderStatus reads this host's network folders for the network-folders API: what each
// mounts, from its systemd units, and its state. It mounts nothing. A unit it may not read is an
// error, never a folder without a unit.
func readNetfolderStatus(context.Context) (map[string]sessions.NetfolderHostStatus, error) {
	folders, unreadable, err := netfolderunits.Read(netfolderUnitDir)
	if err != nil {
		return nil, err
	}
	if len(unreadable) > 0 {
		return nil, fmt.Errorf("units that could not be read: %s", strings.Join(unreadable, ", "))
	}
	states := make([]string, len(folders))
	if netfolderLiveState != nil {
		var wg sync.WaitGroup
		for i, f := range folders {
			wg.Go(func() { states[i] = netfolderLiveState(f.Where) })
		}
		wg.Wait()
	}
	out := make(map[string]sessions.NetfolderHostStatus, len(folders))
	for i, f := range folders {
		out[f.Name] = sessions.NetfolderHostStatus{Name: f.Name, State: states[i], MountContext: f.MountContext, Protocol: f.Type, Source: f.What}
	}
	return out, nil
}
