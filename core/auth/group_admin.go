// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Local groups: the groups an operator manages from the console (origin
// GroupProvisionerOperator), for people no directory provisions. They are the
// mechanism behind api.GroupAdministrator; an edition's department service
// decides whether a server offers it. A group a directory or another
// provisioner owns is that writer's to change: every write here refuses it with
// ErrGroupOriginReadOnly. A workspace-confined actor is refused, as for any
// tenant-wide authority change, and every write is audited.

// CreateLocalGroup creates an empty operator group named displayName, trimmed, in
// tenant; an empty name is ErrLocalGroupNameEmpty (the handler refuses it first). It needs admin authority: a group
// is a tenant-wide directory fact. A group of the tenant already named so,
// whatever its origin, is store.ErrConflict; the directory writer is held first,
// so two concurrent creates of one name cannot both pass the check.
func (a *Authenticator) CreateLocalGroup(ctx context.Context, actor Principal, tenant model.TenantID, displayName string) (model.UserGroup, error) {
	if err := localGroupAdmin(actor, tenant); err != nil {
		return model.UserGroup{}, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return model.UserGroup{}, ErrLocalGroupNameEmpty
	}
	var out model.UserGroup
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := prepareUserAuthorityWrite(ctx, as); err != nil {
			return err
		}
		taken, _, err := as.Groups().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
			{Column: "display_name", Op: model.OpEq, Value: displayName},
		}, Limit: 1})
		if err != nil {
			return err
		}
		if len(taken) > 0 {
			return store.ErrConflict
		}
		g, err := as.Groups().Create(ctx, model.UserGroup{
			TargetTenantID: tenant, DisplayName: displayName, ProvisionedBy: GroupProvisionerOperator,
		})
		if err != nil {
			return err
		}
		out = g
		return auditAct(ctx, as, actor, "group.create", "core.user_group", g.ID)
	})
	if err != nil {
		return model.UserGroup{}, err
	}
	return out, nil
}

// ErrLocalGroupNameEmpty refuses a local group whose name is empty once trimmed.
var ErrLocalGroupNameEmpty = errors.New("auth: a group needs a name")

// ErrGroupHasNestedGroups refuses removing a group other groups are nested
// under: their parent edge would dangle, so a forbid on the group would stop
// reaching their members and those members' principal evidence would fail.
var ErrGroupHasNestedGroups = errors.New("auth: other groups are nested under this group; move or remove them first")

// DeleteLocalGroup removes a group of tenant and its roster: an operator group
// or, by an administrator only, as only one makes it (ErrRoleCeiling
// otherwise), a group made for the sign-in (GroupProvisionerSignIn). SCIM
// cannot take such a group over, so removing it is how an organization that
// turns SCIM on later hands the provider's group to SCIM. The members keep
// their accounts and memberships and lose at once only what the group gave
// them; when that is a role above the actor's, it is not the actor's to take
// (checkGroupCeiling). A group another group is nested under is refused
// (ErrGroupHasNestedGroups).
func (a *Authenticator) DeleteLocalGroup(ctx context.Context, actor Principal, tenant model.TenantID, id model.ID) error {
	if err := localGroupAdmin(actor, tenant); err != nil {
		return err
	}
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		g, err := localGroupInTenant(ctx, as, tenant, id, true)
		if err != nil {
			return err
		}
		if g.ProvisionedBy == GroupProvisionerSignIn {
			if err := checkRoleCeiling(actor, tenant, RoleAdmin); err != nil {
				return err
			}
		}
		if err := checkGroupCeiling(actor, g, actRemove); err != nil {
			return err
		}
		rows, err := groupMemberRows(ctx, as, g.ID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if err := as.GroupMembers().Delete(ctx, r.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		if err := as.Groups().Delete(ctx, g.ID); err != nil {
			return err
		}
		// The nested-group check runs after the first protected write above has
		// reserved the directory writer, so a nesting another operator commits
		// meanwhile is seen here; returning the error rolls the removal back.
		nested, _, err := as.Groups().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "parent_group_id", Op: model.OpEq, Value: g.ID.String()},
		}, Limit: 1})
		if err != nil {
			return err
		}
		if len(nested) > 0 {
			return ErrGroupHasNestedGroups
		}
		return metaAudit(ctx, as, actor, "group.delete", "core.user_group", g.ID,
			map[string]any{"members": len(rows)})
	})
}

// SetLocalGroupMember adds (member true) or takes out (false) user in an
// operator group of tenant. Both are idempotent. Only a member of the tenant
// with no unlifted offboard joins; anyone else is store.ErrNotFound, the answer
// a missing account gets, so the route probes no foreign ids. Joining a group
// that maps a role confers that role, and leaving it takes the role away, so
// the actor must hold one as high for either (checkGroupCeiling).
// Every write needs admin authority. Joining also makes the person a subject of
// the group and of every group it is nested under, and so a holder of every
// scoped grant whose subject is one of them, delegation included: adminGrant
// reports whether one of those groups is the subject of an admin-capable scoped
// grant (the governance module answers it; core/auth cannot read those grants).
// When it says yes, or is nil, the join needs owner authority (ErrRoleCeiling).
func (a *Authenticator) SetLocalGroupMember(ctx context.Context, actor Principal, tenant model.TenantID, group, user model.ID, member bool, adminGrant func(context.Context, model.TenantID, []string) (bool, error)) error {
	if err := localGroupAdmin(actor, tenant); err != nil {
		return err
	}
	if member {
		if err := a.localGroupJoinAuthority(ctx, actor, tenant, group, adminGrant); err != nil {
			return err
		}
		defer a.forgetPasskeys(user)
	}
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if member {
			// The directory writer is reserved before any tenant fact is read.
			if err := prepareUserAuthorityWrite(ctx, as); err != nil {
				return err
			}
		}
		g, err := localGroupInTenant(ctx, as, tenant, group, false)
		if err != nil {
			return err
		}
		rows, _, err := as.GroupMembers().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "group_id", Op: model.OpEq, Value: g.ID.String()},
			{Column: "user_id", Op: model.OpEq, Value: user.String()},
		}, Limit: 1})
		if err != nil {
			return err
		}
		if !member {
			if len(rows) == 0 {
				return nil
			}
			if err := checkGroupCeiling(actor, g, actTakeOut); err != nil {
				return err
			}
			if err := as.GroupMembers().Delete(ctx, rows[0].ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			return metaAudit(ctx, as, actor, "group.member.remove", "core.user_group", g.ID,
				map[string]any{"user_id": user.String()})
		}
		if _, ok, err := membershipOf(ctx, as, user, tenant); err != nil {
			return err
		} else if !ok {
			return store.ErrNotFound
		}
		if err := prepareUserAuthorityWrite(ctx, as, user); err != nil {
			return err
		}
		if excluded, err := subjectExcluded(ctx, as, tenant, user); err != nil {
			return err
		} else if excluded {
			return store.ErrNotFound
		}
		if len(rows) > 0 {
			return nil
		}
		if g.MappedRole != "" {
			if err := checkRoleCeiling(actor, g.TargetTenantID, g.MappedRole); err != nil {
				return err
			}
			// A new owner keeps nothing they were given to sign in with and have not made their own.
			if err := endGivenWaysIn(ctx, as, actor, user, g.TargetTenantID, g.MappedRole); err != nil {
				return err
			}
		}
		if _, err := as.GroupMembers().Create(ctx, model.UserGroupMember{GroupID: g.ID, UserID: user}); err != nil {
			return err
		}
		return metaAudit(ctx, as, actor, "group.member.add", "core.user_group", g.ID,
			map[string]any{"user_id": user.String()})
	})
}

// maxGroupExternalIDLen bounds the provider's group id a group is matched by.
const maxGroupExternalIDLen = 256

// ErrBadGroupExternalID refuses an identity provider group's external id longer than
// maxGroupExternalIDLen.
var ErrBadGroupExternalID = errors.New("auth: a group's external id is at most 256 characters")

// CreateIdentityProviderGroup creates a group the organization's identity provider fills,
// for a Business administrator: origin GroupProvisionerSignIn, named as the provider names
// it and, with externalID, matched to the provider's group by that key only
// (GroupMapper.MapAssertedGroups). A sign-in through the tenant's provider then places the
// people it asserts in it and takes out those it no longer asserts (reconcileAssertedGroups),
// and the role mapped on it (ConfigureGroupRole) is theirs while they are in it. The console
// sets none of its members: the provider owns the roster. SCIM, which writes the provider's
// groups (NULL origin), meets it as a group of that external id or name and is refused a
// second one (its own dedupe); it does not take it over, and an administrator removes the
// group (DeleteLocalGroup) to hand it to SCIM. Only an administrator of the tenant makes one (ErrRoleCeiling otherwise). A group of
// the tenant with that name, or with that external id, is store.ErrConflict.
func (a *Authenticator) CreateIdentityProviderGroup(ctx context.Context, actor Principal, tenant model.TenantID, displayName, externalID string) (model.UserGroup, error) {
	if err := localGroupWriteAllowed(actor, tenant); err != nil {
		return model.UserGroup{}, err
	}
	// A group whose role the provider's assertions will confer is the administrators' to
	// make, as an operator group is on the Business build (checkGroupAdmin).
	if err := checkRoleCeiling(actor, tenant, RoleAdmin); err != nil {
		return model.UserGroup{}, err
	}
	if len(externalID) > maxGroupExternalIDLen {
		return model.UserGroup{}, ErrBadGroupExternalID
	}
	var out model.UserGroup
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := prepareUserAuthorityWrite(ctx, as); err != nil {
			return err
		}
		// One provider group is one group: its external id, or its name in any case (the
		// group mapper matches names without case), names no other group of the tenant.
		groups, err := drainList(ctx, as.Groups().List, byEq("target_tenant_id", tenant.String(), 0))
		if err != nil {
			return err
		}
		for _, g := range groups {
			if strings.EqualFold(g.DisplayName, displayName) || externalID != "" && g.ExternalID == externalID {
				return store.ErrConflict
			}
		}
		g, err := as.Groups().Create(ctx, model.UserGroup{
			TargetTenantID: tenant, DisplayName: displayName, ExternalID: externalID, ProvisionedBy: GroupProvisionerSignIn,
		})
		if err != nil {
			return err
		}
		out = g
		return auditAct(ctx, as, actor, "group.create", "core.user_group", g.ID)
	})
	if err != nil {
		return model.UserGroup{}, err
	}
	return out, nil
}

// localGroupWriteAllowed refuses a write no local group may take: an invalid
// tenant, or an actor confined to one workspace (a group is tenant-wide).
func localGroupWriteAllowed(actor Principal, tenant model.TenantID) error {
	if tenant.IsZero() || tenant.IsSystem() {
		return ErrInvalidToken
	}
	if _, confined := actor.ConfinedWorkspaceIn(tenant); confined {
		return ErrWorkspaceConfined
	}
	return nil
}

// localGroupAdmin is the authority every local-group write needs: an unconfined
// admin of a valid tenant.
func localGroupAdmin(actor Principal, tenant model.TenantID) error {
	if err := localGroupWriteAllowed(actor, tenant); err != nil {
		return err
	}
	return checkRoleCeiling(actor, tenant, RoleAdmin)
}

// localGroupJoinAuthority refuses a join to group by a caller below owner when the
// group, or a group it is nested under, is the subject of an admin-capable scoped
// grant, or when adminGrant cannot say (nil).
//
// The chain and the grants are read before the roster is written, not in one
// transaction (the grants live in the tenant's partition). What could change in
// between is owner-only (nesting) or the grantor's own act (a new grant).
func (a *Authenticator) localGroupJoinAuthority(ctx context.Context, actor Principal, tenant model.TenantID, group model.ID, adminGrant func(context.Context, model.TenantID, []string) (bool, error)) error {
	var chain map[model.TenantID][]string
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		g, err := localGroupInTenant(ctx, as, tenant, group, false)
		if err != nil {
			return err
		}
		_, err = loadGroupClosure(ctx, as, map[model.ID]*model.UserGroup{}, &g, map[model.ID]bool{}, &chain)
		return err
	}); err != nil {
		return err
	}
	held := true
	if adminGrant != nil {
		var err error
		if held, err = adminGrant(ctx, tenant, chain[tenant]); err != nil {
			return err
		}
	}
	if held {
		return checkRoleCeiling(actor, tenant, RoleOwner)
	}
	return nil
}

// localGroupInTenant loads a group of tenant the operator may change: one of
// its own or, with signIn (removal only), one made for the sign-in, under no
// ancestor another provisioner owns (changing its roster or removing it would
// change membership inherited into that ancestor).
func localGroupInTenant(ctx context.Context, as store.AuthScope, tenant model.TenantID, id model.ID, signIn bool) (model.UserGroup, error) {
	g, err := groupInTenant(ctx, as, tenant, id)
	if err != nil {
		return model.UserGroup{}, err
	}
	if g.ProvisionedBy != GroupProvisionerOperator && (!signIn || g.ProvisionedBy != GroupProvisionerSignIn) {
		return model.UserGroup{}, ErrGroupOriginReadOnly
	}
	claims, err := readOnlyGroupAncestors(ctx, as, tenant, g.ParentGroupID, GroupProvisionerOperator)
	if err != nil {
		return model.UserGroup{}, err
	}
	if len(claims) > 0 {
		return model.UserGroup{}, ErrGroupOriginReadOnly
	}
	return g, nil
}
