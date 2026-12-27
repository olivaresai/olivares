// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/governance"
)

// shipGate is the approval policy's door before every publication: a ship's
// push and each push, pull request, merge and issue comment. The tenant's own
// approval policies decide whether a person must review it, by the governed
// action ("gitpublish.push", "gitpublish.pull_request", "gitpublish.merge" or
// "gitpublish.issue_comment") and, where a policy asks for it, by what the
// publication changes: with none that governs it, it is granted; with one, the
// publication waits for a decision of another person (separation of duty is the
// approval service's, as for every approval) and an approved grant is spent
// once, under the ship's operation id, so a retry of the same ship re-obtains
// it and no other ship can use it. A publication whose changed paths cannot be
// read when a policy decides by them is refused, whoever would have to review it.
type shipGate struct {
	policy shipPolicy
	bridge shipBridge
}

type shipPolicy interface {
	ReviewPublication(ctx context.Context, tenant model.TenantID, p governance.Publication) (governance.PublicationReview, error)
}

type shipBridge interface {
	GateUnspentForChange(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef, planHash, reason, requestedBy string, change approvalcore.Change) (ref, status, boundHash string, err error)
	ConsumeApproval(ctx context.Context, tenant model.TenantID, ref, consumerID, policyVersion string) (granted, replay bool, err error)
}

func (g shipGate) Authorize(ctx context.Context, tenant model.TenantID, r gitpublish.GateRequest) (gitpublish.GateDecision, error) {
	review, err := g.policy.ReviewPublication(ctx, tenant, governance.Publication{
		Action: r.Action, SubjectKind: r.SubjectKind, SessionRef: r.SessionRef, LaunchedBy: r.LaunchedBy, Changes: r.Changes})
	if err != nil {
		return gitpublish.GateDecision{}, err
	}
	if review.Policy == "" && !r.RequireApproval {
		return gitpublish.GateDecision{State: gitpublish.GateGranted}, nil
	}
	plan, reason, class := r.PlanHash, r.Reason, review.Change
	if class.Class != "" {
		// An approval is for the change it showed: one asked before the change had a
		// class, or for another class or other paths, never covers this one.
		plan = hexSHA(strings.Join(append([]string{"olivares.gitpublish.change-class.v1", r.PlanHash, class.Class, strconv.Itoa(class.More)}, class.Paths...), "\x00"))
	}
	if class.More > 0 {
		reason += fmt.Sprintf(" The approval lists %d of the %d paths that give the change its class.", len(class.Paths), len(class.Paths)+class.More)
	}
	ref, status, _, err := g.bridge.GateUnspentForChange(ctx, tenant, r.Action, r.SubjectKind, r.SubjectRef, plan, reason, r.RequestedBy,
		approvalcore.Change{SessionRef: r.SessionRef, LaunchedBy: r.LaunchedBy, Class: class.Class, Paths: class.Paths})
	if err != nil {
		return gitpublish.GateDecision{}, err
	}
	switch status {
	case nbPending:
		return gitpublish.GateDecision{Ref: ref, State: gitpublish.GatePending}, nil
	case nbApproved:
		granted, replay, err := g.bridge.ConsumeApproval(ctx, tenant, ref, r.ConsumerID, "")
		if err != nil {
			return gitpublish.GateDecision{}, err
		}
		if granted && !replay {
			return gitpublish.GateDecision{Ref: ref, State: gitpublish.GateGranted}, nil
		}
	}
	// Rejected, canceled, expired, spent by another, no gate or an emergency
	// grant: none of them is a person's approval of this push.
	return gitpublish.GateDecision{Ref: ref, State: gitpublish.GateDenied}, nil
}
