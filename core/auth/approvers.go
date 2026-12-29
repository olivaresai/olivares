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
	people, _, undecided, err = a.people(ctx, tenant)
	return people, undecided, err
}

// people is People, and those who are left out because a rule failed for them (failed): whether
// they may approve is not known.
func (a Approvers) people(ctx context.Context, tenant model.TenantID) (people, failed []Principal, undecided bool, err error) {
	// Asking who may approve is nobody's act: it is not retained in the audit chain.
	ctx = WithAuthorizationRecording(ctx, nil)
	// shortcut: one pass over the tenant's people per question; a tenant with thousands of
	// members wants the answer cached for a few seconds.
	population, err := a.Authenticator.TenantPrincipals(ctx, tenant, AAL3)
	if err != nil {
		return nil, nil, false, err
	}
	people = []Principal{}
	for _, p := range population {
		if p.Kind != KindUser || p.UserID.IsZero() {
			continue
		}
		holds, unknown, broken := a.holds(ctx, tenant, p)
		if !holds && !broken {
			holds, broken = a.inGroup(ctx, tenant, p)
		}
		switch {
		case holds:
			people = append(people, p)
		case broken:
			failed = append(failed, p)
		}
		undecided = undecided || unknown
	}
	return people, failed, undecided, nil
}

// holds reports whether p holds the permission for the organization. A person placed in a
// department does not: they decide nothing for the organization. A forbid that fails is refused
// in the engine, so it is failed (ruleFailed) and not undecided.
func (a Approvers) holds(ctx context.Context, tenant model.TenantID, p Principal) (yes, undecided, failed bool) {
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return false, false, false
	}
	decision := a.Authorizer.Authorize(ctx, a.request(tenant, p))
	return decision.Allow, decision.Undecided(), !p.ExcludedFrom(tenant) && ruleFailed(decision)
}

// ruleFailed reports a refusal that is no answer about the person: a role without the permission
// and a rule that refuses it are answers, and what is left is a rule that failed.
func ruleFailed(d Decision) bool {
	return !d.Allow && d.Reason != ReasonRBACNotPermitted && d.Class != ClassPolicy
}

// InGroup reports whether p is one of the people of Group and no policy keeps them from
// approving. Being asked takes the place of a role that does not approve, and of nothing else:
// a rule that refuses the permission to this person still refuses it. A person placed in a
// department is asked as anybody else in the group.
func (a Approvers) InGroup(ctx context.Context, tenant model.TenantID, p Principal) bool {
	yes, _ := a.inGroup(ctx, tenant, p)
	return yes
}

// inGroup is InGroup, and whether it is no because a rule failed for p (failed).
func (a Approvers) inGroup(ctx context.Context, tenant model.TenantID, p Principal) (yes, failed bool) {
	if a.Group == "" || !slices.Contains(p.GroupsIn(tenant), a.Group) || p.ExcludedFrom(tenant) {
		return false, false
	}
	if _, member := p.RoleIn(tenant); !member && !p.Superadmin {
		return false, false
	}
	ctx = WithAuthorizationRecording(ctx, nil)
	req := a.request(tenant, p).WithinConfinement()
	decision := a.Authorizer.Authorize(ctx, req)
	if decision.Allow || decision.Reason != ReasonRBACNotPermitted {
		return decision.Allow, ruleFailed(decision)
	}
	refusal, refused := a.Authorizer.OverlayRefusal(ctx, req)
	return !refused, refused && ruleFailed(refusal)
}

func (a Approvers) request(tenant model.TenantID, p Principal) Request {
	return Request{Principal: p, Tenant: tenant, Permission: a.Permission, Resource: ResourceFor(a.Permission), Purpose: sdk.PurposeCurrentWhatIf}
}

// Count is how many people could approve. A count that is too low would ask for fewer approvals
// than there are people to give, or for none. So it is an error when the policy could not be
// evaluated for somebody, and it takes in whoever a rule failed for: they may be an approver, and
// an error would hold every request of the organization until that one rule is corrected.
func (a Approvers) Count(ctx context.Context, tenant model.TenantID) (int64, error) {
	return a.Besides(ctx, tenant, "")
}

// Besides is Count without person: how many people could approve what person asks for.
func (a Approvers) Besides(ctx context.Context, tenant model.TenantID, person model.ID) (int64, error) {
	people, failed, undecided, err := a.people(ctx, tenant)
	if err != nil {
		return 0, err
	}
	if undecided {
		return 0, errApproversUndecided
	}
	var n int64
	for _, p := range slices.Concat(people, failed) {
		if p.UserID != person {
			n++
		}
	}
	return n, nil
}

// NobodyBesides reports whether person is the only one who could approve, so nobody else could
// approve what they ask for. It is an error when a rule failed for somebody: they may be an
// approver.
func (a Approvers) NobodyBesides(ctx context.Context, tenant model.TenantID, person model.ID) (bool, error) {
	people, failed, undecided, err := a.people(ctx, tenant)
	if err != nil {
		return false, err
	}
	if undecided || len(failed) > 0 {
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
