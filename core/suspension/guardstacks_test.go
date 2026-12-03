// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package suspension_test

import (
	"log/slog"
	"testing"

	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/suspension"
)

// guardStacks are the store guards of this build over inner. The residency guard and
// its two orders with the suspension guard are the licensed build's
// (guardstacks_residency_test.go).
func guardStacks(_ *testing.T, inner store.Store, log *slog.Logger) map[string]store.Store {
	return map[string]store.Store{"suspension": suspension.Guard(inner, log)}
}
