// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
)

// A Community build does not carry module IV, orchestration (EDITIONS R31): the
// Community export withholds the orchestration module and its composition-root glue. Its
// registry placeholder registers the orchestration tables, keeps the refusal the module
// answered under /v1/m/orchestration (modules.json refusal) and carries its retirement
// step over those tables (modules/schema/orchestration), so removing an account still
// accounts for what an earlier Business server stored there. The licensed build constructs
// the module (orchestration_wire_enterprise.go).

// noOrchestration stands in for the module a Community build does not carry, so boot reads
// set.orchestration in every build. It is never constructed: set.orchestration is nil, and
// boot binds nothing into it.
type noOrchestration struct{}

// UseWorkflowCredentialBinder binds nothing: a Community build runs no workflow.
func (*noOrchestration) UseWorkflowCredentialBinder(any) {}

// orchestrationWiring holds no module in a Community build.
type orchestrationWiring struct {
	orchestration *noOrchestration
}

// newOrchestrationWiring constructs nothing in a Community build: the registry placeholder
// answers the namespace.
func newOrchestrationWiring() (orchestrationWiring, []api.Module) {
	return orchestrationWiring{}, nil
}

// A Community build runs neither orchestration pump.
type orchCadencePump struct{}
type orchWorkflowPump struct{}

func newOrchCadencePump(func(string) string, store.Store, *noOrchestration, *slog.Logger) *orchCadencePump {
	return nil
}
func newOrchWorkflowPump(func(string) string, store.Store, *noOrchestration, *slog.Logger) *orchWorkflowPump {
	return nil
}
func (*orchCadencePump) register(*runtime.Runtime) error  { return nil }
func (*orchWorkflowPump) register(*runtime.Runtime) error { return nil }
