// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// refuseTakenExternalID refuses to give the agent self an external id that another agent has
// (agentExternalIDTaken). What a running agent may do is looked up by its external id, so an
// agent that shares it would answer for the other. sc is the organization's scope: another
// department's agent counts too. Agents that already share one keep it until they are edited.
func refuseTakenExternalID(ctx context.Context, sc store.Scope, externalID string, self model.ID) error {
	if externalID == "" {
		return nil
	}
	agents, _, err := sc.Agents().List(ctx, model.Query{
		Filters: []model.Filter{{Column: "external_id", Op: model.OpEq, Value: externalID}}, Limit: 2,
	})
	if err != nil {
		return err
	}
	for _, a := range agents {
		if a.ID != self {
			return agentExternalIDTaken{}
		}
	}
	return nil
}

// agentExternalIDTaken refuses an external id that another agent has. Status and code are 409
// conflict.
type agentExternalIDTaken struct{}

func (agentExternalIDTaken) Error() string {
	return "Another agent of this organization has this external ID: give each agent its own."
}

func (e agentExternalIDTaken) ClientMessage() string { return e.Error() }

func (agentExternalIDTaken) Unwrap() error { return store.ErrConflict }
