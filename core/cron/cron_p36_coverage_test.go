// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package cron

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSyntaxErrorInterfaceAndParseBoundariesP36(t *testing.T) {
	badSpecs := []struct {
		spec    string
		wantSub string
	}{
		{"* * *", "want 5 fields"},
		{"*/60 * * * *", "minute: invalid step"},
		{"*/-1 * * * *", "minute: invalid step"},
		{"*/abc * * * *", "minute: invalid step"},
		{"* */24 * * *", "hour: invalid step"},
		{"-1 * * * *", "minute: value"},
		{"1,,2 * * * *", "minute: value"},
		{",5 * * * *", "minute: value"},
		{"0 0 0 * *", "day-of-month: value"},
		{"0 0 * 0 *", "month: value"},
		{"0 0 * * 7", "day-of-week: value"},
	}
	for _, tc := range badSpecs {
		_, err := Parse(tc.spec)
		if err == nil {
			t.Errorf("Parse(%q) succeeded, want SyntaxError", tc.spec)
			continue
		}
		var synErr SyntaxError
		if !errors.As(err, &synErr) {
			t.Errorf("Parse(%q) err type = %T, want SyntaxError", tc.spec, err)
			continue
		}
		if synErr.ClientMessage() != synErr.Error() {
			t.Errorf("Parse(%q) ClientMessage() = %q != Error() = %q", tc.spec, synErr.ClientMessage(), synErr.Error())
		}
		if !strings.Contains(synErr.Error(), tc.wantSub) {
			t.Errorf("Parse(%q) err = %q, want substring %q", tc.spec, synErr.Error(), tc.wantSub)
		}
	}

	rawMin := "  0 0 1 1 0  "
	sMin, err := Parse(rawMin)
	if err != nil {
		t.Fatalf("Parse(%q) err = %v", rawMin, err)
	}
	if sMin.String() != rawMin {
		t.Fatalf("String() = %q, want %q", sMin.String(), rawMin)
	}

	if _, err := Parse("59 23 31 12 6"); err != nil {
		t.Fatalf("Parse(upper bounds) err = %v", err)
	}
}

func TestMatchesTimezoneConversionAndStepsP36(t *testing.T) {
	plus2 := time.FixedZone("UTC+2", 2*3600)
	s, err := Parse("0 10 * * *")
	if err != nil {
		t.Fatal(err)
	}
	// 12:00+02:00 is 10:00Z -> matches.
	if !s.Matches(time.Date(2026, 7, 7, 12, 0, 30, 0, plus2)) {
		t.Fatal("12:00+02:00 (10:00Z) should match 0 10 * * *")
	}
	// 10:00+02:00 is 08:00Z -> does not match.
	if s.Matches(time.Date(2026, 7, 7, 10, 0, 0, 0, plus2)) {
		t.Fatal("10:00+02:00 (08:00Z) should not match 0 10 * * *")
	}

	// Step semantics (v % step == 0) across all five fields.
	stepSpec, err := Parse("*/5 */6 */10 */3 */2")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-06-10 is Wednesday (weekday 3, fails dow */2) but day 10 (passes dom */10).
	// Month 6 (6%3==0), hour 12 (12%6==0), minute 15 (15%5==0) -> DOM/DOW OR rule admits it.
	if !stepSpec.Matches(time.Date(2026, 6, 10, 12, 15, 0, 0, time.UTC)) {
		t.Fatal("expected stepSpec to match 2026-06-10T12:15Z via dom")
	}
	// 2026-05-10 fails month */3 (5%3 != 0).
	if stepSpec.Matches(time.Date(2026, 5, 10, 12, 15, 0, 0, time.UTC)) {
		t.Fatal("expected stepSpec to reject May (month 5)")
	}
	// 2026-06-09 is Tuesday (weekday 2, passes dow */2), day 9 (fails dom */10) -> OR rule admits it.
	if !stepSpec.Matches(time.Date(2026, 6, 9, 18, 0, 0, 0, time.UTC)) {
		t.Fatal("expected stepSpec to match 2026-06-09T18:00Z via dow")
	}
}

func TestDueSinceLookbackCapAndOrderingP36(t *testing.T) {
	daily, err := Parse("0 2 * * *")
	if err != nil {
		t.Fatal(err)
	}
	// When last is after now, DueSince returns false.
	now := time.Date(2026, 7, 7, 2, 0, 0, 0, time.UTC)
	if daily.DueSince(now.Add(time.Hour), now) {
		t.Fatal("DueSince with last > now returned true, want false")
	}
	// Seconds are truncated to the minute: last at 02:00:45 means start is 02:01,
	// so at 02:00:59 it is not due.
	if daily.DueSince(time.Date(2026, 7, 7, 2, 0, 45, 0, time.UTC), time.Date(2026, 7, 7, 2, 0, 59, 0, time.UTC)) {
		t.Fatal("DueSince within same minute as last returned true, want false")
	}

	// 31-day lookback cap: Jan 1 trigger is missed if now is Mar 15 (more than 31 days later),
	// even when last was two years earlier.
	yearly, err := Parse("0 0 1 1 *")
	if err != nil {
		t.Fatal(err)
	}
	oldLast := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	if yearly.DueSince(oldLast, time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("DueSince exceeded 31-day lookback cap for Jan 1 checked on Mar 15")
	}
	if !yearly.DueSince(oldLast, time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("DueSince missed Jan 1 trigger within 31-day lookback on Jan 15")
	}

	// Zero last uses a 24-hour lookback: Jan 1 00:00 is not within 24h of Jan 2 01:00.
	if yearly.DueSince(time.Time{}, time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC)) {
		t.Fatal("zero last should not match trigger 25h ago")
	}
}

func TestMatchesDateAndDOMDOWCombinationP36(t *testing.T) {
	// 2026-07-06 is Monday (weekday 1), day 6, month 7.
	monJul6 := time.Date(2026, 7, 6, 15, 0, 0, 0, time.UTC)
	tueJul7 := time.Date(2026, 7, 7, 15, 0, 0, 0, time.UTC)

	bothAny, err := Parse("0 0 * 7 *")
	if err != nil {
		t.Fatal(err)
	}
	if !bothAny.matchesDate(monJul6) || bothAny.matchesDate(time.Date(2026, 8, 6, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("bothAny matchesDate failed month check")
	}

	domOnly, err := Parse("0 0 6 7 *")
	if err != nil {
		t.Fatal(err)
	}
	if !domOnly.matchesDate(monJul6) || domOnly.matchesDate(tueJul7) {
		t.Fatal("domOnly matchesDate failed")
	}

	dowOnly, err := Parse("0 0 * 7 1")
	if err != nil {
		t.Fatal(err)
	}
	if !dowOnly.matchesDate(monJul6) || dowOnly.matchesDate(tueJul7) {
		t.Fatal("dowOnly matchesDate failed")
	}

	// Non-UTC timestamp crossing midnight into UTC day 7 (Tuesday).
	minus5 := time.FixedZone("UTC-5", -5*3600)
	lateJul6Local := time.Date(2026, 7, 6, 22, 0, 0, 0, minus5) // 2026-07-07T03:00Z
	if domOnly.matchesDate(lateJul6Local) {
		t.Fatal("matchesDate should evaluate in UTC (day 7, not local day 6)")
	}
}

func TestMinGapLeapDayAndMultiMonthPatternsP36(t *testing.T) {
	// Feb 29 fires once every 4 years (~1461 days), exceeding MinGapHorizon (800 days).
	leapOnly, err := Parse("0 0 29 2 *")
	if err != nil {
		t.Fatal(err)
	}
	if gap, bounded := leapOnly.MinGap(); bounded || gap != 0 {
		t.Fatalf("leapOnly MinGap = (%v, %v), want (0, false)", gap, bounded)
	}

	// Twice daily at 00:00 and 12:00 -> 12h gap.
	twiceDaily, err := Parse("0 0,12 * * *")
	if err != nil {
		t.Fatal(err)
	}
	if gap, bounded := twiceDaily.MinGap(); !bounded || gap != 12*time.Hour {
		t.Fatalf("twiceDaily MinGap = (%v, %v), want (12h, true)", gap, bounded)
	}

	// Two minutes apart -> 2m gap.
	twoMin, err := Parse("5,7 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	if gap, bounded := twoMin.MinGap(); !bounded || gap != 2*time.Minute {
		t.Fatalf("twoMin MinGap = (%v, %v), want (2m, true)", gap, bounded)
	}

	// April 31 never exists -> unbounded (0, false).
	impossible, err := Parse("0 0 31 4 *")
	if err != nil {
		t.Fatal(err)
	}
	if gap, bounded := impossible.MinGap(); bounded || gap != 0 {
		t.Fatalf("impossible MinGap = (%v, %v), want (0, false)", gap, bounded)
	}
}
