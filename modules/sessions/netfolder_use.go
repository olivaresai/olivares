// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// netfolder_use.go finds what an organization has on a network folder of this server. `olivares
// netfolder add` mounts a share at <mount root>/<name> and registers that path as a folder, the
// one people and sessions use; the network-folders API registers a record that may name such a
// folder. A network folder is therefore a folder registered at <mount root>/<name>, a record, or
// both, and every read and removal of one asks here, so none of them misses the folder.

// netfolderUse is what one organization has on one network folder.
type netfolderUse struct {
	name       string
	mountPoint string
	record     model.Record       // its record on the network-folders API; nil when it has none
	folders    []registeredFolder // its folders on the share: the mount point, those inside it and the one the record names
	refs       []string           // every folder whose sessions use the share, a read-only folder on it included
	elsewhere  bool               // another organization of this server uses the share
}

// foundNetworkFolder is one network folder as the API shows it, with what is on it.
type foundNetworkFolder struct {
	dto networkFolderDTO
	use netfolderUse
}

// onMount reports whether the canonical folder is the mount point or lies inside it.
func onMount(mountPoint, folder string) bool {
	return folder == mountPoint || strings.HasPrefix(folder, mountPoint+"/")
}

// netfolderUseIn is what tenant has on the network folder name among every registered folder.
func (m *Module) netfolderUseIn(folders []registeredFolder, tenant model.TenantID, name string, record model.Record) netfolderUse {
	use := netfolderUse{name: name, mountPoint: path.Join(m.effectiveNetfolderMountRoot(), name), record: record}
	linked := ""
	if record != nil {
		use.mountPoint = record.String(colNFMountPoint)
		if linked = record.String(colNFWorkspaceRef); linked != "" {
			// Its sessions may outlive its registration.
			use.refs = append(use.refs, linked)
		}
	}
	on := func(folder string) bool { return onMount(use.mountPoint, folder) }
	for _, f := range folders {
		mounted := on(f.root)
		reads := slices.ContainsFunc(f.readOnlyFolders, on)
		switch {
		case f.tenant != tenant:
			use.elsewhere = use.elsewhere || mounted || reads
			continue
		case mounted, linked != "" && f.ref == linked:
			use.folders = append(use.folders, f)
		case !reads:
			continue
		}
		if !slices.Contains(use.refs, f.ref) {
			use.refs = append(use.refs, f.ref)
		}
	}
	return use
}

// folder is the folder people use the share as: the one at its mount point, else the one its
// record names. Zero when neither is registered.
func (u netfolderUse) folder() registeredFolder {
	for _, f := range u.folders {
		if f.root == u.mountPoint {
			return f
		}
	}
	for _, f := range u.folders {
		if u.record != nil && f.ref == u.record.String(colNFWorkspaceRef) {
			return f
		}
	}
	return registeredFolder{}
}

// anchor names the network folder in the audit when it has no record: its folder.
func (u netfolderUse) anchor() model.ID {
	if f := u.folder(); f.ref != "" {
		return f.id
	}
	if len(u.folders) > 0 {
		return u.folders[0].id
	}
	return ""
}

// registration is what the audit of a removal records of the network folder.
func (u netfolderUse) registration() validatedNetworkFolder {
	v := validatedNetworkFolder{name: u.name, mountPoint: u.mountPoint, workspaceRef: u.folder().ref}
	if u.record != nil {
		v.protocol = u.record.String(colNFProtocol)
		v.source = u.record.String(colNFSource)
		v.workspaceRef = u.record.String(colNFWorkspaceRef)
		v.mountMode = u.record.String(colNFMountMode)
		v.includeBackup = u.record.Bool(colNFIncludeBackup)
	}
	return v
}

// netfolderUse reads what the caller's organization has on the network folder name; fresh reads
// the registered folders again.
func (m *Module) netfolderUse(ctx context.Context, mc api.ModuleContext, name string, fresh bool) (netfolderUse, error) {
	var record model.Record
	err := mc.Data.View(ctx, func(sc store.Scope) error {
		row, err := findNetfolderByName(ctx, sc, name)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		record = row
		return err
	})
	if err != nil {
		return netfolderUse{}, err
	}
	folders, err := m.registeredFolders(mc.Tenant, fresh)
	if err != nil {
		return netfolderUse{}, errors.Join(errFolderIndexUnread, err)
	}
	return m.netfolderUseIn(folders, mc.Tenant, name, record), nil
}

// networkFolders is every network folder of the caller's organization, or the one named, by
// name. One whose folder the folder list does not show the caller is left out.
func (m *Module) networkFolders(ctx context.Context, mc api.ModuleContext, name string) ([]foundNetworkFolder, error) {
	records := map[string]model.Record{}
	err := mc.Data.View(ctx, func(sc store.Scope) error {
		repo, err := sc.Ext(netfolderKind)
		if err != nil {
			return err
		}
		q := model.Query{Limit: 500}
		if name != "" {
			q.Filters = []model.Filter{eq(colNFName, name)}
		}
		rows, _, err := repo.List(ctx, q)
		for _, row := range rows {
			records[row.String(colNFName)] = row
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	folders, err := m.registeredFolders(mc.Tenant, false)
	if err != nil {
		return nil, errors.Join(errFolderIndexUnread, err)
	}
	names := slices.Collect(maps.Keys(records))
	for _, f := range folders {
		at := path.Base(f.root)
		if f.tenant == mc.Tenant && path.Dir(f.root) == m.effectiveNetfolderMountRoot() && netfolderNameRe.MatchString(at) &&
			(name == "" || at == name) && records[at] == nil {
			names = append(names, at)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) == 0 {
		return nil, nil
	}

	statuses := m.netfolderStatuses(ctx)
	var found []foundNetworkFolder
	for _, n := range names {
		use := m.netfolderUseIn(folders, mc.Tenant, n, records[n])
		record, ref := use.record, use.folder().ref
		if ref != "" {
			folder, owner, shown, err := m.shownFolder(ctx, mc, ref)
			if err != nil {
				return nil, err
			}
			if !shown {
				continue
			}
			if record == nil {
				record = netfolderRecordOf(use, folder, owner, statuses[n])
			}
		}
		if record == nil {
			continue
		}
		dto := toNetworkFolderDTO(record, statuses)
		if ref != "" {
			dto.WorkspaceRef = ref
		}
		found = append(found, foundNetworkFolder{dto: dto, use: use})
	}
	return found, nil
}

// shownFolder is the folder ref and the person it belongs to, when the folder list shows it to
// the caller.
func (m *Module) shownFolder(ctx context.Context, mc api.ModuleContext, ref string) (folder workspaceDTO, owner string, shown bool, err error) {
	rec, owner, err := m.loadWorkspaceRecWithOwner(folderRegistryContext(ctx, mc), mc.Tenant, ref)
	if errors.Is(err, errWorkspaceNotFound) {
		return workspaceDTO{}, "", false, nil // removed since the folders were read
	}
	if err != nil {
		return workspaceDTO{}, "", false, err
	}
	dto, err := toWorkspaceDTOForOwner(rec, owner)
	if err != nil {
		return workspaceDTO{}, "", false, err
	}
	visible, err := m.visibleWorkspaces(ctx, mc, []workspaceDTO{dto})
	if err != nil || len(visible) == 0 {
		return workspaceDTO{}, "", false, err
	}
	return visible[0], owner, true, nil
}

// netfolderRecordOf is the record of a network folder that is registered only as a folder: what
// the folder says, and what the host mounts there.
func netfolderRecordOf(use netfolderUse, folder workspaceDTO, owner string, status NetfolderHostStatus) model.Record {
	return model.Record{
		model.ColID:        folder.ResourceID.String(),
		model.ColCreatedAt: folder.CreatedAt,
		model.ColUpdatedAt: folder.UpdatedAt,
		colNFName:          use.name,
		colNFProtocol:      status.Protocol,
		colNFSource:        status.Source,
		colNFMountPoint:    use.mountPoint,
		colNFMountMode:     folder.MountMode,
		colNFOwnerUserID:   strings.TrimPrefix(owner, personalOwnerPrefix),
		colNFIncludeBackup: folder.Backup,
	}
}

// netfolderStatuses is the state of this host's network folders, nil when it cannot be read.
func (m *Module) netfolderStatuses(ctx context.Context) map[string]NetfolderHostStatus {
	read := m.netfolderStatus
	if m.netfolderHost != nil {
		read = m.netfolderHost.Status
	}
	if read == nil {
		return nil
	}
	statuses, err := read(ctx)
	if err != nil {
		return nil
	}
	return statuses
}

// activeSessionsOn counts the live sessions of the caller's organization that work on the share.
func (m *Module) activeSessionsOn(ctx context.Context, mc api.ModuleContext, use netfolderUse) (int, error) {
	active := 0
	err := mc.Data.View(ctx, func(sc store.Scope) error {
		for _, ref := range use.refs {
			n, err := countActiveRunsForWorkspace(ctx, sc, ref)
			if err != nil {
				return err
			}
			active += n
		}
		return nil
	})
	return active, err
}

// mayRemoveFoldersOn asks, for every folder on the share, what removing that folder alone asks of
// the caller. A refusal is told (never as not found): the mount may not go without them.
func (m *Module) mayRemoveFoldersOn(ctx context.Context, mc api.ModuleContext, use netfolderUse) error {
	for _, f := range use.folders {
		rec, err := m.loadWorkspaceRec(folderRegistryContext(ctx, mc), mc.Tenant, f.ref)
		if errors.Is(err, errWorkspaceNotFound) {
			continue
		}
		if err == nil {
			err = m.activePersonalHomeRefusal(ctx, mc, rec)
		}
		if err == nil {
			err = m.authorizeWorkspaceRight(ctx, mc, permWsAdmin, auth.TrusteeModify, auth.ResourceAttrs{Kind: "resource", ID: f.id.String()})
		}
		var refused *runErr
		if errors.As(err, &refused) && (refused.status == http.StatusForbidden || refused.status == http.StatusNotFound) {
			return forbiddenErr("removing this network folder removes every folder on it, and you may not manage all of them")
		}
		if err != nil {
			return err
		}
	}
	return nil
}
