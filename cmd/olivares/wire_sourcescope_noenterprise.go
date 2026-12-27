// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	schemasourcescope "github.com/olivaresai/olivares/modules/schema/sourcescope"
	"github.com/olivaresai/olivares/modules/sessions"
)

// Stand-in type aliases for the Community build, which withholds modules/sourcescope.
type (
	sourcescopeResolverPort = any
	sourcescopeModulePort   = any
)

// sourcescopeWiring is empty in Community: the registry placeholder serves the
// sourcescope namespace (403 edition_required) and registers its schema and retirement.
type sourcescopeWiring struct{}

func newSourcescopeWiring(*governance.Module) (sourcescopeWiring, store.PolicyResolver, []api.Module) {
	return sourcescopeWiring{}, nil, nil
}

func (sourcescopeWiring) module() sourcescopeModulePort { return nil }

func (sourcescopeWiring) resolver() sourcescopeResolverPort { return nil }

func (sourcescopeWiring) bindAuthenticator(*auth.Authenticator) {}

func (sourcescopeWiring) bindApprovers(auth.Approvers, *governance.Module) {}

func (sourcescopeWiring) bindSecrets(*bootState) {}

func (sourcescopeWiring) bindAccessExpiryPump(b *bootState) *accessPump {
	return newAccessPump(b.st, b.set.gov, nil, b.log)
}

func (sourcescopeWiring) bindDepartmentStandards(*bootState) {}

func (sourcescopeWiring) bindProfilePreparation(*bootState) {}

// bindSourceUse has nothing to bind in Community: no source bindings are written or decided.
func (sourcescopeWiring) bindSourceUse(*bootState) {}

func (sourcescopeWiring) assignedProviderRecords(data api.ModuleData) func(context.Context, model.TenantID) ([]string, error) {
	return func(ctx context.Context, tenant model.TenantID) ([]string, error) {
		return listAssignedProviderRecordRefs(ctx, data, tenant)
	}
}

func (sourcescopeWiring) snapshotScope() workspaceSnapshotScope {
	return inertWorkspaceSnapshotScope{}
}

func (sourcescopeWiring) reachScope(data api.ModuleData) providerReachResolver {
	return storedProfileAccess{data: data}
}

func (sourcescopeWiring) profileAccess(data api.ModuleData) sessions.ProfileAccess {
	return storedProfileAccess{data: data}
}

func newTestWorkspaceSnapshotScope(store.Store) workspaceSnapshotScope {
	return inertWorkspaceSnapshotScope{}
}

type inertWorkspaceSnapshotScope struct{}

func (inertWorkspaceSnapshotScope) readVersion(context.Context, model.TenantID, auth.Principal, string) (string, error) {
	return "", nil
}

func (inertWorkspaceSnapshotScope) allowed(context.Context, model.TenantID, auth.Principal, string) (bool, error) {
	return true, nil
}

func (inertWorkspaceSnapshotScope) txVersion(context.Context, store.Scope, auth.Principal, string) (string, error) {
	return "", nil
}

// storedProfileAccess reads already-stored sourcescope.binding rows for provider profiles,
// AI tools and subscription seats without carrying source-binding authoring. A Community
// server running on an upgraded or downgraded database therefore keeps enforcing stored
// seat restrictions and assignments while refusing new writes with 403 edition_required.
type storedProfileAccess struct{ data api.ModuleData }

type storedBindingDecision struct {
	allowed   bool
	forbidden bool
	bound     bool
	assigned  bool
	byRole    bool
	via       *providerReachVia
}

func (a storedProfileAccess) resolve(ctx context.Context, tenant model.TenantID, principal auth.Principal, sourceType, sourceRef string) (storedBindingDecision, error) {
	if a.data == nil || sourceRef == "" {
		return storedBindingDecision{allowed: true}, nil
	}
	ctx = api.EngineAuthority(ctx)
	var (
		rows           []model.Record
		workspaceSlug  string
		workspaceAbove []string
	)
	err := a.data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(schemasourcescope.BindingKind)
		if errors.Is(err, store.ErrUnknownEntity) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := store.WalkPages(ctx, repo.List, model.Query{
			Filters: []model.Filter{
				{Column: schemasourcescope.ColSourceType, Op: model.OpEq, Value: sourceType},
				{Column: schemasourcescope.ColSourceRef, Op: model.OpEq, Value: sourceRef},
			},
			Limit: 200,
		}, store.UnboundedRows, func(page []model.Record) error {
			for _, rec := range page {
				if rec.Bool(schemasourcescope.ColEnabled) {
					rows = append(rows, rec)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if ws, confined := principal.ConfinedWorkspaceIn(tenant); confined {
			workspaceSlug, workspaceAbove, err = store.WorkspaceLineage(ctx, sc, ws)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return storedBindingDecision{}, err
	}
	if len(rows) == 0 {
		return storedBindingDecision{allowed: true}, nil
	}
	role, _ := principal.RoleIn(tenant)
	userID := principal.UserID.String()
	// The person's directory groups and the ids of the departments they are in, by their
	// membership or by a group filed in one (core/auth). A forbid also asks the ones that only
	// bind the person's API token, which is in no group.
	userGroups, allUserGroups := principal.GroupsIn(tenant), principal.RestrictingGroupsIn(tenant)
	now := time.Now().UTC()

	active := func(rec model.Record, isForbid bool) bool {
		exp := rec.String(schemasourcescope.ColExpiresAt)
		if exp == "" {
			return true
		}
		t, err := time.Parse(time.RFC3339Nano, exp)
		if err != nil {
			return isForbid
		}
		return now.Before(t)
	}
	workspaceDepth := func(ref string) int {
		if workspaceSlug == "" {
			return -1
		}
		if ref == "" {
			ref = model.DefaultWorkspaceSlug
		}
		if ref == workspaceSlug {
			return len(workspaceAbove)
		}
		return slices.Index(workspaceAbove, ref)
	}
	matches := func(tree, ref, workspaceID string, isForbid bool) bool {
		groups := userGroups
		if isForbid {
			groups = allUserGroups
		}
		switch tree {
		case schemasourcescope.ScopeUser:
			return userID != "" && ref == userID
		case schemasourcescope.ScopeUserGroup:
			return slices.Contains(groups, ref)
		case schemasourcescope.ScopeRole:
			return role != "" && ref == role
		case schemasourcescope.ScopeWorkspace:
			return workspaceDepth(ref) >= 0 || slices.Contains(groups, workspaceID)
		default:
			return false
		}
	}
	treeRank := func(tree string) int {
		switch tree {
		case schemasourcescope.ScopeUser:
			return 0
		case schemasourcescope.ScopeUserGroup:
			return 1
		case schemasourcescope.ScopeRole:
			return 2
		case schemasourcescope.ScopeWorkspace:
			return 3
		default:
			return 4
		}
	}

	var (
		forbidHit bool
		confined  bool
		assigned  bool
		winner    *providerReachVia
		winRank   = 99
		winDepth  = -1
	)
	for _, rec := range rows {
		effect := rec.String(schemasourcescope.ColEffect)
		isForbid := effect == schemasourcescope.EffectForbid
		isActive := active(rec, isForbid)
		if !isForbid {
			confined = true
			if isActive {
				assigned = true
			}
		}
		if !isActive {
			continue
		}
		tree := rec.String(schemasourcescope.ColScopeTree)
		ref := rec.String(schemasourcescope.ColScopeRef)
		if !matches(tree, ref, rec.String(schemasourcescope.ColWorkspaceID), isForbid) {
			continue
		}
		if isForbid {
			forbidHit = true
			continue
		}
		rank := treeRank(tree)
		depth := workspaceDepth(ref)
		if winner == nil || rank < winRank || (rank == winRank && tree == schemasourcescope.ScopeWorkspace && depth > winDepth) {
			winner = &providerReachVia{ID: rec.String(model.ColID), ScopeTree: tree, ScopeRef: ref}
			winRank, winDepth = rank, depth
		}
	}
	if forbidHit {
		return storedBindingDecision{forbidden: true, bound: true, assigned: assigned}, nil
	}
	if !confined {
		return storedBindingDecision{allowed: true, bound: true, assigned: assigned}, nil
	}
	if winner != nil {
		return storedBindingDecision{allowed: true, bound: true, assigned: assigned, via: winner}, nil
	}
	_, isConfined := principal.ConfinedWorkspaceIn(tenant)
	rbac := !isConfined && (principal.Superadmin || (role != "" && auth.RoleGrants(role, "sessions:profile:admin")))
	if rbac && assigned {
		return storedBindingDecision{allowed: true, bound: true, assigned: assigned, byRole: true}, nil
	}
	return storedBindingDecision{allowed: false, bound: true, assigned: assigned}, nil
}

func (a storedProfileAccess) MayUse(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef, driver string) (bool, error) {
	for _, source := range []struct{ kind, ref string }{{schemasourcescope.SourceTool, driver}, {schemasourcescope.SourceProfile, profileRef}} {
		if source.ref == "" {
			continue
		}
		d, err := a.resolve(ctx, tenant, principal, source.kind, source.ref)
		if err != nil || !d.allowed {
			return false, err
		}
	}
	return true, nil
}

func (a storedProfileAccess) Limited(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef, driver string) (bool, error) {
	for _, source := range []struct{ kind, ref string }{{schemasourcescope.SourceTool, driver}, {schemasourcescope.SourceProfile, profileRef}} {
		if source.ref == "" {
			continue
		}
		d, err := a.resolve(ctx, tenant, principal, source.kind, source.ref)
		if err != nil || d.bound {
			return d.bound && err == nil, err
		}
	}
	return false, nil
}

func (a storedProfileAccess) Assigned(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef string) (bool, error) {
	d, err := a.resolve(ctx, tenant, principal, schemasourcescope.SourceProfile, profileRef)
	if err != nil {
		return false, err
	}
	return d.allowed && d.via != nil, nil
}

func (a storedProfileAccess) Forbidden(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef string) (bool, error) {
	d, err := a.resolve(ctx, tenant, principal, schemasourcescope.SourceProfile, profileRef)
	return d.forbidden && err == nil, err
}

func (a storedProfileAccess) AssignedSeat(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef string) (bool, error) {
	d, err := a.resolve(ctx, tenant, principal, schemasourcescope.SourceProfile, profileRef)
	if err != nil || principal.UserID.IsZero() {
		return false, err
	}
	return d.allowed && d.via != nil && d.via.ScopeTree == schemasourcescope.ScopeUser && d.via.ScopeRef == principal.UserID.String(), nil
}

func (a storedProfileAccess) AssignedTool(ctx context.Context, tenant model.TenantID, principal auth.Principal, driver string) (bool, error) {
	d, err := a.resolve(ctx, tenant, principal, schemasourcescope.SourceTool, driver)
	return d.assigned && err == nil, err
}

func (a storedProfileAccess) resolveProviderReach(ctx context.Context, tenant model.TenantID, person auth.Principal, profileRef, recordRef, driver string) ([]providerReachVia, bool, error) {
	var vias []providerReachVia
	byRole := false
	for _, source := range []struct{ kind, ref string }{
		{schemasourcescope.SourceProfile, profileRef},
		{schemasourcescope.SourceProfile, recordRef},
		{schemasourcescope.SourceTool, driver},
	} {
		if source.ref == "" {
			continue
		}
		d, err := a.resolve(ctx, tenant, person, source.kind, source.ref)
		if err != nil {
			return nil, false, err
		}
		if d.via != nil {
			vias = append(vias, *d.via)
		}
		byRole = byRole || d.byRole
	}
	return vias, byRole, nil
}
