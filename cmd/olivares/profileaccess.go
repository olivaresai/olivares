// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"

	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sourceseat"
)

// retireSeatSharing is the sessions module's SeatAssignments: the source-scoping bindings that
// shared a subscription seat, retired in the caller's transaction (sourceseat.RetireSeatSharing).
func retireSeatSharing(ctx context.Context, sc store.Scope, profileRef, keep string, apply bool) ([]sessions.SeatSubject, error) {
	retired, err := sourceseat.RetireSeatSharing(ctx, sc, profileRef, keep, apply)
	if err != nil {
		return nil, err
	}
	out := make([]sessions.SeatSubject, 0, len(retired))
	for _, r := range retired {
		out = append(out, sessions.SeatSubject{ScopeTree: r.ScopeTree, ScopeRef: r.ScopeRef})
	}
	return out, nil
}
