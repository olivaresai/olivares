// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vertex

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestSplitCSVHelpers_Coverage(t *testing.T) {
	got := splitCSV(" us-central1, , europe-west4 , ")
	if len(got) != 2 || got[0] != "us-central1" || got[1] != "europe-west4" {
		t.Fatalf("splitCSV() = %v", got)
	}
	gotLower := splitCSVLower(" Google, ANTHROPIC , ")
	if len(gotLower) != 2 || gotLower[0] != "google" || gotLower[1] != "anthropic" {
		t.Fatalf("splitCSVLower() = %v", gotLower)
	}
	if empty := splitCSV(" , "); len(empty) != 0 {
		t.Fatalf("splitCSV(blanks) = %v, want empty", empty)
	}
}

func TestLoadConfig_Coverage(t *testing.T) {
	missingCredFile := filepath.Join(t.TempDir(), "does-not-exist.json")

	tests := []struct {
		name        string
		settings    map[string]string
		wantErrSub  string
		wantOffline bool
		check       func(t *testing.T, c config)
	}{
		{
			name:        "offline_defaults",
			settings:    map[string]string{},
			wantOffline: true,
			check: func(t *testing.T, c config) {
				if !c.enableUsage || c.enableModelArmor || c.enableSanitizationIngest {
					t.Errorf("unexpected feature defaults: usage=%v armor=%v san=%v", c.enableUsage, c.enableModelArmor, c.enableSanitizationIngest)
				}
				if c.maxPages != defaultMaxPages || c.timeout != defaultTimeout {
					t.Errorf("unexpected bounds: maxPages=%d timeout=%v", c.maxPages, c.timeout)
				}
				if len(c.publishers) != 2 || c.publishers[0] != "google" || c.publishers[1] != "anthropic" {
					t.Errorf("unexpected default publishers: %v", c.publishers)
				}
				if c.aiplatformEndpoint != defaultAIPlatformEndpoint || c.modelArmorGlobalURL != defaultModelArmorGlobalURL {
					t.Errorf("unexpected default endpoints: %q %q", c.aiplatformEndpoint, c.modelArmorGlobalURL)
				}
			},
		},
		{
			name: "non_positive_values_clamp_to_defaults",
			settings: map[string]string{
				cfgUsageLookback:        "-5m",
				cfgUsageAlignment:       "0s",
				cfgSanitizationLookback: "-1s",
				cfgMaxPages:             "0",
				cfgTimeout:              "-10s",
				cfgAccessToken:          "static-test-token",
				cfgProject:              " proj-1 ",
			},
			wantOffline: false,
			check: func(t *testing.T, c config) {
				if c.usageLookback != defaultUsageLookback || c.usageAlignment != defaultUsageAlignment || c.sanitizationLookback != defaultSanitizationLookback {
					t.Errorf("expected non-positive durations to clamp to defaults")
				}
				if c.maxPages != defaultMaxPages || c.timeout != defaultTimeout {
					t.Errorf("expected non-positive maxPages/timeout to clamp to defaults")
				}
				if c.project != "proj-1" {
					t.Errorf("project = %q, want proj-1", c.project)
				}
			},
		},
		{
			name: "missing_credentials_file_errors",
			settings: map[string]string{
				cfgCredentialsFile: missingCredFile,
			},
			wantErrSub: "read credentials_file",
		},
		{
			name: "malformed_credentials_json_errors",
			settings: map[string]string{
				cfgCredentialsJSON: `{not-json`,
			},
			wantErrSub: "vertex",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(sdk.Config{Settings: tc.settings}, nil)
			if tc.wantErrSub != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if (got.tokens == nil) != tc.wantOffline {
				t.Errorf("tokens == nil is %v, want %v", got.tokens == nil, tc.wantOffline)
			}
			if tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

func TestCostSampleFromRow_Coverage(t *testing.T) {
	fallback := time.Date(2026, 7, 5, 10, 0, 0, 0, time.UTC)
	explicit := time.Date(2026, 7, 5, 8, 30, 0, 0, time.UTC)

	tests := []struct {
		name         string
		row          costExportRow
		wantOK       bool
		wantModelRef string
		wantMicros   int64
		wantTime     time.Time
		wantWork     string
		wantGeo      string
	}{
		{
			name: "explicit_model_and_timestamp",
			row: costExportRow{
				Model:          " gemini-2.5-pro ",
				SKUDescription: "ignored-sku",
				Cost:           "1.250000",
				UsageStartTime: explicit.Format(time.RFC3339),
				ProjectID:      " gcp-proj-1 ",
				Location:       " us-central1 ",
			},
			wantOK:       true,
			wantModelRef: "gemini-2.5-pro",
			wantMicros:   1_250_000,
			wantTime:     explicit,
			wantWork:     "gcp-proj-1",
			wantGeo:      "us-central1",
		},
		{
			name: "sku_fallback_and_negative_credit_preserved",
			row: costExportRow{
				SKUDescription: "Vertex AI Gemini SKU",
				Cost:           "-0.5",
			},
			wantOK:       true,
			wantModelRef: "Vertex AI Gemini SKU",
			wantMicros:   -500_000,
			wantTime:     fallback,
		},
		{
			name: "no_model_or_sku_skipped",
			row: costExportRow{
				Cost: "3.00",
			},
			wantOK: false,
		},
		{
			name: "zero_cost_skipped",
			row: costExportRow{
				Model: "gemini-2.5-flash",
				Cost:  "0.000000",
			},
			wantOK: false,
		},
		{
			name: "unparseable_cost_skipped",
			row: costExportRow{
				Model: "gemini-2.5-flash",
				Cost:  "abc",
			},
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := costSampleFromRow(tc.row, fallback)
			if ok != tc.wantOK {
				t.Fatalf("costSampleFromRow() ok = %v, want %v", ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if got.ProviderRef != providerRef {
				t.Errorf("ProviderRef = %q, want %q", got.ProviderRef, providerRef)
			}
			if got.ModelRef != tc.wantModelRef {
				t.Errorf("ModelRef = %q, want %q", got.ModelRef, tc.wantModelRef)
			}
			if got.CostMicroUSD != tc.wantMicros {
				t.Errorf("CostMicroUSD = %d, want %d", got.CostMicroUSD, tc.wantMicros)
			}
			if !got.OccurredAt.Equal(tc.wantTime) {
				t.Errorf("OccurredAt = %v, want %v", got.OccurredAt, tc.wantTime)
			}
			if got.WorkspaceRef != tc.wantWork || got.InferenceGeo != tc.wantGeo {
				t.Errorf("workspace/geo = (%q,%q), want (%q,%q)", got.WorkspaceRef, got.InferenceGeo, tc.wantWork, tc.wantGeo)
			}
			if got.Gateway != model.GatewayVertex || got.Provenance != model.ProvenanceBilled {
				t.Errorf("unexpected gateway/provenance: %+v", got)
			}
		})
	}
}

func TestMappingFindings_Coverage(t *testing.T) {
	at := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)

	pf := postureFinding(model.SeverityLow, subjectArmorTemplate, "tpl-1", "template title", "detail-a", at)
	if pf.Kind != safetyPostureKind || pf.Severity != model.SeverityLow || pf.SubjectKind != subjectArmorTemplate || pf.DetailHash == "" || !pf.OccurredAt.Equal(at) {
		t.Fatalf("unexpected postureFinding: %+v", pf)
	}

	df := driftFinding("floor-1", "floor drift", "detail-b", at)
	if df.Kind != policyDriftKind || df.Severity != model.SeverityHigh || df.SubjectKind != subjectArmorFloor || df.DetailHash == "" {
		t.Fatalf("unexpected driftFinding: %+v", df)
	}

	hf := healthFinding(subjectUsage, "proj-1", "usage failed", errors.New("upstream 503"), at)
	if hf.Kind != "health" || hf.Severity != model.SeverityMedium || hf.SubjectKind != subjectUsage || hf.DetailHash == "" {
		t.Fatalf("unexpected healthFinding: %+v", hf)
	}
}
