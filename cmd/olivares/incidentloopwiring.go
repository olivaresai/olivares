// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"

	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

// incidentloopwiring.go is the AGPL composition-root glue for the OPTIONAL
// commercial ITSM/ChatOps governance close-loop (enterprise/incidentloop). It
// defines the seams the default build keeps INERT and the enterprise build fills:
//
//   - the outputConnector edition port — lets buildOutputConnector resolve the
//     "teamsbot" destination kind (the registered-bot Action.Execute Teams
//     connector) under -tags enterprise; the default build returns (nil,false) so
//     "teamsbot" is refused naming Business (no rug-pull — the Apache connectors/teams
//     Workflows destination is unchanged).
//   - the incidentCloseLoop edition port — builds the governance→incident close-loop
//     subscriber from OLIVARES_INCIDENTLOOP_CONFIG under -tags enterprise; the default
//     build returns nil.
//
// Both ports are filled only by the enterprise overlay (edition_ports.go), so the
// default artifact never references the closed module. This file holds only the build-independent seam: the interface the
// composition root depends on, and the bus subscription that binds it.

// incidentCloseLoop is the narrow seam the composition root subscribes to the bus.
// *enterprise/incidentloop.CloseLoop satisfies it under -tags enterprise; the
// default build supplies nil. OnFinding matches event.Handler, so it binds directly
// to bus.Subscribe.
type incidentCloseLoop interface {
	OnFinding(ctx context.Context, e event.Event) error
}

// subscribeIncidentCloseLoop wires the enterprise close-loop to the bus, listening
// for finding.reported so governance lifecycle findings drive the correlated
// incident. It is opt-in and nil-safe: with no enterprise build or no config the
// close-loop is nil and this is a no-op. A subscribe error leaves the close-loop
// inactive — never a boot failure — and the governance finding still stands on the
// bus for the passive notify sinks.
// It returns the close-loop, or nil, for bindIncidentCloseLoopDestinations.
func subscribeIncidentCloseLoop(ctx context.Context, getenv func(string) string, bus eventbus.Bus, log *slog.Logger) incidentCloseLoop {
	if thisEdition.incidentCloseLoop == nil {
		return nil
	}
	cl := thisEdition.incidentCloseLoop(ctx, getenv, log)
	if cl == nil {
		return nil
	}
	if _, err := subscribeClassed(bus, eventbus.ClassNotify, "incident-close-loop",
		[]event.Type{event.TypeFindingReported}, cl.OnFinding); err != nil {
		log.Warn("incident close-loop: bus subscription failed; close-loop inactive", "err", err)
	}
	return cl
}

// incidentNotifyDestinations is a close-loop that can drive notify destinations: a
// target that names one instead of carrying its own credential. connector answers the
// destination a tenant may address, scoped as every delivery is; kind answers the connector behind an open
// destination by name (its descriptor's name), for the close-loop's check of its targets.
type incidentNotifyDestinations interface {
	UseNotifyDestinations(connector func(tenant, name string) (sdk.OutputConnector, bool), kind func(name string) (string, bool))
}

// bindIncidentCloseLoopDestinations hands the notify destinations to a close-loop that
// asks for them. Boot calls it once the console's destinations are open, so the
// close-loop checks its targets against every destination the engine starts with.
func bindIncidentCloseLoopDestinations(cl incidentCloseLoop, d *connectorDispatcher) {
	binder, ok := cl.(incidentNotifyDestinations)
	if !ok || d == nil {
		return
	}
	binder.UseNotifyDestinations(func(tenant, name string) (sdk.OutputConnector, bool) {
		return d.connector(model.TenantID(tenant), name)
	}, d.openKind)
}

// openKind is the connector behind an open destination, by its descriptor's name; false
// for a destination that is not open.
func (d *connectorDispatcher) openKind(name string) (string, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	conn, ok := d.conns[name]
	if !ok || conn == nil {
		return "", false
	}
	return conn.Descriptor().Name, true
}
