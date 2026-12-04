// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// fakeGroupMapper is a test stand-in for the reserved enterprise GroupMapper: it
// matches an asserted IdP identifier to a directory group by ExternalID (the same
// correlation the real enterprise mapper uses). It proves the OPEN-CORE
// reconciliation PLUMBING that CompleteSSO drives; the real matching engine and the
// assembled-binary wire-proof live in the enterprise repo.
type fakeGroupMapper struct{}

func (fakeGroupMapper) MapAssertedGroups(asserted []string, groups []model.UserGroup) []model.ID {
	want := map[string]bool{}
	for _, a := range asserted {
		want[a] = true
	}
	var out []model.ID
	for _, g := range groups {
		if g.ExternalID != "" && want[g.ExternalID] {
			out = append(out, g.ID)
		}
	}
	return out
}

// putGlobalSSOConfig writes a minimal global federation config row directly (no
// sealer needed — it carries no secret), so a test can set scope-level flags like
// SCIMAuthoritative without standing up the sealed-config service.
func putGlobalSSOConfig(t *testing.T, st store.Store, cfg model.FederationConfig) {
	t.Helper()
	cfg.TargetTenantID = model.SystemTenantID
	if cfg.Protocol == "" {
		cfg.Protocol = auth.ProtocolOIDC
	}
	if cfg.Status == "" {
		cfg.Status = model.StatusActive
	}
	if err := st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		_, err := as.FederationConfigs().Create(context.Background(), cfg)
		return err
	}); err != nil {
		t.Fatalf("write global sso config: %v", err)
	}
}

// TestSSOGroupReconciliation_FlipsDecision is the U2 open-core proof: an SSO
// login carrying a groups claim, with a GroupMapper wired, reconciles the user's
// directory-group membership so the group's MappedRole ELEVATES the user's effective
// role — a real authorization decision changed by the assertion, end to end
// (assertion → FederatedIdentity.Groups → CompleteSSO reconcile → Principal.GroupsIn
// → MappedRole elevation → RoleIn).
func TestSSOGroupReconciliation_FlipsDecision(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil).WithGroupMapper(fakeGroupMapper{})
	super := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	// The tenant's provider, which claims the member's domain: a sign-in completed under
	// a tenant's scope is bound to what that tenant's provider claims.
	seedConfig(t, st, tenant, "default", "https://idp.acme.test", "acme.com")

	// A member with a base viewer membership (the per-tenant gate requires a direct
	// membership before a group can confer anything).
	uid, _ := mustMember(t, ctx, a, super, tenant, "eng@acme.com", auth.RoleViewer)

	// An "engineering" group mapped to editor, with NO members yet.
	g := authtest.Group(t, st, tenant, "Engineering", "grp-eng")
	// The mapping writer is Business (scim_groups.go); the store fixture stands in for it.
	authtest.Edit(t, st, g.Group.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleEditor })

	// BEFORE: the member is a plain viewer and carries no group.
	before := loginPrincipal(t, ctx, a, "eng@acme.com")
	if role, _ := before.RoleIn(tenant); role != auth.RoleViewer {
		t.Fatalf("before SSO: RoleIn = %q, want viewer", role)
	}
	if len(before.GroupsIn(tenant)) != 0 {
		t.Fatalf("before SSO: carries a group already: %v", before.GroupsIn(tenant))
	}

	// The IdP asserts the engineering group at login.
	if _, _, err := a.CompleteSSO(ctx, auth.FederatedIdentity{
		Email: "eng@acme.com", Subject: "eng-subject", Groups: []string{"grp-eng"},
	}, "10.0.0.9", tenant, false); err != nil {
		t.Fatalf("CompleteSSO: %v", err)
	}

	// AFTER: the reconciled membership elevates the effective role to editor.
	after := loginPrincipal(t, ctx, a, "eng@acme.com")
	if got := after.GroupsIn(tenant); len(got) != 1 || got[0] != g.Group.ID.String() {
		t.Fatalf("after SSO: GroupsIn = %v, want [%s]", got, g.Group.ID)
	}
	if role, _ := after.RoleIn(tenant); role != auth.RoleEditor {
		t.Fatalf("after SSO: RoleIn = %q, want editor (the group's MappedRole) — the decision did not flip", role)
	}
	_ = uid
}

// TestSSOGroupReconciliation_NoMapperIsNoOp proves the OPEN build (no GroupMapper)
// extracts the asserted groups but confers nothing — the honest cap.
func TestSSOGroupReconciliation_NoMapperIsNoOp(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil) // no group mapper — the base build
	super := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	seedConfig(t, st, tenant, "default", "https://idp.acme.test", "acme.com")
	mustMember(t, ctx, a, super, tenant, "eng@acme.com", auth.RoleViewer)
	g := authtest.Group(t, st, tenant, "Engineering", "grp-eng")
	// The mapping writer is Business (scim_groups.go); the store fixture stands in for it.
	authtest.Edit(t, st, g.Group.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleEditor })
	if _, _, err := a.CompleteSSO(ctx, auth.FederatedIdentity{
		Email: "eng@acme.com", Subject: "eng-subject", Groups: []string{"grp-eng"},
	}, "10.0.0.9", tenant, false); err != nil {
		t.Fatal(err)
	}
	p := loginPrincipal(t, ctx, a, "eng@acme.com")
	if len(p.GroupsIn(tenant)) != 0 {
		t.Fatalf("open build must not reconcile groups (no mapper): %v", p.GroupsIn(tenant))
	}
	if role, _ := p.RoleIn(tenant); role != auth.RoleViewer {
		t.Fatalf("open build must not elevate: RoleIn = %q, want viewer", role)
	}
}

// TestSSOScimAuthoritative_RefusesJITAndReconcile proves the D4 toggle: a
// SCIM-authoritative scope never JIT-creates a new account from a login and never
// reconciles groups (SCIM owns both).
func TestSSOScimAuthoritative_RefusesJITAndReconcile(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil).WithGroupMapper(fakeGroupMapper{})
	super := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	putGlobalSSOConfig(t, st, model.FederationConfig{SCIMAuthoritative: true})
	seedConfig(t, st, tenant, "default", "https://idp.acme.test", "acme.com")

	// A brand-new identity (no local user) is REFUSED, not provisioned.
	if _, _, err := a.CompleteSSO(ctx, auth.FederatedIdentity{
		Email: "newcomer@acme.com", Subject: "new-sub",
	}, "10.0.0.9", tenant, true); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("scim-authoritative JIT err = %v, want ErrUnauthenticated", err)
	}

	// An EXISTING member authenticates, but their groups are NOT reconciled from the
	// login (SCIM owns the roster).
	mustMember(t, ctx, a, super, tenant, "eng@acme.com", auth.RoleViewer)
	g := authtest.Group(t, st, tenant, "Engineering", "grp-eng")
	// The mapping writer is Business (scim_groups.go); the store fixture stands in for it.
	authtest.Edit(t, st, g.Group.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleEditor })
	if _, _, err := a.CompleteSSO(ctx, auth.FederatedIdentity{
		Email: "eng@acme.com", Subject: "eng-sub", Groups: []string{"grp-eng"},
	}, "10.0.0.9", tenant, true); err != nil {
		t.Fatal(err)
	}
	p := loginPrincipal(t, ctx, a, "eng@acme.com")
	if len(p.GroupsIn(tenant)) != 0 {
		t.Fatalf("scim-authoritative must NOT reconcile groups at login: %v", p.GroupsIn(tenant))
	}
}

// TestSSOCorrelatesByEmail proves SSO correlation is by the verified, globally-unique
// EMAIL — the safe key that cannot select the wrong account across IdPs (issuer-
// qualified external_id correlation is deferred with its migration §D5). A
// subject match is NOT used: an identity with a matching subject but a DIFFERENT email
// resolves by email (here provisioning a fresh account), never by the bare subject.
func TestSSOCorrelatesByEmail(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)

	// Seed an SSO-only user whose external_id is the IdP subject.
	var seeded model.User
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		u, err := as.Users().Create(ctx, model.User{
			Email: "a@acme.com", DisplayName: "E", Status: model.StatusActive, ExternalID: "stable-sub-1",
		})
		seeded = u
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Same email ⇒ the seeded user (email correlation).
	if u, err := a.FindOrProvisionByEmail(ctx, auth.FederatedIdentity{Subject: "stable-sub-1", Email: "a@acme.com"}); err != nil || u.ID != seeded.ID {
		t.Fatalf("email match = (%s, %v), want %s", u.ID, err, seeded.ID)
	}
	// Same SUBJECT but a different email ⇒ NOT the seeded user (subject is not a match
	// key — a fresh account is provisioned), proving correlation is email-only.
	u, err := a.FindOrProvisionByEmail(ctx, auth.FederatedIdentity{Subject: "stable-sub-1", Email: "b@acme.com"})
	if err != nil {
		t.Fatal(err)
	}
	if u.ID == seeded.ID {
		t.Fatal("a bare subject must NOT correlate (cross-IdP collision risk); email is the key")
	}
}

// TestSSORefusesSuperadmin proves an SSO completion never mints a session for a
// superadmin account (the cross-tenant/system root), even when an IdP asserts its
// email — the password/first-party bypass the review caught.
func TestSSORefusesSuperadmin(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	if _, err := a.BootstrapSuperadmin(ctx, "root@acme.com", "bootstrap-pass-123"); err != nil {
		t.Fatal(err)
	}
	// An IdP asserting the superadmin's email must be refused, not logged in.
	if _, _, err := a.CompleteSSO(ctx, auth.FederatedIdentity{
		Email: "root@acme.com", Subject: "attacker-sub",
	}, "10.0.0.9", "", false); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("SSO into superadmin err = %v, want ErrUnauthenticated (must never mint a system-root session via SSO)", err)
	}
}

// A Business administrator makes a group the organization's identity provider fills: no
// provisioner of the console's, matched to the provider's group by its external id. At a
// person's first sign-in through the tenant's provider (a Keycloak realm over OIDC, say) the
// asserted group places them in it, and the role mapped on it is theirs at once; a person
// whose group nobody mapped lands as viewer, the least built-in role. The provider owns the
// roster, and one provider group is one group.
func TestSSOFirstSignInLandsWithTheRoleOfItsIdentityProviderGroup(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil).WithGroupMapper(fakeGroupMapper{})
	super := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	seedConfig(t, st, tenant, "default", "https://keycloak.acme.test/realms/acme", "acme.com")

	g, err := a.CreateIdentityProviderGroup(ctx, super, tenant, "Contabilidad", "/contabilidad")
	if err != nil {
		t.Fatalf("CreateIdentityProviderGroup: %v", err)
	}
	if g.ProvisionedBy != auth.GroupProvisionerSignIn || g.ExternalID != "/contabilidad" || g.DisplayName != "Contabilidad" {
		t.Fatalf("the group is %+v, want the sign-in's (origin %q) with its external id", g, auth.GroupProvisionerSignIn)
	}
	// The mapping writer is Business (scim_groups.go); the store fixture stands in for it.
	authtest.Edit(t, st, g.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleEditor })

	// signIn is a sign-in through the realm, whose provider is asked for the person's groups.
	signIn := func(email, subject string, groups ...string) auth.Principal {
		t.Helper()
		if _, _, err := a.CompleteSSO(ctx, auth.FederatedIdentity{Email: email, Subject: subject, Groups: groups, GroupsRead: true}, "10.0.0.9", tenant, false); err != nil {
			t.Fatalf("sign-in of %s: %v", email, err)
		}
		p, found, err := a.PrincipalForUser(ctx, email, auth.AAL1)
		if err != nil || !found {
			t.Fatalf("the account of %s: found=%v err=%v", email, found, err)
		}
		return p
	}
	if role, _ := signIn("ana@acme.com", "ana-subject", "/contabilidad").RoleIn(tenant); role != auth.RoleEditor {
		t.Fatalf("a person the provider puts in the mapped group lands as %q at the first sign-in, want editor", role)
	}
	luis := signIn("luis@acme.com", "luis-subject", "/legal")
	if role, _ := luis.RoleIn(tenant); role != auth.RoleViewer {
		t.Fatalf("a person whose group nobody mapped lands as %q, want viewer", role)
	}

	// The provider owns the roster: nobody is added to the group by hand.
	if err := a.SetLocalGroupMember(ctx, super, tenant, g.ID, luis.UserID, true, nil); !errors.Is(err, auth.ErrGroupOriginReadOnly) {
		t.Fatalf("adding a person to the provider's group by hand = %v, want ErrGroupOriginReadOnly", err)
	}
	// Only an administrator makes one: an editor of the tenant is refused.
	_, editor := mustMember(t, ctx, a, super, tenant, "ivan@acme.com", auth.RoleEditor)
	if _, err := a.CreateIdentityProviderGroup(ctx, editor, tenant, "Engineering", "/engineering"); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("an editor making an identity provider group = %v, want ErrRoleCeiling", err)
	}
	// One provider group is one group: its external id, or its name in any case, again is a
	// conflict; an external id is bounded.
	if _, err := a.CreateIdentityProviderGroup(ctx, super, tenant, "Accounting", "/contabilidad"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a second group with the same external id = %v, want store.ErrConflict", err)
	}
	if _, err := a.CreateIdentityProviderGroup(ctx, super, tenant, "CONTABILIDAD", ""); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a second group with the same name in another case = %v, want store.ErrConflict", err)
	}
	if _, err := a.CreateIdentityProviderGroup(ctx, super, tenant, "Long", strings.Repeat("g", 257)); !errors.Is(err, auth.ErrBadGroupExternalID) {
		t.Fatalf("an external id of 257 characters = %v, want ErrBadGroupExternalID", err)
	}

	// The provider owns the roster both ways: a sign-in with no groups claim keeps what the
	// person holds; one whose claim no longer carries the group takes them out of it, and
	// the role it gave goes with it; a claim with no group at all does the same.
	roleAfter := func(id auth.FederatedIdentity) string {
		t.Helper()
		if _, _, err := a.CompleteSSO(ctx, id, "10.0.0.9", tenant, false); err != nil {
			t.Fatalf("sign-in of %s: %v", id.Email, err)
		}
		p, _, err := a.PrincipalForUser(ctx, id.Email, auth.AAL1)
		if err != nil {
			t.Fatal(err)
		}
		r, _ := p.RoleIn(tenant)
		return r
	}
	if role := roleAfter(auth.FederatedIdentity{Email: "ana@acme.com", Subject: "ana-subject"}); role != auth.RoleEditor {
		t.Fatalf("a sign-in with no groups claim leaves Ana as %q, want editor kept", role)
	}
	if role := roleAfter(auth.FederatedIdentity{Email: "ana@acme.com", Subject: "ana-subject", Groups: []string{"/legal"}, GroupsRead: true}); role != auth.RoleViewer {
		t.Fatalf("after the provider took Ana out of /contabilidad her next sign-in leaves her %q, want viewer", role)
	}
	if role := roleAfter(auth.FederatedIdentity{Email: "ana@acme.com", Subject: "ana-subject", Groups: []string{"/contabilidad"}, GroupsRead: true}); role != auth.RoleEditor {
		t.Fatalf("back in /contabilidad Ana is %q, want editor", role)
	}
	if role := roleAfter(auth.FederatedIdentity{Email: "ana@acme.com", Subject: "ana-subject", GroupsRead: true}); role != auth.RoleViewer {
		t.Fatalf("with no group asserted at all Ana is %q, want viewer", role)
	}
}

// A group SCIM provisions (no provisioner) stays add-only at sign-in: a claim that does not
// carry it never takes a person out of it, so the sign-in never fights SCIM over its roster.
func TestSSOSignInNeverTakesAPersonOutOfASCIMGroup(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil).WithGroupMapper(fakeGroupMapper{})
	mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	seedConfig(t, st, tenant, "default", "https://keycloak.acme.test/realms/acme", "acme.com")
	scim := authtest.Group(t, st, tenant, "Engineering", "grp-eng")
	// The mapping writer is Business (scim_groups.go); the store fixture stands in for it.
	authtest.Edit(t, st, scim.Group.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleEditor })
	signIn := func(groups ...string) string {
		t.Helper()
		if _, _, err := a.CompleteSSO(ctx, auth.FederatedIdentity{Email: "eng@acme.com", Subject: "eng-subject", Groups: groups, GroupsRead: true}, "10.0.0.9", tenant, false); err != nil {
			t.Fatal(err)
		}
		p, _, err := a.PrincipalForUser(ctx, "eng@acme.com", auth.AAL1)
		if err != nil {
			t.Fatal(err)
		}
		r, _ := p.RoleIn(tenant)
		return r
	}
	if role := signIn("grp-eng"); role != auth.RoleEditor {
		t.Fatalf("asserted into the SCIM group: %q, want editor", role)
	}
	if role := signIn("grp-other"); role != auth.RoleEditor {
		t.Fatalf("a claim without the SCIM group took the person out of it: %q, want editor kept", role)
	}
}

// An administrator removes a group made for the sign-in, as a group of their own: its members
// lose the role it gave at once, and the group is gone, so SCIM turned on later may create its
// own. Its roster stays out of the console's hands.
func TestAnAdministratorRemovesASignInGroup(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil).WithGroupMapper(fakeGroupMapper{})
	super := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	seedConfig(t, st, tenant, "default", "https://keycloak.acme.test/realms/acme", "acme.com")
	g, err := a.CreateIdentityProviderGroup(ctx, super, tenant, "Contabilidad", "/contabilidad")
	if err != nil {
		t.Fatal(err)
	}
	// The mapping writer is Business (scim_groups.go); the store fixture stands in for it.
	authtest.Edit(t, st, g.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleEditor })
	if _, _, err := a.CompleteSSO(ctx, auth.FederatedIdentity{Email: "ana@acme.com", Subject: "ana-subject", Groups: []string{"/contabilidad"}, GroupsRead: true}, "10.0.0.9", tenant, false); err != nil {
		t.Fatal(err)
	}
	role := func() string {
		t.Helper()
		p, _, err := a.PrincipalForUser(ctx, "ana@acme.com", auth.AAL1)
		if err != nil {
			t.Fatal(err)
		}
		r, _ := p.RoleIn(tenant)
		return r
	}
	if r := role(); r != auth.RoleEditor {
		t.Fatalf("Ana in the mapped sign-in group is %q, want editor", r)
	}
	// Only an administrator makes such a group, so only one removes it.
	ana, _, err := a.PrincipalForUser(ctx, "ana@acme.com", auth.AAL1)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteLocalGroup(ctx, ana, tenant, g.ID); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("an editor removing the sign-in group: %v, want ErrRoleCeiling", err)
	}
	if err := a.DeleteLocalGroup(ctx, super, tenant, g.ID); err != nil {
		t.Fatalf("removing the sign-in group: %v", err)
	}
	if r := role(); r != auth.RoleViewer {
		t.Fatalf("after the group was removed Ana is %q, want viewer at once", r)
	}
	if _, err := a.CreateIdentityProviderGroup(ctx, super, tenant, "Contabilidad", "/contabilidad"); err != nil {
		t.Fatalf("the name and external id are free again: %v", err)
	}
}
