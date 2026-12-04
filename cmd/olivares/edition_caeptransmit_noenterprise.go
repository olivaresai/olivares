// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import "context"

// caepTransmitter is the composition-root port type for optional outbound CAEP event
// emission in Community builds; Community leaves the edition port nil. The commercial
// implementation lives in caeptransmitgate.go / caeptransmit_enterprise.go.
type caepTransmitter interface {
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
