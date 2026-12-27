// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// What a person reaches in this module, for the reach read (core/api reach.go): the
// organization's folders and the provider profiles a launch of theirs may run on. Both
// answers are the launch's own questions (CheckFolderRight with launchFolderRights,
// askProfileAccess), asked for that person's principal, so the read says what a launch
// does. What is the person's own is not listed: their personal folder and their own
// sign-in to a tool are theirs, not something the organization granted.

// FolderReach is one folder of the organization a person reaches.
type FolderReach struct {
	// Ref is the folder's reference, the one its own routes take.
	Ref  string
	Name string
	// Work is true when a session of the person's may start there and write; false when
	// the person only reads it.
	Work bool
	// Because are the grants that decided what the person may do there, as the authorizer
	// reported them: the ones behind working when Work is true, else the ones behind
	// reading. Empty means the person's role decided.
	Because []auth.DecisionGrant
}

// ReachDoor answers one authorization question with its provenance. The composition root
// wires the server's authorizer, the one every request passes.
type ReachDoor func(context.Context, auth.Request) (bool, auth.DecisionExplanation)

// FoldersReachedBy lists the active folders of the organization person reads, and for each
// whether a session of theirs may work there. A folder whose anchor cannot be read is left
// out, as the folder list leaves it out; any other failure is the caller's to refuse with.
func (m *Module) FoldersReachedBy(ctx context.Context, tenant model.TenantID, person auth.Principal, door ReachDoor) ([]FolderReach, error) {
	if m.Data == nil {
		return nil, errNoData
	}
	type folder struct {
		node  auth.ResourceAttrs
		ref   string
		name  string
		mount string
	}
	var folders []folder
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		var recs []model.Record
		if err := store.WalkPages(ctx, repo.List, model.Query{Limit: 200}, store.UnboundedRows, func(rows []model.Record) error {
			recs = append(recs, rows...)
			return nil
		}); err != nil {
			return err
		}
		for _, rec := range recs {
			if rec.String(colWsState) == wsDisabled {
				continue
			}
			resource, err := sc.Resources().Get(ctx, model.ID(rec.String(model.ColID)))
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			// A person's own folder is theirs: it is in nobody's reach as a grant.
			if strings.HasPrefix(resource.Owner, personalOwnerPrefix) {
				continue
			}
			name := rec.String(colWsName)
			if name == "" {
				name = rec.String(colWsRef)
			}
			folders = append(folders, folder{
				node: auth.ResourceAttrs{Kind: "resource", ID: resource.ID.String()},
				ref:  rec.String(colWsRef), name: name, mount: rec.String(colWsMountMode),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var out []FolderReach
	for _, f := range folders {
		reads, work, because, err := m.FolderGrantDecision(ctx, tenant, person, f.node, f.mount, door)
		if err != nil {
			return nil, err
		}
		if !reads {
			continue
		}
		out = append(out, FolderReach{Ref: f.ref, Name: f.name, Work: work, Because: because})
	}
	return out, nil
}

// FolderGrantDecision returns the deciding grants for the rights a person actually
// has on this folder in its current mount mode.
func (m *Module) FolderGrantDecision(ctx context.Context, tenant model.TenantID, person auth.Principal, node auth.ResourceAttrs, mount string, door ReachDoor) (bool, bool, []auth.DecisionGrant, error) {
	var read, written []auth.DecisionGrant
	holds := func(right auth.TrusteeRight) (bool, error) {
		permission := permWsRead
		if right.Verb != auth.VerbRead {
			permission = permWsWrite
		}
		err := m.CheckFolderRight(ctx, m.Data, auth.Request{Principal: person, Tenant: tenant, Permission: permission, Resource: node}, right, func(q auth.Request) error {
			allowed, why := door(ctx, q)
			if !allowed {
				return forbiddenErr("you do not have this right on the folder")
			}
			if right == auth.TrusteeRead {
				read = append(read, why.Because...)
			} else {
				written = append(written, why.Because...)
			}
			return nil
		})
		var refused *runErr
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, auth.ErrRouteDenied):
			return false, nil
		case errors.As(err, &refused) && (refused.status == http.StatusForbidden || refused.status == http.StatusNotFound):
			return false, nil
		case errors.As(err, &refused) && refused.status == http.StatusServiceUnavailable && (errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrConflict)):
			return false, nil
		}
		return false, err
	}
	reads, err := holds(auth.TrusteeRead)
	if err != nil {
		return false, false, nil, err
	}
	if !reads {
		return false, false, nil, nil
	}
	// Work is the launch's question for this folder as it is mounted: every right a
	// session takes there. A read-only folder is never worked in.
	rights := launchFolderRights(mount)
	work := len(rights) > 1
	for _, right := range rights[1:] {
		if !work {
			break
		}
		if work, err = holds(right); err != nil {
			return false, false, nil, err
		}
	}
	because := read
	if work {
		because = written
	}
	return true, work, because, nil
}

// SharedProfilesUsableBy lists the active provider profiles a launch of person's may run on,
// by the launch's own question (askProfileAccess). A profile that is one person's own
// sign-in is left out, the person's own included: it is theirs, and to everybody else it
// does not exist.
func (m *Module) SharedProfilesUsableBy(ctx context.Context, tenant model.TenantID, person auth.Principal) ([]ProviderProfile, error) {
	ask := m.askProfileAccess(ctx, tenant, person)
	var out []ProviderProfile
	q := model.Query{Limit: 200}
	for {
		profiles, page, err := m.ListProfiles(ctx, tenant, ProfileActive, q)
		if err != nil {
			return nil, err
		}
		for _, profile := range profiles {
			if profile.OwnerRef != "" {
				continue
			}
			switch err := ask(profile); {
			case err == nil:
				out = append(out, profile)
			case notTheirs(err):
			default:
				return nil, err
			}
		}
		if !page.HasMore || page.Cursor == "" {
			return out, nil
		}
		q.Cursor = page.Cursor
	}
}

// SharedProviderRecordReach is one active organization provider key a person directly
// reaches and the compatible session tools they may launch on it.
type SharedProviderRecordReach struct {
	Record  ProviderRecord
	Drivers []string
}

// SharedProviderRecordsUsableBy lists the active organization provider keys directly granted
// or shared to person, along with the compatible session tools the person may run on each.
// Keys owned by a person and keys reached only through a specific profile (already returned
// by SharedProfilesUsableBy) are omitted.
func (m *Module) SharedProviderRecordsUsableBy(ctx context.Context, tenant model.TenantID, person auth.Principal) ([]SharedProviderRecordReach, error) {
	if m.Data == nil {
		return nil, errNoData
	}
	read := auth.WithAuthorizationRecording(launchConfig(ctx), nil)
	mc := api.ModuleContext{Tenant: tenant, Principal: person}
	records, _, err := m.ListProviderRecords(read, tenant, ProviderRecordActive, "",
		model.Query{Limit: 500, Sort: []model.Sort{{Column: model.ColCreatedAt}}})
	if err != nil {
		return nil, err
	}
	var out []SharedProviderRecordReach
	for _, rec := range records {
		if rec.State != ProviderRecordActive || rec.OwnerAccountRef != "" || rec.OwnerRef != "" {
			continue
		}
		if m.rt.ProfileAccess != nil {
			keyOK, kerr := m.rt.ProfileAccess.MayUse(read, tenant, person, rec.Ref, "")
			if kerr != nil {
				return nil, kerr
			}
			if !keyOK {
				continue
			}
		}
		if !m.isRecordShared(rec) && !m.mayAdministerProviders(read, mc) {
			if m.rt.ProfileAccess == nil {
				continue
			}
			err := m.grantedKey(read, mc, rec.Ref)
			if errors.Is(err, ErrProfileNotAssigned) {
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		var drivers []string
		for _, f := range driverfacts.All() {
			if !f.Session || !recordServesDriver(rec.Kind, rec.BaseURL, rec.Service, f.Key) || resolveSkips(f.Key, rec.Kind) {
				continue
			}
			switch err := m.ownToolMayUse(read, tenant, person, f.Key); {
			case err == nil:
				drivers = append(drivers, f.Key)
			case errors.Is(err, ErrProfileNotAssigned):
			default:
				return nil, err
			}
		}
		if len(drivers) > 0 {
			out = append(out, SharedProviderRecordReach{Record: rec, Drivers: drivers})
		}
	}
	return out, nil
}
