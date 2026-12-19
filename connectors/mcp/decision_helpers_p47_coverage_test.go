// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	cedar "github.com/cedar-policy/cedar-go"
)

func TestCompileToolConditionsErrorsAndValidP47(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name:    "syntax_error",
			src:     `forbid (principal, action, resource`,
			wantErr: `tool "exec" conditions:`,
		},
		{
			name:    "empty_policy_set",
			src:     `// only a comment`,
			wantErr: "no rules",
		},
		{
			name:    "permit_rejected",
			src:     `permit (principal, action, resource);`,
			wantErr: "not a forbid rule",
		},
		{
			name:    "invalid_decision_annotation",
			src:     `@decision("allow") forbid (principal, action, resource);`,
			wantErr: `has @decision("allow")`,
		},
		{
			name:    "principal_in_rejected",
			src:     `forbid (principal in Principal::"grp", action, resource);`,
			wantErr: "scopes principal with `in`",
		},
		{
			name:    "resource_in_rejected",
			src:     `forbid (principal, action, resource in Resource::"grp");`,
			wantErr: "scopes resource with `in`",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ps, err := compileToolConditions("exec", tc.src)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil (ps=%v)", tc.wantErr, ps)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}

	validSrc := `
@id("ask-prod")
@decision("ask")
forbid (principal, action, resource) when { context.arguments.env == "prod" };

@id("block-root")
@decision("block")
forbid (principal == Principal::"root", action, resource);
`
	ps, err := compileToolConditions("exec", validSrc)
	if err != nil {
		t.Fatalf("compileToolConditions valid: %v", err)
	}
	if ps == nil {
		t.Fatal("expected non-nil PolicySet")
	}
}

func TestDecisionRankAndEvaluateToolConditionsP47(t *testing.T) {
	if decisionRank(DecisionAllow) != 0 || decisionRank(DecisionAsk) != 1 || decisionRank(DecisionBlock) != 2 {
		t.Fatalf("unexpected decisionRank ordering: allow=%d ask=%d block=%d",
			decisionRank(DecisionAllow), decisionRank(DecisionAsk), decisionRank(DecisionBlock))
	}
	if decisionRank(Decision("unknown")) != 2 {
		t.Fatalf("unknown decision should rank as block (2), got %d", decisionRank(Decision("unknown")))
	}

	src := `
@id("ask-write")
@decision("ask")
forbid (principal, action, resource) when {
  context.arguments has mode && context.arguments.mode == "write"
};

@id("block-force")
@decision("block")
forbid (principal, action, resource) when {
  context.arguments has force && context.arguments.force == true
};
`
	ps, err := compileToolConditions("deploy", src)
	if err != nil {
		t.Fatalf("compileToolConditions: %v", err)
	}

	// Non-object JSON arguments deny closed.
	v := evaluateToolConditions(ps, "deploy", "alice", []byte(`["not-an-object"]`))
	if v.Decision != DecisionBlock || v.RuleID != "tool:deploy/condition:arguments" {
		t.Fatalf("non-object args verdict = %+v, want block/arguments", v)
	}

	// Case-colliding keys deny closed.
	v = evaluateToolConditions(ps, "deploy", "alice", []byte(`{"mode":"read","Mode":"write"}`))
	if v.Decision != DecisionBlock || !strings.Contains(v.Reason, "differ only by case") {
		t.Fatalf("case-colliding args verdict = %+v, want block with case collision reason", v)
	}

	// Unrepresentable number denies closed.
	v = evaluateToolConditions(ps, "deploy", "alice", []byte(`{"ratio":0.123456}`))
	if v.Decision != DecisionBlock || v.RuleID != "tool:deploy/condition:arguments" {
		t.Fatalf("unrepresentable number verdict = %+v, want block/arguments", v)
	}

	// No condition matched -> allow.
	v = evaluateToolConditions(ps, "deploy", "alice", []byte(`{"mode":"read","note":null}`))
	if v.Decision != DecisionAllow || v.RuleID != "tool:deploy" {
		t.Fatalf("non-matching args verdict = %+v, want allow", v)
	}

	// Ask condition only -> ask.
	v = evaluateToolConditions(ps, "deploy", "alice", []byte(`{"mode":"write"}`))
	if v.Decision != DecisionAsk || v.RuleID != "tool:deploy/condition:ask-write" {
		t.Fatalf("ask-only verdict = %+v, want ask/ask-write", v)
	}

	// Both ask and block match -> block wins.
	v = evaluateToolConditions(ps, "deploy", "alice", []byte(`{"mode":"write","force":true}`))
	if v.Decision != DecisionBlock || v.RuleID != "tool:deploy/condition:block-force" {
		t.Fatalf("block-beats-ask verdict = %+v, want block/block-force", v)
	}

	// Evaluation error (accessing missing attribute without `has`) -> deny closed.
	errPS, err := compileToolConditions("deploy", `@id("needs-field") forbid (principal, action, resource) when { context.arguments.missing == "x" };`)
	if err != nil {
		t.Fatalf("compileToolConditions errPS: %v", err)
	}
	v = evaluateToolConditions(errPS, "deploy", "alice", []byte(`{}`))
	if v.Decision != DecisionBlock || v.RuleID != "tool:deploy/condition:needs-field" {
		t.Fatalf("eval error verdict = %+v, want block/needs-field", v)
	}
}

func TestCedarNumberAndFoldKeyP47(t *testing.T) {
	// Integral numbers -> cedar.Long.
	for _, tc := range []struct {
		lit  string
		want int64
	}{
		{"0", 0},
		{"42", 42},
		{"-7", -7},
		{"1.0", 1},
		{"1e3", 1000},
	} {
		val, err := cedarNumber(json.Number(tc.lit))
		if err != nil {
			t.Fatalf("cedarNumber(%q) unexpected error: %v", tc.lit, err)
		}
		got, ok := val.(cedar.Long)
		if !ok || int64(got) != tc.want {
			t.Fatalf("cedarNumber(%q) = %T(%v), want cedar.Long(%d)", tc.lit, val, val, tc.want)
		}
	}

	// Up to 4 fractional digits -> cedar.Decimal.
	val, err := cedarNumber(json.Number("12.3456"))
	if err != nil {
		t.Fatalf("cedarNumber(12.3456) unexpected error: %v", err)
	}
	if _, ok := val.(cedar.Decimal); !ok {
		t.Fatalf("cedarNumber(12.3456) = %T, want cedar.Decimal", val)
	}

	// Rejected numbers.
	bad := []string{
		strings.Repeat("9", 65),
		"1e33",
		"1e-33",
		"notanumber",
		"99999999999999999999",
		"1.23456",
	}
	for _, lit := range bad {
		if _, err := cedarNumber(json.Number(lit)); err == nil {
			t.Errorf("cedarNumber(%q) expected error, got nil", lit)
		}
	}

	// foldKey folds ASCII case and Unicode simple-fold orbits (Kelvin sign, long s).
	if foldKey("Mode") != foldKey("mode") {
		t.Fatalf("foldKey failed ASCII fold: %q vs %q", foldKey("Mode"), foldKey("mode"))
	}
	if foldKey("\u212A") != foldKey("k") {
		t.Fatalf("foldKey failed Kelvin sign fold: %q vs %q", foldKey("\u212A"), foldKey("k"))
	}
	if foldKey("\u017F") != foldKey("s") {
		t.Fatalf("foldKey failed long-s fold: %q vs %q", foldKey("\u017F"), foldKey("s"))
	}
}

func TestFirstValueAuthzResponseP47(t *testing.T) {
	q := url.Values{
		"empty_slice": {},
		"empty_str":   {""},
		"multi":       {"first", "second"},
	}

	if v, ok := firstValue(q, "missing"); ok || v != "" {
		t.Fatalf("missing key = (%q, %v), want (\"\", false)", v, ok)
	}
	if v, ok := firstValue(q, "empty_slice"); ok || v != "" {
		t.Fatalf("empty_slice = (%q, %v), want (\"\", false)", v, ok)
	}
	if v, ok := firstValue(q, "empty_str"); !ok || v != "" {
		t.Fatalf("empty_str = (%q, %v), want (\"\", true)", v, ok)
	}
	if v, ok := firstValue(q, "multi"); !ok || v != "first" {
		t.Fatalf("multi = (%q, %v), want (\"first\", true)", v, ok)
	}
}
