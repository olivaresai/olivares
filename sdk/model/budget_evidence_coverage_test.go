// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package model

import (
	"reflect"
	"strings"
	"testing"
)

func TestBudgetHexAndIDHelpersCoverage(t *testing.T) {
	hexCases := []struct {
		name string
		in   string
		size int
		want bool
	}{
		{name: "valid_lower_hex", in: "0123456789abcdef", size: 16, want: true},
		{name: "wrong_length", in: "0123", size: 8, want: false},
		{name: "uppercase_rejected", in: "0123456789ABCDEF", size: 16, want: false},
		{name: "non_hex_char", in: "0123456g", size: 8, want: false},
		{name: "empty_zero_size", in: "", size: 0, want: true},
	}
	for _, tc := range hexCases {
		t.Run("hex_"+tc.name, func(t *testing.T) {
			if got := budgetHex(tc.in, tc.size); got != tc.want {
				t.Errorf("budgetHex(%q, %d) = %v, want %v", tc.in, tc.size, got, tc.want)
			}
		})
	}

	idCases := []struct {
		name string
		in   string
		want bool
	}{
		{name: "valid_uuid", in: "b14c91e9-b593-48d6-94aa-fc8de67c1f51", want: true},
		{name: "all_zero_uuid_rejected", in: "00000000-0000-0000-0000-000000000000", want: false},
		{name: "uppercase_uuid_rejected", in: "B14C91E9-B593-48D6-94AA-FC8DE67C1F51", want: false},
		{name: "wrong_hyphen_position", in: "b14c91e9_b593-48d6-94aa-fc8de67c1f51", want: false},
		{name: "too_short", in: "b14c91e9-b593-48d6-94aa-fc8de67c1f5", want: false},
		{name: "too_long", in: "b14c91e9-b593-48d6-94aa-fc8de67c1f510", want: false},
		{name: "non_hex_digit", in: "z14c91e9-b593-48d6-94aa-fc8de67c1f51", want: false},
	}
	for _, tc := range idCases {
		t.Run("id_"+tc.name, func(t *testing.T) {
			if got := budgetEvidenceID(tc.in); got != tc.want {
				t.Errorf("budgetEvidenceID(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestBudgetEvidenceCauseVocabularyCoverage(t *testing.T) {
	allValid := []string{
		"amount_not_decidable",
		"budget_census_truncated",
		"budget_limit_malformed",
		"budget_limit_null",
		"budget_static_reserved_malformed",
		"budget_static_reserved_negative",
		"budget_static_reserved_null",
		"cost_cursor_cycle",
		"cost_cursor_missing",
		"cost_cursor_not_advancing",
		"cost_read_failed",
		"cost_row_dimension_malformed",
		"cost_row_malformed",
		"cost_row_other_tenant",
		"cost_row_outside_requested_provenance",
		"cost_row_outside_requested_scope",
		"cost_row_outside_requested_window",
		"cost_row_tenant_malformed",
		"cost_scan_truncated",
		"dynamic_reservation_negative",
		"dynamic_reservation_scan_incomplete",
		"dynamic_reservation_state_unclassified",
		"dynamic_reservation_unknown",
		"dynamic_reservation_unverified",
		"limit_not_positive",
		"scope_dimension_unsupported",
		"scope_group_unresolved",
		"scope_predicate_unsupported",
		"scope_tenant_mismatch",
		"scope_unresolved",
		"static_reservation_negative",
		"static_reservation_unknown",
		"threshold_identity_unrepresentable",
		"threshold_not_finite",
		"threshold_out_of_range",
		"window_invalid",
	}

	if len(allValid) != 36 {
		t.Fatalf("expected 36 causes, got %d", len(allValid))
	}
	for _, cause := range allValid {
		if !budgetEvidenceCause(cause) {
			t.Errorf("budgetEvidenceCause(%q) = false, want true", cause)
		}
	}

	// All 36 sorted causes together are accepted by BudgetEvidenceValidity.
	f := FindingReport{
		Kind:        "finops_budget",
		SubjectKind: "budget",
		SubjectRef:  "b14c91e9-b593-48d6-94aa-fc8de67c1f51",
		DetailHash:  strings.Repeat("f", 64),
		BudgetEvidence: &BudgetAlertEvidenceSummary{
			SchemaVersion: 1,
			DigestVersion: 1,
			AlertID:       "bd283469-7c26-4256-9798-f3b175a8df2a",
			AmountClass:   "lower_bound",
			Crossing:      "proven",
			Causes:        allValid,
		},
	}
	if got := f.BudgetEvidenceValidity(); got != "structurally_valid" {
		t.Fatalf("BudgetEvidenceValidity() with all 36 sorted causes = %q, want structurally_valid", got)
	}

	for _, bad := range []string{"", "COST_READ_FAILED", " cost_read_failed", "unknown_cause"} {
		if budgetEvidenceCause(bad) {
			t.Errorf("budgetEvidenceCause(%q) = true, want false", bad)
		}
	}
}

func TestBudgetEvidenceValidityAndFieldsEdgeCases(t *testing.T) {
	baseValid := func() FindingReport {
		return FindingReport{
			Kind:        "finops_budget",
			SubjectKind: "budget",
			SubjectRef:  "b14c91e9-b593-48d6-94aa-fc8de67c1f51",
			DetailHash:  strings.Repeat("0", 64),
			BudgetEvidence: &BudgetAlertEvidenceSummary{
				SchemaVersion: 1,
				DigestVersion: 1,
				AlertID:       "bd283469-7c26-4256-9798-f3b175a8df2a",
				AmountClass:   "exact",
				Crossing:      "proven",
			},
		}
	}

	cases := []struct {
		name       string
		edit       func(*FindingReport)
		wantValid  string
		wantFields map[string]string
	}{
		{
			name:      "finops_budget_exact_fields",
			edit:      func(*FindingReport) {},
			wantValid: "structurally_valid",
			wantFields: map[string]string{
				"budget_evidence_validation":     "structurally_valid",
				"budget_evidence_schema_version": "1",
				"budget_evidence_digest_version": "1",
				"budget_evidence_amount_class":   "exact",
				"budget_evidence_crossing":       "proven",
				"budget_evidence_alert_id":       "bd283469-7c26-4256-9798-f3b175a8df2a",
			},
		},
		{
			name: "lower_bound_multiple_causes_joined",
			edit: func(f *FindingReport) {
				f.BudgetEvidence.AmountClass = "lower_bound"
				f.BudgetEvidence.Causes = []string{"cost_read_failed", "window_invalid"}
			},
			wantValid: "structurally_valid",
			wantFields: map[string]string{
				"budget_evidence_validation":     "structurally_valid",
				"budget_evidence_schema_version": "1",
				"budget_evidence_digest_version": "1",
				"budget_evidence_amount_class":   "lower_bound",
				"budget_evidence_crossing":       "proven",
				"budget_evidence_alert_id":       "bd283469-7c26-4256-9798-f3b175a8df2a",
				"budget_evidence_causes":         "cost_read_failed,window_invalid",
			},
		},
		{
			name: "incomplete_omits_alert_id_key",
			edit: func(f *FindingReport) {
				f.Kind = "finops_budget_evaluation_incomplete"
				f.BudgetEvidence.AlertID = ""
				f.BudgetEvidence.AmountClass = "unknown"
				f.BudgetEvidence.Crossing = "unproven"
				f.BudgetEvidence.Causes = []string{"window_invalid"}
			},
			wantValid: "structurally_valid",
			wantFields: map[string]string{
				"budget_evidence_validation":     "structurally_valid",
				"budget_evidence_schema_version": "1",
				"budget_evidence_digest_version": "1",
				"budget_evidence_amount_class":   "unknown",
				"budget_evidence_crossing":       "unproven",
				"budget_evidence_causes":         "window_invalid",
			},
		},
		{
			name: "incomplete_empty_subject_wrong_cause_rejected",
			edit: func(f *FindingReport) {
				f.Kind = "finops_budget_evaluation_incomplete"
				f.SubjectRef = ""
				f.BudgetEvidence.AlertID = ""
				f.BudgetEvidence.AmountClass = "unknown"
				f.BudgetEvidence.Crossing = "unproven"
				f.BudgetEvidence.Causes = []string{"window_invalid"}
			},
			wantValid: "invalid",
			wantFields: map[string]string{
				"budget_evidence_validation":   "invalid",
				"budget_evidence_amount_class": "unknown",
				"budget_evidence_crossing":     "unproven",
			},
		},
		{
			name: "incomplete_empty_subject_extra_cause_rejected",
			edit: func(f *FindingReport) {
				f.Kind = "finops_budget_evaluation_incomplete"
				f.SubjectRef = ""
				f.BudgetEvidence.AlertID = ""
				f.BudgetEvidence.AmountClass = "unknown"
				f.BudgetEvidence.Crossing = "unproven"
				f.BudgetEvidence.Causes = []string{"budget_census_truncated", "window_invalid"}
			},
			wantValid: "invalid",
			wantFields: map[string]string{
				"budget_evidence_validation":   "invalid",
				"budget_evidence_amount_class": "unknown",
				"budget_evidence_crossing":     "unproven",
			},
		},
		{
			name: "incomplete_missing_causes_rejected",
			edit: func(f *FindingReport) {
				f.Kind = "finops_budget_evaluation_incomplete"
				f.BudgetEvidence.AlertID = ""
				f.BudgetEvidence.AmountClass = "unknown"
				f.BudgetEvidence.Crossing = "unproven"
				f.BudgetEvidence.Causes = nil
			},
			wantValid: "invalid",
			wantFields: map[string]string{
				"budget_evidence_validation":   "invalid",
				"budget_evidence_amount_class": "unknown",
				"budget_evidence_crossing":     "unproven",
			},
		},
		{
			name: "uppercase_detail_hash_rejected",
			edit: func(f *FindingReport) {
				f.DetailHash = strings.Repeat("A", 64)
			},
			wantValid: "invalid",
			wantFields: map[string]string{
				"budget_evidence_validation":   "invalid",
				"budget_evidence_amount_class": "unknown",
				"budget_evidence_crossing":     "unproven",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := baseValid()
			tc.edit(&f)
			if got := f.BudgetEvidenceValidity(); got != tc.wantValid {
				t.Errorf("BudgetEvidenceValidity() = %q, want %q", got, tc.wantValid)
			}
			if got := f.BudgetEvidenceFields(); !reflect.DeepEqual(got, tc.wantFields) {
				t.Errorf("BudgetEvidenceFields() = %v, want %v", got, tc.wantFields)
			}
		})
	}

	if BudgetEvidenceProducer != "olivares.finops" {
		t.Errorf("BudgetEvidenceProducer = %q, want olivares.finops", BudgetEvidenceProducer)
	}
}
