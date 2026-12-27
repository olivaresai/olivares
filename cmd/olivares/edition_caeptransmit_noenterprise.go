// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"log/slog"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// caepTransmitter is the composition-root port type for optional outbound CAEP event
// emission in Community builds; Community leaves the edition port nil. The commercial
// implementation lives in caeptransmitgate.go / caeptransmit_enterprise.go.
type caepTransmitter interface { //nolint:unused // composition-root port type for the licensed build
	EmitAgentRisk(ctx context.Context, evt CAEPAgentRiskEvent) error
}

// CAEPAgentRiskEvent carries an agent-risk trigger shape for the edition port signature.
type CAEPAgentRiskEvent struct {
	AgentID     string
	TenantID    string
	EventType   string
	Severity    string
	Description string
}

// agentRiskEvents is what the composition root hands the parts of the engine that know of an
// agent's risk. Community tells nobody: each field is nil, which its holder reads as such.
type agentRiskEvents struct {
	loop           *engineLoop
	sessionRevoked func(sessions.SessionRevocation)
	breakerTripped func(tenant model.TenantID, subject, resetsAt string)
}

func startAgentRiskEvents(func(string) string, *editionLiveGates, *slog.Logger) (agentRiskEvents, error) {
	return agentRiskEvents{}, nil
}
