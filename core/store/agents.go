// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/olivaresai/olivares/core/model"
)

// ErrAmbiguous is returned when a lookup by a natural key that must identify
// one record matches more than one row (for example duplicate external_id rows
// written before uniqueness was enforced). Callers must fail closed instead of
// choosing the first row returned.
var ErrAmbiguous = errors.New("store: the lookup matched more than one record")

// agentExternalIDPageSize bounds each page read by ListAgentsByExternalID.
const agentExternalIDPageSize = 100

// FindUniqueAgentByExternalID returns the single agent in sc whose external_id
// equals externalID, or ok=false when none exists or externalID is empty. When
// more than one agent carries externalID it fails closed with ErrAmbiguous so
// callers never bind policy, inventory, or access decisions to the first row.
func FindUniqueAgentByExternalID(ctx context.Context, sc Scope, externalID string) (model.Agent, bool, error) {
	if externalID == "" {
		return model.Agent{}, false, nil
	}
	agents, _, err := sc.Agents().List(ctx, model.Query{
		Filters: []model.Filter{{Column: "external_id", Op: model.OpEq, Value: externalID}},
		Limit:   2,
	})
	switch {
	case err != nil:
		return model.Agent{}, false, err
	case len(agents) > 1:
		return model.Agent{}, false, fmt.Errorf("agent %q: %w", externalID, ErrAmbiguous)
	case len(agents) == 0:
		return model.Agent{}, false, nil
	}
	return agents[0], true, nil
}

// ListAgentsByExternalID walks every page of agents in sc whose external_id
// equals externalID using WalkPages with UnboundedRows. An empty externalID
// matches no agents and returns nil, nil. Use this helper for fail-closed
// fan-out callers that must observe every matching row.
func ListAgentsByExternalID(ctx context.Context, sc Scope, externalID string) ([]model.Agent, error) {
	if externalID == "" {
		return nil, nil
	}
	var out []model.Agent
	q := model.Query{
		Filters: []model.Filter{{Column: "external_id", Op: model.OpEq, Value: externalID}},
		Limit:   agentExternalIDPageSize,
	}
	if err := WalkPages(ctx, sc.Agents().List, q, UnboundedRows, func(page []model.Agent) error {
		out = append(out, page...)
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}
