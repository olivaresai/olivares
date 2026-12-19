// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package admission

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestParseUnreachablePosture(t *testing.T) {
	cases := []struct {
		in   string
		want UnreachablePosture
	}{
		{"", UnreachableDeny},
		{"   ", UnreachableDeny},
		{"deny", UnreachableDeny},
		{"DENY", UnreachableDeny},
		{"  DeNy  ", UnreachableDeny},
		{"allow", UnreachableAllow},
		{"ALLOW", UnreachableAllow},
		{"  Allow\t", UnreachableAllow},
		{"open", UnreachableDeny},
		{"allow_all", UnreachableDeny},
		{"yes", UnreachableDeny},
	}
	for _, tc := range cases {
		if got := ParseUnreachablePosture(tc.in); got != tc.want {
			t.Errorf("ParseUnreachablePosture(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseSpendLimitID(t *testing.T) {
	validID := model.NewID()
	got, err := ParseSpendLimitID("spl_" + validID.String())
	if err != nil {
		t.Fatalf("ParseSpendLimitID(valid) unexpected error: %v", err)
	}
	if got != validID {
		t.Fatalf("ParseSpendLimitID(valid) = %q, want %q", got, validID)
	}

	invalid := []string{
		"",
		validID.String(),
		"spl_",
		"spl_not-a-uuid",
		"SPL_" + validID.String(),
		"other_" + validID.String(),
	}
	for _, wire := range invalid {
		if id, err := ParseSpendLimitID(wire); !errors.Is(err, store.ErrNotFound) || id != "" {
			t.Errorf("ParseSpendLimitID(%q) = (%q, %v), want (\"\", store.ErrNotFound)", wire, id, err)
		}
	}
}

func TestNormalizeEffectivePeriods(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{name: "nil defaults to all", in: nil, want: []string{"daily", "weekly", "monthly"}},
		{name: "empty defaults to all", in: []string{}, want: []string{"daily", "weekly", "monthly"}},
		{name: "single period", in: []string{"weekly"}, want: []string{"weekly"}},
		{name: "deduplicates preserving order", in: []string{"monthly", "daily", "monthly", "daily"}, want: []string{"monthly", "daily"}},
		{name: "invalid period rejected", in: []string{"daily", "yearly"}, wantErr: true},
		{name: "case sensitive", in: []string{"Daily"}, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeEffectivePeriods(tc.in)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidSpendLimit) {
					t.Fatalf("err = %v, want wrapping ErrInvalidSpendLimit", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEncodeDecodeSpendPage(t *testing.T) {
	if got, err := DecodeSpendPage(""); err != nil || got != 0 {
		t.Fatalf("DecodeSpendPage(\"\") = (%d, %v), want (0, nil)", got, err)
	}

	for _, idx := range []int{0, 1, 42, 1000} {
		tok := EncodeSpendPage(idx)
		got, err := DecodeSpendPage(tok)
		if err != nil {
			t.Fatalf("DecodeSpendPage(EncodeSpendPage(%d)) error: %v", idx, err)
		}
		if got != idx {
			t.Fatalf("round-trip %d -> %q -> %d", idx, tok, got)
		}
	}

	if got, err := DecodeSpendPage(""); err != nil || got != 0 {
		t.Errorf("DecodeSpendPage(\"\") = (%d, %v), want (0, nil)", got, err)
	}
	badTokens := []string{
		"!!!not-base64!!!",
		base64.RawURLEncoding.EncodeToString([]byte("abc")),
		base64.RawURLEncoding.EncodeToString([]byte("-1")),
	}
	for _, tok := range badTokens {
		if _, err := DecodeSpendPage(tok); err == nil {
			t.Errorf("DecodeSpendPage(%q) succeeded; want error", tok)
		}
	}
}

func TestValidateEffectiveOptions(t *testing.T) {
	cases := []struct {
		name        string
		opts        SpendLimitEffectiveOptions
		wantPeriods []string
		wantErr     bool
	}{
		{
			name:        "defaults with valid limit",
			opts:        SpendLimitEffectiveOptions{Limit: 1},
			wantPeriods: []string{"daily", "weekly", "monthly"},
		},
		{
			name:        "max limit with spend_desc and one period",
			opts:        SpendLimitEffectiveOptions{Limit: 1000, Periods: []string{"monthly"}, Sort: "spend_desc"},
			wantPeriods: []string{"monthly"},
		},
		{
			name:    "limit zero rejected",
			opts:    SpendLimitEffectiveOptions{Limit: 0},
			wantErr: true,
		},
		{
			name:    "limit over 1000 rejected",
			opts:    SpendLimitEffectiveOptions{Limit: 1001},
			wantErr: true,
		},
		{
			name:    "unknown sort rejected",
			opts:    SpendLimitEffectiveOptions{Limit: 10, Sort: "spend_asc"},
			wantErr: true,
		},
		{
			name:    "spend_desc with default three periods rejected",
			opts:    SpendLimitEffectiveOptions{Limit: 10, Sort: "spend_desc"},
			wantErr: true,
		},
		{
			name:    "spend_desc with two periods rejected",
			opts:    SpendLimitEffectiveOptions{Limit: 10, Periods: []string{"daily", "weekly"}, Sort: "spend_desc"},
			wantErr: true,
		},
		{
			name:    "invalid period rejected",
			opts:    SpendLimitEffectiveOptions{Limit: 10, Periods: []string{"quarterly"}},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateEffectiveOptions(tc.opts)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidSpendLimit) {
					t.Fatalf("err = %v, want wrapping ErrInvalidSpendLimit", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.wantPeriods) {
				t.Fatalf("periods = %v, want %v", got, tc.wantPeriods)
			}
		})
	}
}

func TestPageSpendPrincipals(t *testing.T) {
	actors := []string{"u1", "u2", "u3", "u4", "u5"}

	p1, next1, err := PageSpendPrincipals(actors, "", 2)
	if err != nil || !reflect.DeepEqual(p1, []string{"u1", "u2"}) || next1 == "" {
		t.Fatalf("page 1 = (%v, %q, %v)", p1, next1, err)
	}
	p2, next2, err := PageSpendPrincipals(actors, next1, 2)
	if err != nil || !reflect.DeepEqual(p2, []string{"u3", "u4"}) || next2 == "" {
		t.Fatalf("page 2 = (%v, %q, %v)", p2, next2, err)
	}
	p3, next3, err := PageSpendPrincipals(actors, next2, 2)
	if err != nil || !reflect.DeepEqual(p3, []string{"u5"}) || next3 != "" {
		t.Fatalf("page 3 = (%v, %q, %v)", p3, next3, err)
	}

	// Exact end offset yields empty slice and empty next token.
	pEnd, nextEnd, err := PageSpendPrincipals(actors, EncodeSpendPage(len(actors)), 2)
	if err != nil || len(pEnd) != 0 || nextEnd != "" {
		t.Fatalf("exact end = (%v, %q, %v), want ([], \"\", nil)", pEnd, nextEnd, err)
	}

	// Out-of-bounds offset and malformed page token fail with ErrInvalidSpendLimit.
	if _, _, err := PageSpendPrincipals(actors, EncodeSpendPage(len(actors)+1), 2); !errors.Is(err, ErrInvalidSpendLimit) {
		t.Fatalf("out-of-bounds err = %v, want ErrInvalidSpendLimit", err)
	}
	if _, _, err := PageSpendPrincipals(actors, "!!!", 2); !errors.Is(err, ErrInvalidSpendLimit) {
		t.Fatalf("invalid token err = %v, want ErrInvalidSpendLimit", err)
	}
}

func TestSpendDimsAndReservationJSONTags(t *testing.T) {
	dims := SpendDims{
		ProviderRef:   "openai",
		ModelRef:      "gpt-5",
		AgentRef:      "agent-1",
		IdentityRef:   "spiffe://olivares/agent-1",
		RoutineRef:    "routine-1",
		CostCenterRef: "cc-eng",
		UserGroupRefs: []string{"grp-a"},
	}
	b, err := json.Marshal(dims)
	if err != nil {
		t.Fatalf("Marshal(SpendDims): %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, key := range []string{"provider_ref", "model_ref", "agent_ref", "identity_ref", "routine_ref", "cost_center_ref", "user_group_refs"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("SpendDims JSON missing snake_case key %q: %s", key, string(b))
		}
	}

	if err := SpendLimitPageSizeError(); !errors.Is(err, ErrInvalidSpendLimit) {
		t.Fatalf("SpendLimitPageSizeError() = %v, want wrapping ErrInvalidSpendLimit", err)
	}
	if PermBudgetAdmin != "finops:budget:admin" {
		t.Fatalf("PermBudgetAdmin = %q", PermBudgetAdmin)
	}
}
