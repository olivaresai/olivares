// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Refused folders are identified without changing their registrations or files.

// RefusedFolder is a registered folder every use of which the folder rule refuses.
type RefusedFolder struct {
	Tenant model.TenantID
	// Ref and Name are the folder's reference and name; Path is its registered root.
	Ref, Name, Path string
	// Reason is the sentence every use of it gets: what it touches and the step to take.
	Reason    string
	Integrity bool
}

// refusedFoldersPage is how many registered folders one listing reads.
const refusedFoldersPage = 200

// RefusedFolders lists every registered folder of tenants that the folder rule refuses, as
// every use judges it. It reads with the engine's own authority and changes nothing.
func (m *Module) RefusedFolders(ctx context.Context, tenants []model.TenantID) ([]RefusedFolder, error) {
	if m.Data == nil {
		return nil, nil
	}
	var out []RefusedFolder
	err := visitFolderRegistrations(ctx, tenants, m.Data.View, func(tenant model.TenantID, rec model.Record) error {
		root, ref := rec.String(colWsRootPath), rec.String(colWsRef)
		if root == "" {
			return nil
		}
		if refusal := m.personalAllocationRefusal(tenant, root, rec.String(colWsPersonalRoot), ref); refusal != nil {
			out = append(out, RefusedFolder{Tenant: tenant, Ref: ref, Reason: refusal.msg, Integrity: true})
		} else if refusal := m.folderUseRefusalCtx(ctx, tenant, rec, filepath.Clean(root), nil, true); refusal != nil {
			if refusal == errFolderIndexUnread {
				return errors.New("the registered folders could not be read")
			}
			out = append(out, RefusedFolder{Tenant: tenant, Ref: ref, Name: rec.String(colWsName), Path: root, Reason: refusal.msg})
		}
		return nil
	})
	return out, err
}

// FolderAllocationProjection contains the registry fields that doctor reads.
// An absent nullable mark carries no evidence of an allocation.
func FolderAllocationProjection() model.EntityDescriptor {
	return model.EntityDescriptor{Kind: workspaceKind, Table: workspaceTable, Fields: []model.FieldSpec{
		{Name: colWsRef, Kind: model.KindText}, {Name: colWsRootPath, Kind: model.KindText},
		{Name: colWsPersonalRoot, Kind: model.KindText, Nullable: true},
		{Name: colWsReadOnlyFolders, Kind: model.KindJSON, Nullable: true},
		{Name: colWsState, Kind: model.KindText},
	}}
}

type folderView func(context.Context, model.TenantID, func(store.Scope) error) error

// PersonalFolderIntegrity reads the allocation metadata of the served tenants.
// The resulting findings contain only folder references and the diagnosis.
func (m *Module) PersonalFolderIntegrity(ctx context.Context, tenants []model.TenantID, view folderView) ([]string, error) {
	var findings []string
	err := visitFolderRegistrations(ctx, tenants, view, func(tenant model.TenantID, rec model.Record) error {
		if refusal := m.personalAllocationRefusal(tenant, rec.String(colWsRootPath), rec.String(colWsPersonalRoot), rec.String(colWsRef)); refusal != nil {
			findings = append(findings, refusal.msg)
		}
		return nil
	})
	return findings, err
}

func visitFolderRegistrations(ctx context.Context, tenants []model.TenantID, view folderView, visit func(model.TenantID, model.Record) error) error {
	for _, tenant := range tenants {
		q := model.Query{Limit: refusedFoldersPage}
		for {
			var recs []model.Record
			var page model.Page
			if err := view(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(workspaceKind)
				if err != nil {
					return err
				}
				recs, page, err = repo.List(ctx, q)
				return err
			}); err != nil {
				return err
			}
			for _, rec := range recs {
				if err := visit(tenant, rec); err != nil {
					return err
				}
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			if page.Cursor == q.Cursor {
				return errors.New("registered folder listing cursor did not advance")
			}
			q.Cursor = page.Cursor
		}
	}
	return nil
}

// nameRefusedFolders writes to the log, when the serving engine starts, each registered folder
// the folder rule refuses, with the sentence its uses get. list names the tenants of the serving
// composition (Dependencies.ApprovalRecoveryTenants, set only when the engine serves), so an
// offline command logs nothing; Start hands it over because this runs beside what follows it.
// Best effort: what cannot be read is logged, and the folders are refused at use all the same.
func (m *Module) nameRefusedFolders(ctx context.Context, list func(context.Context) ([]model.TenantID, error)) {
	if list == nil || m.Data == nil {
		return
	}
	tenants, err := list(ctx)
	if err == nil {
		var refused []RefusedFolder
		refused, err = m.RefusedFolders(ctx, tenants)
		for _, f := range refused {
			if f.Integrity {
				m.warnf("sessions: folder integrity finding", "folder", f.Ref, "reason", f.Reason)
				continue
			}
			m.warnf("sessions: this registered folder is refused at every use (409); its registration and its files are kept",
				"tenant", f.Tenant.String(), "folder", f.Ref, "name", f.Name, "path", f.Path, "reason", f.Reason)
		}
	}
	if err != nil && ctx.Err() == nil { // an engine that stops ends ctx: that is no failure to read
		m.warnf("sessions: cannot read the registered folders at start to name the ones refused; they are refused at use all the same",
			"err", redactErr(err))
	}
}
