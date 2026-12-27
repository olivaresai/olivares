// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package approvalcore

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance/effectgate"
)

// GateAndSpend asks for one act and spends the approval that releases it. It is the gate of
// an act that can be done again later, such as a rotation or a purge that is turned back on:
// a decision covers the act it was given for, and the next one opens an approval of its own.
// The approval is spent before the answer, so two requests can never share a decision, and
// an act that fails afterwards has used it.
//
// breakGlass says whether an active emergency grant may stand in for the approval. An
// approval that another request spent first, or that can no longer be spent, answers Expired:
// the approval itself still reads approved, and for this request it has lapsed.
func (b *Bridge) GateAndSpend(ctx context.Context, tenant model.TenantID, breakGlass bool, action, subjectKind, subjectRef, planHash, reason, requestedBy string) (ref, status, boundHash string, err error) {
	var bridge effectgate.Bridge = b
	if !breakGlass {
		bridge = withoutBreakGlass{b}
	}
	ans, err := effectgate.Gate(ctx, bridge, effectgate.GatedEffect{
		Tenant: tenant, Action: action, SubjectKind: subjectKind, SubjectRef: subjectRef,
		PlanHash: planHash, Reason: reason, RequestedBy: requestedBy, Spend: effectgate.SpendOnce,
	})
	if err != nil {
		return "", "", "", err
	}
	if ans.Status == Approved && ans.Outcome != effectgate.Allowed {
		return ans.Ref, Expired, ans.BoundHash, nil
	}
	return ans.Ref, ans.Status, ans.BoundHash, nil
}

// withoutBreakGlass is the bridge without its emergency path: an active grant never answers
// for an act that must have the second person.
type withoutBreakGlass struct{ *Bridge }

func (b withoutBreakGlass) GateUnspentForSession(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef, planHash, reason, requestedBy, _ string) (ref, status, boundHash string, err error) {
	return b.gateNoBreakGlass(ctx, tenant, ReuseUnspent, action, subjectKind, subjectRef, planHash, reason, requestedBy)
}
