// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The evidence a token is judged with is bound by the groups its request is bound by, and
// the seal holds them: neither adding nor dropping one passes for the resolved principal.
func TestTokenEvidenceCarriesTheGroupsThatBindIt(t *testing.T) {
	f := newPrincipalEvidenceFixture(t)
	parent := f.addGroup(f.tenant, "Everybody", "", false)
	group := f.addGroupWithMember(f.tenant, "Contractors", "")
	if err := f.raw.AuthMutate(f.ctx, func(as store.AuthScope) error {
		group.ParentGroupID = parent.ID
		_, err := as.Groups().Update(f.ctx, group)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	other := f.provisionTenant("elsewhere", "elsewhere")
	f.addGroupWithMember(other, "Elsewhere", "")

	resolved, err := f.a.ResolvePrincipalScope(f.deadline(30*time.Minute), f.tokenRef(), f.tenant)
	if err != nil {
		t.Fatalf("resolve the token: %v", err)
	}
	bearer, err := f.a.Authenticate(f.ctx, f.tokRaw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{group.ID.String(), parent.ID.String()}
	slices.Sort(want)
	for name, p := range map[string]Principal{"evidence": resolved, "bearer": bearer} {
		got := p.RestrictingGroupsIn(f.tenant)
		slices.Sort(got)
		if !slices.Equal(got, want) || len(p.GroupsIn(f.tenant)) != 0 {
			t.Errorf("%s: bound by %v and in %v, want bound by %v and in none", name, got, p.GroupsIn(f.tenant), want)
		}
		if elsewhere := p.RestrictingGroupsIn(other); len(elsewhere) != 0 {
			t.Errorf("%s: a token of one organization is bound by the groups of another: %v", name, elsewhere)
		}
	}
	if !validPrincipalAuthoritySeal(resolved) {
		t.Fatal("the resolved token has no valid authority seal")
	}
	for name, groups := range map[string][]string{
		"dropped": nil,
		"one":     {group.ID.String()},
		"swapped": {group.ID.String(), model.NewID().String()},
	} {
		changed := cloneEvidencePrincipal(resolved).withRestrictingGroups(map[model.TenantID][]string{f.tenant: groups})
		if !validPrincipalAuthorityShape(changed) {
			t.Fatalf("%s: the change left the credential's shape", name)
		}
		if validPrincipalAuthoritySeal(changed) {
			t.Errorf("%s: a changed list kept the old seal", name)
		}
	}
	// A producer's copy cannot reach the list of the principal it was made from.
	copied := cloneEvidencePrincipal(resolved)
	copied.restricting[f.tenant][0] = model.NewID().String()
	if !validPrincipalAuthoritySeal(resolved) {
		t.Fatal("a policy producer changed the original principal's groups")
	}
}

// What a token takes from a membership, the list that binds it and the workspace it is
// confined to, belongs to a token somebody holds. No other sealed shape carries the list.
func TestPrincipalAuthoritySealAdmitsAMembershipOnlyForAPersonsToken(t *testing.T) {
	session := deterministicPrincipalAuthoritySealFixture(t)
	bound := map[model.TenantID][]string{session.evidence.tenant: {"99999999-9999-7999-8999-999999999999"}}
	if validPrincipalAuthorityShape(session.withRestrictingGroups(bound)) {
		t.Error("a sign-in, whose own groups bind it, was sealed with a second list")
	}

	f := newPrincipalEvidenceFixture(t)
	owned, err := f.a.ResolvePrincipalScope(f.deadline(30*time.Minute), f.tokenRef(), f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	list := map[model.TenantID][]string{f.tenant: {model.NewID().String()}}
	place := map[model.TenantID]model.ID{f.tenant: model.NewID()}
	if !validPrincipalAuthorityShape(owned.withRestrictingGroups(list)) {
		t.Error("a person's token was refused the list that binds it")
	}
	if !validPrincipalAuthorityShape(owned.withConfinements(place)) {
		t.Error("a person's token was refused the workspace it is confined to")
	}
	nobodys := owned
	nobodys.UserID = ""
	if !validPrincipalAuthorityShape(nobodys) {
		t.Fatal("a token nobody holds left the ordinary shape")
	}
	if validPrincipalAuthorityShape(nobodys.withRestrictingGroups(list)) {
		t.Error("a token nobody holds was sealed as bound by somebody's groups")
	}
	if validPrincipalAuthorityShape(nobodys.withConfinements(place)) {
		t.Error("a token nobody holds was sealed as confined with somebody")
	}
	if validPrincipalAuthorityShape(owned.withConfinements(map[model.TenantID]model.ID{model.NewTenantID(): model.NewID()})) {
		t.Error("a token was sealed as confined in another organization")
	}
	for name, groups := range map[string]map[model.TenantID][]string{
		"another organization": {model.NewTenantID(): {model.NewID().String()}},
		"a malformed group":    {f.tenant: {"contractors"}},
	} {
		if validPrincipalAuthorityShape(owned.withRestrictingGroups(groups)) {
			t.Errorf("%s was sealed", name)
		}
	}
}

// What a person's groups forbid is unknown while they cannot be read, so their token is
// refused; it is served again as soon as they can.
func TestATokenIsRefusedWhileItsPersonsGroupsCannotBeRead(t *testing.T) {
	f := newPrincipalEvidenceFixture(t)
	f.addGroupWithMember(f.tenant, "Contractors", "")
	ref := f.tokenRef()
	down := errors.New("the group members cannot be read")
	readable := f.st.wrap
	f.st.wrap = func(as store.AuthScope) store.AuthScope {
		return unreadableGroupMembers{AuthScope: readable(as), err: down}
	}
	if _, err := f.a.Authenticate(f.ctx, f.tokRaw); !errors.Is(err, down) {
		t.Errorf("bearer with unreadable groups = %v, want the read's own error", err)
	}
	if _, found, err := f.a.PrincipalForToken(f.ctx, f.token.ID); found || !errors.Is(err, down) {
		t.Errorf("simulated token with unreadable groups = found %v, %v; want the read's own error", found, err)
	}
	if err := f.raw.AuthView(f.ctx, func(as store.AuthScope) error {
		_, err := resolveTokenEvidenceMaterial(f.ctx, f.st.wrap(as), ref, f.tenant)
		return err
	}); !errors.Is(err, ErrPrincipalEvidenceUnavailable) {
		t.Errorf("evidence with unreadable groups = %v, want unavailable", err)
	}
	f.st.wrap = readable
	if _, err := f.a.Authenticate(f.ctx, f.tokRaw); err != nil {
		t.Errorf("the token after the groups can be read again = %v", err)
	}
}

type unreadableGroupMembers struct {
	store.AuthScope
	err error
}

func (s unreadableGroupMembers) GroupMembers() store.Repository[model.UserGroupMember] {
	return unreadableGroupMemberRepo{Repository: s.AuthScope.GroupMembers(), err: s.err}
}

type unreadableGroupMemberRepo struct {
	store.Repository[model.UserGroupMember]
	err error
}

func (r unreadableGroupMemberRepo) List(context.Context, model.Query) ([]model.UserGroupMember, model.Page, error) {
	return nil, model.Page{}, r.err
}
