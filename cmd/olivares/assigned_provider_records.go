// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	schemasourcescope "github.com/olivaresai/olivares/modules/schema/sourcescope"
)

// listAssignedProviderRecordRefs lists the organization provider keys (prv_...) of a tenant
// that carry at least one enabled allow assignment, so the sessions module can prepare a
// profile on each for every installed tool that runs on it (the startup reconciliation and a
// finished tool installation). A store without the binding table lists none.
func listAssignedProviderRecordRefs(ctx context.Context, data api.ModuleData, tenant model.TenantID) ([]string, error) {
	if data == nil {
		return nil, nil
	}
	ctx = api.EngineAuthority(ctx)
	seen := map[string]bool{}
	var refs []string
	err := data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(schemasourcescope.BindingKind)
		if errors.Is(err, store.ErrUnknownEntity) {
			return nil
		}
		if err != nil {
			return err
		}
		return store.WalkPages(ctx, repo.List, model.Query{
			Filters: []model.Filter{
				{Column: schemasourcescope.ColSourceType, Op: model.OpEq, Value: schemasourcescope.SourceProfile},
			},
			Limit: 200,
		}, store.UnboundedRows, func(page []model.Record) error {
			for _, rec := range page {
				if !rec.Bool(schemasourcescope.ColEnabled) || rec.String(schemasourcescope.ColEffect) == schemasourcescope.EffectForbid {
					continue
				}
				ref := rec.String(schemasourcescope.ColSourceRef)
				if strings.HasPrefix(ref, "prv_") && !seen[ref] {
					seen[ref] = true
					refs = append(refs, ref)
				}
			}
			return nil
		})
	})
	return refs, err
}

// tenantHoldsProviderGrant reports whether a tenant holds a provider grant: an allow binding
// (enabled or not, live or past its end) on a provider profile, a provider key or an AI tool.
// Writing one is Olivares AI Business (modules/sourcescope profile_assignment.go), so a
// tenant that holds one stored it under the Business rule, which then keeps holding from the
// store (modules/sessions provider_assignment_fact.go). A store without the binding table
// holds none.
func tenantHoldsProviderGrant(ctx context.Context, data api.ModuleData, tenant model.TenantID) (bool, error) {
	if data == nil {
		return false, nil
	}
	ctx = api.EngineAuthority(ctx)
	held := false
	err := data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(schemasourcescope.BindingKind)
		if errors.Is(err, store.ErrUnknownEntity) {
			return nil
		}
		if err != nil {
			return err
		}
		errFound := errors.New("found")
		err = store.WalkPages(ctx, repo.List, model.Query{
			Filters: []model.Filter{{Column: schemasourcescope.ColSourceType, Op: model.OpIn, Value: []string{schemasourcescope.SourceProfile, schemasourcescope.SourceTool}}},
			Limit:   200,
		}, store.UnboundedRows, func(page []model.Record) error {
			for _, rec := range page {
				if rec.String(schemasourcescope.ColEffect) != schemasourcescope.EffectForbid {
					return errFound
				}
			}
			return nil
		})
		if errors.Is(err, errFound) {
			held = true
			return nil
		}
		return err
	})
	return held, err
}

// providersEditionLive reports whether the live license covers Olivares AI Business, the
// edition that assigns the organization's providers: the running edition
// covers Business and the edition's providers rule is on. In the paid build both read the
// live license; a license that lapsed keeps the rule on but no longer covers Business. The
// Community build has no license: false.
func providersEditionLive() bool {
	return thisEdition.grantEdition != nil && license.EditionCovers(thisEdition.grantEdition(), license.EditionBusiness) &&
		thisEdition.providersGranted != nil && thisEdition.providersGranted()
}

// providersRuleOn is the providers rule the guard asks when a tenant stored no fact: Business by
// either answer (the running edition covers it, or the edition's providers rule is on) keeps
// the rule on, so two reads that disagree across a license change never open a tenant's
// providers. Writing the fact and refusing the lift keep providersEditionLive, both answers.
func providersRuleOn() bool {
	return (thisEdition.providersGranted != nil && thisEdition.providersGranted()) ||
		(thisEdition.grantEdition != nil && license.EditionCovers(thisEdition.grantEdition(), license.EditionBusiness))
}
