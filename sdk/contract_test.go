// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestConfigGettersEdgeCases(t *testing.T) {
	var empty sdk.Config
	if empty.Get("any") != "" {
		t.Error("Get on nil Settings should return empty string")
	}
	if _, ok := empty.Lookup("any"); ok {
		t.Error("Lookup on nil Settings should return false")
	}
	if empty.GetInt("any", 42) != 42 {
		t.Error("GetInt on nil Settings should return default")
	}
	if !empty.GetBool("any", true) {
		t.Error("GetBool on nil Settings should return default")
	}
	if empty.GetDuration("any", 3*time.Second) != 3*time.Second {
		t.Error("GetDuration on nil Settings should return default")
	}

	cfg := sdk.Config{Settings: map[string]string{
		"empty_val": "",
		"neg_int":   "-12",
		"bool_zero": "0",
		"bool_one":  "1",
		"bool_bad":  "definitely",
		"dur_ms":    "250ms",
		"dur_bad":   "not-a-duration",
	}}

	if v, ok := cfg.Lookup("empty_val"); !ok || v != "" {
		t.Fatalf("Lookup(empty_val) = (%q, %v), want (\"\", true)", v, ok)
	}
	if got := cfg.GetInt("neg_int", 0); got != -12 {
		t.Errorf("GetInt(neg_int) = %d, want -12", got)
	}
	if got := cfg.GetBool("bool_zero", true); got {
		t.Error("GetBool(bool_zero) = true, want false")
	}
	if got := cfg.GetBool("bool_one", false); !got {
		t.Error("GetBool(bool_one) = false, want true")
	}
	if got := cfg.GetBool("bool_bad", true); !got {
		t.Error("GetBool(bool_bad) should fall back to default true")
	}
	if got := cfg.GetDuration("dur_ms", time.Second); got != 250*time.Millisecond {
		t.Errorf("GetDuration(dur_ms) = %v, want 250ms", got)
	}
	if got := cfg.GetDuration("dur_bad", 7*time.Second); got != 7*time.Second {
		t.Errorf("GetDuration(dur_bad) = %v, want 7s", got)
	}
}

func TestDeliveryOutcomeStringAndAccepted(t *testing.T) {
	cases := []struct {
		outcome  sdk.DeliveryOutcome
		wantStr  string
		accepted bool
	}{
		{sdk.OutcomeIndeterminate, "indeterminate", false},
		{sdk.OutcomeDelivered, "delivered", true},
		{sdk.OutcomeDeliveredWithWarning, "delivered_with_warning", true},
		{sdk.OutcomePartial, "partial", false},
		{sdk.OutcomeRejected, "rejected", false},
		{sdk.OutcomeUnavailable, "unavailable", false},
		{sdk.OutcomeProtocolAnomaly, "protocol_anomaly", false},
		{sdk.DeliveryOutcome(99), "indeterminate", false},
	}

	for _, tc := range cases {
		if got := tc.outcome.String(); got != tc.wantStr {
			t.Errorf("DeliveryOutcome(%d).String() = %q, want %q", tc.outcome, got, tc.wantStr)
		}
		if got := tc.outcome.Accepted(); got != tc.accepted {
			t.Errorf("DeliveryOutcome(%d).Accepted() = %v, want %v", tc.outcome, got, tc.accepted)
		}
	}
}

func TestDeliveryErrorAndNewDeliveryError(t *testing.T) {
	cause := errors.New("upstream refused batch")

	withCause := sdk.NewDeliveryError(sdk.DeliveryReport{
		Outcome:       sdk.OutcomeRejected,
		Sent:          5,
		Rejected:      5,
		Locator:       sdk.LocatorNone,
		FirstRejected: 0,
	}, cause)
	if withCause.Report.FirstRejected != -1 {
		t.Fatalf("LocatorNone FirstRejected = %d, want -1", withCause.Report.FirstRejected)
	}
	if got := withCause.Error(); got != "delivery rejected: upstream refused batch" {
		t.Fatalf("Error() = %q", got)
	}
	if !errors.Is(withCause, cause) {
		t.Fatal("DeliveryError.Unwrap did not expose cause via errors.Is")
	}

	withoutCause := sdk.NewDeliveryError(sdk.DeliveryReport{
		Outcome:       sdk.OutcomePartial,
		Sent:          10,
		Rejected:      2,
		Locator:       sdk.LocatorAggregateCount,
		FirstRejected: 3,
	}, nil)
	if withoutCause.Report.FirstRejected != -1 {
		t.Fatalf("LocatorAggregateCount FirstRejected = %d, want -1", withoutCause.Report.FirstRejected)
	}
	if got := withoutCause.Error(); got != "delivery partial" {
		t.Fatalf("Error() without cause = %q, want %q", got, "delivery partial")
	}

	ordinal := sdk.NewDeliveryError(sdk.DeliveryReport{
		Outcome:          sdk.OutcomePartial,
		Sent:             10,
		Rejected:         2,
		Locator:          sdk.LocatorOrdinal,
		FirstRejected:    4,
		RejectedOrdinals: []int{4, 7},
	}, cause)
	if ordinal.Report.FirstRejected != 4 {
		t.Fatalf("LocatorOrdinal FirstRejected = %d, want 4", ordinal.Report.FirstRejected)
	}

	prefix := sdk.NewDeliveryError(sdk.DeliveryReport{
		Outcome:       sdk.OutcomePartial,
		Sent:          10,
		Rejected:      3,
		Locator:       sdk.LocatorPrefixBoundary,
		FirstRejected: 7,
	}, cause)
	if prefix.Report.FirstRejected != 7 {
		t.Fatalf("LocatorPrefixBoundary FirstRejected = %d, want 7", prefix.Report.FirstRejected)
	}
}

func TestContractConstants(t *testing.T) {
	if sdk.APIVersion != "v1" {
		t.Errorf("APIVersion = %q, want v1", sdk.APIVersion)
	}
	if sdk.IdempotencyKeyField != "idempotency_key" {
		t.Errorf("IdempotencyKeyField = %q, want idempotency_key", sdk.IdempotencyKeyField)
	}
	if sdk.CapabilityContentDelta != "content.delta" {
		t.Errorf("CapabilityContentDelta = %q, want content.delta", sdk.CapabilityContentDelta)
	}

	changes := []sdk.ChangeKind{sdk.ChangeContent, sdk.ChangeACL, sdk.ChangeMetadata, sdk.ChangeDeleted}
	seenChange := make(map[sdk.ChangeKind]struct{}, len(changes))
	for _, ch := range changes {
		if ch == "" {
			t.Fatal("ChangeKind constant must not be empty")
		}
		if _, dup := seenChange[ch]; dup {
			t.Fatalf("duplicate ChangeKind %q", ch)
		}
		seenChange[ch] = struct{}{}
	}

	fields := []sdk.ConfigFieldType{sdk.FieldString, sdk.FieldInt, sdk.FieldBool, sdk.FieldDuration}
	seenField := make(map[sdk.ConfigFieldType]struct{}, len(fields))
	for _, ft := range fields {
		if ft == "" {
			t.Fatal("ConfigFieldType constant must not be empty")
		}
		if _, dup := seenField[ft]; dup {
			t.Fatalf("duplicate ConfigFieldType %q", ft)
		}
		seenField[ft] = struct{}{}
	}
}
