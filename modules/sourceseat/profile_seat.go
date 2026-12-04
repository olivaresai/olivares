// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package sourceseat retires, at the upgrade, the source-scoping bindings that shared one
// person's subscription seat between people. It sits beside modules/sourcescope so every
// edition carries the upgrade rule without carrying source-binding authoring: a server that
// holds bindings written earlier disables the shared ones on start, and a node whose
// assignments module never ran sees store.ErrUnknownEntity and does nothing.
package sourceseat

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	bindingKind model.Kind = "sourcescope.binding"

	colSourceType = "source_type"
	colSourceRef  = "source_ref"
	colScopeTree  = "scope_tree"
	colScopeRef   = "scope_ref"
	colEnabled    = "enabled"
	colEffect     = "effect"

	sourceProfile = "profile"
	scopeUser     = "user"

	effectAllow   = "allow"
	effectForbid  = "forbid"
	effectRequire = "require"
	effectDecline = "decline"

	listCap = 1000

	// auditSeatRetire is the audit action of one assignment the upgrade retired.
	auditSeatRetire = "sourcescope.binding.seat_retired"

	lastAllowDisabledReason = "last allow disabled (the source becomes global)"
)

// SeatSubject is one subject an assignment of a subscription seat named: a person
// (ScopeTree "user"), a group, a department, a role, an agent or a session.
type SeatSubject struct {
	ScopeTree string
	ScopeRef  string
}

// RetireSeatSharing is the upgrade of a subscription seat assigned to several people. In sc,
// the caller's transaction, it keeps the enabled allow assignments of the profile profileRef
// that give it to owner, the person whose login it holds; with no owner, it keeps a lone
// assignment to one person, which shares nothing. Every other enabled allow assignment is
// disabled (the row stays, for the record) with one audit entry each, and the subjects they
// named are returned. A forbid is left as it is. With apply false nothing is written: the
// caller learns which people the write will name, to pin their standing before it writes.
func RetireSeatSharing(ctx context.Context, sc store.Scope, profileRef, owner string, apply bool) ([]SeatSubject, error) {
	rows, err := allExt(ctx, sc, bindingKind, eq(colSourceType, sourceProfile), eq(colSourceRef, profileRef))
	if errors.Is(err, store.ErrUnknownEntity) {
		return nil, nil // a node whose assignments module does not run holds none
	}
	if err != nil {
		return nil, err
	}
	var allows []model.Record
	for _, rec := range rows {
		if rec.Bool(colEnabled) && normalizeEffect(rec.String(colEffect)) != effectForbid {
			allows = append(allows, rec)
		}
	}
	keep := func(rec model.Record) bool {
		if rec.String(colScopeTree) != scopeUser {
			return false
		}
		if owner != "" {
			return rec.String(colScopeRef) == owner
		}
		return len(allows) == 1
	}
	repo, err := sc.Ext(bindingKind)
	if err != nil {
		return nil, err
	}
	var retired []SeatSubject
	seen := map[SeatSubject]bool{}
	for _, rec := range allows {
		if keep(rec) {
			continue
		}
		subject := SeatSubject{ScopeTree: rec.String(colScopeTree), ScopeRef: rec.String(colScopeRef)}
		if !seen[subject] {
			seen[subject] = true
			retired = append(retired, subject)
		}
		if !apply {
			continue
		}
		// The upgrade carries out a decision already made (a seat is one person's), so it
		// records the classifier's verdict on its audit entry instead of waiting for a second
		// principal, as the retirement of a removed person's assignments does.
		otherAllows, err := countOtherEnabledAllows(ctx, sc, sourceProfile, profileRef, rec.String(model.ColID))
		if err != nil {
			return nil, err
		}
		relaxing, reason := classifySeatDisable(otherAllows)
		rec[colEnabled] = false
		if _, err := repo.Update(ctx, rec); err != nil {
			return nil, err
		}
		meta := map[string]any{
			"source_type": sourceProfile, "source_ref": profileRef,
			"scope_tree": subject.ScopeTree, "scope_ref": subject.ScopeRef,
			"reason": "a subscription seat is one person's",
		}
		if relaxing {
			meta["posture_relaxed"] = reason
		}
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: auditSeatRetire, TargetKind: bindingKind, TargetID: model.ID(rec.String(model.ColID)),
			Meta: meta,
		})
		if err != nil {
			return nil, err
		}
		if event.Seq == 0 {
			return nil, errors.New("sourceseat: the retirement of a seat assignment was not recorded")
		}
	}
	return retired, nil
}

func eq(col, val string) model.Filter {
	return model.Filter{Column: col, Op: model.OpEq, Value: val}
}

func normalizeEffect(stored string) string {
	if stored == effectForbid || stored == effectRequire || stored == effectDecline {
		return stored
	}
	return effectAllow
}

func allExt(ctx context.Context, sc store.Scope, kind model.Kind, filters ...model.Filter) ([]model.Record, error) {
	repo, err := sc.Ext(kind)
	if err != nil {
		return nil, err
	}
	var out []model.Record
	err = store.WalkPages(ctx, repo.List, model.Query{Filters: filters, Limit: listCap}, store.UnboundedRows, func(rows []model.Record) error {
		out = append(out, rows...)
		return nil
	})
	return out, err
}

func countOtherEnabledAllows(ctx context.Context, sc store.Scope, sourceType, sourceRef, excludeID string) (int, error) {
	rows, err := allExt(ctx, sc, bindingKind, eq(colSourceType, sourceType), eq(colSourceRef, sourceRef))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range rows {
		if !rec.Bool(colEnabled) || rec.String(model.ColID) == excludeID || normalizeEffect(rec.String(colEffect)) == effectForbid {
			continue
		}
		n++
	}
	return n, nil
}

func classifySeatDisable(otherEnabledAllows int) (bool, string) {
	if otherEnabledAllows == 0 {
		return true, lastAllowDisabledReason
	}
	return false, ""
}
