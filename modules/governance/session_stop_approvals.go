// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"slices"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// CancelSessionApprovals closes pending work and session allowances when a session stops.
// Governance controls are retained by the same rule as an estate stop. The
// trusted composition root supplies the session identities and audit actor.
func (m *Module) CancelSessionApprovals(ctx context.Context, tenant model.TenantID, sessionRefs []string, actor, actorKind string) error {
	_, err := m.closeSessionApprovals(ctx, tenant, sessionRefs, actor, actorKind, false)
	return err
}

// CutSessionApprovals is CancelSessionApprovals for a session whose engine stops or died:
// it closes the same requests and allowances, records that the restart closed those requests,
// and reports how many were still waiting for a person, so the engine can say so.
func (m *Module) CutSessionApprovals(ctx context.Context, tenant model.TenantID, sessionRefs []string, actor, actorKind string) (int, error) {
	return m.closeSessionApprovals(ctx, tenant, sessionRefs, actor, actorKind, true)
}

// closedByRestartRefusal answers a decision on a request a restart closed.
const closedByRestartRefusal = "the server restarted while this request waited, so it was closed and the call did not run; the session asks again if it still needs it"

// CutApproval records that a restart closed the request ref, and reports whether it had no
// answer. A call that dies before the engine closes its request withdraws it by itself: the
// request is then canceled already, and only the cause is added.
func (m *Module) CutApproval(ctx context.Context, tenant model.TenantID, ref, actor, actorKind string) (bool, error) {
	ctx = api.DetachRequestContext(ctx)
	var closed *approvalDTO
	cut := false
	err := m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
		closed, cut = nil, false
		now := m.clock.Now()
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(ref))
		if err != nil {
			return err
		}
		status := effectiveStatus(rec, now)
		if !ksSessionRequest(rec) || status != statusPending && status != statusCanceled {
			return nil
		}
		cut = true
		if rec.Bool(colClosedByRestart) {
			return nil
		}
		rec[colClosedByRestart] = true
		if status == statusPending {
			rec[colStatus], rec[colDecidedAt] = statusCanceled, now.String()
		}
		if rec, err = repo.Update(ctx, rec); err != nil {
			return err
		}
		if _, err = sc.Audit().Append(ctx, model.AuditDraft{Actor: actor, ActorKind: actorKind, Action: "governance.approval.cancel", TargetKind: approvalKind, TargetID: model.ID(ref), Meta: map[string]any{colClosedByRestart: true}}); err != nil {
			return err
		}
		policies, err := m.approvalPolicies(ctx, sc, approvalPolicySubject(rec))
		if err != nil {
			return err
		}
		if status == statusPending {
			dto := toApprovalDTO(rec, now, liveRiskTier(policies, rec))
			closed = &dto
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	if closed != nil {
		m.emitApprovalResolved(ctx, tenant, *closed)
	}
	return cut, nil
}

func (m *Module) closeSessionApprovals(ctx context.Context, tenant model.TenantID, sessionRefs []string, actor, actorKind string, byRestart bool) (int, error) {
	if len(sessionRefs) == 0 {
		return 0, nil
	}
	ctx = api.DetachRequestContext(ctx)
	var closed []approvalDTO
	waiting := 0
	var cause map[string]any
	if byRestart {
		cause = map[string]any{colClosedByRestart: true}
	}
	err := m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
		closed, waiting = nil, 0
		now := m.clock.Now()
		ids, err := m.cancelPendingApprovals(ctx, sc, now, true, byRestart, func(rec model.Record) bool {
			return slices.Contains(sessionRefs, rec.String(colApprovalSessionRef)) && ksSessionRequest(rec)
		})
		if err != nil {
			return err
		}
		waiting = len(ids)
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		for _, sid := range sessionRefs {
			grants, err := listAll(ctx, repo, eq(colApprovalSessionRef, sid), eq(colStatus, statusApproved), eq(colSessionScopeAllowed, true))
			if err != nil {
				return err
			}
			for _, grant := range grants {
				if !ksSessionRequest(grant) {
					continue
				}
				allowed, err := sessionDecisionsAllow(ctx, sc, model.ID(grant.String(model.ColID)))
				if err != nil {
					return err
				}
				if !allowed {
					continue
				}
				grant[colStatus], grant[colDecidedAt] = statusCanceled, now.String()
				if _, err := repo.Update(ctx, grant); err != nil {
					return err
				}
				ids = append(ids, grant.String(model.ColID))
			}
		}
		for _, id := range ids {
			rec, err := repo.Get(ctx, model.ID(id))
			if err != nil {
				return err
			}
			if _, err = sc.Audit().Append(ctx, model.AuditDraft{Actor: actor, ActorKind: actorKind, Action: "governance.approval.cancel", TargetKind: approvalKind, TargetID: model.ID(id), Meta: cause}); err != nil {
				return err
			}
			policies, err := m.approvalPolicies(ctx, sc, approvalPolicySubject(rec))
			if err != nil {
				return err
			}
			closed = append(closed, toApprovalDTO(rec, now, liveRiskTier(policies, rec)))
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, approval := range closed {
		m.emitApprovalResolved(ctx, tenant, approval)
	}
	return waiting, nil
}
