// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package engine

import (
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/store"
)

// RenderedCoreMigrationPlan exposes sqlstore's deterministic rendered-SQL and
// callback-contract fingerprints to the offline migration immutability gate.
func RenderedCoreMigrationPlan(e store.Engine) (map[string]string, error) {
	return sqlstore.RenderedMigrationPlan(e)
}

// RenderedModuleMigrationPlans exposes sqlstore's deterministic module migration
// and schema-trigger transition fingerprints to the offline migration gate.
func RenderedModuleMigrationPlans(
	e store.Engine,
	register func(store.ExtensionRegistry) error,
) ([]string, map[string]string, error) {
	return sqlstore.RenderedModuleMigrationPlans(e, register)
}
