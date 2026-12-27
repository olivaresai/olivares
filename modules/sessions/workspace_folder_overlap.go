// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// workspace_folder_overlap.go keeps one organization's folder, or one person's, out of
// another's. A folder that is, contains or lies inside a folder another organization
// registered would hand that folder's files to everyone the first is shared with, and what
// they write there to the other organization; the same holds inside one organization for a
// folder that belongs to a person (registered with an owner). So such a folder is refused at
// registration (400) and at every use (409), as a folder that holds the server's data is, and
// while two registered folders overlap both are refused. Folders of one organization with no
// owner may nest, as before. The registered roots are canonical (links resolved when each was
// registered), so they compare as names.
//
// Every registered folder of every organization the composition names
// (Dependencies.RegisteredFolderTenants) is read with the engine's own authority, never the
// caller's: only whether one overlaps is used, and its path is never shown.

// folderIndexTTL is how long one reading of every registered folder answers the check at use.
// A registration or a removal on this node reads it again at once; one on another node is seen
// within this time.
const folderIndexTTL = 15 * time.Second

// folderIndexReadTimeout bounds one reading of every registered folder.
const folderIndexReadTimeout = 10 * time.Second

// registeredFolder is one registered folder as the overlap check sees it.
type registeredFolder struct {
	tenant          model.TenantID
	id              model.ID
	ref             string
	root, owner     string
	personal        bool
	state           string
	readOnlyFolders []string
}

// folderIndex is every registered folder, as read at one moment.
type folderIndex struct {
	at      time.Time
	tenants []model.TenantID
	folders []registeredFolder
}

// folderIndexCache holds the last reading of every registered folder.
type folderIndexCache struct {
	mu   sync.Mutex
	last *folderIndex
}

// forget makes the next check read every registered folder again.
func (c *folderIndexCache) forget() {
	c.mu.Lock()
	c.last = nil
	c.mu.Unlock()
}

// errFolderIndexUnread answers a check that could not read the registered folders: the folder
// is not used rather than used unchecked.
var errFolderIndexUnread = &runErr{http.StatusServiceUnavailable, "The registered folders could not be read to check this folder, so it is not used now. Try again in a moment."}

// registeredFolders is every registered folder of the tenants the composition names and of
// tenant, read again when fresh is set, when the last reading is older than folderIndexTTL or
// when it did not cover tenant.
func (m *Module) registeredFolders(tenant model.TenantID, fresh bool) ([]registeredFolder, error) {
	c := &m.rt.folderIndex
	c.mu.Lock()
	defer c.mu.Unlock()
	now := m.now()
	if last := c.last; !fresh && last != nil && now.Sub(last.at) < folderIndexTTL && !now.Before(last.at) && (tenant.IsZero() || slices.Contains(last.tenants, tenant)) {
		return last.folders, nil
	}
	// The engine's own reading: a request's context would confine it to the caller's tenant.
	ctx, cancel := context.WithTimeout(context.Background(), folderIndexReadTimeout)
	defer cancel()
	tenants, err := m.allProfileTenants(ctx, tenant)
	if err != nil {
		return nil, err
	}
	var folders []registeredFolder
	for _, t := range tenants {
		read, err := m.tenantRegisteredFolders(ctx, t)
		if err != nil {
			return nil, err
		}
		folders = append(folders, read...)
	}
	c.last = &folderIndex{at: now, tenants: tenants, folders: folders}
	return folders, nil
}

// tenantRegisteredFolders reads tenant's registered folders with their owners.
func (m *Module) tenantRegisteredFolders(ctx context.Context, tenant model.TenantID) ([]registeredFolder, error) {
	if m.Data == nil {
		return nil, nil
	}
	var out []registeredFolder
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		q := model.Query{Limit: 200}
		for {
			rows, page, err := repo.List(ctx, q)
			if err != nil {
				return err
			}
			for _, row := range rows {
				id, err := model.ParseID(row.String(model.ColID))
				root := row.String(colWsRootPath)
				if err != nil || root == "" {
					continue
				}
				owner := ""
				resource, err := sc.Resources().Get(ctx, id)
				switch {
				case err == nil:
					owner = resource.Owner
				case !errors.Is(err, store.ErrNotFound):
					return err
				}
				roFolders, _ := decodeWorkspaceReadOnlyFolders(row)
				personal := owner != "" || row.String(colWsPersonalRoot) != ""
				out = append(out, registeredFolder{tenant: tenant, id: id, ref: row.String(colWsRef), root: root, owner: owner, personal: personal, state: row.String(colWsState), readOnlyFolders: roFolders})
			}
			if !page.HasMore || page.Cursor == "" {
				return nil
			}
			if page.Cursor == q.Cursor {
				return errors.New("registered folder listing cursor did not advance")
			}
			q.Cursor = page.Cursor
		}
	})
	return out, err
}

// folderOverlap is how root, the canonical root of a folder of tenant with owner (id is the
// folder's own registration, zero for a new one), touches a folder another organization or
// another person registered (either its root or one of its read-only folders); none when it
// touches none.
func folderOverlap(folders []registeredFolder, tenant model.TenantID, id model.ID, owner, root string) folderTouch {
	for _, f := range folders {
		if f.tenant == tenant && f.id == id && !id.IsZero() {
			continue
		}
		if f.tenant == tenant && f.owner == owner {
			continue // the same organization's folder of the same owner (or of none)
		}
		if t := folderPathTouch(root, f.root); t.touches() {
			return t
		}
		for _, ro := range f.readOnlyFolders {
			if t := folderPathTouch(root, ro); t.touches() {
				return t
			}
		}
	}
	return folderTouch{}
}

// readOnlyFolderOverlap is how roPath, a canonical read-only folder of a workspace of tenant
// with owner (id is the workspace's own registration, zero for a new one), touches a folder
// another organization or another person registered as a workspace root; none when it touches
// none. Two organizations or people may share an external read-only directory (such as a
// toolchain or dependency cache), so read-only folders are compared against registered roots.
func readOnlyFolderOverlap(folders []registeredFolder, tenant model.TenantID, id model.ID, owner, roPath string) folderTouch {
	for _, f := range folders {
		if f.tenant == tenant && f.id == id && !id.IsZero() {
			continue
		}
		if f.tenant == tenant && f.owner == owner {
			continue // the same organization's folder of the same owner (or of none)
		}
		if t := folderPathTouch(roPath, f.root); t.touches() {
			return t
		}
	}
	return folderTouch{}
}

func folderPathTouch(path, other string) folderTouch {
	path, other = filepath.Clean(path), filepath.Clean(other)
	switch {
	case other == path:
		return folderTouch{how: touchIs, kind: touchOtherFolder}
	case within(path, other):
		return folderTouch{how: touchContains, kind: touchOtherFolder}
	case within(other, path):
		return folderTouch{how: touchInside, kind: touchOtherFolder}
	default:
		return folderTouch{}
	}
}

// folderOwner is the owner of the registered folder id of tenant among folders.
func folderOwner(folders []registeredFolder, tenant model.TenantID, id model.ID) string {
	for _, f := range folders {
		if f.tenant == tenant && f.id == id {
			return f.owner
		}
	}
	return ""
}

// otherFolderClause says what a folder touches when it overlaps another's folder.
func otherFolderClause(how serverDataTouch) string {
	switch how {
	case touchIs:
		return "is a folder another organization or person registered"
	case touchContains:
		return "contains a folder another organization or person registered"
	default:
		return "lies inside a folder another organization or person registered"
	}
}
