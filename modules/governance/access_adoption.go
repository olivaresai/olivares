// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Access adoption. Where folder grants are authored (Engineer and
// Business), a person below an administrator reaches a registered folder only through a
// grant (step 5, FolderGuarded). Before that holds for a tenant, the reach its people have
// is written down once, as grants: each editor or viewer keeps, at their role, every
// folder they reached the moment before. The grants and the tenant's marker are written
// in one transaction, and default-deny keys on the marker, so a folder never closes
// without the grants that keep it open (the flip never lands alone). A folder
// that a grant already names was arranged by an administrator and is left as it is. The
// marker is never removed, so an administrator who later revokes an adopted grant is not
// widened again, and a person or a folder added afterwards starts with nothing granted.
//
// Below the edition an administrator may lift the tenant's folder restriction
// (LiftFolderAccess): the marker row then carries lifted_at, default-deny stops, and no
// stored grant or guarded mark closes a folder any more (FolderGuarded). The grants stay
// stored and listed. Only an edition that authors folder grants adopts the tenant again,
// over the lifted row (AdoptFolderAccess).
const (
	accessAdoptionKind  = model.Kind("governance.access_adoption")
	accessAdoptionTable = "governance_access_adoption"

	colAdoptionGrants   = "grants"
	colAdoptionLiftedAt = "lifted_at"

	// accessAdoptionNote is the note of every grant the adoption writes.
	accessAdoptionNote = "access adoption: kept the reach this person had before default-deny"
)

// registerAccessAdoption declares the tenant's marker: at most one row per tenant.
func registerAccessAdoption(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  accessAdoptionKind,
		Table: accessAdoptionTable,
		Fields: []model.FieldSpec{
			{Name: colAdoptionGrants, Kind: model.KindInt, Principal: model.None("how many folder grants the adoption wrote, reported only: access_adoption.go:248")},
			// When an administrator lifted the tenant's folder restriction below the edition
			// (LiftFolderAccess). Appended last and nullable, so the additive reconcile adds it to
			// an existing table; a row without it is a tenant adopted and in force.
			{Name: colAdoptionLiftedAt, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "governance_access_adoption_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	})
}

// AdoptsFolderAccess reports whether the running edition authors folder grants, the
// editions where a tenant's folder access is adopted. Once adopted, default-deny keeps
// holding in every license state (FolderGuarded).
func (m *Module) AdoptsFolderAccess() bool {
	return m.grantEdition != nil && license.EditionCovers(m.grantEdition(), license.EditionEngineer)
}

// FolderAccessSince is when default-deny began on this server: the first time an engine
// that carries it ran an edition that authors folder grants. It is written once, as the
// system tenant's row of the marker table, and read ever after. A folder registered since
// was never reached under the old rule, so an adoption keeps no reach of it.
func (m *Module) FolderAccessSince(ctx context.Context) (model.Timestamp, error) {
	if m.data == nil {
		return model.Timestamp{}, errors.New("governance: folder grants are unavailable")
	}
	ctx = api.DetachRequestContext(ctx)
	var since model.Timestamp
	found := false
	read := func(sc store.Scope) error {
		repo, err := sc.Ext(accessAdoptionKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Limit: 1})
		if err != nil || len(rows) == 0 {
			return err
		}
		found = true
		since, err = model.ParseTimestamp(rows[0].String(model.ColCreatedAt))
		return err
	}
	if err := m.data.View(ctx, model.SystemTenantID, read); err != nil || found {
		return since, err
	}
	err := m.data.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		if err := read(sc); err != nil || found {
			return err
		}
		repo, err := sc.Ext(accessAdoptionKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, model.Record{colAdoptionGrants: int64(0)})
		if err != nil {
			return err
		}
		if _, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem, Action: "governance.access.default_deny_began",
			TargetKind: accessAdoptionKind, TargetID: model.ID(rec.String(model.ColID)),
		}); err != nil {
			return err
		}
		since, err = model.ParseTimestamp(rec.String(model.ColCreatedAt))
		return err
	})
	return since, err
}

// accessAdopted reports whether the scope's tenant was adopted and its adoption is in
// force: a marker an administrator lifted (lifted_at) is not.
func accessAdopted(ctx context.Context, sc store.Scope) (bool, error) {
	row, found, err := accessMarker(ctx, sc)
	return found && row.String(colAdoptionLiftedAt) == "", err
}

// accessLifted reports whether an administrator lifted the scope's tenant's folder
// restriction and no edition adopted it again since.
func accessLifted(ctx context.Context, sc store.Scope) (bool, error) {
	row, found, err := accessMarker(ctx, sc)
	return found && row.String(colAdoptionLiftedAt) != "", err
}

// accessMarker reads the scope's tenant's marker row, if it has one.
func accessMarker(ctx context.Context, sc store.Scope) (model.Record, bool, error) {
	repo, err := sc.Ext(accessAdoptionKind)
	if err != nil {
		return nil, false, err
	}
	rows, _, err := repo.List(ctx, model.Query{Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	return rows[0], true, nil
}

// AdoptFolderAccess adopts tenant once, where the edition authors folder grants. reach is
// asked only then: for each folder (its Resource id), the built-in role (editor or
// viewer) of each person (their account id) who reaches it now. Each of them gets a grant
// of that role at that folder, unless a grant names the folder already. It returns how
// many grants it wrote and whether the tenant is adopted, now or before; an edition that
// authors no folder grant is (0, false, nil). A tenant whose grant-expiry rule requires an
// end date the adoption cannot choose is refused with the rule's error and stays as it
// was: its folders are reached as before, never closed without their grants.
func (m *Module) AdoptFolderAccess(ctx context.Context, tenant model.TenantID, reach func(context.Context) (map[model.ID]map[model.ID]string, error)) (int, bool, error) {
	if !m.AdoptsFolderAccess() {
		return 0, false, nil
	}
	if m.data == nil {
		return 0, false, errors.New("governance: folder grants are unavailable")
	}
	ctx = api.DetachRequestContext(ctx)
	var adopted bool
	if err := m.data.View(ctx, tenant, func(sc store.Scope) (err error) {
		adopted, err = accessAdopted(ctx, sc)
		return err
	}); err != nil || adopted {
		return 0, adopted, err
	}
	kept, err := reach(ctx)
	if err != nil {
		return 0, false, err
	}
	// Each grant names a person's account: the write is fenced, as a grant an administrator
	// makes is (scopedgrant_create.go): the accounts' standing is read first, through the
	// standing port the composition wires, and the transaction pins it with the epoch.
	if m.standing == nil {
		return 0, false, errors.New("governance: the folder access cannot be adopted: the standing port is not wired")
	}
	var people []model.ID
	for _, folder := range kept {
		for user := range folder {
			people = append(people, user)
		}
	}
	slices.Sort(people)
	refs, err := auth.FenceSubjects(ctx, m.standing, tenant, slices.Compact(people))
	if err != nil {
		return 0, false, err
	}
	written, reload := 0, false
	err = m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
		written, reload = 0, false
		if len(refs) > 0 {
			if _, err := auth.PinFence(ctx, sc, auth.FenceAuthorization, refs); err != nil {
				return err
			}
		}
		if err := lockOrCheckPolicyAuthorizationEpoch(ctx, sc, len(refs) > 0); err != nil {
			return err
		}
		if done, err := accessAdopted(ctx, sc); err != nil {
			return err
		} else if done {
			return errAlreadyAdopted
		}
		state, err := loadManagedProjectionState(ctx, sc)
		if err != nil {
			return err
		}
		expires, err := auth.ResolveGrantExpiryForTenant(ctx, sc, "", m.clock.Now().Time())
		if err != nil {
			return err
		}
		var add []scopedGrant
		for _, folder := range sortedIDs(kept) {
			if named, err := folderNamedByGrant(ctx, sc, folder); err != nil {
				return err
			} else if named {
				continue
			}
			for _, user := range sortedIDs(kept[folder]) {
				role := kept[folder][user]
				if role != auth.RoleEditor && role != auth.RoleViewer {
					continue
				}
				g := scopedGrant{
					SubjectKind: subjectUser, SubjectRef: user.String(), Role: role,
					Scope: scopeSpec{Tree: scopeFolder, Ref: folder.String()}, Note: accessAdoptionNote, ExpiresAt: expires,
				}
				if !slices.ContainsFunc(state.grants, func(held scopedGrant) bool { return sameScopedGrantIdentity(held, g) }) {
					add = append(add, g)
				}
			}
		}
		if err := refuseAdoptionThatWidens(ctx, sc, kept, add); err != nil {
			return err
		}
		if len(add) > 0 {
			prospective := state
			prospective.grants = append(append([]scopedGrant(nil), state.grants...), add...)
			plan, err := planManagedProjection(ctx, sc, prospective)
			if err != nil {
				return err
			}
			if plan.changed {
				if err := advancePolicyAuthorizationEpoch(ctx, sc); err != nil {
					return err
				}
			}
			repo, err := sc.Ext(scopedGrantKind)
			if err != nil {
				return err
			}
			for _, g := range add {
				if _, err := repo.Create(ctx, grantRecord(g, model.ActorSystem)); err != nil {
					return err
				}
			}
			if err := appendManagedProjection(ctx, sc, plan, model.ActorSystem); err != nil {
				return err
			}
			if err := persistManagedProjectionFreshness(ctx, sc, plan); err != nil {
				return err
			}
			written, reload = len(add), plan.changed
		}
		marker, err := sc.Ext(accessAdoptionKind)
		if err != nil {
			return err
		}
		// A tenant an administrator lifted below the edition is adopted again over its lifted
		// row: the marker stays one row per tenant.
		lifted, wasLifted, err := accessMarker(ctx, sc)
		if err != nil {
			return err
		}
		var rec model.Record
		if wasLifted {
			again := maps.Clone(lifted)
			again[colAdoptionLiftedAt] = nil
			again[colAdoptionGrants] = int64(written)
			rec, err = marker.Update(ctx, again)
		} else {
			rec, err = marker.Create(ctx, model.Record{colAdoptionGrants: int64(written)})
		}
		if err != nil {
			return err
		}
		meta := map[string]any{"grants": written, "folders": len(kept)}
		if wasLifted {
			meta["after_lift"] = true
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem, Action: "governance.access.adopted",
			TargetKind: accessAdoptionKind, TargetID: model.ID(rec.String(model.ColID)),
			Meta: meta,
		})
		return err
	})
	if errors.Is(err, errAlreadyAdopted) {
		return 0, true, nil
	}
	if err != nil {
		return 0, false, err
	}
	if reload {
		m.reloadTenantGrantsLogged(ctx, tenant, FreshnessRecord{})
	}
	return written, true, nil
}

// AdoptionWidensError refuses an adoption that would give a person a folder they do not reach
// now. A folder grant reaches its folder's whole subtree (cedarScopeWhen), so the grant the
// adoption writes for a person at a folder would also open every folder registered below it;
// where one of those is restricted now (a grant names it or a folder between, folderNamedByGrant)
// and the person does not reach it, they would gain what no one gave them. The tenant is then
// not adopted and stays as it was: every folder is reached as before, the restricted one by
// its grants only, and the adoption runs again at its next pass. An administrator resolves it
// by granting the parent folder to the person (an explicit grant, which the adoption leaves as
// it is) or by restricting it.
type AdoptionWidensError struct {
	Person, Folder, Restricted model.ID
}

func (e *AdoptionWidensError) Error() string {
	return fmt.Sprintf("governance: adopting the access of person %s to folder %s would also open folder %s below it, which a grant restricts and they do not reach now; grant folder %s to them or restrict it, and the adoption runs at its next pass",
		e.Person, e.Folder, e.Restricted, e.Folder)
}

// refuseAdoptionThatWidens answers AdoptionWidensError when one of the grants add would reach a
// restricted folder below its own that its person does not reach in kept, the reach measured
// before the adoption. Every folder of the tenant is looked at, also one registered after
// default-deny began and so never measured: no one is measured to reach it, so a restricted
// one refuses.
func refuseAdoptionThatWidens(ctx context.Context, sc store.Scope, kept map[model.ID]map[model.ID]string, add []scopedGrant) error {
	if len(add) == 0 {
		return nil
	}
	at := map[string][]scopedGrant{}
	for _, g := range add {
		at[g.Scope.Ref] = append(at[g.Scope.Ref], g)
	}
	q := model.Query{Filters: []model.Filter{eq("kind", "folder")}, Limit: 500}
	for {
		rows, page, err := sc.Resources().List(ctx, q)
		if err != nil {
			return err
		}
		for _, res := range rows {
			anc, found, err := store.Ancestors(ctx, sc, "resource", res.ID, store.AncestryOptions{})
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			var restricted *bool
			for _, above := range anc.Folders {
				for _, g := range at[above.String()] {
					if _, reaches := kept[res.ID][model.ID(g.SubjectRef)]; reaches {
						continue
					}
					if restricted == nil {
						named, err := folderNamedByGrant(ctx, sc, res.ID)
						if err != nil {
							return err
						}
						restricted = &named
					}
					if *restricted {
						return &AdoptionWidensError{Person: model.ID(g.SubjectRef), Folder: above, Restricted: res.ID}
					}
				}
			}
		}
		if !page.HasMore || page.Cursor == "" {
			return nil
		}
		q.Cursor = page.Cursor
	}
}

// errAlreadyAdopted ends the adoption's transaction when another writer adopted the tenant
// first; it is not an error of the call.
var errAlreadyAdopted = errors.New("governance: the tenant's access was adopted already")

// sortedIDs returns the keys of a map of ids in order, so one adoption writes its rows in
// the same order on every engine.
func sortedIDs[V any](in map[model.ID]V) []model.ID {
	out := make([]model.ID, 0, len(in))
	for id := range in {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}
