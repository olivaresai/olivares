// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pgstore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// RenderedMigrationPlan returns the deterministic SHA-256 fingerprint of the
// shared PostgreSQL rate-limiter bucket schema migration and its function ACL.
func RenderedMigrationPlan() map[string]string {
	h := sha256.New()
	for _, stmt := range []string{createBucketsTableSQL, takeFunctionSQL, grantTakeExecuteSQL} {
		fmt.Fprintf(h, "stmt=%q\n", stmt)
	}
	return map[string]string{
		"runner/schema_migrations_ratelimit/1": hex.EncodeToString(h.Sum(nil)),
	}
}
