// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
)

// mcpContentGateLog is a no-op in Community builds because Community carries neither
// render inspection nor elicitation mediation (see mcpcontentgate.go for the licensed
// implementation).
func mcpContentGateLog(_ *slog.Logger, _ mcpc.RenderInspector, _ mcpc.ElicitationMediator) {}
