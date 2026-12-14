// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// waitTurnLeft waits until the engine kept how turn seq of the run left its folder.
func waitTurnLeft(t *testing.T, m *Module, tenant model.TenantID, ref string, seq int) {
	t.Helper()
	dir, err := m.checkpointRunDir(tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the folder as the turn left it was kept", func() bool {
		turns, err := readCheckpointTurns(dir)
		return err == nil && len(turns) >= seq && turns[seq-1].Left != ""
	})
}
