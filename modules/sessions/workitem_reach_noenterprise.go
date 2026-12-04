//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// reachesSessionWorkOwner is who reaches a session's work items for UnreachedSessionWorkEvents.
// Work items (EDITIONS K2) are part of Olivares AI Engineer: below it nobody reaches one, so the
// events of a session's work item an earlier licensed build stored stay kept back.
func (m *Module) reachesSessionWorkOwner(context.Context, model.TenantID, auth.Principal, string) (bool, error) {
	return false, nil
}
