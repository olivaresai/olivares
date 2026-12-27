// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	knowledgeschema "github.com/olivaresai/olivares/modules/schema/knowledge"
	"github.com/olivaresai/olivares/modules/sessions"
)

// What every edition does with the records the compliance module stores, at the
// composition root. The module is part of Olivares AI Business, and
// the Community export withholds it; its stored records stay, and every edition honors
// them through modules/schema/compliance (set.complianceRecords, bound to the store by
// boot): a stored legal hold vetoes the knowledge deletes, a registered folder's edit and
// the retirement of the account it names, and a restore applies again every erasure the
// restored store predates (cmd_dr.go replayErasures), whichever build serves it.

// holdChecker reads the stored legal holds: the stored records in every edition, and the
// compliance module where the build carries it.
type holdChecker interface {
	CheckHold(ctx context.Context, tenant model.TenantID, sub complianceschema.HoldSubject) (complianceschema.HoldDecision, error)
}

type scopedHoldChecker interface {
	CheckHoldsInScope(ctx context.Context, sc store.Scope, subs []complianceschema.HoldSubject) ([]complianceschema.HoldDecision, error)
}

// complianceHoldGate bridges the knowledge.HoldGate seam to the stored legal holds
// : tenant-wide + class + subject holds evaluated in ONE call, the single
// §4 matching rule. The mapping is field-for-field (ids/matter/scope, never content);
// an error PROPAGATES as-is so knowledge renders its 503 deny — it is NEVER swallowed
// into held=false (a hold that cannot be ruled out blocks the destruction, the safe
// direction). Neither module imports the other; the composition root owns the glue.
type complianceHoldGate struct{ m holdChecker }

var _ knowledgeschema.HoldGate = complianceHoldGate{}
var _ knowledgeschema.ScopedHoldGate = complianceHoldGate{}

func (g complianceHoldGate) Check(ctx context.Context, tenant model.TenantID, subjectKind, subjectRef, dataClass string) (bool, []knowledgeschema.HoldRef, error) {
	dec, err := g.m.CheckHold(ctx, tenant, complianceschema.HoldSubject{Kind: subjectKind, Ref: subjectRef, DataClass: dataClass})
	if err != nil {
		return false, nil, err
	}
	var holds []knowledgeschema.HoldRef
	for _, h := range dec.Holds {
		holds = append(holds, knowledgeschema.HoldRef{ID: h.ID, MatterRef: h.MatterRef, ScopeKind: h.ScopeKind})
	}
	return dec.Held, holds, nil
}

func (g complianceHoldGate) CheckInScope(ctx context.Context, sc store.Scope, queries []knowledgeschema.HoldQuery) ([]knowledgeschema.HoldVerdict, error) {
	if g.m == nil || sc == nil {
		return nil, errors.New("compliance: legal hold check unavailable")
	}
	scoped, ok := g.m.(scopedHoldChecker)
	if !ok {
		return nil, errors.New("compliance: scoped legal hold check unavailable")
	}
	subs := make([]complianceschema.HoldSubject, len(queries))
	for i, q := range queries {
		subs[i] = complianceschema.HoldSubject{
			Kind:      q.SubjectKind,
			Ref:       q.SubjectRef,
			DataClass: q.DataClass,
		}
	}
	decs, err := scoped.CheckHoldsInScope(ctx, sc, subs)
	if err != nil {
		return nil, err
	}
	out := make([]knowledgeschema.HoldVerdict, len(decs))
	for i, dec := range decs {
		out[i].Held = dec.Held
		if len(dec.Holds) != 0 {
			out[i].Holds = make([]knowledgeschema.HoldRef, len(dec.Holds))
			for j, h := range dec.Holds {
				out[i].Holds[j] = knowledgeschema.HoldRef{ID: h.ID, MatterRef: h.MatterRef, ScopeKind: h.ScopeKind}
			}
		}
	}
	return out, nil
}

// sessionsHoldGate bridges the sessions.HoldGate seam to the same stored holds: a
// registered folder is the subject ("workspace", workspace_ref). An error propagates
// so the folder edit is refused (fail closed).
type sessionsHoldGate struct{ m holdChecker }

var _ sessions.HoldGate = sessionsHoldGate{}
var _ sessions.ScopedHoldGate = sessionsHoldGate{}

func (g sessionsHoldGate) Check(ctx context.Context, tenant model.TenantID, subjectKind, subjectRef string) (bool, error) {
	dec, err := g.m.CheckHold(ctx, tenant, complianceschema.HoldSubject{Kind: subjectKind, Ref: subjectRef})
	return dec.Held, err
}

func (g sessionsHoldGate) CheckInScope(ctx context.Context, sc store.Scope, subjectKind string, subjectRefs []string) ([]bool, error) {
	scoped, ok := g.m.(scopedHoldChecker)
	if !ok {
		return nil, errors.New("compliance: scoped legal hold check unavailable")
	}
	subs := make([]complianceschema.HoldSubject, len(subjectRefs))
	for i, ref := range subjectRefs {
		subs[i] = complianceschema.HoldSubject{Kind: subjectKind, Ref: ref}
	}
	decs, err := scoped.CheckHoldsInScope(ctx, sc, subs)
	if err != nil {
		return nil, err
	}
	held := make([]bool, len(decs))
	for i, dec := range decs {
		held[i] = dec.Held
	}
	return held, nil
}

// warnStoredPurgeSchedules runs at a Community boot in place of the sweep loop. Retention
// schedules are Business (docs/editions.md): Community applies none, so a purge schedule a
// Business engine stored and enabled destroys nothing here, and the operator is told once.
func warnStoredPurgeSchedules(ctx context.Context, st store.Store, records *complianceschema.Records, log *slog.Logger) {
	if records == nil {
		return // this composition holds no stored records
	}
	tenants, err := servedWorkTenants(ctx, st)
	if err != nil {
		log.Warn("retention: could not list the organizations to check for stored purge schedules", "err", err)
		return
	}
	stored := 0
	for _, t := range tenants {
		n, err := records.StoredPurgeSchedules(ctx, t)
		if err != nil {
			log.Warn("retention: could not read the stored purge schedules", "tenant", t.String(), "err", err)
			continue
		}
		stored += n
	}
	if stored > 0 {
		log.Warn("retention: stored purge schedules are not applied in Community, so nothing is purged; retention schedules require Olivares AI Business", "schedules", stored)
	}
}
