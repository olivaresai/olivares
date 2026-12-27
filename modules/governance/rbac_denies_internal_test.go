// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A custom role's denies take a read away from whoever holds the role, at the grant's
// scope, whatever else that person holds: a membership's read tier, another grant.
// They are an opt-in list of their own (the Business distribution): a role's excludes
// keep subtracting from that role's own grant only, so no stored role changes meaning.

const deniesTenant = model.TenantID("denies-tenant")

func deniesRoles() map[string]customRole {
	return map[string]customRole{
		"helpdesk": {Name: "helpdesk", Base: auth.RoleViewer, Perms: []string{"authenticator:write"}, Denies: []string{"agent:read"}},
		"plain":    {Name: "plain", Base: auth.RoleViewer, Excludes: []string{"agent:read"}},
	}
}

// The projection emits one forbid per grant whose role denies something, for that
// grant's subject at that grant's scope, and nothing for a role without denies.
func TestADenyingRoleProjectsAForbidForItsSubjectAtItsScope(t *testing.T) {
	auth.ResetModuleCatalog()
	t.Cleanup(auth.ResetModuleCatalog)
	user := model.NewID().String()
	grant := scopedGrant{ID: model.NewID(), SubjectKind: subjectUser, SubjectRef: user, Role: "helpdesk", RoleCustom: true, Scope: scopeSpec{Tree: scopeWorkspace, Ref: "support"}}
	got := projectManagedCedar([]scopedGrant{grant}, deniesRoles(), nil)
	want := `forbid(principal in User::"` + user + `", action in [Action::"agent:read"], resource) when { resource in Workspace::"support" } unless { principal has organization_owner && principal.organization_owner };`
	if !strings.Contains(got, want) {
		t.Fatalf("projection lacks the grant's forbid %s:\n%s", want, got)
	}
	if strings.Count(got, "forbid(") != 1 {
		t.Fatalf("projection carries %d forbids, want 1:\n%s", strings.Count(got, "forbid("), got)
	}
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "permit(") && strings.Contains(line, `Action::"agent:read"`) {
			t.Fatalf("the denying role still permits what it denies: %s", line)
		}
	}

	// A role with excludes and no denies projects exactly as before: no forbid.
	plain := scopedGrant{ID: model.NewID(), SubjectKind: subjectUser, SubjectRef: user, Role: "plain", RoleCustom: true, Scope: scopeSpec{Tree: scopeTenant}}
	if got := projectManagedCedar([]scopedGrant{plain}, deniesRoles(), nil); strings.Contains(got, "forbid(") {
		t.Fatalf("a role without denies projected a forbid:\n%s", got)
	}
}

// What a role denies it never grants itself, whatever its base or groups hold.
func TestADenyingRoleDoesNotGrantWhatItDenies(t *testing.T) {
	auth.ResetModuleCatalog()
	t.Cleanup(auth.ResetModuleCatalog)
	eff := effectivePermsOf("helpdesk", true, "", deniesRoles(), nil)
	if eff["agent:read"] {
		t.Fatal("the role grants a permission it denies")
	}
	if !eff["authenticator:write"] {
		t.Fatal("control: the role lost a permission it does not deny")
	}
}

// Through the scoped engine: a viewer who holds the denying role is forbidden the read
// a viewer membership gives; a holder of another role is not; and another tenant,
// whose policy has no such grant, is untouched.
func TestADenyForbidsTheSubjectAndNoOneElse(t *testing.T) {
	auth.ResetModuleCatalog()
	t.Cleanup(auth.ResetModuleCatalog)
	grant := scopedGrant{ID: model.NewID(), SubjectKind: subjectRole, SubjectRef: auth.RoleViewer, Role: "helpdesk", RoleCustom: true, Scope: scopeSpec{Tree: scopeTenant}}
	source := projectManagedCedar([]scopedGrant{grant}, deniesRoles(), nil)
	e := &scopedEngine{
		resolver: &scopeResolver{data: cd2NoStoreView{}},
		now:      func() time.Time { return cd2Clock },
	}
	state := cedarEpochState(deniesTenant, 1, activationID{authored: 1}, source)
	if state.set == nil {
		t.Fatalf("the projection did not compile:\n%s", source)
	}
	if _, err := e.installIfNotOlder(deniesTenant, state); err != nil {
		t.Fatal(err)
	}
	ask := func(tenant model.TenantID, role string) auth.Effect {
		t.Helper()
		sd, err := e.Scoped(context.Background(), auth.Request{
			Principal:  auth.ScopedPrincipal(model.NewID(), role, tenant, role),
			Permission: "agent:read",
			Tenant:     tenant,
			Resource:   auth.ResourceAttrs{Kind: "agent"},
		})
		if err != nil {
			t.Fatalf("Scoped(%s in %s): %v", role, tenant, err)
		}
		return sd.Effect
	}
	if got := ask(deniesTenant, auth.RoleViewer); got != auth.EffectForbid {
		t.Fatalf("a viewer holding the denying role = %v; want forbid", got)
	}
	if got := ask(deniesTenant, auth.RoleEditor); got == auth.EffectForbid {
		t.Fatal("an editor, who holds no denying role, was forbidden")
	}
	if got := ask(model.TenantID("other-tenant"), auth.RoleViewer); got == auth.EffectForbid {
		t.Fatal("a viewer of another tenant was forbidden by this tenant's deny")
	}
}

// A stored role reads its denies back; a row written before the column existed reads
// none.
func TestAStoredRoleReadsItsDeniesBack(t *testing.T) {
	row := roleRecord("helpdesk", "", "", auth.RoleViewer, nil, nil, nil, "test")
	if got := recToCustomRole(row).Denies; len(got) != 0 {
		t.Fatalf("a row without the column reads denies %v", got)
	}
	row[colRBACDenies] = jsonStringsCol([]string{"agent:read"})
	if got := recToCustomRole(row).Denies; len(got) != 1 || got[0] != "agent:read" {
		t.Fatalf("stored denies read back as %v", got)
	}
}

// A deny never applies to the organization's owner: an administrator who grants a denying role
// cannot take a read away from the owner, whether the grant names the owner's role, a group or
// the owner's account, and whether the person was owner then or became owner later. The forbid
// carries the exception itself, so it holds for every subject. An owner confined to a
// department is not the organization's owner, and the deny applies to them.
func TestADenyNeverAppliesToTheOwner(t *testing.T) {
	auth.ResetModuleCatalog()
	t.Cleanup(auth.ResetModuleCatalog)
	user := model.NewID().String()
	got := projectManagedCedar([]scopedGrant{{ID: model.NewID(), SubjectKind: subjectUser, SubjectRef: user, Role: "helpdesk", RoleCustom: true, Scope: scopeSpec{Tree: scopeTenant}}}, deniesRoles(), nil)
	want := `forbid(principal in User::"` + user + `", action in [Action::"agent:read"], resource) unless { principal has organization_owner && principal.organization_owner };`
	if !strings.Contains(got, want) {
		t.Fatalf("the forbid does not spare the owner; want %s in:\n%s", want, got)
	}

	for _, subject := range []struct{ kind, ref string }{{subjectRole, auth.RoleOwner}, {subjectRole, auth.RoleViewer}} {
		grant := scopedGrant{ID: model.NewID(), SubjectKind: subject.kind, SubjectRef: subject.ref, Role: "helpdesk", RoleCustom: true, Scope: scopeSpec{Tree: scopeTenant}}
		source := projectManagedCedar([]scopedGrant{grant}, deniesRoles(), nil)
		e := &scopedEngine{resolver: &scopeResolver{data: cd2NoStoreView{}}, now: func() time.Time { return cd2Clock }}
		state := cedarEpochState(deniesTenant, 1, activationID{authored: 1}, source)
		if state.set == nil {
			t.Fatalf("the projection did not compile:\n%s", source)
		}
		if _, err := e.installIfNotOlder(deniesTenant, state); err != nil {
			t.Fatal(err)
		}
		ask := func(p auth.Principal) auth.Effect {
			t.Helper()
			sd, err := e.Scoped(context.Background(), auth.Request{
				Principal:  p,
				Permission: "agent:read",
				Tenant:     deniesTenant,
				Resource:   auth.ResourceAttrs{Kind: "agent"},
			})
			if err != nil {
				t.Fatal(err)
			}
			return sd.Effect
		}
		if ask(auth.ScopedPrincipal(model.NewID(), "owner", deniesTenant, auth.RoleOwner)) == auth.EffectForbid {
			t.Errorf("a denying role granted to %s %s forbade the organization's owner", subject.kind, subject.ref)
		}
		if subject.ref == auth.RoleOwner {
			confined := auth.ConfinedScopedPrincipal(model.NewID(), "department owner", deniesTenant, auth.RoleOwner, model.NewID())
			if got := ask(confined); got != auth.EffectForbid {
				t.Errorf("an owner confined to a department was spared the deny: %v", got)
			}
		}
	}
}

// The projection forbids only what a role may deny, whatever the stored row says: a write, an
// admin verb or the delegation read written into a row past the authoring check projects no
// forbid.
func TestTheProjectionForbidsOnlyReadsOutsideDelegation(t *testing.T) {
	auth.ResetModuleCatalog()
	t.Cleanup(auth.ResetModuleCatalog)
	roles := map[string]customRole{"stored": {Name: "stored", Base: auth.RoleViewer, Denies: []string{"agent:write", string(permRBACRead), "agent:read"}}}
	got := projectManagedCedar([]scopedGrant{{ID: model.NewID(), SubjectKind: subjectRole, SubjectRef: auth.RoleViewer, Role: "stored", RoleCustom: true, Scope: scopeSpec{Tree: scopeTenant}}}, roles, nil)
	if !strings.Contains(got, `forbid(principal in Role::"viewer", action in [Action::"agent:read"], resource)`) {
		t.Fatalf("the projection lacks the read's forbid:\n%s", got)
	}
	for _, p := range []string{"agent:write", string(permRBACRead)} {
		for _, line := range strings.Split(got, "\n") {
			if strings.HasPrefix(line, "forbid(") && strings.Contains(line, `Action::"`+p+`"`) {
				t.Errorf("the projection forbids %s from a stored row: %s", p, line)
			}
		}
	}
}

// Only an organization administrator grants a role that denies: a department administrator
// cannot take reads away from people, while an administrator of the organization can.
func TestOnlyAnOrganizationAdministratorGrantsADenyingRole(t *testing.T) {
	auth.ResetModuleCatalog()
	t.Cleanup(auth.ResetModuleCatalog)
	grant := scopedGrant{SubjectKind: subjectUser, SubjectRef: model.NewID().String(), Role: "helpdesk", RoleCustom: true, Scope: scopeSpec{Tree: scopeTenant}}
	department := auth.ConfinedScopedPrincipal(model.NewID(), "department admin", deniesTenant, auth.RoleAdmin, model.NewID())
	err := canDelegate(context.Background(), nil, department, deniesTenant, grant, nil, deniesRoles(), nil)
	if err == nil || !strings.Contains(err.Error(), "organization administrator") {
		t.Fatalf("a department administrator granting a denying role = %v; want the organization administrator refusal", err)
	}
	organization := auth.ScopedPrincipal(model.NewID(), "admin", deniesTenant, auth.RoleAdmin)
	if err := canDelegate(context.Background(), nil, organization, deniesTenant, grant, nil, deniesRoles(), nil); err != nil && strings.Contains(err.Error(), "organization administrator") {
		t.Fatalf("an organization administrator was refused a denying role: %v", err)
	}
}

// ConfinementRefuses names the placement in a department for what that placement refuses
// and nothing else: a write with no department on it and a write to another department are
// one answer, a write inside the person's own department is refused by some other rule, and
// so is anything a person of the whole organization is refused. A read says nothing of
// confinement unless it is an access-matrix one.
func TestConfinementRefusesNamesOnlyThePlacement(t *testing.T) {
	own, other := model.NewID(), model.NewID()
	e := &scopedEngine{resolver: &scopeResolver{data: cd2NoStoreView{}}, now: func() time.Time { return cd2Clock }}
	placed := auth.ConfinedScopedPrincipal(model.NewID(), "placed", deniesTenant, auth.RoleEditor, own)
	whole := auth.ScopedPrincipal(model.NewID(), "whole", deniesTenant, auth.RoleEditor)
	for _, c := range []struct {
		name string
		p    auth.Principal
		perm auth.Permission
		in   model.ID
		want bool
	}{
		{"a write with no department", placed, "sessions:profile:write", "", true},
		{"their own provider, which their placement does not refuse", placed, "sessions:provider:write", "", false},
		{"their own provider asked in another department", placed, "sessions:provider:write", other, true},
		{"a write to another department", placed, "agent:write", other, true},
		{"a write to their own department", placed, "agent:write", own, false},
		{"a read of another department", placed, "agent:read", other, false},
		{"an access-matrix read", placed, "accessgraph:read", "", true},
		{"a read of the whole organization, their own department named", placed, "audit:read", own, true},
		{"a person of the whole organization", whole, "sessions:profile:write", "", false},
	} {
		if got := e.ConfinementRefuses(context.Background(), auth.Request{
			Principal: c.p, Permission: c.perm, Tenant: deniesTenant,
			Resource: auth.ResourceAttrs{Kind: "provider", WorkspaceID: c.in},
		}); got != c.want {
			t.Errorf("%s: ConfinementRefuses = %v, want %v", c.name, got, c.want)
		}
	}
	if (*scopedEngine)(nil).ConfinementRefuses(context.Background(), auth.Request{Principal: placed, Permission: "agent:write", Tenant: deniesTenant}) {
		t.Error("an absent engine reported a placement")
	}
}

// RoleDenies names a role's deny and nothing else: a viewer refused by the Helpdesk-like
// role's forbid is told so, an editor who holds no denying role is not, the organization's
// owner is spared by the forbid itself, and an operator's free-form forbid (which carries
// no grant id) is not a role the person holds.
func TestRoleDeniesNamesOnlyAForbidFromARolesDeny(t *testing.T) {
	auth.ResetModuleCatalog()
	t.Cleanup(auth.ResetModuleCatalog)
	grant := scopedGrant{ID: model.NewID(), SubjectKind: subjectRole, SubjectRef: auth.RoleViewer, Role: "helpdesk", RoleCustom: true, Scope: scopeSpec{Tree: scopeTenant}}
	source := projectManagedCedar([]scopedGrant{grant}, deniesRoles(), nil) +
		`forbid(principal, action in [Action::"agent:write"], resource);` + "\n"
	e := &scopedEngine{resolver: &scopeResolver{data: cd2NoStoreView{}}, now: func() time.Time { return cd2Clock }}
	state := cedarEpochState(deniesTenant, 1, activationID{authored: 1}, source)
	if state.set == nil {
		t.Fatalf("the projection did not compile:\n%s", source)
	}
	if _, err := e.installIfNotOlder(deniesTenant, state); err != nil {
		t.Fatal(err)
	}
	ask := func(role string, perm auth.Permission) bool {
		t.Helper()
		return e.RoleDenies(context.Background(), auth.Request{
			Principal:  auth.ScopedPrincipal(model.NewID(), role, deniesTenant, role),
			Permission: perm,
			Tenant:     deniesTenant,
			Resource:   auth.ResourceAttrs{Kind: "agent"},
		})
	}
	if !ask(auth.RoleViewer, "agent:read") {
		t.Error("a viewer refused by the role's deny: RoleDenies = false")
	}
	if ask(auth.RoleEditor, "agent:read") {
		t.Error("an editor who holds no denying role: RoleDenies = true")
	}
	if ask(auth.RoleOwner, "agent:read") {
		t.Error("the organization's owner, whom a deny never applies to: RoleDenies = true")
	}
	if ask(auth.RoleViewer, "agent:write") {
		t.Error("a free-form forbid was named as a role's deny")
	}
	if (*scopedEngine)(nil).RoleDenies(context.Background(), auth.Request{Tenant: deniesTenant}) {
		t.Error("an absent engine reported a deny")
	}
}
