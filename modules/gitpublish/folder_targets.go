// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// folder_targets.go: a registered folder's own remote is where Changes publishes in
// every edition. The folder's registrar sets the
// remote and its credential on the folder (the sessions module); the composition root
// then keeps one engine-managed target per folder with a remote, so a session's commits
// go through this module's one publication path (the folder's commit fetched into the
// server repository, the secret scan, one approval, the push, the pull request, the
// record) with no target an administrator writes, no Source-scope binding and no
// Engineer page in the person's path. Its bindings name the folder ("folder:<id>"); the
// composition root's custody resolves them from the folder's record.

// FolderBindingPrefix starts the credential and repository binding ids of a folder's
// target: the folder's resource id follows.
const FolderBindingPrefix = "folder:"

// folderPushPrefix is where a session's branch lands on the folder's remote: under
// olivares/, never on a branch a pull request goes into.
const folderPushPrefix = "olivares/"

// FolderTarget is a folder's remote as its target is kept: the folder's resource id
// (also the target's id), the workspace its sessions are authorized in, and the branch
// a pull request goes into.
type FolderTarget struct {
	Folder model.ID
	// Ref is the folder's workspace_ref, as a session run names its folder.
	Ref       string
	Workspace model.ID
	Base      string
	// Actor and ActorKind are the registrar who set the remote.
	Actor, ActorKind string
}

// FolderBinding is the binding id of folder's target.
func FolderBinding(folder model.ID) string { return FolderBindingPrefix + folder.String() }

// FolderOfBinding is the folder a binding id names, or "" for a binding that is no
// folder's.
func FolderOfBinding(id string) model.ID {
	if rest, ok := strings.CutPrefix(id, FolderBindingPrefix); ok {
		if parsed, err := model.ParseID(rest); err == nil {
			return parsed
		}
	}
	return ""
}

var errFolderTarget = refuse("folder_target", http.StatusConflict)

// SetFolderTarget keeps the target of a folder whose remote its registrar set. No route
// serves it and it takes no caller: the composition root calls it once the folder's
// registrar was admitted by the sessions module and the remote was stored.
func (m *Module) SetFolderTarget(ctx context.Context, tenant model.TenantID, ft FolderTarget) (Target, error) {
	if !m.wired() {
		return Target{}, errUnavailable
	}
	if ft.Folder.IsZero() || ft.Ref == "" || ft.Workspace.IsZero() || !validBranch(ft.Base) || strings.HasPrefix(ft.Base, folderPushPrefix) {
		return Target{}, errInvalid
	}
	binding := FolderBinding(ft.Folder)
	var out Target
	err := m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(kindTarget)
		if err != nil {
			return err
		}
		row := model.Record{
			"workspace_id": ft.Workspace.String(), "credential_binding": binding, "repository_binding": binding,
			"push_prefix": folderPushPrefix, "merge_bases": ft.Base, "folder_ref": ft.Ref, "created_by": ft.Actor,
		}
		action := "gitpublish.target.folder_set"
		rec, err := repo.Get(ctx, ft.Folder)
		switch {
		case errors.Is(err, store.ErrNotFound):
			rec, err = repo.CreateWithID(ctx, ft.Folder, row)
		case err == nil:
			for k, v := range row {
				rec[k] = v
			}
			rec, err = repo.Update(ctx, rec)
			action = "gitpublish.target.folder_changed"
		}
		if err != nil {
			return err
		}
		out = targetFrom(rec)
		return appendAudit(ctx, sc, ft.Actor, ft.ActorKind, action, kindTarget, out.ID, targetMeta(out))
	})
	if err != nil {
		return Target{}, storeError(err)
	}
	return out, nil
}

// RemoveFolderTarget withdraws the target of a folder whose remote was removed. A
// publication still in flight keeps it, as DeleteTarget does. Removing a folder that has
// none is success.
func (m *Module) RemoveFolderTarget(ctx context.Context, tenant model.TenantID, folder model.ID, actor, actorKind string) error {
	if !m.wired() {
		return errUnavailable
	}
	err := m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(kindTarget)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, folder)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		cur := targetFrom(rec)
		if cur.Folder.IsZero() {
			return errFolderTarget
		}
		intents, err := listAll(ctx, sc, kindIntent, eq("target_id", folder.String()))
		if err != nil {
			return err
		}
		for _, in := range intents {
			switch in.String("state") {
			case StateDispatching, StateUncertain, StateAbandoned:
				return refuse("target_in_use", http.StatusConflict)
			}
		}
		if err := repo.Delete(ctx, folder); err != nil {
			return err
		}
		return appendAudit(ctx, sc, actor, actorKind, "gitpublish.target.folder_removed", kindTarget, folder, targetMeta(cur))
	})
	return storeError(err)
}

// FolderTargetOf is the target of folder, or store.ErrNotFound when it has no remote.
func (m *Module) FolderTargetOf(ctx context.Context, tenant model.TenantID, folder model.ID) (Target, error) {
	if !m.wired() {
		return Target{}, errUnavailable
	}
	var out Target
	err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		tg, err := loadTarget(ctx, sc, folder)
		if err == nil && tg.Folder.IsZero() {
			err = store.ErrNotFound
		}
		out = tg
		return err
	})
	return out, err
}
