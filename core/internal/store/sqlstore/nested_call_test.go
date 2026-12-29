// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// A store call opened inside another one on SQLite fails at once in the tests that ask for it, and
// names both places.
func TestANestedStoreCallOnSQLiteFailsAtOnceInTests(t *testing.T) {
	FailNestedCalls()
	t.Cleanup(func() { nestedCallsFail.Store(false) })
	st := openSQLiteTest(t, nil)
	tenant := provisionTenant(t, st, "nested")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	calls := map[string]func(inside func()) error{
		"View": func(inside func()) error {
			return st.View(ctx, tenant, func(store.Scope) error { inside(); return nil })
		},
		"Mutate": func(inside func()) error {
			return st.Mutate(ctx, tenant, func(store.Scope) error { inside(); return nil })
		},
		"System": func(inside func()) error {
			return st.System(ctx, func(store.SystemScope) error { inside(); return nil })
		},
		"AuthView": func(inside func()) error {
			return st.AuthView(ctx, func(store.AuthScope) error { inside(); return nil })
		},
	}
	nested := func(outer, inner func(func()) error) (said string) {
		defer func() {
			if p := recover(); p != nil {
				said = fmt.Sprint(p)
			}
		}()
		_ = outer(func() { _ = inner(func() {}) })
		return ""
	}
	for outerName, outer := range calls {
		for innerName, inner := range calls {
			said := nested(outer, inner)
			first, again, found := strings.Cut(said, "opened again at:")
			if !found || !strings.Contains(first, "nested_call_test.go") || !strings.Contains(again, "nested_call_test.go") {
				t.Fatalf("%s inside %s: want a panic that names both places, got %q", innerName, outerName, said)
			}
		}
	}

	// One call after another, and a call of another goroutine that waits for its turn, are fine.
	for name, call := range calls {
		done := make(chan error, 1)
		if err := call(func() { go func() { done <- call(func() {}) }() }); err != nil {
			t.Fatalf("%s after the refused ones: %v", name, err)
		}
		if err := <-done; err != nil {
			t.Fatalf("%s from another goroutine: %v", name, err)
		}
	}
}
