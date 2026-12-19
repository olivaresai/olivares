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

func TestSyntaxErrorCoverage(t *testing.T) {
	t.Run("methods", func(t *testing.T) {
		e := SyntaxError("minute: invalid step \"*/0\"")
		if e.Error() != string(e) {
			t.Fatalf("Error() = %q, want %q", e.Error(), string(e))
		}
		if e.ClientMessage() != string(e) {
			t.Fatalf("ClientMessage() = %q, want %q", e.ClientMessage(), string(e))
		}
	})

	t.Run("parse returns SyntaxError", func(t *testing.T) {
		cases := []struct {
			name string
			spec string
			want string
		}{
			{"wrong field count", "* * *", "want 5 fields"},
			{"bad minute step", "*/60 * * * *", "minute: invalid step"},
			{"bad hour value", "0 24 * * *", "hour: value"},
			{"bad dom value", "0 0 0 * *", "day-of-month: value"},
			{"bad month step", "0 0 * */13 *", "month: invalid step"},
			{"bad dow step", "0 0 * * */7", "day-of-week: invalid step"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := Parse(tc.spec)
				if err == nil {
					t.Fatalf("Parse(%q) succeeded, want error", tc.spec)
				}
				var syn SyntaxError
				if !errors.As(err, &syn) {
					t.Fatalf("Parse(%q) error type = %T, want SyntaxError", tc.spec, err)
				}
				if !strings.Contains(syn.ClientMessage(), tc.want) {
					t.Fatalf("ClientMessage() = %q, want substring %q", syn.ClientMessage(), tc.want)
				}
			})
		}
	})
}

func TestParseEdgeCasesCoverage(t *testing.T) {
	valid := []struct {
		name string
		spec string
	}{
		{"all mins", "0 0 1 1 0"},
		{"all maxes", "59 23 31 12 6"},
		{"max steps", "*/59 */23 */31 */12 */6"},
		{"min steps", "*/1 */1 */1 */1 */1"},
		{"comma lists", "0,15,30,45 6,12,18 1,15 1,6,12 0,3,6"},
		{"padded whitespace", "  5\t10  15  6  2  "},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			s, err := Parse(tc.spec)
			if err != nil {
				t.Fatalf("Parse(%q) unexpected error: %v", tc.spec, err)
			}
			if s.String() != tc.spec {
				t.Errorf("String() = %q, want %q", s.String(), tc.spec)
			}
		})
	}

	invalid := []struct {
		name string
		spec string
	}{
		{"negative minute", "-1 * * * *"},
		{"negative step", "*/-5 * * * *"},
		{"non-numeric step", "*/abc * * * *"},
		{"empty step", "*/ * * * *"},
		{"minute step too large", "*/60 * * * *"},
		{"hour step too large", "* */24 * * *"},
		{"dom step too large", "* * */32 * *"},
		{"month step too large", "* * * */13 *"},
		{"dow step too large", "* * * * */7"},
		{"empty comma entry", "0,,30 * * * *"},
		{"trailing comma", "0, * * * *"},
		{"leading comma", ",0 * * * *"},
		{"whitespace only", "   \t\n  "},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if _, err := Parse(tc.spec); err == nil {
				t.Errorf("Parse(%q) succeeded, want error", tc.spec)
			}
		})
	}
}

func TestMatchesTimezoneAndStepsCoverage(t *testing.T) {
	plusTwo := time.FixedZone("UTC+2", 2*3600)
	cases := []struct {
		name string
		spec string
		when time.Time
		want bool
	}{
		{
			name: "non-UTC converted to UTC matches",
			spec: "0 10 * * *",
			when: time.Date(2026, 7, 7, 12, 0, 30, 0, plusTwo), // 10:00 UTC
			want: true,
		},
		{
			name: "non-UTC converted to UTC misses local hour",
			spec: "0 12 * * *",
			when: time.Date(2026, 7, 7, 12, 0, 0, 0, plusTwo), // 10:00 UTC
			want: false,
		},
		{
			name: "hour step match",
			spec: "0 */6 * * *",
			when: time.Date(2026, 7, 7, 18, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "hour step miss",
			spec: "0 */6 * * *",
			when: time.Date(2026, 7, 7, 17, 0, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "month step match",
			spec: "0 0 * */3 *",
			when: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "month step miss",
			spec: "0 0 * */3 *",
			when: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "dom and dow both restricted match via dom",
			spec: "0 0 15 * 0",
			when: time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC), // Wednesday 15th
			want: true,
		},
		{
			name: "dom and dow both restricted match via dow",
			spec: "0 0 15 * 0",
			when: time.Date(2026, 7, 12, 0, 0, 0, 0, time.UTC), // Sunday 12th
			want: true,
		},
		{
			name: "dom and dow both restricted miss",
			spec: "0 0 15 * 0",
			when: time.Date(2026, 7, 14, 0, 0, 0, 0, time.UTC), // Tuesday 14th
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Parse(tc.spec)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.spec, err)
			}
			if got := s.Matches(tc.when); got != tc.want {
				t.Errorf("Matches(%v) = %t, want %t", tc.when, got, tc.want)
			}
		})
	}
}

func TestDueSinceBoundariesCoverage(t *testing.T) {
	plusTwo := time.FixedZone("UTC+2", 2*3600)
	cases := []struct {
		name string
		spec string
		last time.Time
		now  time.Time
		want bool
	}{
		{
			name: "last in future returns false",
			spec: "* * * * *",
			last: time.Date(2026, 7, 8, 0, 0, 0, 0, time.UTC),
			now:  time.Date(2026, 7, 7, 0, 0, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "last with sub-minute seconds at trigger does not re-fire",
			spec: "0 2 * * *",
			last: time.Date(2026, 7, 7, 2, 0, 45, 0, time.UTC),
			now:  time.Date(2026, 7, 7, 2, 0, 59, 0, time.UTC),
			want: false,
		},
		{
			name: "now with sub-minute seconds at trigger matches",
			spec: "0 2 * * *",
			last: time.Date(2026, 7, 7, 1, 59, 30, 0, time.UTC),
			now:  time.Date(2026, 7, 7, 2, 0, 59, 0, time.UTC),
			want: true,
		},
		{
			name: "non-UTC last and now",
			spec: "0 2 * * *",
			last: time.Date(2026, 7, 7, 3, 59, 0, 0, plusTwo), // 01:59 UTC
			now:  time.Date(2026, 7, 7, 4, 0, 0, 0, plusTwo),  // 02:00 UTC
			want: true,
		},
		{
			name: "zero last misses weekly schedule outside 24h lookback",
			spec: "0 2 * * 1", // Monday 02:00 UTC
			last: time.Time{},
			now:  time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC), // Thursday
			want: false,
		},
		{
			name: "31-day cap ignores firing older than 31 days",
			spec: "0 0 1 1 *", // Jan 1 only
			last: time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC),
			now:  time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC), // Jan 1 is >31d before Mar 15
			want: false,
		},
		{
			name: "31-day cap catches firing within 31 days",
			spec: "0 0 1 3 *", // Mar 1
			last: time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC),
			now:  time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC), // Mar 1 is 14d before Mar 15
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Parse(tc.spec)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.spec, err)
			}
			if got := s.DueSince(tc.last, tc.now); got != tc.want {
				t.Errorf("DueSince(%v, %v) = %t, want %t", tc.last, tc.now, got, tc.want)
			}
		})
	}
}

func TestMinGapAndCanonicalCoverage(t *testing.T) {
	t.Run("single firing inside horizon is unbounded", func(t *testing.T) {
		// Feb 29 fires once in 2000; next firing is 4 years later, beyond MinGapHorizon (800d).
		s, err := Parse("0 0 29 2 *")
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		gap, bounded := s.MinGap()
		if bounded || gap != 0 {
			t.Fatalf("MinGap() = (%v, %t), want (0, false)", gap, bounded)
		}
	})

	t.Run("canonical empty and multiline", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{"", ""},
			{"   \t\n  ", ""},
			{"\n0\t\t12\r\n*\t*\n*", "0 12 * * *"},
		}
		for _, tc := range cases {
			if got := Canonical(tc.in); got != tc.want {
				t.Errorf("Canonical(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})
}
