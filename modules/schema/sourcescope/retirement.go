// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sourcescope

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The source-scoping retirement step. When a tenant removes an account, this step
// deletes every user-tree binding that names the account, allow and forbid alike,
// each with the audit event a delete records; bindings naming anyone else are
// untouched. A binding that was the last enabled allow of its source leaves the
// source unconfined, as the account's own delete would; its event says so, with
// the reason the delete path gives. The step's transaction first pins the tenant's
// authorization epoch and the account's authority version the pass read, so a pass
// that read before a lift or a new offboard conflicts and changes nothing.

const (
	retirementModule        = "sourcescope"
	listCap                 = 200
	policyAssignmentChanged = "an approval policy or DLP ruleset assignment changes (it decides how many approvals and which DLP rules a department or group gets)"
)

var retirementCovers = []string{string(BindingKind) + "." + ColScopeRef}

// RetirementStep returns the source-scoping retirement step over the tables data reaches.
// data is asked at each retirement, so the module or a registry placeholder hands over the
// handle it is given after construction (api.DataConsumer). A nil handle fails the step.
func RetirementStep(data func() api.ModuleData) auth.RetirementStep {
	return retirementStep{data: data}
}

// RetirementCovers returns the counted columns this module's step reads, as kind.column.
func RetirementCovers() []string { return append([]string(nil), retirementCovers...) }

type retirementStep struct{ data func() api.ModuleData }

// Module implements auth.RetirementStep.
func (s retirementStep) Module() string { return retirementModule }

// RetireUser implements auth.RetirementStep.
func (s retirementStep) RetireUser(ctx context.Context, req auth.RetirementRequest) (auth.RetirementOutcome, error) {
	var data api.ModuleData
	if s.data != nil {
		data = s.data()
	}
	if data == nil {
		return auth.RetirementOutcome{}, errors.New("sourcescope: the retirement step has no data handle")
	}
	var out auth.RetirementOutcome
	err := data.Mutate(ctx, req.Tenant, func(sc store.Scope) error {
		out = auth.RetirementOutcome{}
		fact, err := auth.PinRetirement(ctx, sc, req)
		if err != nil {
			return err
		}
		if err := retireUserBindings(ctx, sc, req.User); err != nil {
			return err
		}
		out.FactVersion = fact
		return nil
	})
	if err != nil {
		return auth.RetirementOutcome{}, err
	}
	return out, nil
}

func normalizeEffect(stored string) string {
	if stored == EffectForbid || stored == EffectRequire || stored == EffectDecline {
		return stored
	}
	return EffectAllow
}

func isPolicySource(sourceType string) bool {
	return sourceType == SourceApprovalPolicy || sourceType == SourceDLPRuleset
}

func isStandardsSource(sourceType string) bool {
	return sourceType == SourceInstructions || sourceType == SourceTemplate
}

func liftsEffect(effect string) bool { return effect == EffectForbid || effect == EffectDecline }

func classifyRetirementDelete(sourceType, effect string, enabled bool, otherEnabledAllows int) (bool, string) {
	if isPolicySource(sourceType) {
		return true, policyAssignmentChanged
	}
	if isStandardsSource(sourceType) {
		if enabled && !liftsEffect(normalizeEffect(effect)) {
			return true, "assigned standard removed (a department or group stops being given it)"
		}
		return false, ""
	}
	if !enabled {
		return false, ""
	}
	if normalizeEffect(effect) == EffectForbid {
		return true, "forbid deleted (a restriction removed)"
	}
	if otherEnabledAllows == 0 {
		return true, "last allow deleted (the source becomes global)"
	}
	return false, ""
}

func countOtherEnabledAllows(ctx context.Context, sc store.Scope, sourceType, sourceRef, excludeID string) (int, error) {
	repo, err := sc.Ext(BindingKind)
	if err != nil {
		return 0, err
	}
	var recs []model.Record
	err = store.WalkPages(ctx, repo.List, model.Query{
		Filters: []model.Filter{
			{Column: ColSourceType, Op: model.OpEq, Value: sourceType},
			{Column: ColSourceRef, Op: model.OpEq, Value: sourceRef},
		},
		Limit: listCap,
	}, store.UnboundedRows, func(rows []model.Record) error {
		recs = append(recs, rows...)
		return nil
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range recs {
		if !rec.Bool(ColEnabled) {
			continue
		}
		if rec.String(model.ColID) == excludeID || normalizeEffect(rec.String(ColEffect)) == EffectForbid {
			continue
		}
		n++
	}
	return n, nil
}

// retireUserBindings deletes the user-tree bindings whose scope reference names
// user, and records each delete in the ledger as the system's.
func retireUserBindings(ctx context.Context, sc store.Scope, user model.ID) error {
	repo, err := sc.Ext(BindingKind)
	if err != nil {
		return err
	}
	named, _, err := auth.RowsNaming(ctx, repo, PdeclBindingScopeRef, ColScopeRef, user, model.Filter{Column: ColScopeTree, Op: model.OpEq, Value: ScopeUser})
	if err != nil {
		return err
	}
	for _, rec := range named {
		id := rec.String(model.ColID)
		sourceType := rec.String(ColSourceType)
		sourceRef := rec.String(ColSourceRef)
		scopeTree := rec.String(ColScopeTree)
		effect := normalizeEffect(rec.String(ColEffect))
		enabled := rec.Bool(ColEnabled)

		otherAllows, err := countOtherEnabledAllows(ctx, sc, sourceType, sourceRef, id)
		if err != nil {
			return err
		}
		relaxing, reason := classifyRetirementDelete(sourceType, effect, enabled, otherAllows)
		if err := repo.Delete(ctx, model.ID(id)); err != nil {
			return err
		}
		meta := map[string]any{
			"source_type": sourceType, "source_ref": sourceRef, "scope_tree": scopeTree,
			"effect": effect, "enabled": enabled,
		}
		if relaxing {
			meta["posture_relaxed"] = reason
		}
		if _, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: "sourcescope.binding.retire", TargetKind: BindingKind, TargetID: model.ID(id),
			Meta: meta,
		}); err != nil {
			return err
		}
	}
	return nil
}
