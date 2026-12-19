// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"testing"
	"time"
)

func TestDatedSnapshotFamilyAndHasPrefixP47(t *testing.T) {
	rows := []family{
		{prefix: "claude-opus", contextWindow: 200000, maxOutput: 32000, datedSnapshotOnly: false},
		{prefix: "claude-opus-5-5", contextWindow: 1000000, maxOutput: 128000, datedSnapshotOnly: true},
		{prefix: "claude-fable-5-1", contextWindow: 1000000, maxOutput: 128000, datedSnapshotOnly: true},
	}

	// Valid YYYYMMDD snapshot matches datedSnapshotOnly row.
	f, ok, blocked := datedSnapshotFamily(rows, "claude-opus-5-5-20260927")
	if !ok || blocked || f.prefix != "claude-opus-5-5" {
		t.Fatalf("valid YYYYMMDD = (%+v, ok=%v, blocked=%v), want match claude-opus-5-5", f, ok, blocked)
	}

	// Valid YYYY-MM-DD snapshot matches datedSnapshotOnly row.
	f, ok, blocked = datedSnapshotFamily(rows, "claude-fable-5-1-2026-09-27")
	if !ok || blocked || f.prefix != "claude-fable-5-1" {
		t.Fatalf("valid YYYY-MM-DD = (%+v, ok=%v, blocked=%v), want match claude-fable-5-1", f, ok, blocked)
	}

	// Non-date suffix is blocked so shorter generic family does not answer.
	_, ok, blocked = datedSnapshotFamily(rows, "claude-opus-5-5-preview")
	if ok || !blocked {
		t.Fatalf("non-date suffix = (ok=%v, blocked=%v), want (false, true)", ok, blocked)
	}

	// Exact prefix (no trailing dash) is not matched or blocked by datedSnapshotFamily.
	_, ok, blocked = datedSnapshotFamily(rows, "claude-opus-5-5")
	if ok || blocked {
		t.Fatalf("exact prefix = (ok=%v, blocked=%v), want (false, false)", ok, blocked)
	}

	// Unrelated prefix is neither matched nor blocked.
	_, ok, blocked = datedSnapshotFamily(rows, "claude-opus-4-8")
	if ok || blocked {
		t.Fatalf("unrelated prefix = (ok=%v, blocked=%v), want (false, false)", ok, blocked)
	}

	if !hasPrefix("claude-opus-4-8", "claude-opus") || !hasPrefix("abc", "") {
		t.Fatal("hasPrefix returned false for valid prefixes")
	}
	if hasPrefix("cl", "claude") || hasPrefix("other-model", "claude") {
		t.Fatal("hasPrefix returned true for non-matching prefixes")
	}
}

func TestRejectsThinkingBudgetAndAlwaysOnThinkingP47(t *testing.T) {
	if !RejectsThinkingBudget("claude-opus-4-7") || !RejectsThinkingBudget("claude-fable-5") {
		t.Fatal("expected Opus 4.7 and Fable 5 to reject legacy thinking budget")
	}
	if RejectsThinkingBudget("claude-sonnet-4-6") {
		t.Fatal("expected Sonnet 4.6 to still accept legacy thinking budget")
	}

	for _, id := range []string{"claude-fable-5", " claude-fable-5-1 ", "claude-mythos-5"} {
		if !isAlwaysOnThinkingModel(id) {
			t.Errorf("isAlwaysOnThinkingModel(%q) = false, want true", id)
		}
	}
	for _, id := range []string{"claude-mythos-preview", "claude-opus-4-8", "claude-sonnet-5", ""} {
		if isAlwaysOnThinkingModel(id) {
			t.Errorf("isAlwaysOnThinkingModel(%q) = true, want false", id)
		}
	}

	if got := normalizeThinkingForModel("claude-fable-5", nil); got != nil {
		t.Fatalf("normalizeThinkingForModel(nil) = %+v, want nil", got)
	}

	// Legacy enabled thinking rewritten to adaptive on models that reject budget_tokens.
	in := &Thinking{Type: ThinkingEnabled, BudgetTokens: 4096, Display: ThinkingDisplaySummarized}
	got := normalizeThinkingForModel("claude-opus-4-7", in)
	if got == nil || got == in || got.Type != ThinkingAdaptive || got.BudgetTokens != 0 || got.Display != ThinkingDisplaySummarized {
		t.Fatalf("rewritten thinking = %+v, want new adaptive struct preserving Display", got)
	}

	// Legacy enabled thinking kept unchanged on Sonnet 4.6.
	kept := normalizeThinkingForModel("claude-sonnet-4-6", in)
	if kept != in {
		t.Fatalf("expected original pointer on Sonnet 4.6, got %+v", kept)
	}

	// Disabled thinking dropped on always-on models, kept elsewhere.
	dis := DisabledThinking()
	if got := normalizeThinkingForModel("claude-fable-5", dis); got != nil {
		t.Fatalf("expected disabled thinking dropped on Fable 5, got %+v", got)
	}
	if got := normalizeThinkingForModel("claude-mythos-preview", dis); got != dis {
		t.Fatalf("expected disabled thinking kept on mythos-preview, got %+v", got)
	}
}

func TestCentsMicroUSDAndTimeHelpersP47(t *testing.T) {
	if got := centsIntToMicroUSD(-5); got != 0 {
		t.Fatalf("centsIntToMicroUSD(-5) = %d, want 0", got)
	}
	if got := centsIntToMicroUSD(0); got != 0 {
		t.Fatalf("centsIntToMicroUSD(0) = %d, want 0", got)
	}
	if got := centsIntToMicroUSD(125); got != 1_250_000 {
		t.Fatalf("centsIntToMicroUSD(125) = %d, want 1250000", got)
	}

	for _, tc := range []struct {
		in   string
		want int64
	}{
		{"", 0},
		{"not-a-number", 0},
		{"-1.5", 0},
		{"0", 0},
		{"12.345", 123_450},
		{"100", 1_000_000},
	} {
		if got := centsToMicroUSD(tc.in); got != tc.want {
			t.Errorf("centsToMicroUSD(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	if got := firstNonEmpty("", "", "second", "third"); got != "second" {
		t.Fatalf("firstNonEmpty = %q, want second", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty all empty = %q, want empty", got)
	}

	if got := parseTime(""); !got.IsZero() {
		t.Fatalf("parseTime(\"\") = %v, want zero", got)
	}
	if got := parseTime("not-a-timestamp"); !got.IsZero() {
		t.Fatalf("parseTime(invalid) = %v, want zero", got)
	}
	want := time.Date(2026, 6, 9, 10, 30, 0, 0, time.UTC)
	if got := parseTime("2026-06-09T12:30:00+02:00"); !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("parseTime valid = %v (%v), want %v UTC", got, got.Location(), want)
	}
}
