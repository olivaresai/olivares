// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// OpLikeFold finds the same rows on SQLite and PostgreSQL: it ignores the case of A to Z and of
// no other letter, and only % and _ are wildcards.
func TestLikeFoldFindsTheSameRowsOnSQLite(t *testing.T) { checkLikeFold(t, openSQLiteTest(t, nil)) }

func TestLikeFoldFindsTheSameRowsOnPostgres(t *testing.T) {
	st, _ := openAccessEvidencePG(t)
	checkLikeFold(t, st)
}

func checkLikeFold(t *testing.T, st store.Store) {
	t.Helper()
	ctx := context.Background()
	tenant := provisionTenant(t, st, "like")
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		for _, name := range []string{"user:abc", "USER:Abc", "a%b", "A_B", `a\b`, "axb", "AÖO", "aöo"} {
			if _, err := sc.Agents().Create(ctx, model.Agent{Name: name, Kind: "mcp", Status: model.StatusActive}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for pattern, want := range map[string][]string{
		"%user:a%":  {"USER:Abc", "user:abc"},
		"%SER:ABC%": {"USER:Abc", "user:abc"},
		"User:Ab_":  {"USER:Abc", "user:abc"},
		"user":      nil,
		`A\%B`:      {"a%b"},
		`a\_b`:      {"A_B"},
		`A\\B`:      {`a\b`},
		"a_b":       {"A_B", "a%b", `a\b`, "axb"},
		"%öO":       {"aöo"},
		"aÖ%":       {"AÖO"},
	} {
		var got []string
		if err := st.View(ctx, tenant, func(sc store.Scope) error {
			got = nil
			agents, _, err := sc.Agents().List(ctx, model.Query{Filters: []model.Filter{{Column: "name", Op: model.OpLikeFold, Value: pattern}}})
			for _, a := range agents {
				got = append(got, a.Name)
			}
			return err
		}); err != nil {
			t.Fatalf("%q: %v", pattern, err)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%q finds %q, want %q", pattern, got, want)
		}
	}
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		_, _, err := sc.Agents().List(ctx, model.Query{Filters: []model.Filter{{Column: "name", Op: model.OpLikeFold, Value: 7}}})
		return err
	}); err == nil {
		t.Error("a pattern that is not text was accepted")
	}
}
