// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const approvePermission Permission = "governance:approval:admin"

// grantTo is a scoped-grant engine that gives the approval permission to some people, as a
// custom role does.
type grantTo map[model.ID]bool

func (g grantTo) Scoped(_ context.Context, req Request) (ScopedDecision, error) {
	if g[req.Principal.UserID] && req.Permission == approvePermission {
		return ScopedDecision{Effect: EffectGrant, Reason: "custom role"}, nil
	}
	return ScopedDecision{}, nil
}

type brokenPolicy struct{}

func (brokenPolicy) Evaluate(context.Context, Request) (Decision, error) {
	return Decision{}, errors.New("policy engine unreachable")
}

// The people who could approve are those who hold the permission, by their role or by a grant.
// A person without it, and one placed in a department, are not among them.
func TestApproversAreThePeopleWhoHoldThePermission(t *testing.T) {
	f := newPrincipalEvidenceFixture(t)
	f.addGroup(f.tenant, "administrators", RoleAdmin, true) // the fixture's person
	person := func(email, role string, department model.ID) model.ID {
		t.Helper()
		var id model.ID
		if err := f.raw.AuthMutate(f.ctx, func(as store.AuthScope) error {
			u, err := as.Users().Create(f.ctx, model.User{Email: email, DisplayName: email, Status: model.StatusActive})
			if err != nil {
				return err
			}
			id = u.ID
			_, err = as.Memberships().Create(f.ctx, model.Membership{UserID: u.ID, TargetTenantID: f.tenant, Role: role, WorkspaceID: department})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	approver := person("approver@example.test", RoleViewer, "")
	person("viewer@example.test", RoleViewer, "")
	person("department@example.test", RoleAdmin, model.NewID())

	approvers := Approvers{Authenticator: f.a, Authorizer: NewAuthorizer(nil, WithScopedGrants(grantTo{approver: true})), Permission: approvePermission}
	people, undecided, err := approvers.People(f.ctx, f.tenant)
	got := map[model.ID]bool{}
	for _, p := range people {
		got[p.UserID] = true
	}
	if err != nil || undecided || len(people) != 2 || !got[f.user.ID] || !got[approver] {
		t.Fatalf("people = %v (undecided %v, err %v), want the administrator and the person with the custom role", got, undecided, err)
	}
	if n, err := approvers.Count(f.ctx, f.tenant); err != nil || n != 2 {
		t.Errorf("count = %d (%v), want 2", n, err)
	}
	for asking, want := range map[model.ID]int64{f.user.ID: 1, approver: 1, model.NewID(): 2} {
		if n, err := approvers.Besides(f.ctx, f.tenant, asking); err != nil || n != want {
			t.Errorf("besides %s = %d (%v), want %d", asking, n, err, want)
		}
	}
}

// refusePerson is a policy that refuses one person the permission to approve.
type refusePerson model.ID

func (r refusePerson) Evaluate(_ context.Context, req Request) (Decision, error) {
	if req.Principal.UserID == model.ID(r) && req.Permission == approvePermission {
		return Decision{Allow: false, Reason: "refused by the test", Class: ClassPolicy}, nil
	}
	return Decision{Allow: true}, nil
}

// The people of a group that is asked approve beside those who hold the permission, each counted
// once, whatever their role and also from a department. A policy that refuses one of them still
// does, and nobody approves for a group they are not in.
func TestApproversIncludeThePeopleOfTheGroupThatIsAsked(t *testing.T) {
	f := newPrincipalEvidenceFixture(t)
	f.addGroup(f.tenant, "administrators", RoleAdmin, true) // the fixture's person
	asked := f.addGroup(f.tenant, "On call", "", true).ID
	people := map[string]model.ID{}
	mutate := func(write func(store.AuthScope) error) {
		t.Helper()
		if err := f.raw.AuthMutate(f.ctx, write); err != nil {
			t.Fatal(err)
		}
	}
	for name, in := range map[string]struct {
		department model.ID
		member     bool
	}{"viewer": {member: true}, "department": {department: model.NewID(), member: true}, "refused": {member: true}, "outside": {}} {
		mutate(func(as store.AuthScope) error {
			u, err := as.Users().Create(f.ctx, model.User{Email: name + "@example.test", DisplayName: name, Status: model.StatusActive})
			if err != nil {
				return err
			}
			people[name] = u.ID
			_, err = as.Memberships().Create(f.ctx, model.Membership{UserID: u.ID, TargetTenantID: f.tenant, Role: RoleViewer, WorkspaceID: in.department})
			return err
		})
		if in.member {
			mutate(func(as store.AuthScope) error {
				_, err := as.GroupMembers().Create(f.ctx, model.UserGroupMember{GroupID: asked, UserID: people[name]})
				return err
			})
		}
	}
	approvers := Approvers{Authenticator: f.a, Authorizer: NewAuthorizer(refusePerson(people["refused"])), Permission: approvePermission}
	for group, want := range map[string]int64{"": 1, asked.String(): 3, model.NewID().String(): 1} {
		approvers.Group = group
		if n, err := approvers.Count(f.ctx, f.tenant); err != nil || n != want {
			t.Errorf("with the group %q asked, count = %d (%v), want %d", group, n, err, want)
		}
	}
	approvers.Group = asked.String()
	if n, err := approvers.Besides(f.ctx, f.tenant, people["viewer"]); err != nil || n != 2 {
		t.Errorf("besides one of the group = %d (%v), want 2", n, err)
	}
}

// refuseAs is a policy that answers one refusal for one person.
type refuseAs struct {
	person model.ID
	class  DecisionClass
}

func (r refuseAs) Evaluate(_ context.Context, req Request) (Decision, error) {
	if req.Principal.UserID == r.person && req.Permission == approvePermission {
		return Decision{Reason: "refused by the test", Class: r.class}, nil
	}
	return Decision{Allow: true}, nil
}

// Somebody is the only one who could approve when nobody else holds the permission or a rule
// refuses it to whoever does. A rule that failed for them is refused too, and is no answer.
func TestNobodyBesidesDoubtsARuleThatFailed(t *testing.T) {
	f := newPrincipalEvidenceFixture(t)
	f.addGroup(f.tenant, "administrators", RoleAdmin, true) // the fixture's person
	var other model.ID
	if err := f.raw.AuthMutate(f.ctx, func(as store.AuthScope) error {
		u, err := as.Users().Create(f.ctx, model.User{Email: "other@example.test", DisplayName: "other", Status: model.StatusActive})
		if err != nil {
			return err
		}
		other = u.ID
		_, err = as.Memberships().Create(f.ctx, model.Membership{UserID: u.ID, TargetTenantID: f.tenant, Role: RoleViewer})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	holds := WithScopedGrants(grantTo{other: true})
	for _, tc := range []struct {
		name        string
		authorizer  *Authorizer
		want, doubt bool
	}{
		{"nobody else holds the permission", NewAuthorizer(nil), true, false},
		{"somebody else holds it", NewAuthorizer(nil, holds), false, false},
		{"a rule refuses whoever else holds it", NewAuthorizer(refuseAs{other, ClassPolicy}, holds), true, false},
		{"a rule failed for whoever else holds it", NewAuthorizer(refuseAs{other, ClassInvariant}, holds), false, true},
		{"the policy cannot be evaluated", NewAuthorizer(brokenPolicy{}, holds), false, true},
	} {
		approvers := Approvers{Authenticator: f.a, Authorizer: tc.authorizer, Permission: approvePermission}
		if got, err := approvers.NobodyBesides(f.ctx, f.tenant, f.user.ID); got != tc.want || (err != nil) != tc.doubt {
			t.Errorf("%s: NobodyBesides = %t, %v; want %t, a doubt: %t", tc.name, got, err, tc.want, tc.doubt)
		}
	}
}

// Whoever a rule failed for is refused and may still be an approver, by their permission or by the
// group that is asked, so the count takes them in: one that left them out would ask for fewer
// approvals, or for none. Whoever a rule refuses is not counted.
func TestAFailedRuleDoesNotLowerTheCount(t *testing.T) {
	f := newPrincipalEvidenceFixture(t)
	f.addGroup(f.tenant, "administrators", RoleAdmin, true) // the fixture's person
	asked := f.addGroup(f.tenant, "On call", "", true).ID.String()
	people := map[string]model.ID{}
	for _, name := range []string{"holder", "in the group"} {
		if err := f.raw.AuthMutate(f.ctx, func(as store.AuthScope) error {
			u, err := as.Users().Create(f.ctx, model.User{Email: name[:2] + "@example.test", DisplayName: name, Status: model.StatusActive})
			if err != nil {
				return err
			}
			people[name] = u.ID
			if _, err := as.Memberships().Create(f.ctx, model.Membership{UserID: u.ID, TargetTenantID: f.tenant, Role: RoleViewer}); err != nil {
				return err
			}
			if name == "in the group" {
				_, err = as.GroupMembers().Create(f.ctx, model.UserGroupMember{GroupID: model.ID(asked), UserID: u.ID})
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	holds := WithScopedGrants(grantTo{people["holder"]: true})
	for _, tc := range []struct {
		person, group string
		class         DecisionClass
		want          int64 // besides the fixture's person
	}{
		{"holder", "", ClassPolicy, 0},
		{"holder", "", ClassInvariant, 1},
		{"in the group", asked, ClassPolicy, 1},
		{"in the group", asked, ClassInvariant, 2},
	} {
		approvers := Approvers{Authenticator: f.a, Authorizer: NewAuthorizer(refuseAs{people[tc.person], tc.class}, holds), Permission: approvePermission, Group: tc.group}
		if n, err := approvers.Besides(f.ctx, f.tenant, f.user.ID); err != nil || n != tc.want {
			t.Errorf("%s, class %d: besides = %d (%v), want %d", tc.person, tc.class, n, err, tc.want)
		}
		if n, err := approvers.Count(f.ctx, f.tenant); err != nil || n != tc.want+1 {
			t.Errorf("%s, class %d: count = %d (%v), want %d", tc.person, tc.class, n, err, tc.want+1)
		}
		// They cannot approve while the rule fails, so nobody is told that they can.
		if can, _, err := approvers.People(f.ctx, f.tenant); err != nil || slices.ContainsFunc(can, func(p Principal) bool { return p.UserID == people[tc.person] }) {
			t.Errorf("%s, class %d: people = %v (%v), want them left out", tc.person, tc.class, can, err)
		}
	}
}

// A policy that cannot be evaluated is no count: too few people would ask for fewer approvals.
func TestApproversAreNotCountedWhileThePolicyCannotBeEvaluated(t *testing.T) {
	f := newPrincipalEvidenceFixture(t)
	f.addGroup(f.tenant, "administrators", RoleAdmin, true)
	approvers := Approvers{Authenticator: f.a, Authorizer: NewAuthorizer(brokenPolicy{}), Permission: approvePermission}
	if n, err := approvers.Besides(f.ctx, f.tenant, model.NewID()); err == nil {
		t.Fatalf("besides = %d, want an error", n)
	}
	if people, undecided, err := approvers.People(f.ctx, f.tenant); err != nil || !undecided || len(people) != 0 {
		t.Fatalf("people = %v (undecided %v, err %v), want nobody and undecided", people, undecided, err)
	}
}

func TestIsPersonActing(t *testing.T) {
	f := newPrincipalEvidenceFixture(t)
	asking, err := f.a.Authenticate(f.ctx, f.sessRaw)
	if err != nil {
		t.Fatal(err)
	}
	if !asking.IsPersonActing() {
		t.Error("a person's own session does not count as the person acting")
	}
	for name, p := range map[string]Principal{
		"an account-less token": {Kind: KindToken, CredID: "t1"},
		"an agent":              {UserID: asking.UserID, AgentIdentity: "agent-7"},
		"a session":             {UserID: asking.UserID, SessionIdentity: "ses_1"},
		"a supervised run":      {UserID: asking.UserID, SessionRunRef: "run_1"},
	} {
		if p.IsPersonActing() {
			t.Errorf("%s counts as the person acting", name)
		}
	}
}
