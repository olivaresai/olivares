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

// ScheduleLaunchCredentialPurpose marks the credential the engine mints for the owner of a
// recurring session schedule when the schedule starts a session with nobody signed in. It is
// the sibling of AgentLaunchCredentialPurpose: the same token row, issued only by a locally
// authenticated SYSTEM path, its secret discarded at issue, never an HTTP bearer (authToken
// refuses every purpose it does not name) and never a queued credential
// (RevalidateQueuedCredential refuses every purpose). It differs in its subject: it acts for a
// person, so every time it is read it is rebuilt from that person's account as it is then
// (scheduleLaunchPrincipal), and it ends when their rights end, as their own sign-in does.
const ScheduleLaunchCredentialPurpose = "schedule-launch"

// ScheduleLaunchSpec is the server-derived input of one scheduled start: the schedule, its
// owner, the run it starts and the worker (cluster node) that starts it.
type ScheduleLaunchSpec struct {
	Tenant       model.TenantID
	OwnerUserID  model.ID
	RunRef       string
	ScheduleRef  string
	ScheduleName string
	Node         string
}

// IssueScheduleLaunchCredential mints the credential one scheduled start launches its session
// with, and returns its principal: the owner's present rights in the schedule's tenant, at base
// assurance, bound to the one run. Only a locally authenticated SYSTEM path may call it (the
// schedule worker, after every check of the start passed). The issue is refused when the owner
// holds no role in the tenant, is not active, or is suspended or offboarded there. It is
// recorded in the signed ledger as a scheduled start on behalf of the owner.
func (a *Authenticator) IssueScheduleLaunchCredential(ctx context.Context, actor Principal, spec ScheduleLaunchSpec) (Principal, error) {
	if !actor.IsSystemOperator() {
		return Principal{}, ErrRoleCeiling
	}
	if spec.Tenant.IsZero() || spec.Tenant.IsSystem() || spec.OwnerUserID.IsZero() ||
		strings.TrimSpace(spec.RunRef) == "" || containsSealControl(spec.RunRef) ||
		strings.TrimSpace(spec.ScheduleRef) == "" || containsSealControl(spec.ScheduleRef) {
		return Principal{}, ErrUnauthenticated
	}
	cred, err := NewCredential(PrefixToken)
	if err != nil {
		return Principal{}, err
	}
	var p Principal
	err = a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		grants, _, _, err := loadGrants(ctx, as, spec.OwnerUserID, false)
		if err != nil {
			return err
		}
		role, ok := grants[spec.Tenant]
		if !ok || !IsRole(role) {
			return ErrUnauthenticated
		}
		expires := model.NewTimestamp(a.clock.Now().Time().Add(sessionCredentialTTL))
		row, err := as.Tokens().Create(ctx, model.APIToken{
			Name: "schedule-launch:" + spec.RunRef, Selector: cred.Selector, SecretHash: cred.SecretHash,
			UserID: spec.OwnerUserID, BoundTenantID: spec.Tenant, Role: role, ExpiresAt: &expires,
			Purpose: ScheduleLaunchCredentialPurpose, SessionRunRef: spec.RunRef,
		})
		if err != nil {
			return err
		}
		if p, ok, err = a.scheduleLaunchPrincipal(ctx, as, row); err != nil {
			return err
		} else if !ok {
			return ErrUnauthenticated
		}
		p = p.withCredentialRef(row.Version)
		return metaAudit(ctx, as, actor, "schedule_launch_credential.issue", "core.api_token", row.ID, map[string]any{
			"purpose": ScheduleLaunchCredentialPurpose, "started_by": "schedule",
			"on_behalf_of": spec.OwnerUserID.String(), "tenant_id": spec.Tenant.String(),
			"schedule_ref": spec.ScheduleRef, "schedule_name": spec.ScheduleName,
			"run_ref": spec.RunRef, "worker": spec.Node,
		})
	})
	if err != nil {
		return Principal{}, err
	}
	return p, nil
}

// RevokeScheduleLaunchCredentials revokes the schedule-launch credentials of one run, when the
// run ends, so none outlives it. A run without one is not an error.
func (a *Authenticator) RevokeScheduleLaunchCredentials(ctx context.Context, tenant model.TenantID, runRef string) error {
	if tenant.IsZero() || strings.TrimSpace(runRef) == "" {
		return nil
	}
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, err := drainList(ctx, as.Tokens().List, model.Query{Filters: []model.Filter{
			{Column: "bound_tenant_id", Op: model.OpEq, Value: tenant.String()},
			{Column: "purpose", Op: model.OpEq, Value: ScheduleLaunchCredentialPurpose},
			{Column: "session_run_ref", Op: model.OpEq, Value: runRef},
		}})
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Revoked {
				continue
			}
			row.Revoked = true
			if _, err := as.Tokens().Update(ctx, row); err != nil {
				return err
			}
		}
		return nil
	})
}

// scheduleLaunchPrincipal rebuilds the principal of a schedule-launch row from the owner's
// account as it is now, the way principalFromSession rebuilds a person's sign-in: an active
// account, the role, groups and department the person holds in the row's one tenant today, and
// their standing there (suspended or offboarded refuses). Nothing is frozen at issue: a person
// demoted, confined elsewhere, suspended or removed since gets the narrower principal or none.
// It never carries system administration (a superadmin owner gets only their tenant role), its
// assurance is base (AAL1: no step-up is ever satisfied by it), and it is bound to its run.
func (a *Authenticator) scheduleLaunchPrincipal(ctx context.Context, as store.AuthScope, t model.APIToken) (Principal, bool, error) {
	if t.Purpose != ScheduleLaunchCredentialPurpose || t.IsSuperadmin || t.UserID.IsZero() ||
		t.BoundTenantID.IsZero() || t.BoundTenantID.IsSystem() || t.ExpiresAt == nil || t.SessionRunRef == "" ||
		t.Scope != "" || !t.ParentTokenID.IsZero() || t.Audience != "" || !t.ActAsUserID.IsZero() || t.AgentRef != "" ||
		t.SessionRef != "" || !t.WorkspaceID.IsZero() || t.SessionFence != 0 || t.GroupDerivedRole {
		return Principal{}, false, nil
	}
	u, err := as.Users().Get(ctx, t.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return Principal{}, false, nil
	}
	if err != nil {
		return Principal{}, false, err
	}
	if u.Status != model.StatusActive || u.DeletedAt != nil {
		return Principal{}, false, nil
	}
	grants, groups, confined, err := loadGrants(ctx, as, u.ID, false)
	if err != nil {
		return Principal{}, false, err
	}
	role, ok := grants[t.BoundTenantID]
	if !ok || !IsRole(role) {
		return Principal{}, false, nil
	}
	standing, err := loadStanding(ctx, as, u.ID, "")
	if err != nil {
		return Principal{}, false, err
	}
	if _, excluded := standing.excluded[t.BoundTenantID]; excluded {
		return Principal{}, false, nil
	}
	p := newPrincipal(KindToken, u.ID, t.ID, false, u.DisplayName, grants, groups).
		withConfinements(confined).withStanding(standing).withSessionScope(t.BoundTenantID)
	p.Email = u.Email
	p.PasswordChangeRequired = u.PasswordChangeRequired
	p.AAL = AAL1
	p.scheduleLaunchRun = t.SessionRunRef
	return p, true, nil
}

// ScheduleLaunchRun is the run a schedule-launch principal was issued for, or "" for any
// other principal.
func (p Principal) ScheduleLaunchRun() string { return p.scheduleLaunchRun }
