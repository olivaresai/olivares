//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// Work items, their dependencies, acceptance criteria, decisions and leases (EDITIONS K2)
// are part of Olivares AI Engineer. Below it the sessions module keeps their tables
// registered (workitem_schema.go), so a binary swap finds every table, and holds no work-item
// behavior: nothing creates, assigns, leases or publishes a work item, and every write route
// answers 403 edition_required. What an earlier release stored stays readable (EDITIONS rule
// 5): the work items, their dependencies, acceptance criteria, events and leases, the
// decisions and the work stream answer as the licensed build does (work_read.go,
// work_read_stored.go). The runtime and ownership paths that would act on a work item find
// none they may act on; the entry points they name refuse below.

// workItemsTitle names the capability in the edition refusal.
const workItemsTitle = "Sharing work across sessions"

// ErrWorkItemsEditionRequired is the refusal of a work-item act below Engineer. The
// composition root answers the work ports it binds with it.
var ErrWorkItemsEditionRequired = api.NewEditionRequired(license.EditionEngineer, "work-items", workItemsTitle)

// workItemsEditionRequired returns HTTP 403 with edition_required because work items, their decisions and leases are part of Olivares AI Engineer; nothing is read or changed.
func workItemsEditionRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(ErrWorkItemsEditionRequired))
}

// The common runs list remains available. Asking it for a work item is an Engineer read.
func (m *Module) editionRunListFilter(w http.ResponseWriter, r *http.Request) (*model.Filter, bool) {
	if _, selected := singleQuerySelector(r.URL.RawQuery, "work_item_id"); !selected {
		return nil, true
	}
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(ErrWorkItemsEditionRequired))
	return nil, false
}

// workRoutes mounts the work-item routes of the licensed build, with the same methods, paths
// and permissions and in the same order. Every route, the reads included, answers the refusal
// above before reading anything: the Community build does not carry the code of work items
// (EDITIONS K2, rule 5), and what was stored stays in the store. As in the licensed build, an
// orchestration session credential is re-checked against its live grant on every route
// (orchestrationWorkRegistrar).
func (m *Module) workRoutes(reg api.RouteRegistrar) {
	reg = orchestrationWorkRegistrar{RouteRegistrar: reg, module: m}
	reg.Handle("POST", "/work-items", permWorkWrite, workItemsEditionRequired)
	reg.Handle("GET", "/work-items", permWorkRead, workItemsEditionRequired)
	reg.Handle("GET", "/work-items/{id}", permWorkRead, workItemsEditionRequired)
	reg.Handle("PATCH", "/work-items/{id}", permWorkWrite, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/transitions", permWorkWrite, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/assignments", permWorkAdmin, workItemsEditionRequired)
	reg.Handle("GET", "/work-items/{id}/session-attachments", permWorkRead, workItemsEditionRequired)
	reg.Handle("PUT", "/work-items/{id}/session-attachments/{ref}", permWorkAdmin, workItemsEditionRequired)
	reg.Handle("DELETE", "/work-items/{id}/session-attachments/{ref}", permWorkAdmin, workItemsEditionRequired)
	reg.Handle("GET", "/work-items/{id}/dependencies", permWorkRead, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/dependencies", permWorkWrite, workItemsEditionRequired)
	reg.Handle("DELETE", "/work-items/{id}/dependencies/{dep_id}", permWorkWrite, workItemsEditionRequired)
	reg.Handle("GET", "/work-items/{id}/acceptance", permWorkRead, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/acceptance", permWorkWrite, workItemsEditionRequired)
	reg.Handle("PATCH", "/work-items/{id}/acceptance/{criterion_id}", permWorkWrite, workItemsEditionRequired)
	reg.Handle("GET", "/work-items/{id}/events", permWorkRead, workItemsEditionRequired)
	reg.Handle("GET", "/work-items/{id}/lease", permLeaseRead, workItemsEditionRequired)
	reg.Handle("GET", "/leases", permLeaseRead, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/lease/acquire", permLeaseWrite, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/lease/renew", permLeaseWrite, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/lease/release", permLeaseWrite, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/lease/takeover", permLeaseAdmin, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/lease/revoke", permLeaseAdmin, workItemsEditionRequired)
	reg.Handle("POST", "/work-items/{id}/lease/clock-rebase", permLeaseAdmin, workItemsEditionRequired)
	reg.Handle("POST", "/work-events/{event_id}/replay", permWorkAdmin, workItemsEditionRequired)
	reg.Handle("POST", "/decisions", permDecisionWrite, workItemsEditionRequired)
	reg.Handle("GET", "/decisions", permDecisionRead, workItemsEditionRequired)
	reg.Handle("GET", "/decisions/{id}", permDecisionRead, workItemsEditionRequired)
	reg.Handle("POST", "/decisions/{id}/revoke", permDecisionAdmin, workItemsEditionRequired)
	reg.Handle("GET", "/work-stream", permWorkRead, workItemsEditionRequired)
}

// The session MCP's work envelopes (CallSessionWork) keep their own authorization and
// workspace boundary in every build; once admitted, below Engineer a command and a read of
// work items or decisions answer the refusal.

func (m *Module) dispatchWorkMutation(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, _ string, _ WorkCommand) {
	workItemsEditionRequired(w, r, mc)
}

// dispatchWorkRead refuses as well: the Community build does not carry the code that reads a
// stored work item or decision (EDITIONS K2, rule 5); the rows stay in the store.
func (m *Module) dispatchWorkRead(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, _ string, _ model.ID) {
	workItemsEditionRequired(w, r, mc)
}

// Apply refuses: below Engineer no work command runs. Ownership transfer and a launch bound
// to a work item name it only for a work-item row, which a Community install never holds.
func (m *Module) Apply(context.Context, model.TenantID, WorkPrincipal, WorkCommand) (CommandResult, error) {
	return CommandResult{}, ErrWorkItemsEditionRequired
}

// GetLease refuses: below Engineer no work item is leased.
func (m *Module) GetLease(context.Context, model.TenantID, WorkPrincipal, model.ID) (WorkLease, error) {
	return WorkLease{}, ErrWorkItemsEditionRequired
}

// checkParticipant refuses: below Engineer no participant takes a work item.
func (m *Module) checkParticipant(context.Context, model.TenantID, model.ID, string, string) error {
	return ErrWorkItemsEditionRequired
}

// OwnerDied has no lease to end below Engineer: no session holds a work-item lease.
func (m *Module) OwnerDied(context.Context, model.TenantID, string, string, string) error {
	return nil
}

// ReapWorkLeases has no lease to reap below Engineer.
func (m *Module) ReapWorkLeases(context.Context, model.TenantID, int) (int, error) {
	return 0, nil
}

// DrainWorkOutboxWithPolicy has nothing to drain below Engineer: only work items, channels and
// protocol bindings write the work outbox, and none of them run in this edition.
func (m *Module) DrainWorkOutboxWithPolicy(context.Context, model.TenantID, int, WorkOutboxClaimPolicy) error {
	return nil
}
