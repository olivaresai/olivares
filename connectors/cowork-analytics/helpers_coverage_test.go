// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package coworkanalytics

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestAnalyticsGapsDefensiveCopyAndCoverageFinding(t *testing.T) {
	gaps := AnalyticsGaps()
	if len(gaps) != 4 {
		t.Fatalf("len(AnalyticsGaps) = %d, want 4", len(gaps))
	}
	origID := gaps[0].ID
	gaps[0].ID = "mutated"
	fresh := AnalyticsGaps()
	if fresh[0].ID != origID {
		t.Fatalf("AnalyticsGaps mutated package state: got %q, want %q", fresh[0].ID, origID)
	}

	at := time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)
	s := New()
	s.orgRef = "acme-org"
	cf := s.coverageFinding(at)
	if cf.Kind != findingKindCoverage || cf.Severity != model.SeverityInfo || cf.SubjectRef != "acme-org" || !cf.OccurredAt.Equal(at) {
		t.Fatalf("unexpected coverageFinding: %+v", cf)
	}
	if !strings.Contains(cf.Title, "4 known limits documented") || cf.DetailHash == "" {
		t.Fatalf("unexpected coverageFinding title/hash: %+v", cf)
	}
}

func TestCoworkMetricsActiveAndUserAggregate(t *testing.T) {
	cases := []struct {
		name string
		m    coworkMetrics
		want bool
	}{
		{"all_zero", coworkMetrics{}, false},
		{"sessions", coworkMetrics{DistinctSessionCount: 1}, true},
		{"messages", coworkMetrics{MessageCount: 1}, true},
		{"actions", coworkMetrics{ActionCount: 1}, true},
		{"dispatch_turns", coworkMetrics{DispatchTurnCount: 1}, true},
		{"skills_used", coworkMetrics{SkillsUsedCount: 1}, true},
		{"distinct_skills", coworkMetrics{DistinctSkillsUsedCount: 1}, true},
		{"connectors_used", coworkMetrics{ConnectorsUsedCount: 1}, true},
		{"distinct_connectors", coworkMetrics{DistinctConnectorsUsedCount: 1}, true},
	}
	for _, tc := range cases {
		if got := tc.m.active(); got != tc.want {
			t.Errorf("%s: active() = %v, want %v", tc.name, got, tc.want)
		}
	}

	var agg userAggregate
	agg.add([]userRow{
		{User: userIdentity{ID: "u1"}, CoworkMetrics: coworkMetrics{}},
		{User: userIdentity{ID: "u2"}, CoworkMetrics: coworkMetrics{
			DistinctSessionCount: 2, MessageCount: 5, ActionCount: 3, DispatchTurnCount: 1,
			SkillsUsedCount: 4, DistinctSkillsUsedCount: 2, ConnectorsUsedCount: 6, DistinctConnectorsUsedCount: 3,
		}},
		{User: userIdentity{ID: "u3"}, CoworkMetrics: coworkMetrics{MessageCount: 1}},
	})
	if agg.ActiveUsers != 2 || agg.Sessions != 2 || agg.Messages != 6 || agg.Actions != 3 ||
		agg.DispatchTurns != 1 || agg.SkillInvocations != 4 || agg.DistinctSkills != 2 ||
		agg.ConnectorInvocations != 6 || agg.DistinctConnectors != 3 {
		t.Fatalf("unexpected userAggregate: %+v", agg)
	}
}

func TestBreakdownAggregateAndFindings(t *testing.T) {
	var agg breakdownAggregate
	agg.add("unused", 0)
	agg.add("negative", -2)
	agg.add("zebra", 5)
	agg.add("alpha", 5)
	agg.add("beta", 12)
	agg.add("gamma", 3)
	agg.add("delta", 2)
	agg.add("epsilon", 1)

	if agg.RowsWithCoworkUse != 6 || agg.TotalCoworkSessions != 28 {
		t.Fatalf("counts = rows:%d total:%d, want 6/28", agg.RowsWithCoworkUse, agg.TotalCoworkSessions)
	}

	ordered := agg.sorted()
	wantOrder := []nameCount{
		{Name: "beta", Count: 12},
		{Name: "alpha", Count: 5},
		{Name: "zebra", Count: 5},
		{Name: "gamma", Count: 3},
		{Name: "delta", Count: 2},
		{Name: "epsilon", Count: 1},
	}
	if !reflect.DeepEqual(ordered, wantOrder) {
		t.Fatalf("sorted = %+v, want %+v", ordered, wantOrder)
	}

	at := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	bf := breakdownFinding("acme", "2026-07-01", "skills", agg, "2026-07-01T05:00:00Z", at)
	if bf.Kind != findingKindEngagement || bf.Severity != model.SeverityInfo {
		t.Fatalf("unexpected breakdownFinding metadata: %+v", bf)
	}
	if !strings.Contains(bf.Title, "top: beta, alpha, zebra, gamma, delta") {
		t.Fatalf("expected top %d names in title, got %q", topBreakdownNames, bf.Title)
	}
	if strings.Contains(bf.Title, "epsilon") {
		t.Fatalf("6th name should be omitted from title, got %q", bf.Title)
	}

	// Empty breakdown omits "; top: ".
	emptyBF := breakdownFinding("acme", "2026-07-01", "connectors", breakdownAggregate{}, "", at)
	if strings.Contains(emptyBF.Title, "; top:") {
		t.Fatalf("empty breakdown should not include top suffix: %q", emptyBF.Title)
	}

	// engagementFinding detail hash changes when distinct counts change.
	sum := summaryRow{CoworkDailyActiveUserCount: 3, CoworkWeeklyActiveUserCount: 7, CoworkMonthlyActiveUserCount: 15, AssignedSeatCount: 20}
	e1 := engagementFinding("acme", "2026-07-01", sum, userAggregate{ActiveUsers: 3, DistinctSkills: 2}, "2026-07-01T05:00:00Z", at)
	e2 := engagementFinding("acme", "2026-07-01", sum, userAggregate{ActiveUsers: 3, DistinctSkills: 4}, "2026-07-01T05:00:00Z", at)
	if e1.Title != e2.Title {
		t.Fatalf("distinct_skills should not alter headline title: %q vs %q", e1.Title, e2.Title)
	}
	if e1.DetailHash == e2.DetailHash {
		t.Fatal("expected distinct_skills change to alter DetailHash")
	}
}

func TestSourceDescriptorOpenCloseAndClock(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 6 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":          "https://anthropic.example.test///",
		"anthropic_version": "2024-01-01",
		"org_ref":           "  org-42  ",
		"date":              " 2026-07-01 ",
		"max_pages":         "0",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.baseURL != "https://anthropic.example.test" || s.version != "2024-01-01" || s.orgRef != "org-42" || s.date != "2026-07-01" || s.maxPages != defaultMaxPages {
		t.Fatalf("unexpected config: base=%q ver=%q org=%q date=%q maxPages=%d", s.baseURL, s.version, s.orgRef, s.date, s.maxPages)
	}
	if s.client != nil {
		t.Fatal("expected nil client when api_key is empty")
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}
	if itoa(12345) != "12345" {
		t.Fatalf("itoa(12345) = %q", itoa(12345))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
