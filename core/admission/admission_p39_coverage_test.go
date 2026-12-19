// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package admission

import (
	"errors"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestParseUnreachablePostureP39(t *testing.T) {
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
		{"allow-all", UnreachableDeny},
		{"open", UnreachableDeny},
		{"unknown", UnreachableDeny},
	}
	for _, tc := range cases {
		if got := ParseUnreachablePosture(tc.in); got != tc.want {
			t.Errorf("ParseUnreachablePosture(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseSpendLimitIDP39(t *testing.T) {
	rawID := model.NewID()
	got, err := ParseSpendLimitID("spl_" + string(rawID))
	if err != nil {
		t.Fatalf("ParseSpendLimitID(valid) error = %v", err)
	}
	if got != rawID {
		t.Fatalf("ParseSpendLimitID(valid) = %q, want %q", got, rawID)
	}

	invalid := []string{
		"",
		"spl_",
		"spl_not-a-uuid",
		string(rawID),
		"bud_" + string(rawID),
		"SPL_" + string(rawID),
	}
	for _, wire := range invalid {
		id, err := ParseSpendLimitID(wire)
		if !errors.Is(err, store.ErrNotFound) || id != "" {
			t.Errorf("ParseSpendLimitID(%q) = (%q, %v), want (\"\", store.ErrNotFound)", wire, id, err)
		}
	}
}

func TestNormalizeEffectivePeriodsP39(t *testing.T) {
	got, err := NormalizeEffectivePeriods(nil)
	if err != nil {
		t.Fatalf("NormalizeEffectivePeriods(nil) error = %v", err)
	}
	wantAll := []string{"daily", "weekly", "monthly"}
	if !reflect.DeepEqual(got, wantAll) {
		t.Fatalf("NormalizeEffectivePeriods(nil) = %v, want %v", got, wantAll)
	}

	got, err = NormalizeEffectivePeriods([]string{"monthly", "daily", "monthly", "weekly", "daily"})
	if err != nil {
		t.Fatalf("NormalizeEffectivePeriods(dedup) error = %v", err)
	}
	wantDedup := []string{"monthly", "daily", "weekly"}
	if !reflect.DeepEqual(got, wantDedup) {
		t.Fatalf("NormalizeEffectivePeriods(dedup) = %v, want %v", got, wantDedup)
	}

	for _, bad := range [][]string{{"yearly"}, {"daily", "hourly"}, {""}} {
		if _, err := NormalizeEffectivePeriods(bad); !errors.Is(err, ErrInvalidSpendLimit) {
			t.Errorf("NormalizeEffectivePeriods(%v) error = %v, want ErrInvalidSpendLimit", bad, err)
		}
	}
}

func TestValidateEffectiveOptionsP39(t *testing.T) {
	periods, err := ValidateEffectiveOptions(SpendLimitEffectiveOptions{Limit: 1})
	if err != nil || !reflect.DeepEqual(periods, []string{"daily", "weekly", "monthly"}) {
		t.Fatalf("ValidateEffectiveOptions(min limit) = (%v, %v)", periods, err)
	}

	periods, err = ValidateEffectiveOptions(SpendLimitEffectiveOptions{
		Periods: []string{"weekly", "weekly"},
		Sort:    "spend_desc",
		Limit:   1000,
	})
	if err != nil || !reflect.DeepEqual(periods, []string{"weekly"}) {
		t.Fatalf("ValidateEffectiveOptions(single period spend_desc) = (%v, %v)", periods, err)
	}

	badCases := []struct {
		name string
		opts SpendLimitEffectiveOptions
	}{
		{"invalid period", SpendLimitEffectiveOptions{Periods: []string{"quarterly"}, Limit: 10}},
		{"limit zero", SpendLimitEffectiveOptions{Limit: 0}},
		{"limit negative", SpendLimitEffectiveOptions{Limit: -5}},
		{"limit over max", SpendLimitEffectiveOptions{Limit: 1001}},
		{"invalid sort", SpendLimitEffectiveOptions{Limit: 10, Sort: "spend_asc"}},
		{"spend_desc default periods", SpendLimitEffectiveOptions{Limit: 10, Sort: "spend_desc"}},
		{"spend_desc two periods", SpendLimitEffectiveOptions{Periods: []string{"daily", "weekly"}, Limit: 10, Sort: "spend_desc"}},
	}
	for _, tc := range badCases {
		if _, err := ValidateEffectiveOptions(tc.opts); !errors.Is(err, ErrInvalidSpendLimit) {
			t.Errorf("%s: error = %v, want ErrInvalidSpendLimit", tc.name, err)
		}
	}
	if !errors.Is(SpendLimitPageSizeError(), ErrInvalidSpendLimit) {
		t.Fatalf("SpendLimitPageSizeError() does not wrap ErrInvalidSpendLimit")
	}
}

func TestPageSpendPrincipalsAndCursorCodecP39(t *testing.T) {
	if idx, err := DecodeSpendPage(""); err != nil || idx != 0 {
		t.Fatalf("DecodeSpendPage(\"\") = (%d, %v), want (0, nil)", idx, err)
	}
	for _, n := range []int{0, 1, 42, 999} {
		tok := EncodeSpendPage(n)
		got, err := DecodeSpendPage(tok)
		if err != nil || got != n {
			t.Fatalf("round-trip %d via %q = (%d, %v)", n, tok, got, err)
		}
	}
	for _, bad := range []string{"!!!", EncodeSpendPage(-1), "YWJj"} {
		if _, err := DecodeSpendPage(bad); err == nil {
			t.Errorf("DecodeSpendPage(%q) succeeded, want error", bad)
		}
	}

	actors := []string{"u1", "u2", "u3", "u4", "u5"}
	var collected []string
	page := ""
	pages := 0
	for {
		slice, next, err := PageSpendPrincipals(actors, page, 2)
		if err != nil {
			t.Fatalf("PageSpendPrincipals(page=%q) error = %v", page, err)
		}
		collected = append(collected, slice...)
		pages++
		if next == "" {
			break
		}
		page = next
	}
	if pages != 3 || !reflect.DeepEqual(collected, actors) {
		t.Fatalf("paged %d pages -> %v, want 3 pages -> %v", pages, collected, actors)
	}

	// Exact end boundary returns empty slice and empty next cursor.
	tail, next, err := PageSpendPrincipals(actors, EncodeSpendPage(len(actors)), 2)
	if err != nil || len(tail) != 0 || next != "" {
		t.Fatalf("PageSpendPrincipals(exact end) = (%v, %q, %v), want ([], \"\", nil)", tail, next, err)
	}

	// Past-end cursor and malformed cursor return ErrInvalidSpendLimit.
	if _, _, err := PageSpendPrincipals(actors, EncodeSpendPage(len(actors)+1), 2); !errors.Is(err, ErrInvalidSpendLimit) {
		t.Fatalf("PageSpendPrincipals(past end) error = %v, want ErrInvalidSpendLimit", err)
	}
	if _, _, err := PageSpendPrincipals(actors, "!!!", 2); !errors.Is(err, ErrInvalidSpendLimit) {
		t.Fatalf("PageSpendPrincipals(malformed) error = %v, want ErrInvalidSpendLimit", err)
	}
}
