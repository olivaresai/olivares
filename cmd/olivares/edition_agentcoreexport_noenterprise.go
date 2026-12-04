// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"

	"github.com/olivaresai/olivares/modules/governance"
)

func wireAgentCoreExportPlatform(_ func(string) string, _ *approvalBridge, _ *governance.Module, _, _ any, _ *slog.Logger) error {
	return nil
}
