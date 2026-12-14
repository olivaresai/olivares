// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// inTurn keeps a complete turn of the run around write, as a live session's turn is kept:
// the folder before the turn (its Start), then write, then the folder as the turn left it
// (its Left). A ship then knows write's changes are the run's own. The module needs a
// checkpoint root (WithCheckpointRoot).
func inTurn(t *testing.T, m *Module, tenant model.TenantID, runRef string, write func()) {
	t.Helper()
	ctx := t.Context()
	dir, err := m.checkpointRunDir(tenant, runRef)
	if err != nil {
		t.Fatalf("checkpoint dir: %v", err)
	}
	began := m.now()
	start, _, err := m.snapshotNow(ctx, tenant, runRef, dir)
	if err != nil {
		t.Fatalf("turn start: %v", err)
	}
	if err := m.appendCheckpointAt(ctx, tenant, runRef, dir, start, "turn", "", began); err != nil {
		t.Fatalf("keep turn: %v", err)
	}
	write()
	left, at, err := m.snapshotNow(ctx, tenant, runRef, dir)
	if err != nil {
		t.Fatalf("turn left: %v", err)
	}
	turns, err := readCheckpointTurns(dir)
	if err != nil || len(turns) == 0 {
		t.Fatalf("turns = %v, %v", turns, err)
	}
	last := slices.Clone(turns)
	last[len(last)-1].Left, last[len(last)-1].LeftAt = left, at
	if err := writeCheckpointTurns(dir, last); err != nil {
		t.Fatalf("keep turn left: %v", err)
	}
}
