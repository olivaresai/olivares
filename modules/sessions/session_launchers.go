// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// SessionLaunchers answers who started each of the given core Sessions: the account
// recorded as the launcher of the run whose current launch attempt opened it
// (colRunCoreSessionID). It is the people column of the access map, which the
// composition root wires in (cmd/olivares boot.go).
//
// Who started a session is a fact of that session, so the answer follows the owner
// rule every run read asks (readableRuns): a caller learns it for their own sessions,
// and for everyone's only as an administrator under Business oversight. A session no
// person's account is recorded on, one the caller may not read and one no run opened
// are absent from the answer, never guessed. It reads and writes nothing else.
func (m *Module) SessionLaunchers(ctx context.Context, mc api.ModuleContext, sessions []model.ID) (map[model.ID]model.ID, error) {
	out := map[model.ID]model.ID{}
	ids := make([]string, 0, len(sessions))
	for _, id := range sessions {
		if !id.IsZero() {
			ids = append(ids, id.String())
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	filters := []model.Filter{{Column: colRunCoreSessionID, Op: model.OpIn, Value: ids}}
	if own, ownOnly := m.readableRuns(auth.WithAuthorizationRecording(ctx, nil), mc); ownOnly {
		filters = append(filters, storeFilters(own)...)
	}
	err := m.runtimeData(ctx).View(ctx, mc.Tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		q := model.Query{Filters: filters, Limit: runListScanPage}
		for {
			rows, page, err := repo.List(ctx, q)
			if err != nil {
				return err
			}
			for _, rec := range rows {
				launcher := model.ID(rec.String(colRunLauncherUserID))
				session := model.ID(rec.String(colRunCoreSessionID))
				if !launcher.IsZero() && !session.IsZero() {
					out[session] = launcher
				}
			}
			if !page.HasMore {
				return nil
			}
			if page.Cursor == "" {
				return errors.New("sessions: the runs of the asked sessions could not be listed to their end")
			}
			q.Cursor = page.Cursor
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
