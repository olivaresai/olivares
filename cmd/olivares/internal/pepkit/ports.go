// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pepkit

import (
	"context"

	claudeapi "github.com/olivaresai/olivares/connectors/claude-api"
	"github.com/olivaresai/olivares/core/model"
	ctxpolicy "github.com/olivaresai/olivares/modules/schema/knowledge"
	"github.com/olivaresai/olivares/sdk/event"
)

// The ports below are the gates and sources more than one policy enforcement point reads:
// the hook firewall, the session launch gate and the edition ports of every build, and the
// inline inference proxy of Olivares AI Engineer (internal/inferencepep, which names them
// with aliases). They moved here unchanged so that a build without the inference proxy
// still declares them.

// ContentInspector is the narrow seam the decider depends on (Go structurally satisfies it;
// *contentfirewall.Inspector implements it under -tags enterprise).
type ContentInspector interface {
	Inspect(ctx context.Context, in claudeapi.ContentInspectionInput) claudeapi.ContentInspectionDecision
}

// ComputerUseGate is the narrow seam the decider depends on (Go structurally satisfies
// it; *computeruse.Gate implements it under -tags enterprise).
type ComputerUseGate interface {
	GovernComputerUse(ctx context.Context, in claudeapi.ComputerUseInput) claudeapi.ComputerUseDecision
}

// ServerToolEgressGate is the narrow seam the decider depends on (Go structurally satisfies
// it; *servertoolegress.Gate implements it under -tags enterprise).
type ServerToolEgressGate interface {
	GovernEgress(ctx context.Context, in claudeapi.ServerToolEgressInput) claudeapi.ServerToolEgressDecision
}

// CircuitBreakerState is the state of a circuit breaker for one agent.
type CircuitBreakerState struct {
	State    string // closed | open | half_open
	RuleRef  string // the rule that tripped it
	ResetsAt string // when auto-reset fires (open+suspend only)
}

// ContextPolicyResolver is the effective context-policy decision consumed by the
// inline inference proxy. The knowledge module satisfies it, and the composition wires
// it (cmd/olivares/wire.go); the proxy imports only the policy's shapes.
type ContextPolicyResolver interface {
	Apply(ctx context.Context, tenant model.TenantID, q ctxpolicy.ContextPolicyQuery) (ctxpolicy.EffectivePolicy, error)
}

// ObservationSink publishes a cost/finding observation on the bus (best-effort).
// eventbus.Bus satisfies it; nil disables emission.
type ObservationSink interface {
	Publish(ctx context.Context, e event.Event) error
}
