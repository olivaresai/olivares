// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"

	"github.com/olivaresai/olivares/core/api"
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
