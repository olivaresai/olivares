//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"

	"github.com/olivaresai/olivares/core/model"
)

// Driving a session through a work item's lease (EDITIONS K2) is part of Olivares AI Engineer. A
// build without it launches no session for a work item and gives no fenced text, input, interrupt
// or stop: each entry point answers ErrWorkItemsEditionRequired before it reads anything, so a
// request that names a work lease fence is refused naming Engineer. A run a work item launched in
// a licensed build keeps its stamp; the shared runtime still refuses it an unfenced control while
// its lease is live (run_work_binding.go), and controls it once the lease has ended.

// InputForWork refuses: no work lease drives a session below Engineer.
func (m *Module) InputForWork(context.Context, model.TenantID, string, int64, []byte) error {
	return ErrWorkItemsEditionRequired
}

// TextForWork refuses: no work lease drives a session below Engineer.
func (m *Module) TextForWork(context.Context, model.TenantID, string, int64, string) error {
	return ErrWorkItemsEditionRequired
}

// interruptForWork refuses: no work lease drives a session below Engineer.
func (m *Module) interruptForWork(context.Context, model.TenantID, string, int64, string, string) error {
	return ErrWorkItemsEditionRequired
}

// StopForWork refuses: no work lease drives a session below Engineer.
func (m *Module) StopForWork(context.Context, model.TenantID, string, int64, string) error {
	return ErrWorkItemsEditionRequired
}

// prepareWorkLaunch refuses: only a work item's launch carries a work call, and none is made
// below Engineer.
func (m *Module) prepareWorkLaunch(context.Context, model.TenantID, WorkLaunchSpec, *CreateRunParams) (workLaunchReservation, model.Record, bool, error) {
	return workLaunchReservation{}, nil, false, ErrWorkItemsEditionRequired
}

// findWorkLaunchByDispatch refuses, as prepareWorkLaunch does.
func (m *Module) findWorkLaunchByDispatch(context.Context, model.TenantID, [sha256.Size]byte) (model.Record, bool, error) {
	return nil, false, ErrWorkItemsEditionRequired
}

// validateWorkLaunchReplay refuses, as prepareWorkLaunch does.
func validateWorkLaunchReplay(model.Record, workLaunchReservation) error {
	return ErrWorkItemsEditionRequired
}

// bindWorkLaunch refuses, as prepareWorkLaunch does.
func (m *Module) bindWorkLaunch(context.Context, model.TenantID, CreateRunParams, workLaunchReservation, string, Lease) error {
	return ErrWorkItemsEditionRequired
}
