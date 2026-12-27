// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type errModuleData struct {
	err error
}

func (d errModuleData) View(context.Context, model.TenantID, func(store.Scope) error) error {
	return d.err
}

func (d errModuleData) Mutate(context.Context, model.TenantID, func(store.Scope) error) error {
	return d.err
}

var _ api.ModuleData = errModuleData{}

func TestPolicyValidateAndCanonicalizeABACCoverage(t *testing.T) {
	tooManyRules := make([]map[string]any, maxABACRules+1)
	for i := range tooManyRules {
		tooManyRules[i] = map[string]any{"deny": true, "verb": "write"}
	}
	tooManyRaw, err := json.Marshal(map[string]any{"rules": tooManyRules})
	if err != nil {
		t.Fatalf("marshal oversized rules: %v", err)
	}
	longMatch := strings.Repeat("a", maxMatchLen+1)

	cases := []struct {
		name      string
		req       policyRequest
		wantErr   string
		checkSpec func(t *testing.T, got map[string]any)
	}{
		{
			name:    "empty name rejected",
			req:     policyRequest{Name: "   ", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"verb":"write"}]}`)},
			wantErr: "name is required",
		},
		{
			name:    "unknown kind rejected",
			req:     policyRequest{Name: "p1", Kind: "unknown_kind", Spec: json.RawMessage(`{}`)},
			wantErr: "kind must be one of",
		},
		{
			name:    "null abac spec rejected as empty rules",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`null`)},
			wantErr: "at least one rule",
		},
		{
			name:    "empty abac spec rejected as empty rules",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC},
			wantErr: "at least one rule",
		},
		{
			name:    "unknown field smuggled in abac spec rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"verb":"write"}],"secret":"x"}`)},
			wantErr: "invalid abac spec",
		},
		{
			name:    "unknown field smuggled inside abac rule rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"verb":"write","extra":"bad"}]}`)},
			wantErr: "invalid abac spec",
		},
		{
			name:    "rule count above cap rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: tooManyRaw},
			wantErr: "too many rules",
		},
		{
			name:    "allow rule rejected because abac is deny-only",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":false,"verb":"read"}]}`)},
			wantErr: "every abac rule must be a deny rule",
		},
		{
			name:    "invalid verb rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"verb":"execute"}]}`)},
			wantErr: "rule verb must be one of read, write, admin",
		},
		{
			name:    "invalid principal_kind rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"principal_kind":"service"}]}`)},
			wantErr: "rule principal_kind must be one of user, token",
		},
		{
			name:    "permission exceeding max length rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"permission":"` + longMatch + `"}]}`)},
			wantErr: "rule match value too long",
		},
		{
			name:    "resource exceeding max length rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"resource":"` + longMatch + `"}]}`)},
			wantErr: "rule match value too long",
		},
		{
			name:    "inline url credential in permission rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"permission":"https://user:pass@example.com"}]}`)},
			wantErr: "must not contain a credential",
		},
		{
			name:    "inline secret assignment in resource rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"resource":"api_key=redacted"}]}`)},
			wantErr: "must not contain a credential",
		},
		{
			name:    "negative min_aal rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"min_aal":-1}]}`)},
			wantErr: "rule min_aal must be between 1 and 3",
		},
		{
			name:    "min_aal above 3 rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true,"min_aal":4}]}`)},
			wantErr: "rule min_aal must be between 1 and 3",
		},
		{
			name:    "selectorless deny-all rule rejected",
			req:     policyRequest{Name: "p1", Kind: policyKindABAC, Spec: json.RawMessage(`{"rules":[{"deny":true}]}`)},
			wantErr: "must select at least one",
		},
		{
			name: "min_aal alone is a valid selector",
			req:  policyRequest{Name: "  step-up  ", Kind: "  ABAC ", Spec: json.RawMessage(`{"rules":[{"deny":true,"min_aal":3}]}`)},
			checkSpec: func(t *testing.T, got map[string]any) {
				t.Helper()
				rules, ok := got["rules"].([]any)
				if !ok || len(rules) != 1 {
					t.Fatalf("rules = %#v, want 1 rule", got["rules"])
				}
				rule := rules[0].(map[string]any)
				if rule["min_aal"] != float64(3) || rule["deny"] != true {
					t.Fatalf("canonical rule = %#v, want min_aal=3 deny=true", rule)
				}
			},
		},
		{
			name: "rule fields normalized and trimmed",
			req:  policyRequest{Name: "norm", Kind: "ABAC", Spec: json.RawMessage(`{"rules":[{"deny":true,"permission":"  governance:policy:admin ","verb":" ADMIN ","resource":"  policy ","principal_kind":" TOKEN "}]}`)},
			checkSpec: func(t *testing.T, got map[string]any) {
				t.Helper()
				rule := got["rules"].([]any)[0].(map[string]any)
				if rule["permission"] != "governance:policy:admin" || rule["verb"] != "admin" || rule["resource"] != "policy" || rule["principal_kind"] != "token" {
					t.Fatalf("canonical rule = %#v", rule)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.req
			got, msg := req.validateAndCanonicalize()
			if tc.wantErr != "" {
				if msg == "" || !strings.Contains(msg, tc.wantErr) {
					t.Fatalf("validateAndCanonicalize() msg = %q (got=%#v), want substring %q", msg, got, tc.wantErr)
				}
				return
			}
			if msg != "" {
				t.Fatalf("unexpected error message: %q", msg)
			}
			if tc.checkSpec != nil {
				tc.checkSpec(t, got)
			}
		})
	}
}

func TestPolicyValidateAndCanonicalizeApprovalAndGrantExpiryCoverage(t *testing.T) {
	tooManyPaths := make([]string, maxChangePaths+1)
	for i := range tooManyPaths {
		tooManyPaths[i] = "docs/*.md"
	}
	tooManyPathsRaw, err := json.Marshal(map[string]any{"sensitive_paths": tooManyPaths})
	if err != nil {
		t.Fatalf("marshal sensitive_paths: %v", err)
	}
	longVal := strings.Repeat("x", maxMatchLen+1)

	cases := []struct {
		name    string
		req     policyRequest
		wantErr string
	}{
		{
			name: "grant_expiry empty spec allowed",
			req:  policyRequest{Name: "ge-empty", Kind: policyKindGrantExpiry},
		},
		{
			name: "grant_expiry null spec allowed",
			req:  policyRequest{Name: "ge-null", Kind: policyKindGrantExpiry, Spec: json.RawMessage(`null`)},
		},
		{
			name:    "grant_expiry unknown field rejected",
			req:     policyRequest{Name: "ge-unk", Kind: policyKindGrantExpiry, Spec: json.RawMessage(`{"default_seconds":60,"extra":1}`)},
			wantErr: "invalid grant_expiry spec",
		},
		{
			name:    "grant_expiry negative default rejected",
			req:     policyRequest{Name: "ge-neg", Kind: policyKindGrantExpiry, Spec: json.RawMessage(`{"default_seconds":-1}`)},
			wantErr: "default_seconds and maximum_seconds must be whole numbers",
		},
		{
			name:    "grant_expiry above one year cap rejected",
			req:     policyRequest{Name: "ge-cap", Kind: policyKindGrantExpiry, Spec: json.RawMessage(`{"maximum_seconds":31536001}`)},
			wantErr: "default_seconds and maximum_seconds must be whole numbers",
		},
		{
			name:    "grant_expiry default exceeding maximum rejected",
			req:     policyRequest{Name: "ge-order", Kind: policyKindGrantExpiry, Spec: json.RawMessage(`{"default_seconds":120,"maximum_seconds":60}`)},
			wantErr: "default_seconds cannot exceed maximum_seconds",
		},
		{
			name: "grant_expiry valid equal bounds accepted",
			req:  policyRequest{Name: "ge-ok", Kind: policyKindGrantExpiry, Spec: json.RawMessage(`{"default_seconds":3600,"maximum_seconds":3600}`)},
		},
		{
			name:    "approval unknown field rejected",
			req:     policyRequest{Name: "ap-unk", Kind: policyKindApproval, Spec: json.RawMessage(`{"required_approvals":1,"bogus":true}`)},
			wantErr: "invalid approval spec",
		},
		{
			name:    "approval float required_approvals yields plain sentence",
			req:     policyRequest{Name: "ap-float", Kind: policyKindApproval, Spec: json.RawMessage(`{"required_approvals":1.5}`)},
			wantErr: "required_approvals must be a whole number from 0 to 64.",
		},
		{
			name:    "approval expires_in_seconds above cap rejected",
			req:     policyRequest{Name: "ap-exp", Kind: policyKindApproval, Spec: json.RawMessage(`{"expires_in_seconds":31536001}`)},
			wantErr: "expires_in_seconds must be a whole number from 0 to 31536000",
		},
		{
			name:    "approval escalate_in_seconds above cap rejected",
			req:     policyRequest{Name: "ap-esc", Kind: policyKindApproval, Spec: json.RawMessage(`{"escalate_in_seconds":31536001}`)},
			wantErr: "escalate_in_seconds must be a whole number from 0 to 31536000",
		},
		{
			name:    "approval match action too long rejected",
			req:     policyRequest{Name: "ap-act", Kind: policyKindApproval, Spec: json.RawMessage(`{"match":{"action":"` + longVal + `"}}`)},
			wantErr: "match value too long",
		},
		{
			name:    "approval invalid risk_tier rejected",
			req:     policyRequest{Name: "ap-tier", Kind: policyKindApproval, Spec: json.RawMessage(`{"risk_tier":"extreme"}`)},
			wantErr: "risk_tier must be one of low, medium, high, critical",
		},
		{
			name:    "approval invalid change_class rejected",
			req:     policyRequest{Name: "ap-cc", Kind: policyKindApproval, Spec: json.RawMessage(`{"match":{"change_class":"binary"}}`)},
			wantErr: "match.change_class must be one of docs_only, code, sensitive",
		},
		{
			name:    "approval sensitive_paths too many globs rejected",
			req:     policyRequest{Name: "ap-many", Kind: policyKindApproval, Spec: tooManyPathsRaw},
			wantErr: "sensitive_paths lists too many globs",
		},
		{
			name:    "approval sensitive_paths traversal glob rejected",
			req:     policyRequest{Name: "ap-trav", Kind: policyKindApproval, Spec: json.RawMessage(`{"sensitive_paths":["../etc/passwd"]}`)},
			wantErr: "sensitive_paths holds an invalid glob",
		},
		{
			name:    "approval sensitive_paths too many double stars rejected",
			req:     policyRequest{Name: "ap-stars", Kind: policyKindApproval, Spec: json.RawMessage(`{"sensitive_paths":["a/**/b/**/c/**"]}`)},
			wantErr: "sensitive_paths holds an invalid glob",
		},
		{
			name:    "approval critical tier with single approval rejected",
			req:     policyRequest{Name: "ap-crit1", Kind: policyKindApproval, Spec: json.RawMessage(`{"risk_tier":"CRITICAL","required_approvals":1}`)},
			wantErr: "a critical action requires at least 2 approvals",
		},
		{
			name: "approval critical tier with unset required_approvals accepted",
			req:  policyRequest{Name: "ap-crit0", Kind: policyKindApproval, Spec: json.RawMessage(`{"risk_tier":"critical"}`)},
		},
		{
			name: "approval critical tier with two approvals accepted",
			req:  policyRequest{Name: "ap-crit2", Kind: policyKindApproval, Spec: json.RawMessage(`{"risk_tier":"critical","required_approvals":2}`)},
		},
		{
			name:    "approval change_record invalid system rejected",
			req:     policyRequest{Name: "ap-cr", Kind: policyKindApproval, Spec: json.RawMessage(`{"change_record":{"system":"linear","key":"CHG001"}}`)},
			wantErr: "change_record.system must be one of servicenow, jira",
		},
		{
			name: "approval change_record valid servicenow accepted",
			req:  policyRequest{Name: "ap-cr-ok", Kind: policyKindApproval, Spec: json.RawMessage(`{"change_record":{"system":"ServiceNow","key":"CHG0030001","states":["Approved"]}}`)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.req
			got, msg := req.validateAndCanonicalize()
			if tc.wantErr != "" {
				if msg == "" || !strings.Contains(msg, tc.wantErr) {
					t.Fatalf("validateAndCanonicalize() msg = %q (got=%#v), want substring %q", msg, got, tc.wantErr)
				}
				return
			}
			if msg != "" {
				t.Fatalf("unexpected error: %q", msg)
			}
			if got == nil {
				t.Fatal("canonical spec map must be non-nil")
			}
		})
	}
}

func TestApprovalCommunityLineAndKeepsDisabledPolicyCoverage(t *testing.T) {
	communityCases := []struct {
		name string
		spec approvalSpec
		want bool
	}{
		{name: "empty review spec within community line", spec: approvalSpec{RequiredApprovals: 1}, want: true},
		{name: "matching high default tier and single review", spec: approvalSpec{RequiredApprovals: 1, RiskTier: string(RiskTierHigh), Match: approvalMatch{Action: "custom.review"}}, want: true},
		{name: "matching critical default tier with quorum two", spec: approvalSpec{RequiredApprovals: 2, RiskTier: string(RiskTierCritical), Match: approvalMatch{Action: "deploy.apply"}}, want: true},
		{name: "explicit tier on empty action is business", spec: approvalSpec{RequiredApprovals: 1, RiskTier: string(RiskTierHigh)}, want: false},
		{name: "lowering tier from default is business", spec: approvalSpec{RequiredApprovals: 1, RiskTier: string(RiskTierLow), Match: approvalMatch{Action: "custom.review"}}, want: false},
		{name: "raising quorum above default floor is business", spec: approvalSpec{RequiredApprovals: 2, Match: approvalMatch{Action: "custom.review"}}, want: false},
		{name: "change_class selector is business", spec: approvalSpec{Match: approvalMatch{ChangeClass: "sensitive"}}, want: false},
		{name: "sensitive_paths is business", spec: approvalSpec{SensitivePaths: []string{"auth/**"}}, want: false},
		{name: "require_other_than_launcher is business", spec: approvalSpec{RequireOtherThanLauncher: true}, want: false},
		{name: "fallback_group is business", spec: approvalSpec{EscalateInSeconds: 60, FallbackGroup: "On call"}, want: false},
		{name: "change_record binding is business", spec: approvalSpec{ChangeRecord: &changeRecordSpec{System: "jira", Key: "CHG-101"}}, want: false},
	}
	for _, tc := range communityCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := withinCommunityApprovalLine(tc.spec); got != tc.want {
				t.Fatalf("withinCommunityApprovalLine(%+v) = %v, want %v", tc.spec, got, tc.want)
			}
		})
	}

	stored := model.Policy{
		Name:    "legacy-approval",
		Kind:    policyKindApproval,
		Enabled: true,
		Spec:    map[string]any{"required_approvals": float64(2), "match": map[string]any{"action": "custom.review"}},
	}
	canon := map[string]any{"required_approvals": float64(2), "match": map[string]any{"action": "custom.review"}}

	disableCases := []struct {
		name string
		req  policyRequest
		want bool
	}{
		{name: "enabling is authoring not disable", req: policyRequest{Name: stored.Name, Kind: stored.Kind, Enabled: true}, want: false},
		{name: "renaming while disabling is authoring", req: policyRequest{Name: "other", Kind: stored.Kind, Enabled: false}, want: false},
		{name: "kind mismatch is not disable", req: policyRequest{Name: stored.Name, Kind: policyKindABAC, Enabled: false}, want: false},
		{name: "identical canonical spec preserves disable", req: policyRequest{Name: stored.Name, Kind: stored.Kind, Enabled: false}, want: true},
	}
	for _, tc := range disableCases {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.req
			got, err := req.keepsDisabledPolicy(stored, canon)
			if err != nil {
				t.Fatalf("keepsDisabledPolicy error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("keepsDisabledPolicy = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestABACRuleMatchingAndPermResourceCoverage(t *testing.T) {
	permCases := []struct {
		perm auth.Permission
		want string
	}{
		{perm: "agent:write", want: "agent"},
		{perm: "governance:policy:admin", want: "policy"},
		{perm: "a:b:c:read", want: "c"},
		{perm: "malformed", want: ""},
		{perm: ":read", want: ""},
		{perm: "", want: ""},
	}
	for _, tc := range permCases {
		if got := permResource(tc.perm); got != tc.want {
			t.Errorf("permResource(%q) = %q, want %q", tc.perm, got, tc.want)
		}
	}

	tenant := model.NewTenantID()
	userAAL1 := auth.Principal{Kind: auth.KindUser, AAL: 1}
	userAAL3 := auth.Principal{Kind: auth.KindUser, AAL: 3}
	tok := auth.Principal{Kind: auth.KindToken, AAL: 0}

	matchCases := []struct {
		name string
		rule abacRule
		req  auth.Request
		want bool
	}{
		{
			name: "exact permission match",
			rule: abacRule{Deny: true, Permission: "governance:policy:admin"},
			req:  auth.Request{Principal: userAAL1, Permission: "governance:policy:admin", Tenant: tenant},
			want: true,
		},
		{
			name: "exact permission mismatch",
			rule: abacRule{Deny: true, Permission: "governance:policy:admin"},
			req:  auth.Request{Principal: userAAL1, Permission: "governance:policy:read", Tenant: tenant},
			want: false,
		},
		{
			name: "multi-selector AND requires all fields",
			rule: abacRule{Deny: true, Verb: auth.VerbWrite, Resource: "policy", PrincipalKind: string(auth.KindToken)},
			req:  auth.Request{Principal: userAAL1, Permission: "governance:policy:write", Tenant: tenant},
			want: false,
		},
		{
			name: "multi-selector AND matches when all fields match",
			rule: abacRule{Deny: true, Verb: auth.VerbWrite, Resource: "policy", PrincipalKind: string(auth.KindToken)},
			req:  auth.Request{Principal: tok, Permission: "governance:policy:write", Tenant: tenant},
			want: true,
		},
		{
			name: "min_aal denies token with zero assurance",
			rule: abacRule{Deny: true, MinAAL: 1},
			req:  auth.Request{Principal: tok, Permission: "agent:read", Tenant: tenant},
			want: true,
		},
		{
			name: "min_aal denies under-assured user",
			rule: abacRule{Deny: true, PrincipalKind: string(auth.KindUser), MinAAL: 3},
			req:  auth.Request{Principal: userAAL1, Permission: "governance:policy:admin", Tenant: tenant},
			want: true,
		},
		{
			name: "min_aal allows caller meeting assurance bar",
			rule: abacRule{Deny: true, PrincipalKind: string(auth.KindUser), MinAAL: 3},
			req:  auth.Request{Principal: userAAL3, Permission: "governance:policy:admin", Tenant: tenant},
			want: false,
		},
		{
			name: "legacy split session output read matches legacy run read rule",
			rule: abacRule{Deny: true, Permission: "sessions:run:read"},
			req:  auth.Request{Principal: userAAL1, Permission: "sessions:output:read", Tenant: tenant},
			want: true,
		},
		{
			name: "legacy split session git write matches legacy run resource rule",
			rule: abacRule{Deny: true, Resource: "run", Verb: auth.VerbWrite},
			req:  auth.Request{Principal: userAAL1, Permission: "sessions:git:write", Tenant: tenant},
			want: true,
		},
		{
			name: "legacy split session terminal write matches legacy workspace write rule",
			rule: abacRule{Deny: true, Permission: "sessions:workspace:write"},
			req:  auth.Request{Principal: userAAL1, Permission: "sessions:terminal:write", Tenant: tenant},
			want: true,
		},
		{
			name: "legacy split session workspace-content read matches legacy workspace read rule",
			rule: abacRule{Deny: true, Permission: "sessions:workspace:read"},
			req:  auth.Request{Principal: userAAL1, Permission: "sessions:workspace-content:read", Tenant: tenant},
			want: true,
		},
	}

	for _, tc := range matchCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rule.matches(tc.req); got != tc.want {
				t.Fatalf("rule %+v matches(%+v) = %v, want %v", tc.rule, tc.req, got, tc.want)
			}
		})
	}
}

func TestABACEvaluatorFailClosedAndTenantIsolationCoverage(t *testing.T) {
	ctx := context.Background()
	tenantA := model.NewTenantID()
	tenantB := model.NewTenantID()

	t.Run("zero and system tenants short-circuit allow", func(t *testing.T) {
		e := &evaluator{}
		for _, tid := range []model.TenantID{"", model.SystemTenantID} {
			d, err := e.Evaluate(ctx, auth.Request{Tenant: tid, Permission: "agent:write"})
			if err != nil || !d.Allow {
				t.Fatalf("Evaluate(tenant=%q) = %+v, %v; want allow, nil", tid, d, err)
			}
		}
	})

	t.Run("unwired data handle allows without error", func(t *testing.T) {
		e := &evaluator{}
		d, err := e.Evaluate(ctx, auth.Request{Tenant: tenantA, Permission: "agent:write"})
		if err != nil || !d.Allow {
			t.Fatalf("Evaluate with nil data = %+v, %v; want allow, nil", d, err)
		}
	})

	t.Run("store error fails closed and is not cached", func(t *testing.T) {
		offline := errors.New("store offline")
		e := &evaluator{data: errModuleData{err: offline}}
		d, err := e.Evaluate(ctx, auth.Request{Tenant: tenantA, Permission: "agent:write"})
		if !errors.Is(err, offline) || d.Allow {
			t.Fatalf("Evaluate on store error = %+v, %v; want a refusal with the store's error", d, err)
		}
		if _, cached := e.cache[tenantA]; cached {
			t.Fatal("a store error must not be cached")
		}
	})

	t.Run("corrupt compiled set fails closed with errCorruptPolicy", func(t *testing.T) {
		e := &evaluator{
			data: errModuleData{err: errors.New("should hit cache")},
			cache: map[model.TenantID]*compiledSet{
				tenantA: {err: errCorruptPolicy},
				tenantB: {rules: []abacRule{{Deny: true, Verb: auth.VerbWrite}}},
			},
		}
		d, err := e.Evaluate(ctx, auth.Request{Tenant: tenantA, Permission: "agent:read"})
		if !errors.Is(err, errCorruptPolicy) || d.Allow {
			t.Fatalf("corrupt set Evaluate = %+v, %v; want deny + errCorruptPolicy", d, err)
		}
		// Tenant B remains isolated and evaluates its own rule set with ClassPolicy provenance.
		dB, errB := e.Evaluate(ctx, auth.Request{Tenant: tenantB, Permission: "agent:write"})
		if errB != nil || dB.Allow || dB.Class != auth.ClassPolicy {
			t.Fatalf("tenantB write Evaluate = %+v, %v; want deny (ClassPolicy)", dB, errB)
		}
		dBRead, errBRead := e.Evaluate(ctx, auth.Request{Tenant: tenantB, Permission: "agent:read"})
		if errBRead != nil || !dBRead.Allow {
			t.Fatalf("tenantB read Evaluate = %+v, %v; want allow", dBRead, errBRead)
		}
		// Invalidate removes only the targeted tenant.
		e.invalidate(tenantA)
		if _, ok := e.cache[tenantA]; ok {
			t.Fatal("tenantA should have been invalidated")
		}
		if _, ok := e.cache[tenantB]; !ok {
			t.Fatal("tenantB cache entry must remain untouched")
		}
	})

	t.Run("parseABACSpec rejects tampered spec and accepts valid map", func(t *testing.T) {
		if _, err := parseABACSpec(map[string]any{"rules": "tampered"}); err == nil {
			t.Fatal("parseABACSpec accepted non-array rules")
		}
		spec, err := parseABACSpec(map[string]any{
			"rules": []any{map[string]any{"deny": true, "verb": "write"}},
		})
		if err != nil || len(spec.Rules) != 1 || !spec.Rules[0].Deny || spec.Rules[0].Verb != "write" {
			t.Fatalf("parseABACSpec valid = %+v, %v", spec, err)
		}
	})
}
