// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"errors"
	"log/slog"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/residency"
	"github.com/olivaresai/olivares/core/runtime/sandboxrt"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A Community build does not carry the modules its export withholds:
// capabilities, eventing, inventory, notify, sandbox, siemforward and skills answer through
// registry placeholders, which register their tables and nothing else. Observability answers
// through its stand-in, which serves the proof of origin every edition holds
// (observability_standin_noenterprise.go). The licensed build configures them
// (wire_withheld_enterprise.go).

// errUnknownDestination is what the connector dispatcher answers for a destination a
// tenant may not address.
var errUnknownDestination = errors.New("notify: unknown destination")

// withheldModules holds no reference in a Community build.
type withheldModules struct{}

// newWithheldModules configures only the observability stand-in in a Community build: no
// sandbox runs on the isolated runtime it is handed.
func newWithheldModules(*connectorDispatcher, mcpc.ToolPinVerifier, eventingWiring, evalsWiring, *sessions.Module, *sandboxrt.Engine) (withheldModules, []api.Module) {
	return withheldModules{}, []api.Module{newObservabilityStandIn()}
}

func (w withheldModules) forProfile(moduleProfile) withheldModules { return w }

func (withheldModules) bindInventorySweep(store.Store, *residency.Registry) {}

func (withheldModules) notifyOutboxPump(func(string) string, store.Store, *slog.Logger) scheduledPump {
	return nil
}

// routeLicence asks nothing in a Community build: it delivers as it always did.
func routeLicence(string) func() error { return nil }

// ledgerForwardPump schedules nothing in a Community build: it does not forward the
// audit ledger to SIEM towers.
func (withheldModules) ledgerForwardPump(func(string) string, store.Store, *slog.Logger) scheduledPump {
	return nil
}
