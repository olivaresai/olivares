// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package sqlstore

import (
	"testing"

	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/suspension"
)

// selectiveLifetimeWrapper is one guard stack TestPostgresSelectiveOwnedTransactionLifetime
// holds a selective transaction through.
type selectiveLifetimeWrapper struct {
	order string
	store store.Store
}

// selectiveLifetimeWrappers is the suspension guard alone: the residency guard is the
// licensed build's (selective_lifetime_residency_test.go).
func selectiveLifetimeWrappers(_ *testing.T, st store.Store) []selectiveLifetimeWrapper {
	return []selectiveLifetimeWrapper{{"suspension", suspension.Guard(st, nil)}}
}
