// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package model_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestObservationPointerReceiversAndDiscriminators(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		obs  model.Observation
		want model.ObservationType
	}{
		{"edge_ptr", &model.EdgeObservation{OriginRef: "agent-1"}, model.ObsEdge},
		{"cost_ptr", &model.CostSample{ProviderRef: "anthropic"}, model.ObsCost},
		{"finding_ptr", &model.FindingReport{Kind: "guardrail"}, model.ObsFinding},
		{"metric_ptr", &model.MetricSample{Name: "sessions.count"}, model.ObsMetric},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.obs.ObservationType(); got != tc.want {
				t.Errorf("ObservationType() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGovernanceAttributionAndTaxonomyConstants(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		got  string
		want string
	}{
		{"label_engine", model.LabelEngine, "engine"},
		{"label_posture", model.LabelPosture, "posture"},
		{"label_project_folder", model.LabelProjectFolder, "project_folder"},
		{"engine_claude", model.EngineClaude, "claude"},
		{"engine_codex", model.EngineCodex, "codex"},
		{"engine_grok", model.EngineGrok, "grok"},
		{"posture_enforced", model.PostureEnforced, "enforced"},
		{"posture_observed", model.PostureObserved, "observed"},
		{"field_owasp_llm", model.FieldOWASPLLM, "owasp_llm"},
		{"field_owasp_asi", model.FieldOWASPASI, "owasp_asi"},
		{"field_atlas", model.FieldATLAS, "atlas"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
			}
		})
	}
}

func TestFindingReportJSONOmitEmptyAndTaxonomyRoundTrip(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 15, 11, 0, 0, 0, time.UTC)

	t.Run("optional_fields_omitted_when_empty", func(t *testing.T) {
		in := model.FindingReport{
			Kind:        "guardrail",
			Severity:    model.SeverityHigh,
			SubjectKind: "session",
			SubjectRef:  "sess-1",
			Title:       "Prompt injection attempt",
			DetailHash:  strings.Repeat("a", 64),
			OccurredAt:  now,
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		text := string(raw)
		for _, field := range []string{"ObservedPermissionMode", "BudgetEvidence", "SessionRef", "AgentRef"} {
			if strings.Contains(text, field) {
				t.Errorf("empty optional field %s should be omitted: %s", field, text)
			}
		}
	})

	t.Run("full_finding_with_taxonomy_and_budget_evidence", func(t *testing.T) {
		in := model.FindingReport{
			ObservedPermissionMode: "bypassPermissions",
			Kind:                   "finops_budget",
			Severity:               model.SeverityHigh,
			SubjectKind:            "budget",
			SubjectRef:             "budget-1",
			SessionRef:             "osn_1",
			AgentRef:               "agent-1",
			Title:                  "Budget threshold crossed",
			DetailHash:             strings.Repeat("b", 64),
			BudgetEvidence: &model.BudgetAlertEvidenceSummary{
				SchemaVersion: 1,
				AlertID:       "alert-1",
				AmountClass:   "exact",
				Crossing:      "proven",
				DigestVersion: 1,
			},
			OccurredAt: now,
			OWASPLLM:   []string{"LLM01:2025"},
			OWASPASI:   []string{"ASI01"},
			ATLAS:      []string{"AML.T0051.001"},
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out model.FindingReport
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.ObservedPermissionMode != in.ObservedPermissionMode {
			t.Errorf("ObservedPermissionMode = %q, want %q", out.ObservedPermissionMode, in.ObservedPermissionMode)
		}
		if out.SessionRef != in.SessionRef || out.AgentRef != in.AgentRef {
			t.Errorf("session and agent = %q, %q, want %q, %q", out.SessionRef, out.AgentRef, in.SessionRef, in.AgentRef)
		}
		if out.BudgetEvidence == nil || out.BudgetEvidence.AlertID != "alert-1" {
			t.Fatalf("BudgetEvidence lost: %+v", out.BudgetEvidence)
		}
		if len(out.OWASPLLM) != 1 || len(out.OWASPASI) != 1 || len(out.ATLAS) != 1 {
			t.Fatalf("taxonomy slices mismatch: %+v / %+v / %+v", out.OWASPLLM, out.OWASPASI, out.ATLAS)
		}
	})
}

func TestEdgeCostAndMetricSampleShapes(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)

	edge := model.EdgeObservation{
		OriginKind:   "agent",
		OriginRef:    "agent-1",
		ResourceKind: "postgres.table",
		ResourceRef:  "public.orders",
		Mode:         model.ModeRead,
		Confidence:   model.ConfidenceAttributed,
		ObservedAt:   now,
		Labels: map[string]string{
			model.LabelEngine:        model.EngineClaude,
			model.LabelPosture:       model.PostureEnforced,
			model.LabelProjectFolder: "payments",
		},
	}
	if edge.ObservationType() != model.ObsEdge || edge.Labels[model.LabelPosture] != model.PostureEnforced {
		t.Fatalf("unexpected EdgeObservation: %+v", edge)
	}

	cost := model.CostSample{
		ProviderRef:           "anthropic",
		ModelRef:              "claude-sonnet-4",
		SessionRef:            "sess-1",
		InputTokens:           1000,
		OutputTokens:          250,
		CostMicroUSD:          4500,
		OccurredAt:            now,
		CacheReadTokens:       600,
		CacheCreation1hTokens: 100,
		CacheCreation5mTokens: 50,
		WorkspaceRef:          "ws-1",
		APIKeyRef:             "key-masked",
		Actor:                 "dev@example.com",
		ServiceTier:           "standard",
		ContextWindow:         "0-200k",
		InferenceGeo:          "us",
		Speed:                 "standard",
		CostType:              "tokens",
		Labels:                map[string]string{"team": "platform"},
	}
	if cost.ObservationType() != model.ObsCost || cost.CacheReadTokens+cost.CacheCreation1hTokens+cost.CacheCreation5mTokens > cost.InputTokens {
		t.Fatalf("unexpected CostSample: %+v", cost)
	}

	metric := model.MetricSample{
		Name:        "claude_code.lines_of_code.count",
		Value:       128,
		Additive:    true,
		Unit:        "lines",
		SubjectKind: "developer",
		SubjectRef:  "dev@example.com",
		OccurredAt:  now,
		Dimensions:  map[string]string{"type": "added"},
		Labels:      map[string]string{"team": "platform"},
	}
	if metric.ObservationType() != model.ObsMetric || !metric.Additive || metric.Value != 128 {
		t.Fatalf("unexpected MetricSample: %+v", metric)
	}
}
