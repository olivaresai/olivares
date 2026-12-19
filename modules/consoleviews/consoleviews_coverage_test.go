// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk"
)

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func TestFavoritesValidateAndFavoritesOfCoverage(t *testing.T) {
	tooMany := make([]favoriteLink, maxFavorites+1)
	for i := range tooMany {
		tooMany[i] = favoriteLink{Kind: "feature", ID: fmt.Sprintf("page-%d", i)}
	}

	validateCases := []struct {
		name    string
		body    favoritesBody
		wantErr string
	}{
		{"empty list valid", favoritesBody{Favorites: []favoriteLink{}}, ""},
		{"valid feature and utility", favoritesBody{Favorites: []favoriteLink{
			{Kind: "feature", ID: "sessions"},
			{Kind: "utility", ID: "api-playground"},
		}}, ""},
		{"too many favorites", favoritesBody{Favorites: tooMany}, "too many favorites"},
		{"invalid kind", favoritesBody{Favorites: []favoriteLink{{Kind: "other", ID: "sessions"}}}, `kind "feature" or "utility"`},
		{"invalid id starts with digit", favoritesBody{Favorites: []favoriteLink{{Kind: "feature", ID: "1bad"}}}, "console page id"},
		{"invalid id has underscore", favoritesBody{Favorites: []favoriteLink{{Kind: "feature", ID: "bad_id"}}}, "console page id"},
		{"duplicate id", favoritesBody{Favorites: []favoriteLink{
			{Kind: "feature", ID: "sessions"},
			{Kind: "utility", ID: "sessions"},
		}}, "listed twice"},
	}

	for _, tc := range validateCases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.body.validate()
			if tc.wantErr == "" && got != "" {
				t.Errorf("validate() = %q, want empty", got)
			}
			if tc.wantErr != "" && !strings.Contains(got, tc.wantErr) {
				t.Errorf("validate() = %q, want substring %q", got, tc.wantErr)
			}
		})
	}

	t.Run("favoritesOf handles nil, corrupt, invalid and valid records", func(t *testing.T) {
		if dto := favoritesOf(nil); dto.Stored || len(dto.Favorites) != 0 {
			t.Errorf("favoritesOf(nil) = %+v, want empty unstored", dto)
		}

		corrupt := model.Record{colParams: "{not-json", model.ColUpdatedAt: "2026-01-01T00:00:00Z"}
		if dto := favoritesOf(&corrupt); !dto.Stored || len(dto.Favorites) != 0 || dto.UpdatedAt != "2026-01-01T00:00:00Z" {
			t.Errorf("favoritesOf(corrupt) = %+v", dto)
		}

		invalid := model.Record{colParams: `{"favorites":[{"kind":"bad","id":"x"}]}`}
		if dto := favoritesOf(&invalid); !dto.Stored || len(dto.Favorites) != 0 {
			t.Errorf("favoritesOf(invalid) = %+v, want empty stored slice", dto)
		}

		valid := model.Record{
			colParams:          `{"favorites":[{"kind":"feature","id":"sessions"}]}`,
			model.ColUpdatedAt: "2026-05-01T12:00:00Z",
		}
		dto := favoritesOf(&valid)
		if !dto.Stored || len(dto.Favorites) != 1 || dto.Favorites[0].ID != "sessions" || dto.UpdatedAt != "2026-05-01T12:00:00Z" {
			t.Errorf("favoritesOf(valid) = %+v", dto)
		}
	})
}

func TestUIStateValidateAndOfCoverage(t *testing.T) {
	if got := preferenceLimit("olivares.reviewed"); got != 512<<10 {
		t.Errorf("preferenceLimit(olivares.reviewed) = %d, want %d", got, 512<<10)
	}
	if got := preferenceLimit("olivares.lang"); got != 16384 {
		t.Errorf("preferenceLimit(olivares.lang) = %d, want 16384", got)
	}

	tooManyPanes := make(map[string]int, maxPanes+1)
	for i := 0; i <= maxPanes; i++ {
		tooManyPanes[fmt.Sprintf("pane-%d", i)] = 300
	}

	cases := []struct {
		name    string
		body    uiStateBody
		wantErr string
	}{
		{"empty body rejected", uiStateBody{}, "at least one interface setting"},
		{"unknown preference rejected", uiStateBody{Preferences: map[string]*string{"unknown.key": strPtr("v")}}, "unknown preference key"},
		{"ordinary preference over 16KiB rejected", uiStateBody{Preferences: map[string]*string{"olivares.lang": strPtr(strings.Repeat("a", 16385))}}, "exceeds 16384"},
		{"reviewed preference within 512KiB accepted", uiStateBody{Preferences: map[string]*string{"olivares.reviewed": strPtr(strings.Repeat("r", 20000))}}, ""},
		{"reviewed preference over 512KiB rejected", uiStateBody{Preferences: map[string]*string{"olivares.reviewed": strPtr(strings.Repeat("r", (512<<10)+1))}}, "exceeds"},
		{"nil preference value allowed for deletion", uiStateBody{Preferences: map[string]*string{"olivares.lang": nil}}, ""},
		{"invalid sidebar rejected", uiStateBody{Sidebar: "compact"}, `sidebar must be "full" or "rail"`},
		{"valid rail sidebar", uiStateBody{Sidebar: "rail"}, ""},
		{"valid show_edition_badge false", uiStateBody{ShowEditionBadge: boolPtr(false)}, ""},
		{"too many panes rejected", uiStateBody{PaneWidths: tooManyPanes}, "too many panes"},
		{"invalid pane id rejected", uiStateBody{PaneWidths: map[string]int{"Bad_Pane": 320}}, "pane id"},
		{"negative pane width rejected", uiStateBody{PaneWidths: map[string]int{"left-pane": -1}}, "0 (the default) to 4000"},
		{"oversized pane width rejected", uiStateBody{PaneWidths: map[string]int{"left-pane": 4001}}, "0 (the default) to 4000"},
		{"valid pane width zero and max", uiStateBody{PaneWidths: map[string]int{"left-pane": 0, "right-pane": 4000}}, ""},
		{"invalid quiet hours propagated", uiStateBody{QuietHours: &quietHours{Start: "99:00", End: "07:00", TimeZone: "UTC", Days: []int{1}}}, "24-hour time"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.body.validate()
			if tc.wantErr == "" && got != "" {
				t.Errorf("validate() = %q, want empty", got)
			}
			if tc.wantErr != "" && !strings.Contains(got, tc.wantErr) {
				t.Errorf("validate() = %q, want substring %q", got, tc.wantErr)
			}
		})
	}

	t.Run("uiStateOf defaults and decoding", func(t *testing.T) {
		if dto := uiStateOf(nil); dto.Stored || !dto.ShowEditionBadge {
			t.Errorf("uiStateOf(nil) = %+v, want Stored=false ShowEditionBadge=true", dto)
		}
		corrupt := model.Record{colParams: "not-json"}
		if dto := uiStateOf(&corrupt); dto.Stored || !dto.ShowEditionBadge {
			t.Errorf("uiStateOf(corrupt) = %+v, want Stored=false ShowEditionBadge=true", dto)
		}
		invalid := model.Record{colParams: `{"sidebar":"bad"}`}
		if dto := uiStateOf(&invalid); dto.Stored || !dto.ShowEditionBadge {
			t.Errorf("uiStateOf(invalid) = %+v, want Stored=false ShowEditionBadge=true", dto)
		}
		badgeFalse := model.Record{colParams: `{"sidebar":"rail","show_edition_badge":false}`, model.ColUpdatedAt: "2026-06-01T00:00:00Z"}
		dto := uiStateOf(&badgeFalse)
		if !dto.Stored || dto.Sidebar != "rail" || dto.ShowEditionBadge || dto.UpdatedAt != "2026-06-01T00:00:00Z" {
			t.Errorf("uiStateOf(badgeFalse) = %+v", dto)
		}
		badgeOmitted := model.Record{colParams: `{"sidebar":"full"}`}
		if dto := uiStateOf(&badgeOmitted); !dto.Stored || !dto.ShowEditionBadge {
			t.Errorf("uiStateOf(badgeOmitted) = %+v, want ShowEditionBadge=true", dto)
		}
	})
}

func TestQuietHoursValidateAndAtCoverage(t *testing.T) {
	if got := clockMinutes("00:00"); got != 0 {
		t.Errorf("clockMinutes(00:00) = %d, want 0", got)
	}
	if got := clockMinutes("23:59"); got != 1439 {
		t.Errorf("clockMinutes(23:59) = %d, want 1439", got)
	}

	valCases := []struct {
		name    string
		q       quietHours
		wantErr string
	}{
		{"valid", quietHours{Enabled: true, Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{0, 6}}, ""},
		{"bad start clock", quietHours{Start: "24:00", End: "07:00", TimeZone: "UTC", Days: []int{1}}, "24-hour time"},
		{"bad end clock", quietHours{Start: "22:00", End: "7:00", TimeZone: "UTC", Days: []int{1}}, "24-hour time"},
		{"empty timezone", quietHours{Start: "22:00", End: "07:00", TimeZone: "", Days: []int{1}}, "IANA time zone"},
		{"Local timezone rejected", quietHours{Start: "22:00", End: "07:00", TimeZone: "Local", Days: []int{1}}, "IANA time zone"},
		{"unknown timezone rejected", quietHours{Start: "22:00", End: "07:00", TimeZone: "Mars/Olympus", Days: []int{1}}, "IANA time zone"},
		{"empty days rejected", quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: nil}, "one to seven weekdays"},
		{"too many days rejected", quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{0, 1, 2, 3, 4, 5, 6, 0}}, "one to seven weekdays"},
		{"negative day rejected", quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{-1}}, "distinct weekdays"},
		{"day 7 rejected", quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{7}}, "distinct weekdays"},
		{"duplicate day rejected", quietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{2, 2}}, "distinct weekdays"},
	}

	for _, tc := range valCases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.q.validate()
			if tc.wantErr == "" && got != "" {
				t.Errorf("validate() = %q, want empty", got)
			}
			if tc.wantErr != "" && !strings.Contains(got, tc.wantErr) {
				t.Errorf("validate() = %q, want substring %q", got, tc.wantErr)
			}
		})
	}

	// 2026-06-05 is a Friday (Weekday == 5), 2026-06-06 is Saturday (Weekday == 6).
	atCases := []struct {
		name string
		q    quietHours
		now  time.Time
		want bool
	}{
		{
			name: "disabled returns false",
			q:    quietHours{Enabled: false, Start: "09:00", End: "17:00", TimeZone: "UTC", Days: []int{5}},
			now:  time.Date(2026, 6, 5, 12, 0, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "daytime inside at start boundary",
			q:    quietHours{Enabled: true, Start: "09:00", End: "17:00", TimeZone: "UTC", Days: []int{5}},
			now:  time.Date(2026, 6, 5, 9, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "daytime outside at end boundary",
			q:    quietHours{Enabled: true, Start: "09:00", End: "17:00", TimeZone: "UTC", Days: []int{5}},
			now:  time.Date(2026, 6, 5, 17, 0, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "overnight Friday night held",
			q:    quietHours{Enabled: true, Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{5}},
			now:  time.Date(2026, 6, 5, 22, 30, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "overnight Saturday morning held by Friday window",
			q:    quietHours{Enabled: true, Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{5}},
			now:  time.Date(2026, 6, 6, 6, 59, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "overnight Saturday 07:00 released",
			q:    quietHours{Enabled: true, Start: "22:00", End: "07:00", TimeZone: "UTC", Days: []int{5}},
			now:  time.Date(2026, 6, 6, 7, 0, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "whole day start equals end",
			q:    quietHours{Enabled: true, Start: "08:00", End: "08:00", TimeZone: "UTC", Days: []int{5}},
			now:  time.Date(2026, 6, 5, 8, 0, 0, 0, time.UTC),
			want: true,
		},
	}

	for _, tc := range atCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.q.at(tc.now); got != tc.want {
				t.Errorf("at(%s) = %v, want %v", tc.now, got, tc.want)
			}
		})
	}
}

func TestSavedViewInputValidateVisibilityAndMetadataCoverage(t *testing.T) {
	t.Run("privateFeature identifies reserved slugs", func(t *testing.T) {
		for _, slug := range []string{favoritesFeature, uiStateFeature, accessRequestFeature} {
			if !privateFeature(slug) {
				t.Errorf("privateFeature(%q) = false, want true", slug)
			}
		}
		if privateFeature("sessions") {
			t.Error("privateFeature(sessions) = true, want false")
		}
	})

	cases := []struct {
		name    string
		in      savedViewInput
		wantErr string
	}{
		{
			name: "valid trims whitespace",
			in: savedViewInput{
				FeatureID:   "  sessions ",
				Name:        "  Failed runs ",
				Description: "  last 24h ",
				Params:      json.RawMessage(`  {"status":"failed"}  `),
			},
			wantErr: "",
		},
		{
			name:    "invalid feature slug",
			in:      savedViewInput{FeatureID: "Bad_Slug", Name: "x", Params: json.RawMessage(`{}`)},
			wantErr: "lowercase slug",
		},
		{
			name:    "reserved favorites feature",
			in:      savedViewInput{FeatureID: favoritesFeature, Name: "x", Params: json.RawMessage(`{}`)},
			wantErr: "reserved",
		},
		{
			name:    "reserved ui-state feature",
			in:      savedViewInput{FeatureID: uiStateFeature, Name: "x", Params: json.RawMessage(`{}`)},
			wantErr: "reserved",
		},
		{
			name:    "empty name",
			in:      savedViewInput{FeatureID: "sessions", Name: "   ", Params: json.RawMessage(`{}`)},
			wantErr: "name is required",
		},
		{
			name:    "name over max length",
			in:      savedViewInput{FeatureID: "sessions", Name: strings.Repeat("a", maxNameLen+1), Params: json.RawMessage(`{}`)},
			wantErr: "name is required",
		},
		{
			name:    "description over max length",
			in:      savedViewInput{FeatureID: "sessions", Name: "ok", Description: strings.Repeat("d", maxDescLen+1), Params: json.RawMessage(`{}`)},
			wantErr: "description too long",
		},
		{
			name:    "empty params",
			in:      savedViewInput{FeatureID: "sessions", Name: "ok"},
			wantErr: "params is required",
		},
		{
			name:    "params over max bytes",
			in:      savedViewInput{FeatureID: "sessions", Name: "ok", Params: json.RawMessage(`{"x":"` + strings.Repeat("a", maxParamsBytes) + `"}`)},
			wantErr: "params is required",
		},
		{
			name:    "params array rejected",
			in:      savedViewInput{FeatureID: "sessions", Name: "ok", Params: json.RawMessage(`[1,2]`)},
			wantErr: "JSON object",
		},
		{
			name:    "invalid json params rejected",
			in:      savedViewInput{FeatureID: "sessions", Name: "ok", Params: json.RawMessage(`{bad}`)},
			wantErr: "JSON object",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			got := in.validate()
			if tc.wantErr == "" && got != "" {
				t.Errorf("validate() = %q, want empty", got)
			}
			if tc.wantErr != "" && !strings.Contains(got, tc.wantErr) {
				t.Errorf("validate() = %q, want substring %q", got, tc.wantErr)
			}
			if tc.wantErr == "" && (in.FeatureID != "sessions" || in.Name != "Failed runs" || in.Description != "last 24h" || string(in.Params) != `{"status":"failed"}`) {
				t.Errorf("normalized input = %+v", in)
			}
		})
	}

	t.Run("visible and toDTO", func(t *testing.T) {
		ownRec := model.Record{
			model.ColID: "v1", colFeature: "sessions", colName: "Mine",
			colOwner: "user:alice", colShared: false, colParams: `{}`,
		}
		if !visible(ownRec, "user:alice") || visible(ownRec, "user:bob") {
			t.Error("private view visibility mismatch")
		}
		sharedRec := model.Record{
			model.ColID: "v2", colFeature: "sessions", colName: "Team",
			colOwner: "user:alice", colShared: true, colParams: `{"a":1}`,
		}
		if !visible(sharedRec, "user:bob") {
			t.Error("shared view should be visible to other caller")
		}
		accessReqRec := model.Record{
			model.ColID: "v3", colFeature: accessRequestFeature, colName: "Req",
			colOwner: "user:alice", colShared: true, colParams: `{}`,
		}
		if visible(accessReqRec, "user:bob") {
			t.Error("shared access-request row must not be visible to non-owner")
		}
		if dto := toDTO(sharedRec, "user:alice"); !dto.Mine || dto.ID != "v2" {
			t.Errorf("toDTO(owner) = %+v", dto)
		}
		if dto := toDTO(sharedRec, "user:bob"); dto.Mine || !dto.Shared {
			t.Errorf("toDTO(other) = %+v", dto)
		}
	})

	t.Run("module descriptor and lifecycle", func(t *testing.T) {
		m := New()
		desc := m.Descriptor()
		if desc.Name != Name || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
			t.Errorf("Descriptor() = %+v", desc)
		}
		if m.APINamespace() != Namespace {
			t.Errorf("APINamespace() = %q, want %q", m.APINamespace(), Namespace)
		}
		if perms := m.Permissions(); len(perms) != 2 || perms[0] != permViewRead || perms[1] != permViewWrite {
			t.Errorf("Permissions() = %v", perms)
		}
		if err := m.Start(context.Background()); err != nil {
			t.Errorf("Start() = %v", err)
		}
		if err := m.Stop(context.Background()); err != nil {
			t.Errorf("Stop() = %v", err)
		}
	})
}
