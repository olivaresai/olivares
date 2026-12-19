// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeprojects

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestParsePolicyCoverage(t *testing.T) {
	tests := []struct {
		name        string
		raw         string
		wantNil     bool
		wantErr     bool
		wantErrSub  string
		wantPatCnt  int
		wantArchDay int
	}{
		{
			name:    "empty_string",
			raw:     "",
			wantNil: true,
		},
		{
			name:    "whitespace_only",
			raw:     "   \t\n ",
			wantNil: true,
		},
		{
			name:       "invalid_json",
			raw:        "{not-json",
			wantErr:    true,
			wantErrSub: "invalid JSON",
		},
		{
			name:       "invalid_regex",
			raw:        `{"forbidden_name_patterns":["(unclosed"]}`,
			wantErr:    true,
			wantErrSub: "invalid forbidden_name_pattern",
		},
		{
			name:        "valid_full_policy",
			raw:         `{"forbidden_name_patterns":["^tmp-","secret"],"max_members_per_project":10,"max_api_keys_per_project":5,"require_archive_after_days":30}`,
			wantPatCnt:  2,
			wantArchDay: 30,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pc, err := parsePolicy(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parsePolicy(%q) succeeded, want error containing %q", tc.raw, tc.wantErrSub)
				}
				if tc.wantErrSub != "" && !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Errorf("err = %q, want substring %q", err.Error(), tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("parsePolicy(%q) unexpected error: %v", tc.raw, err)
			}
			if tc.wantNil {
				if pc != nil {
					t.Fatalf("expected nil policy, got %+v", pc)
				}
				return
			}
			if len(pc.compiledPatterns) != tc.wantPatCnt || pc.RequireArchiveAfterDays != tc.wantArchDay {
				t.Errorf("policy = %+v (compiled=%d)", pc, len(pc.compiledPatterns))
			}
		})
	}
}

func TestEvaluateProjectPolicyCoverage(t *testing.T) {
	now := time.Date(2026, 6, 27, 0, 0, 0, 0, time.UTC)
	pol, err := parsePolicy(`{"forbidden_name_patterns":["^scratch-","secret"],"require_archive_after_days":30}`)
	if err != nil {
		t.Fatalf("parsePolicy: %v", err)
	}

	tests := []struct {
		name         string
		policy       *PolicyConfig
		proj         project
		wantFindings int
		wantSev      model.Severity
	}{
		{
			name:         "nil_policy_emits_nothing",
			policy:       nil,
			proj:         project{ID: "p0", Name: "scratch-anything", CreatedAt: "2020-01-01T00:00:00Z"},
			wantFindings: 0,
		},
		{
			name:         "compliant_fresh_project",
			policy:       pol,
			proj:         project{ID: "p1", Name: "Production API", CreatedAt: "2026-06-20T00:00:00Z"},
			wantFindings: 0,
		},
		{
			name:         "archived_old_project_not_flagged_stale",
			policy:       pol,
			proj:         project{ID: "p2", Name: "Legacy", CreatedAt: "2024-01-01T00:00:00Z", ArchivedAt: "2025-01-01T00:00:00Z"},
			wantFindings: 0,
		},
		{
			name:         "bad_created_at_ignored",
			policy:       pol,
			proj:         project{ID: "p3", Name: "Clean", CreatedAt: "not-rfc3339"},
			wantFindings: 0,
		},
		{
			name:         "uppercase_name_matches_lowercase_pattern",
			policy:       pol,
			proj:         project{ID: "p4", Name: "  SCRATCH-Demo ", CreatedAt: "2026-06-25T00:00:00Z"},
			wantFindings: 1,
			wantSev:      model.SeverityHigh,
		},
		{
			name:         "both_forbidden_name_and_stale",
			policy:       pol,
			proj:         project{ID: "p5", Name: "secret-old", CreatedAt: "2026-01-01T00:00:00Z"},
			wantFindings: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			s.policy = tc.policy
			var sink collectSink
			if err := s.evaluateProjectPolicy(context.Background(), &sink, tc.proj, now); err != nil {
				t.Fatalf("evaluateProjectPolicy: %v", err)
			}
			if len(sink.obs) != tc.wantFindings {
				t.Fatalf("findings = %d, want %d", len(sink.obs), tc.wantFindings)
			}
			if tc.wantFindings == 1 && tc.wantSev != "" {
				f := sink.obs[0].(model.FindingReport)
				if f.Severity != tc.wantSev {
					t.Errorf("severity = %q, want %q", f.Severity, tc.wantSev)
				}
			}
		})
	}
}

func TestSanitizeNameCoverage(t *testing.T) {
	exact80 := strings.Repeat("x", 80)
	over80 := strings.Repeat("y", 95)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", "(unnamed)"},
		{"spaces_only", "   \t ", "(unnamed)"},
		{"trimmed", "  Alpha Project  ", "Alpha Project"},
		{"exact_80", exact80, exact80},
		{"over_80_truncated", over80, strings.Repeat("y", 80) + "…"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeName(tc.in); got != tc.want {
				t.Errorf("sanitizeName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestClassifyArtifactEventCoverage(t *testing.T) {
	tests := []struct {
		in   string
		want ArtifactState
	}{
		{"  ARTIFACT_CREATED ", ArtifactCreated},
		{"project.artifact_shared.v1", ArtifactShared},
		{"org_artifact_archived", ArtifactArchived},
		{"workspace_file_uploaded", ArtifactCreated},
		{"FILE_SHARED", ArtifactShared},
		{"file_deleted_by_admin", ArtifactArchived},
		{"artifact_updated", ArtifactCreated},
		{"member_added", ""},
	}
	for _, tc := range tests {
		if got := ClassifyArtifactEvent(tc.in); got != tc.want {
			t.Errorf("ClassifyArtifactEvent(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEmitArtifactLifecycleFindingCoverage(t *testing.T) {
	fixed := time.Date(2026, 6, 27, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		ev        ArtifactEvent
		retention *ArtifactRetentionPolicy
		wantObs   int
	}{
		{
			name: "zero_time_defaults_to_now_no_retention",
			ev: ArtifactEvent{
				ArtifactRef: "art_1",
				ProjectRef:  "prj_1",
				EventType:   "artifact_created",
				State:       ArtifactCreated,
			},
			retention: nil,
			wantObs:   2,
		},
		{
			name: "retention_enabled_but_created_not_shared",
			ev: ArtifactEvent{
				ArtifactRef: "art_2",
				ProjectRef:  "prj_1",
				EventType:   "artifact_created",
				State:       ArtifactCreated,
				OccurredAt:  fixed,
			},
			retention: &ArtifactRetentionPolicy{RequireArchiveOnShare: true},
			wantObs:   2,
		},
		{
			name: "retention_disabled_on_share",
			ev: ArtifactEvent{
				ArtifactRef: "art_3",
				ProjectRef:  "prj_1",
				EventType:   "artifact_shared",
				State:       ArtifactShared,
				OccurredAt:  fixed,
			},
			retention: &ArtifactRetentionPolicy{RequireArchiveOnShare: false},
			wantObs:   2,
		},
		{
			name: "retention_enabled_on_share_emits_violation",
			ev: ArtifactEvent{
				ArtifactRef: "art_4",
				ProjectRef:  "prj_1",
				EventType:   "artifact_shared",
				State:       ArtifactShared,
				OccurredAt:  fixed,
			},
			retention: &ArtifactRetentionPolicy{RequireArchiveOnShare: true},
			wantObs:   3,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var sink collectSink
			if err := EmitArtifactLifecycleFinding(context.Background(), &sink, tc.ev, tc.retention); err != nil {
				t.Fatalf("EmitArtifactLifecycleFinding: %v", err)
			}
			if len(sink.obs) != tc.wantObs {
				t.Fatalf("obs count = %d, want %d", len(sink.obs), tc.wantObs)
			}
		})
	}
}

func TestOpenConfigValidationAndCloseCoverage(t *testing.T) {
	t.Run("custom_settings_and_non_positive_max_pages", func(t *testing.T) {
		s := New()
		err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"base_url":          "https://anthropic.internal///",
			"anthropic_version": "2024-01-01",
			"org_ref":           "my-org",
			"max_pages":         "0",
			"policy":            `{"require_archive_after_days":60}`,
		}})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if s.baseURL != "https://anthropic.internal" || s.version != "2024-01-01" || s.orgRef != "my-org" {
			t.Errorf("unexpected config fields: base=%q ver=%q org=%q", s.baseURL, s.version, s.orgRef)
		}
		if s.maxPages != defaultMaxPages {
			t.Errorf("maxPages = %d, want default %d", s.maxPages, defaultMaxPages)
		}
		if s.policy == nil || s.policy.RequireArchiveAfterDays != 60 {
			t.Errorf("policy = %+v", s.policy)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	t.Run("invalid_policy_fails_open", func(t *testing.T) {
		s := New()
		err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"policy": `{"forbidden_name_patterns":["["]}`,
		}})
		if err == nil || !strings.Contains(err.Error(), "invalid policy config") {
			t.Fatalf("expected invalid policy error, got %v", err)
		}
	})
}
