// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk"
)

// Approvers answers who could approve something in an organization: the people who hold the
// permission to decide it, whatever role or policy gives it to them. In most organizations
// they are its administrators; a custom role can hold the permission without administering
// anything, and that person approves too.
type Approvers struct {
	Authenticator *Authenticator
	Authorizer    *Authorizer
	Permission    Permission
	// Group is the directory group asked to decide as well, by its ID; empty asks none. Its
	// people approve beside those who hold the permission, whatever their role.
	Group string
}

var errApproversUndecided = errors.New("the policy that says who may approve could not be evaluated")

// People are the active people of tenant who may approve once any step-up is done: those who
// hold the permission and those of Group. A token and an agent decide nothing. undecided
// reports that the policy could not be evaluated for somebody, who is left out.
func (a Approvers) People(ctx context.Context, tenant model.TenantID) (people []Principal, undecided bool, err error) {
	people, undecided, _, err = a.people(ctx, tenant)
	return people, undecided, err
}

// people is People, and whether a rule failed for somebody who is left out (failed).
func (a Approvers) people(ctx context.Context, tenant model.TenantID) (people []Principal, undecided, failed bool, err error) {
	// Asking who may approve is nobody's act: it is not retained in the audit chain.
	ctx = WithAuthorizationRecording(ctx, nil)
	// shortcut: one pass over the tenant's people per question; a tenant with thousands of
	// members wants the answer cached for a few seconds.
	population, err := a.Authenticator.TenantPrincipals(ctx, tenant, AAL3)
	if err != nil {
		return nil, false, false, err
	}
	people = []Principal{}
	for _, p := range population {
		if p.Kind != KindUser || p.UserID.IsZero() {
			continue
		}
		holds, unknown, broken := a.holds(ctx, tenant, p)
		if holds || a.InGroup(ctx, tenant, p) {
			people = append(people, p)
			continue
		}
		undecided, failed = undecided || unknown, failed || broken
	}
	return people, undecided, failed, nil
}

// holds reports whether p holds the permission for the organization. A person placed in a
// department does not: they decide nothing for the organization. failed reports a refusal that
// is no answer about p: a role without the permission, a rule that refuses it and an account
// removed from the organization are answers, and what is left is a rule that failed. A forbid
// that fails is refused in the engine, so it is failed and not undecided.
func (a Approvers) holds(ctx context.Context, tenant model.TenantID, p Principal) (yes, undecided, failed bool) {
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return false, false, false
	}
	decision := a.Authorizer.Authorize(ctx, a.request(tenant, p))
	failed = !decision.Allow && !p.ExcludedFrom(tenant) && decision.Reason != ReasonRBACNotPermitted && decision.Class != ClassPolicy
	return decision.Allow, decision.Undecided(), failed
}

// InGroup reports whether p is one of the people of Group and no policy keeps them from
// approving. Being asked takes the place of a role that does not approve, and of nothing else:
// a rule that refuses the permission to this person still refuses it. A person placed in a
// department is asked as anybody else in the group.
func (a Approvers) InGroup(ctx context.Context, tenant model.TenantID, p Principal) bool {
	if a.Group == "" || !slices.Contains(p.GroupsIn(tenant), a.Group) || p.ExcludedFrom(tenant) {
		return false
	}
	if _, member := p.RoleIn(tenant); !member && !p.Superadmin {
		return false
	}
	ctx = WithAuthorizationRecording(ctx, nil)
	req := a.request(tenant, p).WithinConfinement()
	decision := a.Authorizer.Authorize(ctx, req)
	if decision.Allow || decision.Reason != ReasonRBACNotPermitted {
		return decision.Allow
	}
	_, refused := a.Authorizer.OverlayRefusal(ctx, req)
	return !refused
}

func (a Approvers) request(tenant model.TenantID, p Principal) Request {
	return Request{Principal: p, Tenant: tenant, Permission: a.Permission, Resource: ResourceFor(a.Permission), Purpose: sdk.PurposeCurrentWhatIf}
}

// Count is how many people could approve. It is an error when the policy could not be
// evaluated for somebody: a count that is too low would ask for fewer approvals than there are
// people to give.
func (a Approvers) Count(ctx context.Context, tenant model.TenantID) (int64, error) {
	return a.Besides(ctx, tenant, "")
}

// Besides is Count without person: how many people could approve what person asks for.
func (a Approvers) Besides(ctx context.Context, tenant model.TenantID, person model.ID) (int64, error) {
	people, undecided, err := a.People(ctx, tenant)
	if err != nil {
		return 0, err
	}
	if undecided {
		return 0, errApproversUndecided
	}
	var n int64
	for _, p := range people {
		if p.UserID != person {
			n++
		}
	}
	return n, nil
}

// NobodyBesides reports whether person is the only one who could approve, so nobody else could
// approve what they ask for. Besides counts who can approve now; this also asks whether that is
// the policies' answer, and is an error when a rule failed for somebody: they may be an approver.
func (a Approvers) NobodyBesides(ctx context.Context, tenant model.TenantID, person model.ID) (bool, error) {
	people, _, failed, err := a.people(ctx, tenant)
	if err != nil {
		return false, err
	}
	if failed {
		return false, errApproversUndecided
	}
	return !slices.ContainsFunc(people, func(p Principal) bool { return p.UserID != person }), nil
}

// IsPersonActing reports whether a person acts with this principal themself, by their session
// or their own token: it names their account, and no agent, session or single-purpose
// credential acts in their name.
func (p Principal) IsPersonActing() bool {
	return !p.UserID.IsZero() && !p.IsPurposeRestricted() && p.SessionIdentity == "" && p.SessionRunRef == "" && p.AgentIdentity == ""
}
