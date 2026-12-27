// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"maps"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// writeProviderAssignment stores the row an earlier release wrote under Business, so a test
// starts from the store such a server left.
func (m *Module) writeProviderAssignment(ctx context.Context, tenant model.TenantID, why string) error {
	ctx = api.EngineAuthority(api.DetachRequestContext(ctx))
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerAssignmentKind)
		if err != nil {
			return err
		}
		row, found, err := providerAssignmentRow(ctx, sc)
		if err != nil {
			return err
		}
		var rec model.Record
		switch {
		case found && row.String(colPALiftedAt) == "":
			return nil
		case found:
			again := maps.Clone(row)
			again[colPALiftedAt] = nil
			rec, err = repo.Update(ctx, again)
		default:
			rec, err = repo.Create(ctx, model.Record{})
		}
		if err != nil {
			return err
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem, Action: "sessions.providers.assigned",
			TargetKind: providerAssignmentKind, TargetID: model.ID(rec.String(model.ColID)),
			Meta: map[string]any{"why": why, "after_lift": found},
		})
		return err
	})
	if errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}
