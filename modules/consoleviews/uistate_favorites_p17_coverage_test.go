// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func p17StrPtr(s string) *string { return &s }
func p17BoolPtr(b bool) *bool    { return &b }

func TestFavoritesBodyValidateP17(t *testing.T) {
	t.Parallel()

	tooMany := make([]favoriteLink, maxFavorites+1)
	for i := range tooMany {
		tooMany[i] = favoriteLink{Kind: "feature", ID: fmt.Sprintf("page-%d", i)}
	}

	cases := []struct {
		name    string
		body    favoritesBody
		wantSub string
	}{
		{name: "empty list is valid", body: favoritesBody{Favorites: []favoriteLink{}}},
		{
			name: "valid feature and utility entries",
			body: favoritesBody{Favorites: []favoriteLink{
				{Kind: "feature", ID: "sessions"},
				{Kind: "utility", ID: "settings-1"},
			}},
		},
		{name: "exceeds max favorites", body: favoritesBody{Favorites: tooMany}, wantSub: "too many favorites"},
		{name: "invalid kind rejected", body: favoritesBody{Favorites: []favoriteLink{{Kind: "admin", ID: "sessions"}}}, wantSub: `kind "feature" or "utility"`},
		{name: "invalid id starting with digit rejected", body: favoritesBody{Favorites: []favoriteLink{{Kind: "feature", ID: "1sessions"}}}, wantSub: "console page id"},
		{name: "invalid id with underscore rejected", body: favoritesBody{Favorites: []favoriteLink{{Kind: "feature", ID: "bad_id"}}}, wantSub: "console page id"},
		{
			name: "duplicate page id rejected",
			body: favoritesBody{Favorites: []favoriteLink{
				{Kind: "feature", ID: "sessions"},
				{Kind: "utility", ID: "sessions"},
			}},
			wantSub: "listed twice",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.body.validate()
			if tc.wantSub == "" {
				if got != "" {
					t.Fatalf("validate() = %q, want empty", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("validate() = %q, want substring %q", got, tc.wantSub)
			}
		})
	}
}

func TestFavoritesOfP17(t *testing.T) {
	t.Parallel()

	nilDTO := favoritesOf(nil)
	if nilDTO.Stored || nilDTO.Favorites == nil || len(nilDTO.Favorites) != 0 {
		t.Fatalf("favoritesOf(nil) = %+v, want Stored=false and empty slice", nilDTO)
	}

	validRec := model.Record{
		colParams:          `{"favorites":[{"kind":"feature","id":"sessions"}]}`,
		model.ColUpdatedAt: "2026-06-10T10:00:00Z",
	}
	gotValid := favoritesOf(&validRec)
	if !gotValid.Stored || len(gotValid.Favorites) != 1 || gotValid.Favorites[0].ID != "sessions" || gotValid.UpdatedAt != "2026-06-10T10:00:00Z" {
		t.Fatalf("favoritesOf(valid) = %+v", gotValid)
	}

	badJSONRec := model.Record{colParams: "{not-json"}
	gotBadJSON := favoritesOf(&badJSONRec)
	if !gotBadJSON.Stored || len(gotBadJSON.Favorites) != 0 {
		t.Fatalf("favoritesOf(bad json) = %+v, want Stored=true and empty slice", gotBadJSON)
	}

	invalidBodyRec := model.Record{colParams: `{"favorites":[{"kind":"bad","id":"sessions"}]}`}
	gotInvalid := favoritesOf(&invalidBodyRec)
	if !gotInvalid.Stored || len(gotInvalid.Favorites) != 0 {
		t.Fatalf("favoritesOf(invalid body) = %+v, want Stored=true and empty slice", gotInvalid)
	}
}

func TestPreferenceLimitAndUIStateValidateP17(t *testing.T) {
	t.Parallel()

	if got := preferenceLimit("olivares.reviewed"); got != 512<<10 {
		t.Fatalf("preferenceLimit(olivares.reviewed) = %d, want %d", got, 512<<10)
	}
	if got := preferenceLimit("olivares.lang"); got != 16384 {
		t.Fatalf("preferenceLimit(olivares.lang) = %d, want 16384", got)
	}

	tooManyPanes := make(map[string]int, maxPanes+1)
	for i := 0; i <= maxPanes; i++ {
		tooManyPanes[fmt.Sprintf("pane-%d", i)] = 300
	}

	cases := []struct {
		name    string
		body    uiStateBody
		wantSub string
	}{
		{name: "empty body rejected", body: uiStateBody{}, wantSub: "at least one interface setting"},
		{name: "valid sidebar full", body: uiStateBody{Sidebar: "full"}},
		{name: "valid sidebar rail", body: uiStateBody{Sidebar: "rail"}},
		{name: "invalid sidebar", body: uiStateBody{Sidebar: "mini"}, wantSub: `sidebar must be "full" or "rail"`},
		{name: "valid show edition badge false", body: uiStateBody{ShowEditionBadge: p17BoolPtr(false)}},
		{name: "valid preference deletion via nil", body: uiStateBody{Preferences: map[string]*string{"olivares.lang": nil}}},
		{name: "unknown preference key", body: uiStateBody{Preferences: map[string]*string{"unknown.key": p17StrPtr("1")}}, wantSub: "unknown preference key"},
		{name: "oversized preference", body: uiStateBody{Preferences: map[string]*string{"olivares.lang": p17StrPtr(strings.Repeat("x", 16385))}}, wantSub: "exceeds 16384 bytes"},
		{name: "too many panes", body: uiStateBody{PaneWidths: tooManyPanes}, wantSub: errTooManyPanes.Error()},
		{name: "invalid pane id uppercase", body: uiStateBody{PaneWidths: map[string]int{"MainPane": 320}}, wantSub: "pane id"},
		{name: "negative pane width", body: uiStateBody{PaneWidths: map[string]int{"main": -1}}, wantSub: "0 (the default) to 4000"},
		{name: "pane width above max", body: uiStateBody{PaneWidths: map[string]int{"main": maxPaneWidth + 1}}, wantSub: "0 (the default) to 4000"},
		{name: "valid pane width zero resets default", body: uiStateBody{PaneWidths: map[string]int{"main-pane": 0}}},
		{name: "invalid quiet hours propagated", body: uiStateBody{QuietHours: &quietHours{Enabled: true, Start: "99:00", End: "07:00", TimeZone: "UTC", Days: []int{1}}}, wantSub: "24-hour time"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.body.validate()
			if tc.wantSub == "" {
				if got != "" {
					t.Fatalf("validate() = %q, want empty", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("validate() = %q, want substring %q", got, tc.wantSub)
			}
		})
	}
}

func TestUIStateOfP17(t *testing.T) {
	t.Parallel()

	nilDTO := uiStateOf(nil)
	if nilDTO.Stored || !nilDTO.ShowEditionBadge {
		t.Fatalf("uiStateOf(nil) = %+v, want Stored=false, ShowEditionBadge=true", nilDTO)
	}

	badRec := model.Record{colParams: "{bad"}
	if got := uiStateOf(&badRec); got.Stored || !got.ShowEditionBadge {
		t.Fatalf("uiStateOf(bad json) = %+v, want fallback defaults", got)
	}

	invalidRec := model.Record{colParams: `{"sidebar":"invalid"}`}
	if got := uiStateOf(&invalidRec); got.Stored || !got.ShowEditionBadge {
		t.Fatalf("uiStateOf(invalid body) = %+v, want fallback defaults", got)
	}

	// Valid row with ShowEditionBadge omitted defaults ShowEditionBadge to true.
	omittedBadgeRec := model.Record{colParams: `{"sidebar":"rail"}`, model.ColUpdatedAt: "2026-06-10T11:00:00Z"}
	gotOmitted := uiStateOf(&omittedBadgeRec)
	if !gotOmitted.Stored || gotOmitted.Sidebar != "rail" || !gotOmitted.ShowEditionBadge || gotOmitted.UpdatedAt != "2026-06-10T11:00:00Z" {
		t.Fatalf("uiStateOf(omitted badge) = %+v", gotOmitted)
	}

	// Valid row with ShowEditionBadge explicitly false preserves false.
	falseBadgeRec := model.Record{colParams: `{"show_edition_badge":false}`}
	gotFalse := uiStateOf(&falseBadgeRec)
	if !gotFalse.Stored || gotFalse.ShowEditionBadge {
		t.Fatalf("uiStateOf(false badge) = %+v, want Stored=true, ShowEditionBadge=false", gotFalse)
	}
}

func TestQuietHoursValidateP17(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		qh      quietHours
		wantSub string
	}{
		{name: "valid utc weekdays", qh: quietHours{Enabled: true, Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{1, 2, 3, 4, 5}}},
		{name: "valid iana timezone", qh: quietHours{Enabled: false, Start: "00:00", End: "23:59", TimeZone: "Europe/Madrid", Days: []int{0, 6}}},
		{name: "bad start 24:00", qh: quietHours{Start: "24:00", End: "07:00", TimeZone: "UTC", Days: []int{1}}, wantSub: "24-hour time"},
		{name: "bad end 07:60", qh: quietHours{Start: "22:00", End: "07:60", TimeZone: "UTC", Days: []int{1}}, wantSub: "24-hour time"},
		{name: "single digit hour rejected", qh: quietHours{Start: "9:00", End: "17:00", TimeZone: "UTC", Days: []int{1}}, wantSub: "24-hour time"},
		{name: "empty timezone rejected", qh: quietHours{Start: "22:00", End: "07:00", TimeZone: "", Days: []int{1}}, wantSub: "IANA time zone"},
		{name: "Local timezone rejected", qh: quietHours{Start: "22:00", End: "07:00", TimeZone: "Local", Days: []int{1}}, wantSub: "IANA time zone"},
		{name: "unknown timezone rejected", qh: quietHours{Start: "22:00", End: "07:00", TimeZone: "Mars/Olympus", Days: []int{1}}, wantSub: "IANA time zone"},
		{name: "empty days rejected", qh: quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: nil}, wantSub: "one to seven weekdays"},
		{name: "more than 7 days rejected", qh: quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{0, 1, 2, 3, 4, 5, 6, 0}}, wantSub: "one to seven weekdays"},
		{name: "negative weekday rejected", qh: quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{-1}}, wantSub: "distinct weekdays"},
		{name: "weekday 7 rejected", qh: quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{7}}, wantSub: "distinct weekdays"},
		{name: "duplicate weekday rejected", qh: quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{1, 1}}, wantSub: "distinct weekdays"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.qh.validate()
			if tc.wantSub == "" {
				if got != "" {
					t.Fatalf("validate() = %q, want empty", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("validate() = %q, want substring %q", got, tc.wantSub)
			}
		})
	}
}

func TestQuietHoursAtAndClockMinutesP17(t *testing.T) {
	t.Parallel()

	if got := clockMinutes("00:00"); got != 0 {
		t.Fatalf("clockMinutes(00:00) = %d, want 0", got)
	}
	if got := clockMinutes("13:45"); got != 13*60+45 {
		t.Fatalf("clockMinutes(13:45) = %d, want %d", got, 13*60+45)
	}

	// 2026-06-12 is a Friday (Weekday 5), 2026-06-13 is a Saturday (Weekday 6).
	sameDay := quietHours{Enabled: true, Start: "09:00", End: "17:00", TimeZone: "UTC", Days: []int{int(time.Friday)}}
	overnight := quietHours{Enabled: true, Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{int(time.Friday)}}
	wholeDay := quietHours{Enabled: true, Start: "08:00", End: "08:00", TimeZone: "UTC", Days: []int{int(time.Friday)}}
	madrid := quietHours{Enabled: true, Start: "22:00", End: "23:00", TimeZone: "Europe/Madrid", Days: []int{int(time.Friday)}}
	disabled := quietHours{Enabled: false, Start: "00:00", End: "23:59", TimeZone: "UTC", Days: []int{int(time.Friday)}}

	cases := []struct {
		name string
		qh   quietHours
		now  time.Time
		want bool
	}{
		{name: "disabled never holds", qh: disabled, now: time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC), want: false},
		{name: "invalid config never holds", qh: quietHours{Enabled: true, Start: "bad"}, now: time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC), want: false},
		{name: "same-day before start", qh: sameDay, now: time.Date(2026, 6, 12, 8, 59, 0, 0, time.UTC), want: false},
		{name: "same-day at start inclusive", qh: sameDay, now: time.Date(2026, 6, 12, 9, 0, 0, 0, time.UTC), want: true},
		{name: "same-day at end exclusive", qh: sameDay, now: time.Date(2026, 6, 12, 17, 0, 0, 0, time.UTC), want: false},
		{name: "same-day wrong weekday", qh: sameDay, now: time.Date(2026, 6, 13, 12, 0, 0, 0, time.UTC), want: false},
		{name: "overnight friday night holds", qh: overnight, now: time.Date(2026, 6, 12, 22, 30, 0, 0, time.UTC), want: true},
		{name: "overnight saturday early morning holds", qh: overnight, now: time.Date(2026, 6, 13, 6, 59, 0, 0, time.UTC), want: true},
		{name: "overnight saturday at end exclusive", qh: overnight, now: time.Date(2026, 6, 13, 7, 0, 0, 0, time.UTC), want: false},
		{name: "overnight friday morning does not hold", qh: overnight, now: time.Date(2026, 6, 12, 6, 0, 0, 0, time.UTC), want: false},
		{name: "equal start and end holds friday after start", qh: wholeDay, now: time.Date(2026, 6, 12, 15, 0, 0, 0, time.UTC), want: true},
		{name: "equal start and end holds saturday before end", qh: wholeDay, now: time.Date(2026, 6, 13, 7, 59, 0, 0, time.UTC), want: true},
		// In June, Europe/Madrid is CEST (UTC+2): 20:30 UTC is 22:30 local on Friday.
		{name: "iana timezone Europe/Madrid holds at 20:30 UTC", qh: madrid, now: time.Date(2026, 6, 12, 20, 30, 0, 0, time.UTC), want: true},
		{name: "iana timezone Europe/Madrid outside at 21:00 UTC (23:00 local)", qh: madrid, now: time.Date(2026, 6, 12, 21, 0, 0, 0, time.UTC), want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.qh.at(tc.now); got != tc.want {
				t.Fatalf("at(%v) = %v, want %v", tc.now, got, tc.want)
			}
		})
	}
}
