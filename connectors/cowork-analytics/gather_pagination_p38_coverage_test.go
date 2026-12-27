// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package coworkanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p38AnalyticsSink struct {
	findings []model.FindingReport
	failAt   int // 1-based index to fail at; 0 = never fail
	err      error
}

func (s *p38AnalyticsSink) Emit(_ context.Context, o model.Observation) error {
	next := len(s.findings) + 1
	if s.failAt > 0 && next == s.failAt {
		return s.err
	}
	if f, ok := o.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func p38AnalyticsClock() time.Time {
	return time.Date(2026, 7, 20, 14, 0, 0, 0, time.UTC)
}

func TestCoworkAnalyticsGatherFullPipelineAndPaginationP38(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.Header.Get("x-api-key") != "test-admin-key" {
			t.Errorf("x-api-key = %q, want test-admin-key", r.Header.Get("x-api-key"))
		}
		if r.Header.Get("anthropic-version") != "2024-01-01" {
			t.Errorf("anthropic-version = %q, want 2024-01-01", r.Header.Get("anthropic-version"))
		}
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case summariesPath:
			if r.URL.Query().Get("starting_date") != "2026-07-19" || r.URL.Query().Get("ending_date") != "2026-07-20" {
				t.Errorf("summaries query = %v", r.URL.Query())
			}
			_ = json.NewEncoder(w).Encode(summariesResponse{
				Data: []summaryRow{
					{StartingDate: "2026-07-18", CoworkDailyActiveUserCount: 1},
					{StartingDate: "2026-07-19", AssignedSeatCount: 50, CoworkDailyActiveUserCount: 12, CoworkWeeklyActiveUserCount: 25, CoworkMonthlyActiveUserCount: 40},
				},
				DataRefreshedAt: "", // empty to exercise users fallback
			})
		case usersPath:
			page := r.URL.Query().Get("page")
			switch page {
			case "":
				_ = json.NewEncoder(w).Encode(usersResponse{
					Data: []userRow{
						{
							User: userIdentity{ID: "u-1"},
							CoworkMetrics: coworkMetrics{
								DistinctSessionCount: 3, MessageCount: 10, ActionCount: 4,
								DispatchTurnCount: 2, SkillsUsedCount: 5, DistinctSkillsUsedCount: 2,
								ConnectorsUsedCount: 3, DistinctConnectorsUsedCount: 1,
							},
						},
						{User: userIdentity{ID: "u-inactive"}}, // all zero: not counted as active
					},
					HasMore:         true,
					NextPage:        "u-page-2",
					DataRefreshedAt: "2026-07-20T12:00:00Z",
				})
			case "u-page-2":
				_ = json.NewEncoder(w).Encode(usersResponse{
					Data: []userRow{
						{User: userIdentity{ID: "u-2"}, CoworkMetrics: coworkMetrics{MessageCount: 1}},
					},
					HasMore: false,
				})
			}
		case skillsPath:
			page := r.URL.Query().Get("page")
			if page == "" {
				_ = json.NewEncoder(w).Encode(skillsResponse{
					Data: []skillRow{
						{SkillName: "skill-zero", CoworkMetrics: struct {
							DistinctSessionSkillUsedCount int64 `json:"distinct_session_skill_used_count"`
						}{DistinctSessionSkillUsedCount: 0}},
						{SkillName: "zeta", CoworkMetrics: struct {
							DistinctSessionSkillUsedCount int64 `json:"distinct_session_skill_used_count"`
						}{DistinctSessionSkillUsedCount: 5}},
						{SkillName: "alpha", CoworkMetrics: struct {
							DistinctSessionSkillUsedCount int64 `json:"distinct_session_skill_used_count"`
						}{DistinctSessionSkillUsedCount: 5}},
					},
					NextPage: "s-page-2",
				})
			} else {
				_ = json.NewEncoder(w).Encode(skillsResponse{
					Data: []skillRow{
						{SkillName: "top-skill", CoworkMetrics: struct {
							DistinctSessionSkillUsedCount int64 `json:"distinct_session_skill_used_count"`
						}{DistinctSessionSkillUsedCount: 12}},
					},
					DataRefreshedAt: "2026-07-20T12:30:00Z",
				})
			}
		case connectorsPath:
			_ = json.NewEncoder(w).Encode(connectorsResponse{
				Data: []connectorRow{
					{ConnectorName: "c1", CoworkMetrics: struct {
						DistinctSessionConnectorUsedCount int64 `json:"distinct_session_connector_used_count"`
					}{DistinctSessionConnectorUsedCount: 10}},
					{ConnectorName: "c2", CoworkMetrics: struct {
						DistinctSessionConnectorUsedCount int64 `json:"distinct_session_connector_used_count"`
					}{DistinctSessionConnectorUsedCount: 9}},
					{ConnectorName: "c3", CoworkMetrics: struct {
						DistinctSessionConnectorUsedCount int64 `json:"distinct_session_connector_used_count"`
					}{DistinctSessionConnectorUsedCount: 8}},
					{ConnectorName: "c4", CoworkMetrics: struct {
						DistinctSessionConnectorUsedCount int64 `json:"distinct_session_connector_used_count"`
					}{DistinctSessionConnectorUsedCount: 7}},
					{ConnectorName: "c5", CoworkMetrics: struct {
						DistinctSessionConnectorUsedCount int64 `json:"distinct_session_connector_used_count"`
					}{DistinctSessionConnectorUsedCount: 6}},
					{ConnectorName: "c6", CoworkMetrics: struct {
						DistinctSessionConnectorUsedCount int64 `json:"distinct_session_connector_used_count"`
					}{DistinctSessionConnectorUsedCount: 5}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	s.now = p38AnalyticsClock
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":           "test-admin-key",
		"base_url":          srv.URL + "/",
		"anthropic_version": "2024-01-01",
		"org_ref":           "acme-org",
		"date":              "2026-07-19",
		"max_pages":         "5",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close(context.Background()) }()

	sink := &p38AnalyticsSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.findings) != 4 {
		t.Fatalf("findings = %d, want 4", len(sink.findings))
	}

	// 1: coverage posture finding
	if sink.findings[0].Kind != findingKindCoverage || sink.findings[0].SubjectRef != "acme-org" {
		t.Errorf("finding[0] = %+v", sink.findings[0])
	}
	// 2: engagement summary finding
	eng := sink.findings[1]
	if eng.Kind != findingKindEngagement {
		t.Errorf("finding[1].Kind = %q, want %q", eng.Kind, findingKindEngagement)
	}
	for _, want := range []string{"DAU=12", "WAU=25", "MAU=40", "seats=50", "active=2", "sessions=3", "messages=11"} {
		if !strings.Contains(eng.Title, want) {
			t.Errorf("engagement title %q missing %q", eng.Title, want)
		}
	}
	// 3: skills breakdown (top-skill > alpha > zeta, zero excluded)
	skillsF := sink.findings[2]
	if !strings.Contains(skillsF.Title, "3 skills used") || !strings.Contains(skillsF.Title, "top: top-skill, alpha, zeta") {
		t.Errorf("skills title = %q", skillsF.Title)
	}
	// 4: connectors breakdown (capped to top 5 in Title)
	connsF := sink.findings[3]
	if !strings.Contains(connsF.Title, "6 connectors used") || !strings.Contains(connsF.Title, "top: c1, c2, c3, c4, c5") || strings.Contains(connsF.Title, "c6") {
		t.Errorf("connectors title = %q", connsF.Title)
	}
}

func TestCoworkAnalyticsFetchSummaryFallbackVariantsP38(t *testing.T) {
	cases := []struct {
		name    string
		rows    []summaryRow
		wantDAU int64
	}{
		{
			name:    "empty data returns zero row",
			rows:    nil,
			wantDAU: 0,
		},
		{
			name: "matches legacy Date field when StartingDate empty",
			rows: []summaryRow{
				{Date: "2026-07-18", CoworkDailyActiveUserCount: 3},
				{Date: "2026-07-19", CoworkDailyActiveUserCount: 9},
			},
			wantDAU: 9,
		},
		{
			name: "falls back to first row when requested day absent",
			rows: []summaryRow{
				{StartingDate: "2026-07-17", CoworkDailyActiveUserCount: 4},
				{StartingDate: "2026-07-18", CoworkDailyActiveUserCount: 7},
			},
			wantDAU: 4,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(summariesResponse{Data: tc.rows, DataRefreshedAt: "2026-07-19T00:00:00Z"})
			}))
			defer srv.Close()

			s := New()
			if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
				"api_key":  "test-key",
				"base_url": srv.URL,
			}}); err != nil {
				t.Fatalf("Open: %v", err)
			}
			row, refreshed, err := s.fetchSummary(context.Background(), "2026-07-19")
			if err != nil {
				t.Fatalf("fetchSummary: %v", err)
			}
			if row.CoworkDailyActiveUserCount != tc.wantDAU {
				t.Errorf("DAU = %d, want %d", row.CoworkDailyActiveUserCount, tc.wantDAU)
			}
			if refreshed != "2026-07-19T00:00:00Z" {
				t.Errorf("refreshed = %q", refreshed)
			}
		})
	}
}

func TestCoworkAnalyticsGatherErrorsAndSinkFailuresP38(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case summariesPath:
			_ = json.NewEncoder(w).Encode(summariesResponse{})
		case usersPath:
			_ = json.NewEncoder(w).Encode(usersResponse{})
		case skillsPath:
			_ = json.NewEncoder(w).Encode(skillsResponse{})
		case connectorsPath:
			_ = json.NewEncoder(w).Encode(connectorsResponse{})
		}
	}))
	defer srv.Close()

	wantErr := errors.New("emit failed")
	for failAt := 1; failAt <= 4; failAt++ {
		s := New()
		s.now = p38AnalyticsClock
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"api_key":  "test-key",
			"base_url": srv.URL,
			"date":     "2026-07-19",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p38AnalyticsSink{failAt: failAt, err: wantErr}
		if err := s.Gather(context.Background(), sink); !errors.Is(err, wantErr) {
			t.Errorf("failAt=%d: Gather err = %v, want %v", failAt, err, wantErr)
		}
	}

	// Offline Gather is a no-op.
	offline := New()
	if err := offline.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	sink := &p38AnalyticsSink{}
	if err := offline.Gather(context.Background(), sink); err != nil || len(sink.findings) != 0 {
		t.Fatalf("offline Gather: err=%v findings=%d", err, len(sink.findings))
	}
}

func TestCoworkAnalyticsHelpersAndGapsCopyP38(t *testing.T) {
	if got := nextDay("2026-12-31"); got != "2027-01-01" {
		t.Errorf("nextDay(2026-12-31) = %q, want 2027-01-01", got)
	}
	if got := nextDay("not-a-date"); got != "not-a-date" {
		t.Errorf("nextDay(invalid) = %q, want not-a-date", got)
	}

	gaps := AnalyticsGaps()
	if len(gaps) == 0 {
		t.Fatal("expected documented analytics gaps")
	}
	origID := gaps[0].ID
	gaps[0].ID = "mutated"
	if AnalyticsGaps()[0].ID != origID {
		t.Error("AnalyticsGaps must return a defensive copy")
	}

	// Empty breakdown finding omits "; top:" suffix.
	empty := breakdownFinding("org-1", "2026-07-19", "skills", breakdownAggregate{}, "", p38AnalyticsClock())
	if strings.Contains(empty.Title, "; top:") {
		t.Errorf("empty breakdown title should not contain '; top:': %q", empty.Title)
	}
}
