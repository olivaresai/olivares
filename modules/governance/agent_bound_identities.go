// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// boundIdentityRefs is the external_id of every identity that an agent named agentRef is bound
// to, in the order of the agents. An agent's external_id is not unique: whoever
// decides by it reads all of them, because the first one says nothing about the others. An
// unknown agent, one with no identity and one whose identity is gone add none.
func boundIdentityRefs(ctx context.Context, sc store.Scope, agentRef string) ([]string, error) {
	var refs []string
	q := model.Query{Filters: []model.Filter{
		eq("external_id", agentRef), {Column: "identity_id", Op: model.OpNotNull},
	}, Limit: listCap}
	seen := map[model.ID]bool{}
	err := store.WalkPages(ctx, sc.Agents().List, q, store.UnboundedRows, func(agents []model.Agent) error {
		for _, a := range agents {
			if a.IdentityID.IsZero() || seen[a.IdentityID] {
				continue
			}
			seen[a.IdentityID] = true
			id, err := sc.Identities().Get(ctx, a.IdentityID)
			if isNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			refs = append(refs, id.ExternalID)
		}
		return nil
	})
	return refs, err
}
