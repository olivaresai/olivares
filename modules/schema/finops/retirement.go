// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package finops

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The FinOps retirement step. When a tenant removes an account, this step removes the
// spend limits that person set for themself, which nobody else decided and which name
// nobody else, and reports, by id, what the tenant itself must resolve:
//   - a policy whose spec names the account through a counted declaration (a
//     spend limit an administrator scoped to the account) blocks the retirement until
//     the tenant deletes it: the limit is the tenant's own spending decision;
//   - an attempt not yet terminal whose binding or target set names the account
//     blocks it until the attempt settles, is released or expires; a terminal
//     attempt holds nothing and is kept as the record of what happened;
//   - a stored policy whose kind the policy-kind registry does not know blocks it
//     too. The whole policy table is read for these, not only the kinds this
//     module writes.
// The step's transaction first pins the tenant's authorization epoch and the
// account's authority version the pass read, so a pass that read before a lift or
// a new offboard conflicts.

// RetirementStep returns the FinOps retirement step over the tables data reaches. data is
// asked at each retirement, so the module or a registry placeholder hands over the handle it
// is given after construction (api.DataConsumer). A nil handle fails the step.
func RetirementStep(data func() api.ModuleData) auth.RetirementStep {
	return retirementStep{data: data}
}

// RetirementCovers returns the counted columns the step reads, as kind.column.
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
		return auth.RetirementOutcome{}, errors.New("finops: the retirement step has no data handle")
	}
	var out auth.RetirementOutcome
	err := data.Mutate(ctx, req.Tenant, func(sc store.Scope) error {
		out = auth.RetirementOutcome{}
		fact, err := auth.PinRetirement(ctx, sc, req)
		if err != nil {
			return err
		}
		if err := removeSelfSetLimits(ctx, sc, req.User); err != nil {
			return err
		}
		policies, unknownPolicy, err := PoliciesNaming(ctx, sc, req.User)
		if err != nil {
			return err
		}
		attempts, unknownAttempt, err := attemptsNaming(ctx, sc, req.User)
		if err != nil {
			return err
		}
		out.Blocking = append(policies, attempts...)
		if unknownPolicy {
			out.UnknownKinds = append(out.UnknownKinds, string(corePolicyKind))
		}
		if unknownAttempt {
			out.UnknownKinds = append(out.UnknownKinds, string(AttemptKind))
		}
		out.FactVersion = fact
		return nil
	})
	if err != nil {
		return auth.RetirementOutcome{}, err
	}
	return out, nil
}

// retirementModule is the declared module name of this step.
const retirementModule = "finops"

// corePolicyKind is the core policy entity, whose spec this step reads.
const corePolicyKind model.Kind = "core.policy"

// policySpecDecl is the core policy spec's declaration: the variant the policy's
// kind selects from the policy-kind registry, read as the write seam reads it.
var PolicySpecDecl = model.Union("kind", model.PolicyKinds)

// retirementCovers are the counted columns this module's step reads.
var retirementCovers = []string{
	string(corePolicyKind) + ".spec",
	string(AttemptKind) + "." + ColAttemptBinding,
	string(AttemptKind) + "." + ColAttemptTargets,
}

// retirementAuditActor is who the spend-limit history names for a limit this step removed:
// the module, as its own rows in the audit chain name it.
const retirementAuditActor = "finops"

// removeSelfSetLimits deletes the spend limits user set for themself, each with its row in
// the spend-limit history, as every other removal of a limit leaves one.
func removeSelfSetLimits(ctx context.Context, sc store.Scope, user model.ID) error {
	type limit struct {
		policy model.Policy
		spec   StoredSpendLimitSpec
	}
	var own []limit
	q := model.Query{Filters: []model.Filter{{Column: "kind", Op: model.OpEq, Value: PolicyKindSelfSpendLimit}}, Limit: ListCap}
	for {
		rows, page, err := sc.Policies().List(ctx, q)
		if err != nil {
			return err
		}
		for _, p := range rows {
			raw, err := json.Marshal(p.Spec)
			if err != nil {
				return err
			}
			var spec StoredSpendLimitSpec
			// A spec that does not decode is not one this step may judge: PoliciesNaming
			// reads it after, and reports it.
			if json.Unmarshal(raw, &spec) == nil && spec.ScopeKey == "user:"+user.String() {
				own = append(own, limit{p, spec})
			}
		}
		if !page.HasMore || page.Cursor == "" {
			break
		}
		q.Cursor = page.Cursor
	}
	if len(own) == 0 {
		return nil
	}
	history, err := sc.Ext(SpendLimitAuditKind)
	if err != nil {
		return err
	}
	for _, l := range own {
		before := admission.SpendLimit{
			Type: "spend_limit", ID: "spl_" + l.policy.ID.String(),
			CreatedAt: l.policy.CreatedAt.String(), UpdatedAt: l.policy.UpdatedAt.String(),
			Scope:    admission.SpendLimitScope{Type: l.spec.ScopeType, UserID: l.spec.ScopeKey},
			Currency: "USD", Period: l.spec.Period,
		}
		if !l.spec.Unlimited {
			cents := strconv.FormatInt(l.spec.AmountMicroUSD/10_000, 10)
			before.Amount = &cents
		}
		state, err := json.Marshal(before)
		if err != nil {
			return err
		}
		if err := sc.Policies().Delete(ctx, l.policy.ID); err != nil {
			return err
		}
		if _, err := history.Create(ctx, model.Record{
			ColSpendAuditActor: retirementAuditActor, ColSpendAuditAction: "delete",
			ColSpendAuditLimitID: before.ID, ColSpendAuditBefore: string(state),
		}); err != nil {
			return err
		}
	}
	return nil
}

// attemptsNaming returns, as blocking references, the attempts not yet terminal
// whose binding or target set names user, and whether the attempt table holds a
// row whose kind no registry knows. A phase outside the closed vocabulary is not
// terminal.
func attemptsNaming(ctx context.Context, sc store.Scope, user model.ID) ([]string, bool, error) {
	repo, err := sc.Ext(AttemptKind)
	if err != nil {
		return nil, false, err
	}
	var (
		blocking []string
		unknown  bool
	)
	seen := map[string]bool{}
	for _, c := range []struct {
		column string
		decl   *model.ColumnDecl
	}{{ColAttemptBinding, pdeclAttemptBinding}, {ColAttemptTargets, pdeclAttemptTargets}} {
		named, u, err := auth.RowsNaming(ctx, repo, c.decl, c.column, user)
		if err != nil {
			return nil, false, err
		}
		unknown = unknown || u
		for _, rec := range named {
			id := rec.String(model.ColID)
			phase := AttemptPhase(rec.String(ColAttemptPhase))
			if seen[id] || (KnownPhase(phase) && !HeldPhase(phase)) {
				continue
			}
			seen[id] = true
			blocking = append(blocking, string(AttemptKind)+":"+id)
		}
	}
	return blocking, unknown, nil
}

// policiesNaming returns, as blocking references, the policies whose spec names
// user through a counted declaration, and whether the policy table holds a row
// whose kind the registry does not know. It reads every policy, whatever its kind,
// and prefers the stored spec text, which is what the write seam reads.
func PoliciesNaming(ctx context.Context, sc store.Scope, user model.ID) ([]string, bool, error) {
	var (
		blocking []string
		unknown  bool
	)
	check := func(id model.ID, kind string, spec any) error {
		if _, known := model.PolicyKinds.Variant(kind); !known {
			unknown = true
			return nil
		}
		rec := model.Record{"kind": kind}
		if spec != nil {
			rec["spec"] = spec
		}
		ids, err := PolicySpecDecl.CountedUserIDs(rec, "spec")
		if errors.Is(err, model.ErrUnknownKind) {
			unknown = true
			return nil
		}
		if err != nil {
			return err
		}
		for _, n := range ids {
			if n == user {
				blocking = append(blocking, string(corePolicyKind)+":"+id.String())
				break
			}
		}
		return nil
	}
	q := model.Query{Limit: ListCap}
	if snaps, ok := sc.Policies().(store.PolicySnapshotRepository); ok {
		for {
			rows, page, err := snaps.ListPolicySnapshots(ctx, q)
			if err != nil {
				return nil, false, err
			}
			for _, p := range rows {
				var spec any
				if p.Spec != nil {
					spec = *p.Spec
				}
				if err := check(p.ID, p.Kind, spec); err != nil {
					return nil, false, err
				}
			}
			if !page.HasMore || page.Cursor == "" {
				return blocking, unknown, nil
			}
			q.Cursor = page.Cursor
		}
	}
	for {
		rows, page, err := sc.Policies().List(ctx, q)
		if err != nil {
			return nil, false, err
		}
		for _, p := range rows {
			var spec any
			if p.Spec != nil {
				spec = p.Spec
			}
			if err := check(p.ID, p.Kind, spec); err != nil {
				return nil, false, err
			}
		}
		if !page.HasMore || page.Cursor == "" {
			return blocking, unknown, nil
		}
		q.Cursor = page.Cursor
	}
}
