// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skills

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The skills retirement step. When a tenant removes an account, this step removes the
// assignments that give skills to that person, each with the audit event a removal
// records; assignments to a folder, an agent or anyone else are untouched, and so is
// every catalog row the person wrote. The step's transaction first pins the tenant's
// authorization epoch and the account's authority version the pass read, so a pass that
// read before a lift or a new offboard conflicts and changes nothing.

const retirementModule = "skills"

var retirementCovers = []string{string(AssignmentKind) + "." + ColTargetID}

// RetirementStep returns the skills retirement step over the tables data reaches. data is
// asked at each retirement, so the module or a registry placeholder hands over the handle
// it is given after construction (api.DataConsumer). A nil handle fails the step.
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
		return auth.RetirementOutcome{}, errors.New("skills: the retirement step has no data handle")
	}
	var out auth.RetirementOutcome
	err := data.Mutate(ctx, req.Tenant, func(sc store.Scope) error {
		out = auth.RetirementOutcome{}
		fact, err := auth.PinRetirement(ctx, sc, req)
		if err != nil {
			return err
		}
		if err := retireUserAssignments(ctx, sc, req.User); err != nil {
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

// retireUserAssignments removes the assignments whose target is user, and records each
// removal in the ledger as the system's.
func retireUserAssignments(ctx context.Context, sc store.Scope, user model.ID) error {
	repo, err := sc.Ext(AssignmentKind)
	if err != nil {
		return err
	}
	named, _, err := auth.RowsNaming(ctx, repo, PdeclAssignmentTarget, ColTargetID, user,
		model.Filter{Column: ColTargetKind, Op: model.OpEq, Value: TargetUser})
	if err != nil {
		return err
	}
	for _, rec := range named {
		id := model.ID(rec.String(model.ColID))
		if err := repo.Delete(ctx, id); err != nil {
			return err
		}
		if _, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: "skills.assignment.retire", TargetKind: AssignmentKind, TargetID: id,
			Meta: map[string]any{
				"pack_id": rec.String("pack_id"), "revision_id": rec.String("revision_id"), "target_kind": TargetUser,
			},
		}); err != nil {
			return err
		}
	}
	return nil
}
