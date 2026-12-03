// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"log/slog"
	"sort"
	"strings"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// newFinopsWiring constructs nothing in a Community build: the FinOps module (budgets, spend
// limits, spend analysis) is part of Olivares AI Business (EDITIONS.md U5), the Community
// export withholds it, and its namespace answers through the registry placeholder, which
// keeps its tables. With no module there is no budget gate: a launch, a model call and a
// scheduled job are admitted as they were by a module that held no budget. The licensed
// build constructs it (wire_finops_enterprise.go).
func newFinopsWiring(claudeAdminActuatorConfig, *approvalBridge, *moduleActivity, *slog.Logger) finopsWiring {
	return finopsWiring{}
}

// spendLimitsOf is the spend-limit administration of the apps gateway in a Community build:
// the answers the FinOps module's Community build gave, over a store in which this build
// writes no spend limit.
func spendLimitsOf(budgetChecker) spendLimitAdmin {
	return communitySpendLimits{}
}

// communitySpendLimits answers the apps gateway's spend-limit API where no edition of the
// build holds spend limits. Writing one is refused with the edition sentence (501
// not_in_edition), whoever it is for; reading answers that none is stored: an empty list and
// mutation history, no limit at any id, and for each principal asked no cap and no spend
// this build has recorded. Every request is validated as the module validates it.
type communitySpendLimits struct{}

func (communitySpendLimits) SpendLimitUpsert(context.Context, model.TenantID, coreadmission.SpendLimitSpec, string) (coreadmission.SpendLimit, bool, error) {
	return coreadmission.SpendLimit{}, false, coreadmission.ErrNotInEdition
}

func (communitySpendLimits) SpendLimitGet(context.Context, model.TenantID, model.ID) (coreadmission.SpendLimit, error) {
	return coreadmission.SpendLimit{}, store.ErrNotFound
}

func (communitySpendLimits) SpendLimitDelete(context.Context, model.TenantID, model.ID, string) error {
	return store.ErrNotFound
}

func (communitySpendLimits) SpendLimitList(_ context.Context, _ model.TenantID, limit int, _, _ model.ID) (coreadmission.SpendLimitListResult, error) {
	if limit < 1 || limit > 1000 {
		return coreadmission.SpendLimitListResult{}, coreadmission.SpendLimitPageSizeError()
	}
	return coreadmission.SpendLimitListResult{Data: []coreadmission.SpendLimit{}}, nil
}

func (communitySpendLimits) SpendLimitAudit(_ context.Context, _ model.TenantID, limit int) (coreadmission.SpendLimitAuditResult, error) {
	if limit < 1 || limit > 1000 {
		return coreadmission.SpendLimitAuditResult{}, coreadmission.SpendLimitPageSizeError()
	}
	return coreadmission.SpendLimitAuditResult{}, nil
}

// SpendLimitEffective lists the principals asked by user_ids (none when none is asked: no
// cap is stored and no spend is recorded here), each with no cap and no spend, in the
// module's order and pages.
func (communitySpendLimits) SpendLimitEffective(_ context.Context, _ model.TenantID, opts coreadmission.SpendLimitEffectiveOptions) (coreadmission.SpendLimitEffectiveResult, error) {
	periods, err := coreadmission.ValidateEffectiveOptions(opts)
	if err != nil {
		return coreadmission.SpendLimitEffectiveResult{}, err
	}
	asked := map[string]bool{}
	for _, u := range opts.UserIDs {
		if u = strings.TrimSpace(u); u != "" {
			asked[u] = true
		}
	}
	q := strings.ToLower(strings.TrimSpace(opts.Query))
	actors := make([]string, 0, len(asked))
	for a := range asked {
		if q == "" || strings.Contains(strings.ToLower(a), q) {
			actors = append(actors, a)
		}
	}
	// Every principal's recorded spend is zero, so spend_desc orders them by name too.
	sort.Strings(actors)
	selected, next, err := coreadmission.PageSpendPrincipals(actors, opts.Page, opts.Limit)
	if err != nil {
		return coreadmission.SpendLimitEffectiveResult{}, err
	}
	out := coreadmission.SpendLimitEffectiveResult{NextPage: next}
	for _, actor := range selected {
		for _, period := range periods {
			out.Data = append(out.Data, coreadmission.SpendLimitEffectiveRow{
				Scope:             coreadmission.SpendLimitScope{Type: "user", UserID: actor},
				Actor:             coreadmission.SpendLimitActor{Type: "user_actor", UserID: actor},
				Currency:          "USD",
				Period:            period,
				PeriodToDateSpend: "0",
				Groups:            []string{},
			})
		}
	}
	return out, nil
}
