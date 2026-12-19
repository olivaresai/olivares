// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pgstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api/ratelimit"
)

func TestRenderedMigrationPlanCoverage(t *testing.T) {
	t.Parallel()

	plan1 := RenderedMigrationPlan()
	plan2 := RenderedMigrationPlan()

	const key = "runner/schema_migrations_ratelimit/1"
	if len(plan1) != 1 {
		t.Fatalf("len(RenderedMigrationPlan()) = %d, want 1", len(plan1))
	}
	fp, ok := plan1[key]
	if !ok {
		t.Fatalf("RenderedMigrationPlan() missing key %q: %v", key, plan1)
	}
	if len(fp) != 64 {
		t.Fatalf("fingerprint len = %d, want 64 hex chars (%q)", len(fp), fp)
	}
	if fp != plan2[key] {
		t.Fatalf("RenderedMigrationPlan() not deterministic: %q != %q", fp, plan2[key])
	}

	h := sha256.New()
	for _, stmt := range []string{createBucketsTableSQL, takeFunctionSQL, grantTakeExecuteSQL} {
		fmt.Fprintf(h, "stmt=%q\n", stmt)
	}
	want := hex.EncodeToString(h.Sum(nil))
	if fp != want {
		t.Fatalf("fingerprint = %q, want %q", fp, want)
	}
}

func TestMustSafeIdentValidAndPanicCoverage(t *testing.T) {
	t.Parallel()

	for _, valid := range []string{"olivares", "public", "_private_1", "a", strings.Repeat("a", 63)} {
		if got := mustSafeIdent(valid); got != valid {
			t.Errorf("mustSafeIdent(%q) = %q, want %q", valid, got, valid)
		}
	}

	for _, invalid := range []string{"", "1bad", "UPPER", "a-b", "a.b", "public; DROP TABLE x", strings.Repeat("a", 64)} {
		func(in string) {
			defer func() {
				if r := recover(); r == nil {
					t.Errorf("mustSafeIdent(%q) did not panic", in)
				}
			}()
			mustSafeIdent(in)
		}(invalid)
	}
}

func TestStoreTakeEmptyRequestsCoverage(t *testing.T) {
	t.Parallel()

	s := &Store{}
	ctx := context.Background()

	allowed, states, err := s.Take(ctx, nil)
	if err != nil || !allowed || states != nil {
		t.Fatalf("Take(nil) = (%v, %v, %v), want (true, nil, nil)", allowed, states, err)
	}

	allowed, states, err = s.Take(ctx, []ratelimit.StoreRequest{})
	if err != nil || !allowed || states != nil {
		t.Fatalf("Take(empty) = (%v, %v, %v), want (true, nil, nil)", allowed, states, err)
	}
}

func TestStoreSweepOnceStoppedFastPathCoverage(t *testing.T) {
	t.Parallel()

	stop := make(chan struct{})
	close(stop)
	s := &Store{stop: stop}
	// Must return immediately on closed stop channel without touching s.db.
	s.sweepOnce()
}

func TestErrNotPostgresSentinelCoverage(t *testing.T) {
	t.Parallel()

	if ErrNotPostgres == nil {
		t.Fatal("ErrNotPostgres is nil")
	}
	if !strings.Contains(ErrNotPostgres.Error(), "postgres") {
		t.Errorf("ErrNotPostgres = %q, want mention of postgres", ErrNotPostgres.Error())
	}
}
