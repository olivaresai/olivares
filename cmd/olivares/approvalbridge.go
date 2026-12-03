// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"log/slog"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
)

// The OUTBOUND approval core lives in internal/approvalcore (with Enterprise
// break-glass and paid gates in internal/approvalbridge). This file wires
// the shared neutral constants and operator configuration loader; see
// wire_approvalbridge_*.go for edition-specific type aliases and
// newApprovalBridge.
const (
	nbPending    = approvalcore.Pending
	nbApproved   = approvalcore.Approved
	nbRejected   = approvalcore.Rejected
	nbCanceled   = approvalcore.Canceled
	nbExpired    = approvalcore.Expired
	nbNoGate     = approvalcore.NoGate
	nbBreakGlass = approvalcore.BreakGlass

	noGateRefPrefix     = approvalcore.NoGateRefPrefix
	breakGlassRefPrefix = approvalcore.BreakGlassRefPrefix
	planBindingMarker   = approvalcore.PlanBindingMarker
)

// loadApprovalBridgeConfig reads the optional OUTBOUND-gate provisioning file named by
// OLIVARES_APPROVAL_BRIDGE_CONFIG (a JSON approvalBridgeConfig), the same operator-
// secret pattern as OLIVARES_HITL_CONFIG / OLIVARES_NOTIFY_CONFIG: the service tokens
// the bridge proposes as live here by value, never in the store. An unset path yields
// an empty config for the local approval service; a supplied path must be readable
// and contain valid JSON or startup fails.
func loadApprovalBridgeConfig(_ *slog.Logger) (approvalBridgeConfig, error) {
	path := osGetenv("OLIVARES_APPROVAL_BRIDGE_CONFIG")
	if path == "" {
		return approvalBridgeConfig{}, nil
	}
	var cfg approvalBridgeConfig
	if err := loadOperatorJSONConfig("OLIVARES_APPROVAL_BRIDGE_CONFIG", path, &cfg); err != nil {
		return approvalBridgeConfig{}, err
	}
	return cfg, nil
}

// newApprovalBridge lives in wire_approvalbridge_enterprise.go and
// wire_approvalbridge_noenterprise.go.
