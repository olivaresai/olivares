// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Lifting a tenant's folder restriction below the edition.
//
// A folder restriction a tenant stored (default-deny once adopted, a folder a grant names,
// now or before) keeps holding in every license state (FolderGuarded). Below the edition
// that authors folder grants nobody can author a grant, so without a way out a team whose
// license ended would keep every folder, new ones included, closed to its people. What was
// stored stays removable: an administrator removes the restriction
// for the tenant by one explicit act, recorded in the audit log. Every folder is then
// reached by role again, as on a server that never restricted folders; the grants stay
// stored and listed. Lifting is one-way below the edition: only an edition that authors
// folder grants restores default-deny, by adopting the tenant again (AdoptFolderAccess).

// ErrFolderAccessInEdition refuses a lift while the running edition authors folder grants:
// there the restriction is the edition's rule, and its grants are changed one by one.
var ErrFolderAccessInEdition error = folderAccessInEditionError{}

type folderAccessInEditionError struct{}

func (folderAccessInEditionError) Error() string {
	return "governance: folder access is restricted by the running edition; change its grants instead"
}

// EditionInForce marks the refusal for the sessions route that asks for the lift.
func (folderAccessInEditionError) EditionInForce() bool { return true }

// FolderAccessLifted reports whether an administrator lifted tenant's folder restriction
// and no edition adopted it again since.
func (m *Module) FolderAccessLifted(ctx context.Context, tenant model.TenantID) (bool, error) {
	if m.data == nil {
		return false, errors.New("governance: folder grants are unavailable")
	}
	ctx = api.DetachRequestContext(ctx)
	lifted := false
	err := m.data.View(ctx, tenant, func(sc store.Scope) (err error) {
		lifted, err = accessLifted(ctx, sc)
		return err
	})
	return lifted, err
}

// LiftFolderAccess removes tenant's stored folder restriction, below the edition only
// (ErrFolderAccessInEdition otherwise), and records it in the audit log under the
// administrator who asked, with meta (what opened, as the caller measured it). It answers
// false when the tenant was lifted already.
func (m *Module) LiftFolderAccess(ctx context.Context, tenant model.TenantID, admin auth.Principal, meta map[string]any) (bool, error) {
	if m.AdoptsFolderAccess() {
		return false, ErrFolderAccessInEdition
	}
	if m.data == nil {
		return false, errors.New("governance: folder grants are unavailable")
	}
	// The lift is evidence: it names the administrator who asked, or it is not made.
	actor, err := admin.AttributableActor()
	if err != nil {
		return false, err
	}
	ctx = api.DetachRequestContext(ctx)
	lifted := false
	err = m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(accessAdoptionKind)
		if err != nil {
			return err
		}
		row, found, err := accessMarker(ctx, sc)
		if err != nil {
			return err
		}
		now := model.NewTimestamp(m.clock.Now().Time()).String()
		var rec model.Record
		switch {
		case found && row.String(colAdoptionLiftedAt) != "":
			return nil
		case found:
			row[colAdoptionLiftedAt] = now
			rec, err = repo.Update(ctx, row)
		default:
			rec, err = repo.Create(ctx, model.Record{colAdoptionGrants: int64(0), colAdoptionLiftedAt: now})
		}
		if err != nil {
			return err
		}
		lifted = true
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: actor, ActorKind: admin.ActorKind(), Action: "governance.access.lifted",
			TargetKind: accessAdoptionKind, TargetID: model.ID(rec.String(model.ColID)),
			Meta: meta,
		})
		return err
	})
	if err != nil {
		return false, err
	}
	return lifted, nil
}
