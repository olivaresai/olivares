// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"

	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

// approvalSessionFolders answers governance's question of whose folder a session works in with
// the sessions module's record of it. What neither knows stays unknown, which governance keeps
// to the person who launched the session.
func approvalSessionFolders(sm *sessions.Module) governance.SessionFolders {
	return func(ctx context.Context, sc store.Scope, sessionRef string) (governance.SessionFolder, error) {
		kind, err := sm.SessionFolderOf(ctx, sc, sessionRef)
		if err != nil {
			return governance.SessionFolderUnknown, err
		}
		switch kind {
		case sessions.SessionFolderPersonal:
			return governance.SessionFolderPersonal, nil
		case sessions.SessionFolderUnregistered:
			return governance.SessionFolderUnregistered, nil
		case sessions.SessionFolderRegistered:
			return governance.SessionFolderShared, nil
		}
		return governance.SessionFolderUnknown, nil
	}
}
