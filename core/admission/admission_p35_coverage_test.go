// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package admission

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestParseUnreachablePostureP35(t *testing.T) {
	cases := []struct {
		in   string
		want UnreachablePosture
	}{
		{"", UnreachableDeny},
		{"   ", UnreachableDeny},
		{"deny", UnreachableDeny},
		{"DENY", UnreachableDeny},
		{"  DeNy \t", UnreachableDeny},
		{"allow", UnreachableAllow},
		{"ALLOW", UnreachableAllow},
		{"  Allow\n", UnreachableAllow},
		{"allow_all", UnreachableDeny},
		{"fail-open", UnreachableDeny},
	}
	for _, tc := range cases {
		if got := ParseUnreachablePosture(tc.in); got != tc.want {
			t.Errorf("ParseUnreachablePosture(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseSpendLimitIDP35(t *testing.T) {
	const rawUUID = "11111111-2222-4333-8444-555555555555"
	id, err := ParseSpendLimitID("spl_" + rawUUID)
	if err != nil {
		t.Fatalf("ParseSpendLimitID valid: unexpected err = %v", err)
	}
	if id != model.ID(rawUUID) {
		t.Fatalf("ParseSpendLimitID valid = %q, want %q", id, rawUUID)
	}

	invalid := []string{
		"",
		rawUUID,
		"spl_",
		"spl_not-a-uuid",
		"SPL_" + rawUUID,
		"other_" + rawUUID,
	}
	for _, wire := range invalid {
		got, err := ParseSpendLimitID(wire)
		if !errors.Is(err, store.ErrNotFound) || got != "" {
			t.Errorf("ParseSpendLimitID(%q) = (%q, %v), want (\"\", store.ErrNotFound)", wire, got, err)
		}
	}
}

func TestNormalizeEffectivePeriodsP35(t *testing.T) {
	def, err := NormalizeEffectivePeriods(nil)
	if err != nil {
		t.Fatalf("NormalizeEffectivePeriods(nil) err = %v", err)
	}
	wantDef := []string{"daily", "weekly", "monthly"}
	if !reflect.DeepEqual(def, wantDef) {
		t.Fatalf("NormalizeEffectivePeriods(nil) = %v, want %v", def, wantDef)
	}

	dedup, err := NormalizeEffectivePeriods([]string{"monthly", "daily", "monthly", "weekly", "daily"})
	if err != nil {
		t.Fatalf("NormalizeEffectivePeriods(dedup) err = %v", err)
	}
	wantDedup := []string{"monthly", "daily", "weekly"}
	if !reflect.DeepEqual(dedup, wantDedup) {
		t.Fatalf("NormalizeEffectivePeriods(dedup) = %v, want %v", dedup, wantDedup)
	}

	for _, bad := range [][]string{{"yearly"}, {"daily", "hourly"}, {""}} {
		if got, err := NormalizeEffectivePeriods(bad); !errors.Is(err, ErrInvalidSpendLimit) || got != nil {
			t.Errorf("NormalizeEffectivePeriods(%v) = (%v, %v), want ErrInvalidSpendLimit", bad, got, err)
		}
	}
}

func TestEncodeDecodeSpendPageAndPagingP35(t *testing.T) {
	if got, err := DecodeSpendPage(""); err != nil || got != 0 {
		t.Fatalf("DecodeSpendPage(\"\") = (%d, %v), want (0, nil)", got, err)
	}
	for _, idx := range []int{0, 1, 42, 999} {
		tok := EncodeSpendPage(idx)
		got, err := DecodeSpendPage(tok)
		if err != nil || got != idx {
			t.Fatalf("roundtrip %d -> %q -> (%d, %v)", idx, tok, got, err)
		}
	}

	negTok := base64.RawURLEncoding.EncodeToString([]byte("-1"))
	nanTok := base64.RawURLEncoding.EncodeToString([]byte("abc"))
	for _, bad := range []string{"!!!", negTok, nanTok} {
		if _, err := DecodeSpendPage(bad); err == nil {
			t.Errorf("DecodeSpendPage(%q) succeeded, want error", bad)
		}
	}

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
	// Exact end offset returns empty slice and no next token.
	pEnd, nextEnd, err := PageSpendPrincipals(actors, EncodeSpendPage(len(actors)), 2)
	if err != nil || len(pEnd) != 0 || nextEnd != "" {
		t.Fatalf("page end = (%v, %q, %v)", pEnd, nextEnd, err)
	}
	// Offset past len(actors) fails with ErrInvalidSpendLimit.
	if _, _, err := PageSpendPrincipals(actors, EncodeSpendPage(len(actors)+1), 2); !errors.Is(err, ErrInvalidSpendLimit) {
		t.Fatalf("page past end err = %v, want ErrInvalidSpendLimit", err)
	}
}

func TestValidateEffectiveOptionsAndJSONContractP35(t *testing.T) {
	periods, err := ValidateEffectiveOptions(SpendLimitEffectiveOptions{Limit: 100})
	if err != nil || !reflect.DeepEqual(periods, []string{"daily", "weekly", "monthly"}) {
		t.Fatalf("default valid opts = (%v, %v)", periods, err)
	}
	periods, err = ValidateEffectiveOptions(SpendLimitEffectiveOptions{
		Periods: []string{"weekly", "weekly"},
		Sort:    "spend_desc",
		Limit:   1000,
	})
	if err != nil || !reflect.DeepEqual(periods, []string{"weekly"}) {
		t.Fatalf("single-period spend_desc = (%v, %v)", periods, err)
	}

	invalidOpts := []SpendLimitEffectiveOptions{
		{Limit: 0},
		{Limit: 1001},
		{Limit: 10, Periods: []string{"quarterly"}},
		{Limit: 10, Sort: "spend_asc"},
		{Limit: 10, Sort: "spend_desc"}, // defaults to 3 periods -> invalid for spend_desc
		{Limit: 10, Sort: "spend_desc", Periods: []string{"daily", "weekly"}},
	}
	for i, opt := range invalidOpts {
		if _, err := ValidateEffectiveOptions(opt); !errors.Is(err, ErrInvalidSpendLimit) {
			t.Errorf("case %d (%+v): err = %v, want ErrInvalidSpendLimit", i, opt, err)
		}
	}

	if !errors.Is(SpendLimitPageSizeError(), ErrInvalidSpendLimit) {
		t.Fatalf("SpendLimitPageSizeError does not wrap ErrInvalidSpendLimit")
	}

	dims := SpendDims{
		ProviderRef:    "openai",
		ModelRef:       "gpt-5",
		AgentRef:       "agent-a",
		CostCenterRef:  "cc-100",
		UserGroupRefs:  []string{"grp-1"},
		AgentGroupRefs: []string{"ag-1"},
	}
	raw, err := json.Marshal(dims)
	if err != nil {
		t.Fatalf("marshal SpendDims: %v", err)
	}
	s := string(raw)
	for _, wantKey := range []string{`"provider_ref":"openai"`, `"model_ref":"gpt-5"`, `"cost_center_ref":"cc-100"`, `"user_group_refs":["grp-1"]`, `"agent_group_refs":["ag-1"]`} {
		if !strings.Contains(s, wantKey) {
			t.Errorf("SpendDims JSON %s missing %s", s, wantKey)
		}
	}
	if PermBudgetAdmin == "" || ErrNotInEdition == nil || ErrAdmissionConflict == nil || ErrInvalidAdmission == nil {
		t.Fatalf("expected non-empty exported sentinel values")
	}
}
