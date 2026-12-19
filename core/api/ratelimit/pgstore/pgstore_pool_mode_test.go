// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pgstore_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/api/ratelimit/pgstore"
	"github.com/olivaresai/olivares/core/store"
)

func TestOpenRefusesTransactionPoolModeWithoutDDLDSN(t *testing.T) {
	t.Parallel()

	_, err := pgstore.Open(context.Background(), "postgres://olivares_app@pgbouncer:6432/olivares", pgstore.Options{
		PoolMode: store.PGPoolModeTransaction,
	})
	if !errors.Is(err, store.ErrPGDirectDSNRequired) {
		t.Fatalf("pgstore.Open(transaction, empty DDLDSN) error = %v, want %v", err, store.ErrPGDirectDSNRequired)
	}
}
