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
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api/ratelimit"
)

func TestMustSafeIdentValidAndPanicP48(t *testing.T) {
	valid := []string{"public", "engine_v2", "_internal", "a", "schema123"}
	for _, ident := range valid {
		if got := mustSafeIdent(ident); got != ident {
			t.Errorf("mustSafeIdent(%q) = %q, want %q", ident, got, ident)
		}
	}

	invalid := []string{
		"",
		"Public",
		"1leading",
		"has-hyphen",
		"schema.table",
		"public; DROP TABLE users",
		"space inside",
	}
	for _, ident := range invalid {
		func(in string) {
			defer func() {
				if r := recover(); r == nil {
					t.Errorf("mustSafeIdent(%q) did not panic", in)
				}
			}()
			_ = mustSafeIdent(in)
		}(ident)
	}
}

func TestRenderedMigrationPlanDeterministicAndConcurrentP48(t *testing.T) {
	h := sha256.New()
	for _, stmt := range []string{createBucketsTableSQL, takeFunctionSQL, grantTakeExecuteSQL} {
		fmt.Fprintf(h, "stmt=%q\n", stmt)
	}
	wantDigest := hex.EncodeToString(h.Sum(nil))
	const wantKey = "runner/schema_migrations_ratelimit/1"

	const workers = 8
	var wg sync.WaitGroup
	results := make([]map[string]string, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = RenderedMigrationPlan()
		}(i)
	}
	wg.Wait()

	for i, plan := range results {
		if len(plan) != 1 {
			t.Fatalf("worker %d: plan len = %d, want 1", i, len(plan))
		}
		got, ok := plan[wantKey]
		if !ok {
			t.Fatalf("worker %d: missing key %q in plan %v", i, wantKey, plan)
		}
		if len(got) != 64 {
			t.Fatalf("worker %d: digest length = %d, want 64", i, len(got))
		}
		if got != wantDigest {
			t.Fatalf("worker %d: digest = %q, want %q", i, got, wantDigest)
		}
	}

	// Mutating a returned map must not affect subsequent calls.
	first := RenderedMigrationPlan()
	first["extra"] = "mutated"
	second := RenderedMigrationPlan()
	if _, leaked := second["extra"]; leaked {
		t.Fatal("RenderedMigrationPlan returned shared mutable map")
	}
}

func TestTakeEmptyRequestsAdmitsWithoutDBP48(t *testing.T) {
	// Zero-value Store has nil db; empty request slices must short-circuit
	// without dereferencing s.db.
	st := &Store{}
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		reqs []ratelimit.StoreRequest
	}{
		{name: "nil slice", reqs: nil},
		{name: "empty slice", reqs: []ratelimit.StoreRequest{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allowed, states, err := st.Take(ctx, tc.reqs)
			if err != nil {
				t.Fatalf("Take(%s) unexpected error: %v", tc.name, err)
			}
			if !allowed {
				t.Fatalf("Take(%s) allowed = false, want true", tc.name)
			}
			if states != nil {
				t.Fatalf("Take(%s) states = %v, want nil", tc.name, states)
			}
		})
	}
}

func TestOpenRejectsUnparseableDSNP48(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, "://not-a-valid-postgres-dsn", Options{})
	if err == nil {
		_ = st.Close()
		t.Fatal("Open succeeded on invalid DSN, want error")
	}
	if !strings.Contains(err.Error(), "ratelimit pgstore: open:") {
		t.Errorf("unexpected error prefix: %v", err)
	}
	if ErrNotPostgres == nil || !strings.Contains(ErrNotPostgres.Error(), "postgres") {
		t.Errorf("ErrNotPostgres = %v, want descriptive postgres error", ErrNotPostgres)
	}
}

func TestTakeFunctionSQLShapeAndSchemaQualificationP48(t *testing.T) {
	parts := strings.Split(takeFunctionSQL, "$fn$")
	if len(parts) != 3 {
		t.Fatalf("takeFunctionSQL $fn$ delimiter split produced %d parts, want 3", len(parts))
	}
	body := parts[1]
	for _, needle := range []string{
		"pg_catalog.clock_timestamp()",
		"GREATEST",
		"LEAST",
		schemaQualifiedBuckets,
	} {
		if !strings.Contains(body, needle) {
			t.Errorf("takeFunctionSQL body missing %q", needle)
		}
	}
	for _, headerNeedle := range []string{
		"SECURITY INVOKER",
		"SET search_path = pg_catalog",
		schemaQualifiedTakeFunction,
	} {
		if !strings.Contains(parts[0], headerNeedle) {
			t.Errorf("takeFunctionSQL header missing %q", headerNeedle)
		}
	}
	if schemaQualifiedBuckets != engineSchema+".ratelimit_buckets" {
		t.Errorf("schemaQualifiedBuckets = %q, want %q", schemaQualifiedBuckets, engineSchema+".ratelimit_buckets")
	}
	if schemaQualifiedTakeFunction != engineSchema+".olivares_ratelimit_take" {
		t.Errorf("schemaQualifiedTakeFunction = %q, want %q", schemaQualifiedTakeFunction, engineSchema+".olivares_ratelimit_take")
	}
}
