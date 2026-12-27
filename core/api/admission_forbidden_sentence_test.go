// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// forbidsAsRoleDeny is a scoped engine that forbids every request, as an authored forbid
// does, and reports whether that forbid is a role's deny.
type forbidsAsRoleDeny struct{ roleDeny bool }

func (forbidsAsRoleDeny) Scoped(context.Context, auth.Request) (auth.ScopedDecision, error) {
	return auth.ScopedDecision{Effect: auth.EffectForbid, Reason: "cedar: forbidden by policy", Class: auth.ClassPolicy}, nil
}

func (f forbidsAsRoleDeny) RoleDenies(context.Context, auth.Request) bool { return f.roleDeny }

// confines is a scoped engine whose forbid is the person's placement in a department.
type confines struct{ forbidsAsRoleDeny }

func (confines) ConfinementRefuses(context.Context, auth.Request) bool { return true }

// ruled is a scoped engine whose forbid is a rule an administrator named.
type ruled struct{ forbidsAsRoleDeny }

func (ruled) RefusingRule(context.Context, auth.Request) string { return "no-changes-on-fridays" }

// A refusal names what the route asks and what refused the caller, not only what the
// permission's lowest role holds. A route that asks a scoped grant refuses a holder of every
// built-in role but the owner, a route that raises the role floor refuses the roles below it,
// and a role's deny refuses its holder whatever role they have: the sentence said «built-in
// roles: editor and above» to an editor refused for want of a grant, and «viewer and above»
// to a viewer whose Helpdesk role denies the read or whom another rule refuses.
func TestAdmitRefusalNamesTheRouteRequirementAndTheDeny(t *testing.T) {
	tenant := model.NewTenantID()
	editor := auth.ScopedPrincipal(model.NewID(), "editor", tenant, auth.RoleEditor)
	viewer := auth.ScopedPrincipal(model.NewID(), "viewer", tenant, auth.RoleViewer)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	const content = auth.Permission("sessions:workspace-content:read")
	for _, c := range []struct {
		name     string
		az       *auth.Authorizer
		p        auth.Principal
		perm     auth.Permission
		meta     auth.RouteMetadata
		governed routeGovernance
		want     string
	}{
		{"a scoped grant", auth.NewAuthorizer(nil), editor, "agent:write",
			auth.RouteMetadata{RequireScopedGrant: true, RBACMinimumRole: auth.RoleEditor}, ungovernedRoute,
			`This needs the "agent:write" permission granted on this resource in this organization: no built-in role reaches it by itself.`},
		{"a raised role floor", auth.NewAuthorizer(nil), editor, "agent:write",
			auth.RouteMetadata{RBACMinimumRole: auth.RoleAdmin}, ungovernedRoute,
			`This needs the "agent:write" permission in this organization (built-in roles: admin and above).`},
		{"a role's deny", auth.NewAuthorizer(nil, auth.WithScopedGrants(forbidsAsRoleDeny{roleDeny: true})), viewer, content,
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "sessions:workspace-content:read" permission, which a role you hold in this organization denies you; an administrator of this organization can remove the deny or the grant that carries it.`},
		{"a role's deny on a route that also asks a grant", auth.NewAuthorizer(nil, auth.WithScopedGrants(forbidsAsRoleDeny{roleDeny: true})), viewer, content,
			auth.RouteMetadata{RequireScopedGrant: true}, ungovernedRoute,
			`This needs the "sessions:workspace-content:read" permission, which a role you hold in this organization denies you; an administrator of this organization can remove the deny or the grant that carries it.`},
		// An authored forbid that is not a role's deny refuses a caller whose role already
		// includes the permission: the sentence says so, and never sends them to ask for the
		// role they hold, nor claims a deny of a role it cannot name.
		{"another forbid", auth.NewAuthorizer(nil, auth.WithScopedGrants(forbidsAsRoleDeny{})), viewer, content,
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "sessions:workspace-content:read" permission in this organization. Your role (viewer) includes it, but a rule of this organization refuses it to you here; an administrator of this organization can say which rule and change it.`},
		{"another forbid of an editor", auth.NewAuthorizer(nil, auth.WithScopedGrants(forbidsAsRoleDeny{})), editor, "agent:write",
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "agent:write" permission in this organization. Your role (editor) includes it, but a rule of this organization refuses it to you here; an administrator of this organization can say which rule and change it.`},
		// A rule with a name is told by it, so an administrator finds the one to change.
		{"a named rule", auth.NewAuthorizer(nil, auth.WithScopedGrants(ruled{})), editor, "agent:write",
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "agent:write" permission in this organization. Your role (editor) includes it, but the rule "no-changes-on-fridays" of this organization refuses it to you here; an administrator of this organization can change that rule.`},
		{"a named rule and a role below the permission", auth.NewAuthorizer(nil, auth.WithScopedGrants(ruled{})), viewer, "agent:write",
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "agent:write" permission in this organization (built-in roles: editor and above).`},
		// The placement in a department is a rule the sentence can name, and only for a caller
		// whose role includes the permission; a role's deny still comes first.
		{"a placement in a department", auth.NewAuthorizer(nil, auth.WithScopedGrants(confines{})), editor, "agent:write",
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "agent:write" permission in this organization. Your role (editor) includes it, but you are placed in a department, and a person placed in a department changes only what belongs to that department. An administrator of this organization can do it for you or change your placement.`},
		{"a placement in a department that refuses a read", auth.NewAuthorizer(nil, auth.WithScopedGrants(confines{})), viewer, content,
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "sessions:workspace-content:read" permission in this organization. Your role (viewer) includes it, but you are placed in a department, and this reads the whole organization. An administrator of this organization can do it for you or change your placement.`},
		{"a placement in a department of a role below the permission", auth.NewAuthorizer(nil, auth.WithScopedGrants(confines{})), viewer, "agent:write",
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "agent:write" permission in this organization (built-in roles: editor and above).`},
		{"a role's deny of a person placed in a department", auth.NewAuthorizer(nil, auth.WithScopedGrants(confines{forbidsAsRoleDeny{roleDeny: true}})), viewer, content,
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "sessions:workspace-content:read" permission, which a role you hold in this organization denies you; an administrator of this organization can remove the deny or the grant that carries it.`},
		// A caller whose role does not include it is still told the lowest role that does.
		{"a role below the permission", auth.NewAuthorizer(nil), viewer, "agent:write",
			auth.RouteMetadata{}, ungovernedRoute,
			`This needs the "agent:write" permission in this organization (built-in roles: editor and above).`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &Server{authz: c.az, log: log}
			_, err := s.admit(t.Context(), auth.Request{
				Principal: c.p, Permission: c.perm, Tenant: tenant,
				Resource: auth.ResourceFor(c.perm), Route: c.meta,
			}, errForbidden, c.governed)
			if err == nil || err.Error() != c.want {
				t.Fatalf("admit answered %v, want %q", err, c.want)
			}
			if status, code := statusFor(err); !errors.Is(err, errForbidden) || status != http.StatusForbidden || code != "forbidden" {
				t.Fatalf("the refusal maps to %d %q, want 403 forbidden", status, code)
			}
		})
	}

	// A concealing route keeps its 404 exactly: naming the deny there would confirm the row.
	t.Run("a concealing route", func(t *testing.T) {
		s := &Server{authz: auth.NewAuthorizer(nil, auth.WithScopedGrants(forbidsAsRoleDeny{roleDeny: true})), log: log}
		_, err := s.admit(t.Context(), auth.Request{
			Principal: viewer, Permission: content, Tenant: tenant, Resource: auth.ResourceFor(content),
		}, store.ErrNotFound, ungovernedRoute)
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("admit answered %v, want the route's store.ErrNotFound", err)
		}
		if status, code := statusFor(err); status != http.StatusNotFound || code != "not_found" {
			t.Fatalf("the concealed refusal maps to %d %q, want 404 not_found", status, code)
		}
	})

	// Admits discards the refusal, so it never asks for its sentence.
	t.Run("Admits", func(t *testing.T) {
		s := &Server{authz: auth.NewAuthorizer(nil, auth.WithScopedGrants(forbidsAsRoleDeny{roleDeny: true})), log: log}
		if s.Admits(t.Context(), auth.Request{Principal: viewer, Permission: content, Tenant: tenant, Resource: auth.ResourceFor(content)}) {
			t.Fatal("Admits admitted a request a forbid refuses")
		}
	})
}
