// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// OrgSettingDefaultRole is the organization setting that names the role a new person
// receives when the path that creates them names none: a first sign-in through the
// organization's identity provider or directory, an account its SCIM client
// provisions, a person its directory admits again. An explicit role (an invitation, a
// person an administrator adds) is never replaced by it, and a role mapped to one of
// the person's groups still raises them, as it does over any membership.
const OrgSettingDefaultRole = "default_role"

// DefaultRoleChoices are the roles an organization may make its default, least first:
// the existing roles up to admin. Owner is never a default.
var DefaultRoleChoices = []string{RoleViewer, RoleMember, RoleEditor, RoleAdmin}

// DefaultRoleFrom reads the default role an administrator chose in an organization's
// settings: viewer when the setting names no role that may be a default, and viewer
// when it is unset (where the server gives the member role the unset default is member:
// Authenticator.DefaultRole).
func DefaultRoleFrom(settings map[string]any) string {
	if r, ok := settings[OrgSettingDefaultRole].(string); ok && slices.Contains(DefaultRoleChoices, r) {
		return r
	}
	return RoleViewer
}

// joinRole is the role a person created without an explicit one receives in org: the
// organization's default role while this server can assign it, viewer otherwise (the
// member role where the build does not offer it). Where no administrator chose one the
// default is unsetDefaultRole.
func (a *Authenticator) joinRole(org model.Org) string {
	if _, chosen := org.Settings[OrgSettingDefaultRole]; !chosen {
		return a.unsetDefaultRole()
	}
	r := DefaultRoleFrom(org.Settings)
	if a.assignableRole(r) != nil {
		return RoleViewer
	}
	return r
}

// unsetDefaultRole is the role a new person receives where no administrator chose a
// default: member where this server gives the member role (a Business license), viewer
// where it does not (Community, Engineer). An administrator's choice, viewer included,
// always wins over it.
func (a *Authenticator) unsetDefaultRole() string {
	if a.assignableRole(RoleMember) == nil {
		return RoleMember
	}
	return RoleViewer
}

// tenantJoinRole reads tenant's organization in its own transaction and returns its
// join role. It runs before a sign-in's auth transaction, never inside it. A tenant
// with no organization row has no setting to read: its default is the unset one,
// rather than a refusal of a path that worked without the setting.
func (a *Authenticator) tenantJoinRole(ctx context.Context, tenant model.TenantID) (string, error) {
	var org model.Org
	err := a.st.System(ctx, func(sys store.SystemScope) error {
		var e error
		org, e = sys.GetOrg(ctx, tenant)
		return e
	})
	if errors.Is(err, store.ErrNotFound) {
		return a.unsetDefaultRole(), nil
	}
	if err != nil {
		return "", err
	}
	return a.joinRole(org), nil
}

// DefaultRole returns the role a new person from the organization's identity receives
// in tenant. The caller has authorized a read of the tenant's memberships.
func (a *Authenticator) DefaultRole(ctx context.Context, tenant model.TenantID) (string, error) {
	return a.tenantJoinRole(ctx, tenant)
}

// AssignableDefaultRoles are the choices this server can assign: DefaultRoleChoices
// without the member role where the build does not offer it.
func (a *Authenticator) AssignableDefaultRoles() []string {
	out := make([]string, 0, len(DefaultRoleChoices))
	for _, r := range DefaultRoleChoices {
		if a.assignableRole(r) == nil {
			out = append(out, r)
		}
	}
	return out
}

// SetDefaultRole makes role tenant's default role. It refuses a role that may not be a
// default (ErrInvalidRole), one the server cannot assign (ErrRoleUnavailable) and one
// above the actor's own role in the tenant, and records the change, with the role it
// replaces, on the tenant's ledger in the same transaction. The choice is stored even
// when it is viewer, so it stays the administrator's where the unset default is member.
func (a *Authenticator) SetDefaultRole(ctx context.Context, actor Principal, tenant model.TenantID, role string) error {
	if !slices.Contains(DefaultRoleChoices, role) {
		return ErrInvalidRole
	}
	if err := a.assignableRole(role); err != nil {
		return err
	}
	if err := checkRoleCeiling(actor, tenant, role); err != nil {
		return err
	}
	return a.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		org, err := sc.Org(ctx)
		if err != nil {
			return err
		}
		previous := DefaultRoleFrom(org.Settings)
		if _, chosen := org.Settings[OrgSettingDefaultRole]; !chosen {
			previous = a.unsetDefaultRole()
		}
		settings := maps.Clone(org.Settings)
		if settings == nil {
			settings = map[string]any{}
		}
		settings[OrgSettingDefaultRole] = role
		if _, err := sc.SetOrgSettings(ctx, settings, org.Version); err != nil {
			return err
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: actor.Actor(), ActorKind: actor.ActorKind(),
			Action: "membership.default_role.set", TargetKind: "core.org",
			Meta: map[string]any{"role": role, "previous": previous},
		})
		return err
	})
}
