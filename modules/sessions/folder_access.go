// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// folder_access.go tells the caller of a folder listing what each folder it lists is
// to them. The listing keeps every folder the caller may see, as visibleWorkspaces
// decides: another person's «My files» is theirs alone, the administrator's included, and an
// administrator of folders finds only a leaver's, to hand it
// over or deregister it (J2). Each row then says whether the caller may work in it,
// and whose it is, so a picker offers only the folders a session can start in and
// nobody sees two «My files» they cannot tell apart.

// What the caller may do with a listed folder (workspaceDTO.Access).
const (
	// folderAccessWork: a session of the caller may start in the folder, and its
	// files are the caller's to read and, unless it is mounted read-only, to change.
	folderAccessWork = "work"
	// folderAccessRead: the caller may open the folder and read it, but a session of
	// theirs may not start there.
	folderAccessRead = "read"
	// folderAccessManage: the caller sees the folder only to administer it (a folder
	// registered as another person's own, or the «My files» of a person who left):
	// neither its files nor a session in it are theirs.
	folderAccessManage = "manage"
)

// Which «My files» a listed personal folder is (workspaceDTO.PersonalKind).
const (
	// personalOwn is the caller's own «My files».
	personalOwn = "own"
	// personalOther is a «My files» the server made for another person, including one
	// that came to the caller from a person who left.
	personalOther = "other"
)

// permPeopleRead is the core permission that reads the people of an organization,
// their email included (the members roster).
const permPeopleRead auth.Permission = "user:read"

// PersonName is how a person who owns a folder is named: the name they show, and the
// email that names them when they show none.
type PersonName struct {
	DisplayName string
	Email       string
}

// OwnerNames reads the names of the people with these user ids, the owners of folders
// in tenant. A person it does not know is left out of the answer.
type OwnerNames func(ctx context.Context, tenant model.TenantID, users []model.ID) (map[model.ID]PersonName, error)

// UseOwnerNames binds the names of folder owners before the module serves; a commit
// also reads the committer's name and email there (committer). Without it a listing
// names no owner.
func (m *Module) UseOwnerNames(names OwnerNames) { m.ownerNames = names }

// PeopleWhoLeft reads which of these people, owners of folders in tenant, no longer work
// in it: removed from the organization, suspended there or deactivated. A person who
// still works there is left out of the answer (auth.Authenticator.PeopleWhoLeft).
type PeopleWhoLeft func(ctx context.Context, tenant model.TenantID, users []model.ID) (map[model.ID]bool, error)

// UsePeopleWhoLeft binds who left before the module serves. Without it no listing holds
// another person's «My files».
func (m *Module) UsePeopleWhoLeft(left PeopleWhoLeft) { m.peopleWhoLeft = left }

// homesOfPeopleWhoLeft returns, by resource id, the «My files» among items whose owner
// left the organization: the only other people's homes an administrator of folders is
// shown, to find, hand over or deregister what a leaver kept (J2). Every other person's
// home is theirs alone, the administrator's included, so a home whose
// owner cannot be read, or whose standing cannot be read, is not among them.
func (m *Module) homesOfPeopleWhoLeft(ctx context.Context, mc api.ModuleContext, items []workspaceDTO) (map[model.ID]bool, error) {
	if m.peopleWhoLeft == nil || m.Data == nil {
		return nil, nil
	}
	caller := personalFolderOwner(mc.Principal)
	owners := map[model.ID]model.ID{}
	if err := m.Data.View(ctx, mc.Tenant, func(sc store.Scope) error {
		for _, folder := range items {
			if folder.personalRoot == "" {
				continue
			}
			resource, err := sc.Resources().Get(ctx, folder.ResourceID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if resource.Owner == caller || !strings.HasPrefix(resource.Owner, personalOwnerPrefix) {
				continue
			}
			if owner := model.ID(strings.TrimPrefix(resource.Owner, personalOwnerPrefix)); !owner.IsZero() {
				owners[folder.ResourceID] = owner
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(owners) == 0 {
		return nil, nil
	}
	var ids []model.ID
	seen := map[model.ID]bool{}
	for _, id := range owners {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	left, err := m.peopleWhoLeft(ctx, mc.Tenant, ids)
	if err != nil {
		m.warnf("sessions: could not read who left the organization; no other person's «My files» is listed", "err", redactErr(err))
		return nil, nil
	}
	homes := map[model.ID]bool{}
	for folder, owner := range owners {
		if left[owner] {
			homes[folder] = true
		}
	}
	return homes, nil
}

// mayWorkIn reports whether a session of the caller may start in folder: the rights a
// launch asks there (askWorkspaceRights), for a session that works in it, not one that
// runs Read only. It only asks, so its decisions are not
// retained as the caller's use of the folder.
func (m *Module) mayWorkIn(ctx context.Context, mc api.ModuleContext, folder workspaceDTO) bool {
	probe := auth.WithAuthorizationRecording(ctx, nil)
	node := auth.ResourceAttrs{Kind: "resource", ID: folder.ResourceID.String()}
	return m.folderLaunchRefusal(probe, mc.Tenant, mc.Principal, node, folder.MountMode, false, func(q auth.Request) bool {
		return mc.Admission != nil && mc.Admission(probe, q)
	}) == nil
}

// nameFolderOwners sets, on each folder a person owns, that person's name, and on each
// «My files» whether it is the caller's own. The name is the one the person shows; their
// email stands in for it only for a caller who may read the organization's people.
// The names are a label: when they cannot be read the folders are listed without them.
func (m *Module) nameFolderOwners(ctx context.Context, mc api.ModuleContext, items []workspaceDTO) error {
	if len(items) == 0 || m.Data == nil {
		return nil
	}
	caller := personalFolderOwner(mc.Principal)
	owners := make([]model.ID, len(items))
	if err := m.Data.View(ctx, mc.Tenant, func(sc store.Scope) error {
		for i := range items {
			resource, err := sc.Resources().Get(ctx, items[i].ResourceID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if !strings.HasPrefix(resource.Owner, personalOwnerPrefix) {
				continue
			}
			owners[i] = model.ID(strings.TrimPrefix(resource.Owner, personalOwnerPrefix))
			if items[i].personalRoot != "" {
				items[i].PersonalKind = personalOther
				if resource.Owner == caller && !items[i].transferred {
					items[i].PersonalKind = personalOwn
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if m.ownerNames == nil {
		return nil
	}
	var ids []model.ID
	seen := map[model.ID]bool{}
	for _, id := range owners {
		if !id.IsZero() && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	names, err := m.ownerNames(ctx, mc.Tenant, ids)
	if err != nil {
		m.warnf("sessions: could not read the names of the folders' owners", "err", redactErr(err))
		return nil
	}
	mayReadPeople := sync.OnceValue(func() bool {
		return mc.Admits(auth.WithAuthorizationRecording(ctx, nil), permPeopleRead, auth.ResourceFor(permPeopleRead))
	})
	for i, id := range owners {
		name, known := names[id]
		if !known {
			continue
		}
		items[i].OwnerName = strings.TrimSpace(name.DisplayName)
		if items[i].OwnerName == "" && mayReadPeople() {
			items[i].OwnerName = name.Email
		}
	}
	return nil
}
