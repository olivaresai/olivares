// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// RunLauncher is who started an admitted run (runLauncher), for assignments that
// name a person or a group of people (an MCP server's user and group targets). sc
// is the composition root's tenant scope; runRef comes from the run's authenticated
// session credential, never from a caller. A run an agent or a work lease started
// carries no account: its reference has an empty User, which names nobody.
func (m *Module) RunLauncher(ctx context.Context, sc store.Scope, runRef string) (auth.PersonRef, error) {
	repo, err := sc.Ext(runKind)
	if err != nil {
		return auth.PersonRef{}, err
	}
	rec, err := findRunRec(ctx, repo, runRef)
	if err != nil {
		return auth.PersonRef{}, err
	}
	return runLauncher(rec), nil
}
