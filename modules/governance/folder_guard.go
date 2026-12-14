// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"maps"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// folderGrantGuarded is the key, in a folder Resource's metadata, that keeps the folder
// guarded after the last grant that named it is gone: a grant row is deleted when it
// expires (expireGrants), is revoked or its person retires, and the folder it restricted
// must not open to everyone then. Only this file writes it; nothing removes it.
const folderGrantGuarded = "folder_grant_guarded"

// FolderGuarded reports whether a folder is reached below an administrator only through a
// grant (the sessions module asks it). It is true for every folder of a tenant whose access
// was adopted (access_adoption.go: default-deny), and, before that, for a folder that a
// folder grant names, or names a folder above, now or before (F9). A grant past its
// end date still guards, and so does the folder once that grant is swept, revoked or
// retired (keepFolderGuarded): the folder it restricted does not open to everyone when the
// grant ends.
//
// The answer is read from the store alone, never from the running edition: a restriction
// the organization stored keeps holding while no license covers it (a license that lapsed
// or was removed, a lower one, a store restored without its license, a build that does not
// author grants). Below the edition what closes is authoring grants, not applying them.
// A server that never stored a grant nor adopted default-deny has no guarded folder: its
// folders stay shared by its people. An administrator who lifted the tenant's folder
// restriction below the edition (LiftFolderAccess) has no guarded folder either, until an
// edition that authors grants adopts the tenant again.
//
// It reads with the engine's authority, as admission does: the question is asked for a
// caller whose request may be confined to one workspace, and the grant rows are tenant
// policy, not that workspace's rows.
func (m *Module) FolderGuarded(ctx context.Context, tenant model.TenantID, folder model.ID) (bool, error) {
	if m.data == nil {
		return false, errors.New("governance: folder grants are unavailable")
	}
	ctx = api.DetachRequestContext(ctx)
	guarded := false
	err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		row, found, err := accessMarker(ctx, sc)
		if err != nil {
			return err
		}
		if found {
			// Adopted and in force: every folder is guarded. Lifted by an administrator
			// below the edition (LiftFolderAccess): none is, whatever the stored grants name.
			guarded = row.String(colAdoptionLiftedAt) == ""
			return nil
		}
		guarded, err = folderNamedByGrant(ctx, sc, folder)
		return err
	})
	return guarded, err
}

// folderNamedByGrant reports whether a folder grant names folder or a folder above it, now
// or before (keepFolderGuarded).
func folderNamedByGrant(ctx context.Context, sc store.Scope, folder model.ID) (bool, error) {
	nodes := []string{folder.String()}
	anc, found, err := store.Ancestors(ctx, sc, "resource", folder, store.AncestryOptions{})
	if err != nil {
		return false, err
	}
	if found {
		for _, id := range anc.Folders {
			nodes = append(nodes, id.String())
		}
	}
	for _, node := range nodes {
		res, ok, err := findResourceByID(ctx, sc, node)
		if err != nil {
			return false, err
		}
		if ok && res.Metadata[folderGrantGuarded] == true {
			return true, nil
		}
	}
	repo, err := sc.Ext(scopedGrantKind)
	if err != nil {
		return false, err
	}
	rows, _, err := repo.List(ctx, model.Query{Limit: 1, Filters: []model.Filter{
		{Column: colSGScopeTree, Op: model.OpEq, Value: scopeFolder},
		{Column: colSGScopeRef, Op: model.OpIn, Value: nodes},
	}})
	return len(rows) > 0, err
}

// keepFolderGuarded marks the folder a folder grant names as guarded, in the transaction
// that deletes the grant's row, so FolderGuarded still answers true for it when no grant
// row is left. Every path that deletes a folder grant calls it before the delete. A grant
// on anything but a stored folder has nothing to keep.
func keepFolderGuarded(ctx context.Context, sc store.Scope, g scopedGrant) error {
	if g.Scope.Tree != scopeFolder {
		return nil
	}
	res, ok, err := findResourceByID(ctx, sc, g.Scope.Ref)
	if err != nil || !ok || res.Kind != "folder" || res.Metadata[folderGrantGuarded] == true {
		return err
	}
	res.Metadata = maps.Clone(res.Metadata)
	if res.Metadata == nil {
		res.Metadata = map[string]any{}
	}
	res.Metadata[folderGrantGuarded] = true
	_, err = sc.Resources().Update(ctx, res)
	return err
}
