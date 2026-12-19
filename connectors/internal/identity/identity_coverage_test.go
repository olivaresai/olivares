// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package identity_test

import (
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestNewSharedSetDirectCoverage(t *testing.T) {
	if s := identity.NewSharedSet(nil); s.Len() != 0 || s.Has("any") {
		t.Fatalf("NewSharedSet(nil) = len %d, want 0", s.Len())
	}
	if s := identity.NewSharedSet([]string{}); s.Len() != 0 {
		t.Fatalf("NewSharedSet(empty) = len %d, want 0", s.Len())
	}

	s := identity.NewSharedSet([]string{"", "  \t\n ", "RoleA", "rolea", "  ROLEA\t", "RoleB"})
	if s.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", s.Len())
	}
	for _, q := range []string{"rolea", "ROLEA", " \tRoleA\n ", "roleb", "  ROLEB  "} {
		if !s.Has(q) {
			t.Errorf("Has(%q) = false, want true", q)
		}
	}
	for _, q := range []string{"", " \t\n", "rolec", "rolea "} {
		want := q == "rolea "
		if got := s.Has(q); got != want {
			t.Errorf("Has(%q) = %v, want %v", q, got, want)
		}
	}
}

func TestSharedSetZeroValueCoverage(t *testing.T) {
	var zero identity.SharedSet
	if zero.Len() != 0 {
		t.Fatalf("zero SharedSet.Len() = %d, want 0", zero.Len())
	}
	if zero.Has("") || zero.Has("app_rw") {
		t.Fatal("zero SharedSet must report Has == false for all inputs")
	}
	if got := zero.ConfidenceFor(); got != model.ConfidenceAttributed {
		t.Fatalf("zero SharedSet.ConfidenceFor() = %q, want %q", got, model.ConfidenceAttributed)
	}
	if got := zero.ConfidenceFor("a", "b"); got != model.ConfidenceAttributed {
		t.Fatalf("zero SharedSet.ConfidenceFor(a, b) = %q, want %q", got, model.ConfidenceAttributed)
	}
}

func TestConfidenceForOrderWhitespaceAndCaseCoverage(t *testing.T) {
	s := identity.ParseSharedAccounts("  pgbouncer\t, ,ETL_POOL\n,etl_pool")
	if s.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", s.Len())
	}

	cases := []struct {
		name string
		refs []string
		want model.Confidence
	}{
		{"shared first", []string{"PGBOUNCER", "agent-1", "agent-2"}, model.ConfidenceApproximate},
		{"shared middle with whitespace", []string{"agent-1", " \tetl_pool\n ", "agent-2"}, model.ConfidenceApproximate},
		{"shared last", []string{"", "   ", "pgbouncer"}, model.ConfidenceApproximate},
		{"all blank refs", []string{"", "  ", "\t\n"}, model.ConfidenceAttributed},
		{"distinct non-shared refs", []string{"agent-1", "agent-2", "svc@10.0.0.1"}, model.ConfidenceAttributed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.ConfidenceFor(tc.refs...); got != tc.want {
				t.Errorf("ConfidenceFor(%v) = %q, want %q", tc.refs, got, tc.want)
			}
		})
	}
}
