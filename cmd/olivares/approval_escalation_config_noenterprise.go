//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"log/slog"

	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A Community start refuses the file these would read (businessProtectionKeys).

func approvalEscalationOptions(func(string) string, *slog.Logger) ([]governance.Option, error) {
	return nil, nil
}

func wireApprovalEscalation(*governance.Module, *sessions.Module) {}
