// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// UnreachedSessionWorkEvents is the session owner rule for a door outside the work-item routes:
// the event log and the webhooks of the eventing module, which serve the events this module
// emitted by their type's permission. It answers which of eventIDs are events of a work item a
// session owns that p does not reach in tenant. It decides by each event's recorded aggregate,
// as /work-stream does, whatever its type: every event of a work item follows the item, a type
// added later included. The work event table is append-only, so the record outlives the
// eventing module's copy. An event of no work item (a Message's), of a work item a person or an
// agent owns, and an ID this module never emitted are not in the answer. An event of a work
// item whose ID does not parse or names no item is unreached, deny-closed. Who reaches a
// session is reachesSessionWorkOwner.
func (m *Module) UnreachedSessionWorkEvents(ctx context.Context, tenant model.TenantID, p auth.Principal, eventIDs []string) (map[string]bool, error) {
	unreached := map[string]bool{}
	if len(eventIDs) == 0 {
		return unreached, nil
	}
	if m.Data == nil {
		return nil, unknown("evidence_unavailable", nil)
	}
	owners := map[string]string{} // event ID -> the session that owns its work item
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		events, err := sc.Ext(workEventKind)
		if err != nil {
			return err
		}
		items, err := sc.Ext(workItemKind)
		if err != nil {
			return err
		}
		for _, raw := range eventIDs {
			id, err := model.ParseID(raw)
			if err != nil {
				continue // not an event this module emitted
			}
			rows, _, err := events.List(ctx, model.Query{
				Filters: []model.Filter{{Column: colEventID, Op: model.OpEq, Value: id.String()}}, Limit: 1,
			})
			if err != nil {
				return err
			}
			if len(rows) == 0 || rows[0].String(colEventAggregateKind) != string(workItemKind) {
				continue
			}
			itemID, err := model.ParseID(rows[0].String(colEventAggregateID))
			if err != nil {
				unreached[raw] = true
				continue
			}
			item, err := items.Get(ctx, itemID)
			if errors.Is(err, store.ErrNotFound) {
				unreached[raw] = true
				continue
			}
			if err != nil {
				return err
			}
			if item.String(colWorkOwnerKind) == "session" {
				owners[raw] = item.String(colWorkOwnerRef)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Asked outside the read: the rule reads the store.
	reached := map[string]bool{}
	for id, sid := range owners {
		ok, seen := reached[sid]
		if !seen {
			if ok, err = m.reachesSessionWorkOwner(ctx, tenant, p, sid); err != nil {
				return nil, err
			}
			reached[sid] = ok
		}
		if !ok {
			unreached[id] = true
		}
	}
	return unreached, nil
}
