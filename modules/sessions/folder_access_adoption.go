// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// FolderAccessAdopter writes, once for a tenant, the grants that keep the reach its people
// have of the registered folders, where default-deny holds. The governance
// module implements it: reach is asked only when the tenant is adopted now, and maps each
// folder's Resource id to the built-in role of each person who reaches it. It returns how
// many grants it wrote and whether the tenant is adopted, now or before.
type FolderAccessAdopter interface {
	AdoptFolderAccess(ctx context.Context, tenant model.TenantID, reach func(context.Context) (map[model.ID]map[model.ID]string, error)) (int, bool, error)
}

// AdoptFolderAccess makes the reach of tenant's people explicit before default-deny holds
// there. Each editor and viewer keeps, at their role, every folder
// registered before since (when default-deny began on this server) that they read now. The
// question is the one the file routes ask (CheckFolderRight, answered by authorize), so a
// workspace confinement, a forbid and a folder a grant already guards stay as they are. A
// folder registered since was never reached under the old rule and keeps no one. A
// person's own folder is theirs by the owner rule and is never granted. An administrator,
// an owner, a member (who reaches a folder only through a grant) and the account-wide
// superadmin are not asked. A person the tenant suspended or removed reaches nothing now
// and is given nothing. people is read only when the tenant is adopted now. It returns how
// many grants were written and whether the tenant is adopted, now or before.
func (m *Module) AdoptFolderAccess(ctx context.Context, tenant model.TenantID, adopter FolderAccessAdopter, since model.Timestamp, people func(context.Context) ([]auth.Principal, error), authorize func(auth.Request) auth.Decision) (int, bool, error) {
	if adopter == nil {
		return 0, false, nil
	}
	return adopter.AdoptFolderAccess(ctx, tenant, func(ctx context.Context) (map[model.ID]map[model.ID]string, error) {
		who, err := people(ctx)
		if err != nil {
			return nil, err
		}
		return m.folderReach(ctx, tenant, since, who, authorize)
	})
}

// folderReach is AdoptFolderAccess's question for each shared folder and each editor or
// viewer of the tenant. An answer the engine could not give fails the whole adoption: a
// reach left out would close a folder on its people.
func (m *Module) folderReach(ctx context.Context, tenant model.TenantID, since model.Timestamp, people []auth.Principal, authorize func(auth.Request) auth.Decision) (map[model.ID]map[model.ID]string, error) {
	type person struct {
		principal auth.Principal
		role      string
	}
	var asked []person
	for _, p := range people {
		role, ok := p.RoleIn(tenant)
		if p.Kind != auth.KindUser || p.UserID.IsZero() || p.Superadmin || !ok || (role != auth.RoleEditor && role != auth.RoleViewer) {
			continue
		}
		asked = append(asked, person{p, role})
	}
	folders, err := m.sharedFolders(ctx, tenant, since)
	if err != nil || len(asked) == 0 {
		return nil, err
	}
	reach := map[model.ID]map[model.ID]string{}
	for _, folder := range folders {
		node := auth.ResourceAttrs{Kind: "resource", ID: folder.String()}
		for _, p := range asked {
			err := m.CheckFolderRight(ctx, m.Data, auth.Request{Principal: p.principal, Tenant: tenant, Permission: permWsRead, Resource: node}, auth.TrusteeRead, func(q auth.Request) error {
				switch d := authorize(q); {
				case d.Undecided():
					return errReachUndecided
				case !d.Allow:
					return forbiddenErr("you do not have this right on the folder")
				}
				return nil
			})
			var refused *runErr
			switch {
			case err == nil:
				if reach[folder] == nil {
					reach[folder] = map[model.ID]string{}
				}
				reach[folder][p.principal.UserID] = p.role
			case errors.As(err, &refused) && (refused.status == http.StatusForbidden || refused.status == http.StatusNotFound):
			default:
				return nil, err
			}
		}
	}
	return reach, nil
}

// errReachUndecided fails an adoption whose reach question the engine could not answer:
// read as "not reached", it would close the folder on that person.
var errReachUndecided = errors.New("sessions: a person's reach of a folder could not be decided")

// sharedFolders lists the Resource ids of tenant's folders registered before since that
// are not a person's own, every page of them.
func (m *Module) sharedFolders(ctx context.Context, tenant model.TenantID, since model.Timestamp) ([]model.ID, error) {
	var out []model.ID
	q := model.Query{Limit: 1000}
	for {
		page, err := m.listWorkspacePage(ctx, tenant, q)
		if err != nil {
			return nil, err
		}
		if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			for _, folder := range page.Items {
				registered, err := model.ParseTimestamp(folder.CreatedAt)
				if err != nil {
					return err
				}
				if !registered.Before(since) {
					continue
				}
				res, err := sc.Resources().Get(ctx, folder.ResourceID)
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				if res.Kind == "folder" && !strings.HasPrefix(res.Owner, personalOwnerPrefix) {
					out = append(out, folder.ResourceID)
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if !page.HasMore || page.Cursor == "" {
			return out, nil
		}
		q.Cursor = page.Cursor
	}
}
