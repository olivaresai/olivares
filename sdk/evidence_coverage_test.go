// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func TestEvidenceBindingValidCoverage(t *testing.T) {
	cases := []struct {
		name    string
		binding sdk.EvidenceBinding
		want    bool
	}{
		{
			name:    "valid_binding",
			binding: sdk.EvidenceBinding{OperationID: "op-1", EffectDigest: "sha256:abc"},
			want:    true,
		},
		{
			name:    "zero_value",
			binding: sdk.EvidenceBinding{},
			want:    false,
		},
		{
			name:    "missing_operation_id",
			binding: sdk.EvidenceBinding{EffectDigest: "sha256:abc"},
			want:    false,
		},
		{
			name:    "missing_effect_digest",
			binding: sdk.EvidenceBinding{OperationID: "op-1"},
			want:    false,
		},
		{
			name:    "whitespace_operation_id",
			binding: sdk.EvidenceBinding{OperationID: " \t\n ", EffectDigest: "sha256:abc"},
			want:    false,
		},
		{
			name:    "whitespace_effect_digest",
			binding: sdk.EvidenceBinding{OperationID: "op-1", EffectDigest: "  \r\n "},
			want:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.binding.Valid(); got != tc.want {
				t.Errorf("EvidenceBinding(%+v).Valid() = %v, want %v", tc.binding, got, tc.want)
			}
		})
	}
}

func TestEvidenceReceiptPredicatesCoverage(t *testing.T) {
	expected := sdk.EvidenceBinding{OperationID: "op-42", EffectDigest: "sha256:deadbeef"}

	cases := []struct {
		name         string
		receipt      sdk.EvidenceReceipt
		binding      sdk.EvidenceBinding
		wantAnchored bool
		wantFailure  sdk.FailureClass
	}{
		{
			name: "anchored_exact_match",
			receipt: sdk.EvidenceReceipt{
				OperationID:  expected.OperationID,
				EffectDigest: expected.EffectDigest,
				EvidenceRef:  "ledger:tenant-a:seq-99",
				Fault:        sdk.EvidenceFaultNone,
			},
			binding:      expected,
			wantAnchored: true,
			wantFailure:  sdk.FailureNone,
		},
		{
			name: "mismatched_operation_id",
			receipt: sdk.EvidenceReceipt{
				OperationID:  "op-other",
				EffectDigest: expected.EffectDigest,
				EvidenceRef:  "ledger:tenant-a:seq-99",
			},
			binding:      expected,
			wantAnchored: false,
			wantFailure:  sdk.FailureEvidenceFault,
		},
		{
			name: "mismatched_effect_digest",
			receipt: sdk.EvidenceReceipt{
				OperationID:  expected.OperationID,
				EffectDigest: "sha256:different",
				EvidenceRef:  "ledger:tenant-a:seq-99",
			},
			binding:      expected,
			wantAnchored: false,
			wantFailure:  sdk.FailureEvidenceFault,
		},
		{
			name: "whitespace_evidence_ref",
			receipt: sdk.EvidenceReceipt{
				OperationID:  expected.OperationID,
				EffectDigest: expected.EffectDigest,
				EvidenceRef:  "   \t ",
			},
			binding:      expected,
			wantAnchored: false,
			wantFailure:  sdk.FailureEvidenceFault,
		},
		{
			name: "ref_present_with_fault",
			receipt: sdk.EvidenceReceipt{
				OperationID:  expected.OperationID,
				EffectDigest: expected.EffectDigest,
				EvidenceRef:  "ledger:tenant-a:seq-99",
				Fault:        sdk.EvidenceFaultSpoolDegraded,
			},
			binding:      expected,
			wantAnchored: false,
			wantFailure:  sdk.FailureEvidenceFault,
		},
		{
			name: "unknown_custom_fault_fails_closed",
			receipt: sdk.EvidenceReceipt{
				OperationID:  expected.OperationID,
				EffectDigest: expected.EffectDigest,
				EvidenceRef:  "ledger:tenant-a:seq-99",
				Fault:        sdk.EvidenceFault("custom_unrecognized_fault"),
			},
			binding:      expected,
			wantAnchored: false,
			wantFailure:  sdk.FailureEvidenceFault,
		},
		{
			name: "invalid_expected_binding_refuses",
			receipt: sdk.EvidenceReceipt{
				OperationID:  "",
				EffectDigest: "",
				EvidenceRef:  "ledger:tenant-a:seq-99",
			},
			binding:      sdk.EvidenceBinding{},
			wantAnchored: false,
			wantFailure:  sdk.FailureEvidenceFault,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.receipt.AnchoredFor(tc.binding); got != tc.wantAnchored {
				t.Errorf("AnchoredFor = %v, want %v", got, tc.wantAnchored)
			}
			if got := tc.receipt.MustRefuse(tc.binding); got != !tc.wantAnchored {
				t.Errorf("MustRefuse = %v, want %v", got, !tc.wantAnchored)
			}
			if got := tc.receipt.FailureClass(tc.binding); got != tc.wantFailure {
				t.Errorf("FailureClass = %q, want %q", got, tc.wantFailure)
			}
		})
	}
}

func TestClassifyAnchorMatrixCoverage(t *testing.T) {
	validBinding := sdk.EvidenceBinding{OperationID: "op-100", EffectDigest: "sha256:1234"}

	cases := []struct {
		name             string
		binding          sdk.EvidenceBinding
		evidenceRef      string
		appendDropped    bool
		transactionFault sdk.EvidenceFault
		wantRef          string
		wantFault        sdk.EvidenceFault
		wantAnchored     bool
	}{
		{
			name:             "committed_anchored",
			binding:          validBinding,
			evidenceRef:      "ledger:t1:42",
			appendDropped:    false,
			transactionFault: sdk.EvidenceFaultNone,
			wantRef:          "ledger:t1:42",
			wantFault:        sdk.EvidenceFaultNone,
			wantAnchored:     true,
		},
		{
			name:             "transaction_fault_takes_precedence_over_ref_and_drop",
			binding:          validBinding,
			evidenceRef:      "ledger:t1:42",
			appendDropped:    true,
			transactionFault: sdk.EvidenceFaultLedgerUnavailable,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultLedgerUnavailable,
			wantAnchored:     false,
		},
		{
			name:             "spool_full_fault",
			binding:          validBinding,
			evidenceRef:      "",
			appendDropped:    false,
			transactionFault: sdk.EvidenceFaultSpoolFull,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultSpoolFull,
			wantAnchored:     false,
		},
		{
			name:             "ledger_unwired_fault",
			binding:          validBinding,
			evidenceRef:      "",
			appendDropped:    false,
			transactionFault: sdk.EvidenceFaultLedgerUnwired,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultLedgerUnwired,
			wantAnchored:     false,
		},
		{
			name:             "tenant_unresolved_fault",
			binding:          validBinding,
			evidenceRef:      "",
			appendDropped:    false,
			transactionFault: sdk.EvidenceFaultTenantUnresolved,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultTenantUnresolved,
			wantAnchored:     false,
		},
		{
			name:             "append_dropped_without_ref_is_spool_degraded",
			binding:          validBinding,
			evidenceRef:      "",
			appendDropped:    true,
			transactionFault: sdk.EvidenceFaultNone,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultSpoolDegraded,
			wantAnchored:     false,
		},
		{
			name:             "append_dropped_with_whitespace_ref_is_spool_degraded",
			binding:          validBinding,
			evidenceRef:      "  \t ",
			appendDropped:    true,
			transactionFault: sdk.EvidenceFaultNone,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultSpoolDegraded,
			wantAnchored:     false,
		},
		{
			name:             "append_dropped_with_non_empty_ref_is_write_error",
			binding:          validBinding,
			evidenceRef:      "ledger:t1:42",
			appendDropped:    true,
			transactionFault: sdk.EvidenceFaultNone,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultWriteError,
			wantAnchored:     false,
		},
		{
			name:             "missing_ref_without_drop_is_write_error",
			binding:          validBinding,
			evidenceRef:      "",
			appendDropped:    false,
			transactionFault: sdk.EvidenceFaultNone,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultWriteError,
			wantAnchored:     false,
		},
		{
			name:             "whitespace_ref_without_drop_is_write_error",
			binding:          validBinding,
			evidenceRef:      "   ",
			appendDropped:    false,
			transactionFault: sdk.EvidenceFaultNone,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultWriteError,
			wantAnchored:     false,
		},
		{
			name:             "invalid_binding_with_ref_is_write_error",
			binding:          sdk.EvidenceBinding{OperationID: "op-only"},
			evidenceRef:      "ledger:t1:42",
			appendDropped:    false,
			transactionFault: sdk.EvidenceFaultNone,
			wantRef:          "",
			wantFault:        sdk.EvidenceFaultWriteError,
			wantAnchored:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sdk.ClassifyAnchor(tc.binding, tc.evidenceRef, tc.appendDropped, tc.transactionFault)
			if got.OperationID != tc.binding.OperationID || got.EffectDigest != tc.binding.EffectDigest {
				t.Errorf("binding copied wrong: got (%q, %q), want (%q, %q)", got.OperationID, got.EffectDigest, tc.binding.OperationID, tc.binding.EffectDigest)
			}
			if got.EvidenceRef != tc.wantRef {
				t.Errorf("EvidenceRef = %q, want %q", got.EvidenceRef, tc.wantRef)
			}
			if got.Fault != tc.wantFault {
				t.Errorf("Fault = %q, want %q", got.Fault, tc.wantFault)
			}
			if got.AnchoredFor(tc.binding) != tc.wantAnchored {
				t.Errorf("AnchoredFor = %v, want %v", got.AnchoredFor(tc.binding), tc.wantAnchored)
			}
		})
	}
}
