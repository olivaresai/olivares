// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"fmt"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// ToolPinnedByDeployment reports whether the server's configuration names driver's
// executable: that file is the administrator's choice, and no update replaces it.
func (m *Module) ToolPinnedByDeployment(driver string) bool {
	return m.explicitToolProgram(driver) != ""
}

// HoldToolForUpdate admits an update that replaces program in place: no live session may
// run it, and until release no new session of driver starts on this server. Unlike
// LockUnusedTool it does not hold every other tool's launches while the update downloads.
func (m *Module) HoldToolForUpdate(driver, program string) (release func(), err error) {
	unlock, err := m.LockUnusedTool(program)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if _, held := m.toolUpdates.LoadOrStore(driver, true); held {
		return nil, fmt.Errorf("%w: another update of this tool is running", ErrToolInUse)
	}
	return func() { m.toolUpdates.Delete(driver) }, nil
}

// toolUpdateRefusal refuses a start on this server while its tool is being replaced. Every
// caller holds toolMu for reading, so a start is either registered before the hold looks
// for live sessions or sees the hold here. A container and another host run their own copy.
func (m *Module) toolUpdateRefusal(p CreateRunParams) error {
	if p.RunOn != "" || p.Isolation == IsolationContainer {
		return nil
	}
	driver := launchDriverKey(p)
	if _, held := m.toolUpdates.Load(driver); !held {
		return nil
	}
	name := driver
	if facts, ok := driverfacts.Lookup(driver); ok {
		name = facts.Name
	}
	return conflictErr(name + " is being updated on this server. Start the session again in a few minutes.")
}
