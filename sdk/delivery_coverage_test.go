// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func TestDeliveryOutcomeMethodsTableCoverage(t *testing.T) {
	cases := []struct {
		name          string
		outcome       sdk.DeliveryOutcome
		wantString    string
		wantRetryable bool
		wantAccepted  bool
	}{
		{"indeterminate", sdk.OutcomeIndeterminate, "indeterminate", true, false},
		{"delivered", sdk.OutcomeDelivered, "delivered", false, true},
		{"delivered_with_warning", sdk.OutcomeDeliveredWithWarning, "delivered_with_warning", false, true},
		{"partial", sdk.OutcomePartial, "partial", false, false},
		{"rejected", sdk.OutcomeRejected, "rejected", false, false},
		{"unavailable", sdk.OutcomeUnavailable, "unavailable", true, false},
		{"protocol_anomaly", sdk.OutcomeProtocolAnomaly, "protocol_anomaly", false, false},
		{"unknown_out_of_range", sdk.DeliveryOutcome(255), "indeterminate", false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.outcome.String(); got != tc.wantString {
				t.Errorf("String() = %q, want %q", got, tc.wantString)
			}
			if got := tc.outcome.Retryable(); got != tc.wantRetryable {
				t.Errorf("Retryable() = %v, want %v", got, tc.wantRetryable)
			}
			if got := tc.outcome.Accepted(); got != tc.wantAccepted {
				t.Errorf("Accepted() = %v, want %v", got, tc.wantAccepted)
			}
		})
	}
}

func TestDeliveryClassifyCountTableCoverage(t *testing.T) {
	cases := []struct {
		name     string
		sent     int
		rejected int
		want     sdk.DeliveryOutcome
	}{
		{"single delivered", 1, 0, sdk.OutcomeDelivered},
		{"single rejected", 1, 1, sdk.OutcomeRejected},
		{"single anomaly over-rejected", 1, 2, sdk.OutcomeProtocolAnomaly},
		{"batch all delivered", 10, 0, sdk.OutcomeDelivered},
		{"batch one rejected", 10, 1, sdk.OutcomePartial},
		{"batch nine rejected", 10, 9, sdk.OutcomePartial},
		{"batch all rejected", 10, 10, sdk.OutcomeRejected},
		{"batch anomaly over-rejected", 10, 11, sdk.OutcomeProtocolAnomaly},
		{"unknown sent zero rejected", 0, 0, sdk.OutcomeDelivered},
		{"unknown sent positive rejected", 0, 1, sdk.OutcomeIndeterminate},
		{"negative sent positive rejected", -1, 1, sdk.OutcomeIndeterminate},
		{"negative rejected with batch", 5, -1, sdk.OutcomeProtocolAnomaly},
		{"negative rejected with zero sent", 0, -1, sdk.OutcomeProtocolAnomaly},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sdk.ClassifyCount(tc.sent, tc.rejected); got != tc.want {
				t.Errorf("ClassifyCount(%d, %d) = %v, want %v", tc.sent, tc.rejected, got, tc.want)
			}
		})
	}
}

func TestDeliveryErrorAndReportForTableCoverage(t *testing.T) {
	sentinel := errors.New("backend refused record")

	t.Run("NewDeliveryError locator defaults and Error/Unwrap", func(t *testing.T) {
		cases := []struct {
			name              string
			report            sdk.DeliveryReport
			err               error
			wantFirstRejected int
			wantErrString     string
		}{
			{
				name: "LocatorNone forces FirstRejected -1",
				report: sdk.DeliveryReport{
					Outcome:       sdk.OutcomeRejected,
					Sent:          1,
					Rejected:      1,
					Locator:       sdk.LocatorNone,
					FirstRejected: 0,
					Code:          400,
				},
				err:               sentinel,
				wantFirstRejected: -1,
				wantErrString:     "delivery rejected: backend refused record",
			},
			{
				name: "LocatorAggregateCount forces FirstRejected -1",
				report: sdk.DeliveryReport{
					Outcome:       sdk.OutcomePartial,
					Sent:          5,
					Rejected:      2,
					Locator:       sdk.LocatorAggregateCount,
					FirstRejected: 2,
				},
				err:               nil,
				wantFirstRejected: -1,
				wantErrString:     "delivery partial",
			},
			{
				name: "LocatorOrdinal preserves FirstRejected and ordinals",
				report: sdk.DeliveryReport{
					Outcome:          sdk.OutcomePartial,
					Sent:             4,
					Rejected:         2,
					Locator:          sdk.LocatorOrdinal,
					FirstRejected:    1,
					RejectedOrdinals: []int{1, 3},
				},
				err:               sentinel,
				wantFirstRejected: 1,
				wantErrString:     "delivery partial: backend refused record",
			},
			{
				name: "LocatorPrefixBoundary preserves FirstRejected zero",
				report: sdk.DeliveryReport{
					Outcome:       sdk.OutcomeRejected,
					Sent:          3,
					Rejected:      3,
					Locator:       sdk.LocatorPrefixBoundary,
					FirstRejected: 0,
					Code:          6,
				},
				err:               nil,
				wantFirstRejected: 0,
				wantErrString:     "delivery rejected",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				de := sdk.NewDeliveryError(tc.report, tc.err)
				if de.Report.FirstRejected != tc.wantFirstRejected {
					t.Errorf("FirstRejected = %d, want %d", de.Report.FirstRejected, tc.wantFirstRejected)
				}
				if got := de.Error(); got != tc.wantErrString {
					t.Errorf("Error() = %q, want %q", got, tc.wantErrString)
				}
				if tc.err != nil && !errors.Is(de, tc.err) {
					t.Errorf("errors.Is(de, sentinel) = false, want true")
				}
				if tc.err == nil && de.Unwrap() != nil {
					t.Errorf("Unwrap() = %v, want nil", de.Unwrap())
				}

				wrapped := fmt.Errorf("outer: %w", de)
				gotReport := sdk.ReportFor(wrapped)
				if gotReport.Outcome != tc.report.Outcome ||
					gotReport.Sent != tc.report.Sent ||
					gotReport.Rejected != tc.report.Rejected ||
					gotReport.FirstRejected != tc.wantFirstRejected ||
					gotReport.Code != tc.report.Code ||
					!slices.Equal(gotReport.RejectedOrdinals, tc.report.RejectedOrdinals) {
					t.Errorf("ReportFor(wrapped) = %+v, mismatch", gotReport)
				}
			})
		}
	})

	t.Run("ReportFor non-DeliveryError falls back to indeterminate", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"plain error", errors.New("connection reset")},
			{"nil error", nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := sdk.ReportFor(tc.err)
				if got.Outcome != sdk.OutcomeIndeterminate || got.Rejected != -1 || got.FirstRejected != -1 {
					t.Errorf("ReportFor(%v) = %+v, want indeterminate/-1/-1", tc.err, got)
				}
			})
		}
	})
}
