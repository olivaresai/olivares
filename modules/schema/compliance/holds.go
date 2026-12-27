// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package compliance

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A stored legal hold (modules/compliance holds.go places and releases one) vetoes every
// destruction path in every edition: the knowledge deletes, a registered folder's edit,
// the retirement of the account it names and an erasure, the one a restore replays
// included. This file reads the stored holds; placing and releasing one is the module's.

// Hold scope, status and custody-event vocabularies (§1/§4).
const (
	HoldScopeTenant  = "tenant"
	HoldScopeClass   = "data_class"
	HoldScopeSubject = "subject"

	HoldStatusActive   = "active"
	HoldStatusReleased = "released"

	HoldEventSet              = "set"
	HoldEventNotDetached      = "not_detached"
	HoldEventReleaseRequested = "release_requested"
	HoldEventReleased         = "released"
)

// HoldSubject identifies what a caller wants to destroy/erase: an optional
// (kind, ref) subject pair and/or an optional §2 data-class id.
type HoldSubject struct {
	Kind      string // e.g. "user", "agent", "kb", "session" ("" if class-only)
	Ref       string
	DataClass string // §2 registry id ("" if subject-only)
}

// HoldRef identifies one covering hold — enough for a 423 body and a follow-up
// GET /holds/{id}; ids and references only, never content.
type HoldRef struct {
	ID        string `json:"id"`
	MatterRef string `json:"matter_ref"`
	ScopeKind string `json:"scope_kind"`
}

// HoldDecision is the gate's answer: whether ANY active hold covers the subject,
// and which (the Sedona both-must-clear rule: disposition proceeds only when no
// hold covers it).
type HoldDecision struct {
	Held  bool      `json:"held"`
	Holds []HoldRef `json:"holds,omitempty"`
}

// LockHolds takes the tenant's disposition lock in sc's transaction (store.DispositionLockKey),
// so the holds read after it stay the tenant's holds until the transaction ends: no hold is
// placed or released in between. A transaction that asks the holds and then destroys rows no
// preservation descriptor covers calls it before asking. A scope that cannot take the lock
// refuses (fail closed).
func LockHolds(ctx context.Context, sc store.Scope) error {
	locker, ok := sc.(store.TransactionLocker)
	if !ok {
		return errors.New("compliance: the legal holds cannot be locked in this transaction")
	}
	return locker.LockTransaction(ctx, store.DispositionLockKey(sc.Tenant()))
}

// EvalHolds runs the §4 matching rule against the tenant's ACTIVE holds inside an
// existing scope (shared by CheckHold, the HTTP face and the sweep's class check).
func EvalHolds(ctx context.Context, sc store.Scope, sub HoldSubject) (HoldDecision, error) {
	decs, err := EvalHoldsBatch(ctx, sc, []HoldSubject{sub})
	if err != nil {
		return HoldDecision{}, err
	}
	return decs[0], nil
}

// EvalHoldsBatch evaluates every subject in subs against one read of the
// tenant's active holds inside sc's transaction. Even an empty subs slice reads
// active holds so an unreadable hold table still fails closed.
func EvalHoldsBatch(ctx context.Context, sc store.Scope, subs []HoldSubject) ([]HoldDecision, error) {
	recs, err := ActiveHoldRows(ctx, sc)
	if err != nil {
		return nil, err
	}
	out := make([]HoldDecision, len(subs))
	for i, sub := range subs {
		for _, rec := range recs {
			if !holdCovers(rec, sub) {
				continue
			}
			out[i].Held = true
			out[i].Holds = append(out[i].Holds, holdRefOf(rec))
		}
	}
	return out, nil
}

// holdCovers is the ONE matching rule (§4): a tenant-scope hold covers everything;
// a data_class-scope hold covers the exact queried class; a subject-scope hold
// covers the exact (kind, ref) pair.
func holdCovers(rec model.Record, sub HoldSubject) bool {
	switch rec.String(ColLHScopeKind) {
	case HoldScopeTenant:
		return true
	case HoldScopeClass:
		return sub.DataClass != "" && rec.String(ColDataClass) == sub.DataClass
	case HoldScopeSubject:
		return sub.Kind != "" && rec.String(ColSubjectKind) == sub.Kind && rec.String(ColSubjectRef) == sub.Ref
	default:
		return false
	}
}

func holdRefOf(rec model.Record) HoldRef {
	return HoldRef{
		ID:        rec.String(model.ColID),
		MatterRef: rec.String(ColLHMatterRef),
		ScopeKind: rec.String(ColLHScopeKind),
	}
}

// ActiveHoldRows loads the tenant's ACTIVE holds (a small set) for the in-batch
// hold check. An active hold this rule cannot read (a subject hold without its
// subject, a class or a scope it does not know) is an error, never a hold that
// covers nothing: the caller denies.
func ActiveHoldRows(ctx context.Context, sc store.Scope) ([]model.Record, error) {
	repo, err := sc.Ext(LegalHoldKind)
	if err != nil {
		return nil, err
	}
	rows, err := listAll(ctx, repo, eq(ColStatus, HoldStatusActive))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		switch row.String(ColLHScopeKind) {
		case HoldScopeTenant:
		case HoldScopeSubject:
			if row.String(ColSubjectKind) == "" || row.String(ColSubjectRef) == "" {
				return nil, errors.New("compliance: incomplete active subject hold")
			}
		case HoldScopeClass:
			if _, known := DataClassByID[row.String(ColDataClass)]; !known {
				return nil, errors.New("compliance: unknown active hold class")
			}
		default:
			return nil, errors.New("compliance: unknown active hold scope")
		}
	}
	return rows, nil
}

// HoldSubjects are what a hold may name to cover the subject's erasure: the key binds
// every ciphertext for the subject, even when the request narrows its physical sweep
// to particular classes.
func (k SubjectKey) HoldSubjects() []HoldSubject {
	subjects := []HoldSubject{{Kind: string(SubjectKeyKind), Ref: k.ID.String()}}
	for _, ref := range k.Identifiers() {
		subjects = append(subjects, HoldSubject{Kind: k.Kind, Ref: ref})
	}
	for _, class := range AffectedClasses(k.Kind) {
		subjects = append(subjects, HoldSubject{DataClass: class})
	}
	return subjects
}

// ErasureHoldsIn answers, in sc's transaction, the active holds that cover the
// subject's erasure (HoldSubjects) or one of the request's classes.
func ErasureHoldsIn(ctx context.Context, sc store.Scope, key SubjectKey, classes []string) (HoldDecision, error) {
	rows, err := ActiveHoldRows(ctx, sc)
	if err != nil {
		return HoldDecision{}, err
	}
	subjects := key.HoldSubjects()
	for _, class := range classes {
		subjects = append(subjects, HoldSubject{DataClass: class})
	}
	var decision HoldDecision
	for _, row := range rows {
		for _, subject := range subjects {
			if holdCovers(row, subject) {
				decision.Held = true
				decision.Holds = append(decision.Holds, holdRefOf(row))
				break
			}
		}
	}
	return decision, nil
}

// ErasureHeld answers an ErasureHeldError when an active hold covers the subject's
// erasure or one of the request's classes, in sc's transaction.
func ErasureHeld(ctx context.Context, sc store.Scope, key SubjectKey, classes []string) error {
	decision, err := ErasureHoldsIn(ctx, sc, key, classes)
	if err != nil {
		return err
	}
	if decision.Held {
		return &ErasureHeldError{Holds: decision.Holds}
	}
	return nil
}
