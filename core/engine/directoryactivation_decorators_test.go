// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package engine_test

import (
	"log/slog"
	"testing"

	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/suspension"
)

// activationDecoratedStores are the store decorators of this build that must not
// acquire directory-writer activation authority. The residency guard is the licensed
// build's (directoryactivation_residency_test.go).
func activationDecoratedStores(_ *testing.T, raw store.Store, log *slog.Logger) map[string]store.Store {
	return map[string]store.Store{"suspension": suspension.Guard(raw, log)}
}
