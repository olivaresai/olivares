// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type failingEvaluatorModuleData struct {
	viewErr error
	views   int
}

func (f *failingEvaluatorModuleData) View(_ context.Context, _ model.TenantID, _ func(store.Scope) error) error {
	f.views++
	return f.viewErr
}

func (f *failingEvaluatorModuleData) Mutate(_ context.Context, _ model.TenantID, _ func(store.Scope) error) error {
	return f.viewErr
}

var _ api.ModuleData = (*failingEvaluatorModuleData)(nil)

func TestPermResourceCoverage(t *testing.T) {
	tests := []struct {
		name string
		perm auth.Permission
		want string
	}{
		{name: "two segment permission", perm: "agent:write", want: "agent"},
		{name: "three segment module permission", perm: "governance:policy:write", want: "policy"},
		{name: "four segment permission", perm: "org:governance:policy:admin", want: "policy"},
		{name: "hyphenated resource segment", perm: "sessions:workspace-content:read", want: "workspace-content"},
		{name: "no colon separator", perm: "malformed", want: ""},
		{name: "empty permission", perm: "", want: ""},
		{name: "leading colon only", perm: ":read", want: ""},
		{name: "trailing colon", perm: "agent:", want: "agent"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := permResource(tc.perm); got != tc.want {
				t.Fatalf("permResource(%q) = %q, want %q", tc.perm, got, tc.want)
			}
		})
	}
}

func TestParseABACSpecCoverage(t *testing.T) {
	tests := []struct {
		name      string
		spec      map[string]any
		wantCount int
		wantErr   bool
	}{
		{
			name: "valid single deny rule",
			spec: map[string]any{
				"rules": []any{
					map[string]any{
						"deny":           true,
						"permission":     "agent:write",
						"verb":           "write",
						"resource":       "agent",
						"principal_kind": "token",
						"min_aal":        2,
					},
				},
			},
			wantCount: 1,
		},
		{
			name:      "empty spec map",
			spec:      map[string]any{},
			wantCount: 0,
		},
		{
			name:    "corrupt rules type",
			spec:    map[string]any{"rules": "not-an-array"},
			wantErr: true,
		},
		{
			name: "corrupt min_aal type",
			spec: map[string]any{
				"rules": []any{
					map[string]any{"deny": true, "min_aal": "high"},
				},
			},
			wantErr: true,
		},
		{
			name:    "unmarshalable channel value",
			spec:    map[string]any{"rules": make(chan int)},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseABACSpec(tc.spec)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseABACSpec() succeeded with %+v, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseABACSpec() unexpected error: %v", err)
			}
			if len(got.Rules) != tc.wantCount {
				t.Fatalf("len(Rules) = %d, want %d", len(got.Rules), tc.wantCount)
			}
		})
	}
}

func TestABACRuleMatchesCoverage(t *testing.T) {
	tests := []struct {
		name string
		rule abacRule
		req  auth.Request
		want bool
	}{
		{
			name: "exact permission matches",
			rule: abacRule{Deny: true, Permission: "agent:write"},
			req:  auth.Request{Permission: "agent:write"},
			want: true,
		},
		{
			name: "exact permission mismatch",
			rule: abacRule{Deny: true, Permission: "agent:write"},
			req:  auth.Request{Permission: "agent:read"},
			want: false,
		},
		{
			name: "verb matches",
			rule: abacRule{Deny: true, Verb: auth.VerbAdmin},
			req:  auth.Request{Permission: "governance:policy:admin"},
			want: true,
		},
		{
			name: "verb mismatch",
			rule: abacRule{Deny: true, Verb: auth.VerbAdmin},
			req:  auth.Request{Permission: "governance:policy:read"},
			want: false,
		},
		{
			name: "resource matches across namespace",
			rule: abacRule{Deny: true, Resource: "policy"},
			req:  auth.Request{Permission: "governance:policy:write"},
			want: true,
		},
		{
			name: "resource mismatch",
			rule: abacRule{Deny: true, Resource: "policy"},
			req:  auth.Request{Permission: "governance:approval:write"},
			want: false,
		},
		{
			name: "principal kind token matches token",
			rule: abacRule{Deny: true, PrincipalKind: string(auth.KindToken)},
			req:  auth.Request{Principal: auth.Principal{Kind: auth.KindToken}, Permission: "agent:write"},
			want: true,
		},
		{
			name: "principal kind token does not match user",
			rule: abacRule{Deny: true, PrincipalKind: string(auth.KindToken)},
			req:  auth.Request{Principal: auth.Principal{Kind: auth.KindUser}, Permission: "agent:write"},
			want: false,
		},
		{
			name: "min AAL denies principal below threshold",
			rule: abacRule{Deny: true, Permission: "governance:policy:admin", MinAAL: 3},
			req:  auth.Request{Principal: auth.Principal{Kind: auth.KindUser, AAL: 2}, Permission: "governance:policy:admin"},
			want: true,
		},
		{
			name: "min AAL allows principal at exact threshold",
			rule: abacRule{Deny: true, Permission: "governance:policy:admin", MinAAL: 3},
			req:  auth.Request{Principal: auth.Principal{Kind: auth.KindUser, AAL: 3}, Permission: "governance:policy:admin"},
			want: false,
		},
		{
			name: "min AAL allows principal above threshold",
			rule: abacRule{Deny: true, Permission: "governance:policy:admin", MinAAL: 2},
			req:  auth.Request{Principal: auth.Principal{Kind: auth.KindUser, AAL: 3}, Permission: "governance:policy:admin"},
			want: false,
		},
		{
			name: "min AAL denies token with zero assurance",
			rule: abacRule{Deny: true, Permission: "governance:policy:admin", MinAAL: 1},
			req:  auth.Request{Principal: auth.Principal{Kind: auth.KindToken, AAL: 0}, Permission: "governance:policy:admin"},
			want: true,
		},
		{
			name: "combined selectors require all conditions",
			rule: abacRule{Deny: true, Resource: "policy", Verb: auth.VerbWrite, PrincipalKind: string(auth.KindUser), MinAAL: 3},
			req:  auth.Request{Principal: auth.Principal{Kind: auth.KindUser, AAL: 1}, Permission: "governance:policy:write"},
			want: true,
		},
		{
			name: "combined selectors fail when one differs",
			rule: abacRule{Deny: true, Resource: "policy", Verb: auth.VerbWrite, PrincipalKind: string(auth.KindToken), MinAAL: 3},
			req:  auth.Request{Principal: auth.Principal{Kind: auth.KindUser, AAL: 1}, Permission: "governance:policy:write"},
			want: false,
		},
		{
			name: "split session permission matches legacy deny rule",
			rule: abacRule{Deny: true, Permission: "sessions:run:read"},
			req:  auth.Request{Permission: "sessions:output:read"},
			want: true,
		},
		{
			name: "split workspace content permission matches legacy workspace read rule",
			rule: abacRule{Deny: true, Resource: "workspace", Verb: auth.VerbRead},
			req:  auth.Request{Permission: "sessions:workspace-content:read"},
			want: true,
		},
		{
			name: "split session permission respects principal kind on legacy fallback",
			rule: abacRule{Deny: true, Permission: "sessions:run:write", PrincipalKind: string(auth.KindToken)},
			req:  auth.Request{Principal: auth.Principal{Kind: auth.KindUser}, Permission: "sessions:stop:write"},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rule.matches(tc.req); got != tc.want {
				t.Fatalf("matches() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEvaluatorEvaluateAndInvalidateCoverage(t *testing.T) {
	tenantA := model.NewTenantID()
	tenantB := model.NewTenantID()

	t.Run("zero and system tenants short-circuit without touching store", func(t *testing.T) {
		data := &failingEvaluatorModuleData{viewErr: errors.New("store should not be called")}
		ev := &evaluator{data: data}

		for _, tenant := range []model.TenantID{"", model.SystemTenantID} {
			dec, err := ev.Evaluate(context.Background(), auth.Request{Tenant: tenant, Permission: "agent:write"})
			if err != nil {
				t.Fatalf("tenant %q: unexpected error: %v", tenant, err)
			}
			if !dec.Allow {
				t.Fatalf("tenant %q: Allow = false, want true", tenant)
			}
		}
		if data.views != 0 {
			t.Fatalf("store View calls = %d, want 0", data.views)
		}
	})

	t.Run("nil module data allows without restriction", func(t *testing.T) {
		ev := &evaluator{}
		dec, err := ev.Evaluate(context.Background(), auth.Request{Tenant: tenantA, Permission: "agent:write"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !dec.Allow || dec.Reason != "no policy engine wired" {
			t.Fatalf("decision = %+v, want allow with no policy engine wired", dec)
		}
	})

	t.Run("transient load error fails open and is not cached", func(t *testing.T) {
		data := &failingEvaluatorModuleData{viewErr: errors.New("connection refused")}
		ev := &evaluator{data: data}
		req := auth.Request{Tenant: tenantA, Permission: "agent:write"}

		for i := 1; i <= 2; i++ {
			dec, err := ev.Evaluate(context.Background(), req)
			if err != nil {
				t.Fatalf("attempt %d: unexpected error: %v", i, err)
			}
			if !dec.Allow || dec.Reason != "policy load unavailable" {
				t.Fatalf("attempt %d: decision = %+v, want fail-open allow", i, dec)
			}
		}
		if data.views != 2 {
			t.Fatalf("store View calls = %d, want 2 (load error must not be cached)", data.views)
		}
	})

	t.Run("corrupt cached policy fails closed", func(t *testing.T) {
		data := &failingEvaluatorModuleData{viewErr: errors.New("unused")}
		ev := &evaluator{
			data: data,
			cache: map[model.TenantID]*compiledSet{
				tenantA: {err: errCorruptPolicy},
			},
		}

		dec, err := ev.Evaluate(context.Background(), auth.Request{Tenant: tenantA, Permission: "agent:read"})
		if !errors.Is(err, errCorruptPolicy) {
			t.Fatalf("err = %v, want %v", err, errCorruptPolicy)
		}
		if dec.Allow {
			t.Fatalf("Allow = true on corrupt policy, want false")
		}
	})

	t.Run("cached rules enforce tenant isolation and invalidate evicts target tenant only", func(t *testing.T) {
		data := &failingEvaluatorModuleData{viewErr: errors.New("store unavailable")}
		ev := &evaluator{
			data: data,
			cache: map[model.TenantID]*compiledSet{
				tenantA: {
					rules: []abacRule{{Deny: true, Permission: "agent:write"}},
				},
				tenantB: {
					rules: []abacRule{{Deny: true, Permission: "agent:admin"}},
				},
			},
		}

		decA, err := ev.Evaluate(context.Background(), auth.Request{Tenant: tenantA, Permission: "agent:write"})
		if err != nil {
			t.Fatalf("tenantA Evaluate error: %v", err)
		}
		if decA.Allow || decA.Class != auth.ClassPolicy {
			t.Fatalf("tenantA decision = %+v, want deny with ClassPolicy", decA)
		}

		decB, err := ev.Evaluate(context.Background(), auth.Request{Tenant: tenantB, Permission: "agent:write"})
		if err != nil {
			t.Fatalf("tenantB Evaluate error: %v", err)
		}
		if !decB.Allow {
			t.Fatalf("tenantB decision = %+v, want allow", decB)
		}

		ev.invalidate(tenantA)
		// After invalidation, tenantA misses cache and hits the failing store (fail-open);
		// tenantB remains cached and still denies agent:admin without hitting the store.
		decAAfter, err := ev.Evaluate(context.Background(), auth.Request{Tenant: tenantA, Permission: "agent:write"})
		if err != nil || !decAAfter.Allow {
			t.Fatalf("tenantA post-invalidate decision = %+v, err = %v; want cache miss", decAAfter, err)
		}
		if data.views != 1 {
			t.Fatalf("store View calls = %d, want 1", data.views)
		}

		decBAdmin, err := ev.Evaluate(context.Background(), auth.Request{Tenant: tenantB, Permission: "agent:admin"})
		if err != nil || decBAdmin.Allow || decBAdmin.Class != auth.ClassPolicy {
			t.Fatalf("tenantB admin decision = %+v, err = %v; want cached deny", decBAdmin, err)
		}
		if data.views != 1 {
			t.Fatalf("store View calls after tenantB check = %d, want 1", data.views)
		}
	})
}
