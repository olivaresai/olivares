// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package identity_test

import (
	"sync"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestNewSharedSetNormalizationAndDedupP66(t *testing.T) {
	if s := identity.NewSharedSet(nil); s.Len() != 0 {
		t.Fatalf("NewSharedSet(nil).Len() = %d, want 0", s.Len())
	}
	if s := identity.NewSharedSet([]string{}); s.Len() != 0 {
		t.Fatalf("NewSharedSet(empty).Len() = %d, want 0", s.Len())
	}

	s := identity.NewSharedSet([]string{
		"  App_RW ",
		"app_rw",
		"\tETL_Pool\n",
		"   ",
		"",
		"etl_pool",
	})
	if s.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", s.Len())
	}
	if !s.Has("app_rw") || !s.Has("ETL_POOL") {
		t.Fatal("normalized entries missing from SharedSet")
	}
}

func TestParseSharedAccountsEdgeDelimitersP66(t *testing.T) {
	cases := []struct {
		name    string
		csv     string
		wantLen int
		member  string
	}{
		{"whitespace only", "   \t\n  ", 0, "app"},
		{"leading and trailing commas", ",svc_a,svc_b,", 2, "svc_a"},
		{"consecutive commas", "svc_a,,,svc_b", 2, "svc_b"},
		{"single iam role arn", "arn:aws:iam::111122223333:role/DataPool", 1, "ARN:AWS:IAM::111122223333:ROLE/DATAPOOL"},
		{"mysql user host", "pool_user@10.0.1.%", 1, "POOL_USER@10.0.1.%"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := identity.ParseSharedAccounts(tc.csv)
			if s.Len() != tc.wantLen {
				t.Fatalf("Len() = %d, want %d", s.Len(), tc.wantLen)
			}
			wantHas := tc.wantLen > 0
			if got := s.Has(tc.member); got != wantHas {
				t.Fatalf("Has(%q) = %v, want %v", tc.member, got, wantHas)
			}
		})
	}
}

func TestHasWhitespaceAndCaseInsensitivityP66(t *testing.T) {
	s := identity.ParseSharedAccounts("pgbouncer, shared-role")

	for _, ref := range []string{"pgbouncer", " PGBOUNCER ", "\tpgbouncer\n", "SHARED-ROLE"} {
		if !s.Has(ref) {
			t.Errorf("Has(%q) = false, want true", ref)
		}
	}
	for _, ref := range []string{"", "   ", "\t\n", "pgbouncer2", "pg", "shared-role-extra"} {
		if s.Has(ref) {
			t.Errorf("Has(%q) = true, want false", ref)
		}
	}

	var zero identity.SharedSet
	if zero.Len() != 0 || zero.Has("pgbouncer") {
		t.Fatal("zero-value SharedSet must be empty and never match")
	}
}

func TestConfidenceForMultipleRefsOrderingP66(t *testing.T) {
	shared := identity.ParseSharedAccounts("pool_rw, shared_iam")

	cases := []struct {
		name string
		refs []string
		want model.Confidence
	}{
		{"first ref shared", []string{"pool_rw", "agent-1", "agent-2"}, model.ConfidenceApproximate},
		{"middle ref shared", []string{"agent-1", "  SHARED_IAM  ", "agent-2"}, model.ConfidenceApproximate},
		{"last ref shared", []string{"agent-1", "agent-2", "pool_rw"}, model.ConfidenceApproximate},
		{"blanks with shared", []string{"", "   ", "pool_rw"}, model.ConfidenceApproximate},
		{"all distinct non-shared", []string{"agent-1", "agent-2", "agent-3"}, model.ConfidenceAttributed},
		{"no args", nil, model.ConfidenceAttributed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shared.ConfidenceFor(tc.refs...); got != tc.want {
				t.Fatalf("ConfidenceFor(%v) = %q, want %q", tc.refs, got, tc.want)
			}
		})
	}

	var zero identity.SharedSet
	if got := zero.ConfidenceFor("pool_rw", "shared_iam"); got != model.ConfidenceAttributed {
		t.Fatalf("zero.ConfidenceFor = %q, want %q", got, model.ConfidenceAttributed)
	}
}

func TestSharedSetConcurrentReadsP66(t *testing.T) {
	if identity.OriginKind != "identity" {
		t.Fatalf("OriginKind = %q, want identity", identity.OriginKind)
	}
	s := identity.ParseSharedAccounts("shared_a, shared_b, shared_c")

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if s.Len() != 3 {
					t.Errorf("Len() = %d, want 3", s.Len())
				}
				if !s.Has("SHARED_B") || s.Has("private_user") {
					t.Errorf("unexpected Has result")
				}
				if got := s.ConfidenceFor("private_user", "shared_c"); got != model.ConfidenceApproximate {
					t.Errorf("ConfidenceFor shared = %q, want approximate", got)
				}
				if got := s.ConfidenceFor("private_user"); got != model.ConfidenceAttributed {
					t.Errorf("ConfidenceFor private = %q, want attributed", got)
				}
			}
		}()
	}
	wg.Wait()
}
