// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
)

type (
	approvalBridge       = approvalcore.Bridge
	approvalBridgeConfig = approvalcore.Config
	approvalBridgeTenant = approvalcore.Tenant
	serviceCred          = approvalcore.ServiceCred
	approverEvidence     = approvalcore.ApproverEvidence
)

// newApprovalBridge builds the Community core bridge from the operator config (see approvalcore.New).
func newApprovalBridge(cfg approvalBridgeConfig, log *slog.Logger) *approvalBridge {
	return approvalcore.New(cfg, parseBusinessTenant, log)
}
