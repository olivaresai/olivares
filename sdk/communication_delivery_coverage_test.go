// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func commCovDigest(seed byte) []byte {
	out := make([]byte, sdk.DeliveryDigestSize)
	for i := range out {
		out[i] = seed + byte(i)
	}
	return out
}

func commCovValidDispatchParams() sdk.DeliveryDispatchParams {
	return sdk.DeliveryDispatchParams{
		TenantID:            "tenant-alpha",
		WorkspaceID:         "ws-alpha",
		DeliveryID:          "deliv-01",
		MessageID:           "msg-01",
		DispatchID:          "disp-01",
		AttemptID:           "att-01",
		EndpointID:          "ep-01",
		EndpointGeneration:  1,
		EndpointFingerprint: commCovDigest(1),
		Provider:            "slack",
		Transport:           "https/webhook:v1",
		OperationID:         sdk.OperationID("op-01"),
		RequestDigest:       commCovDigest(33),
		MessageKind:         sdk.DeliveryMessageKindRequest,
		Urgency:             sdk.DeliveryUrgencyNormal,
		WorkItemID:          "wi-01",
		AckDueAt:            time.Date(2026, 12, 14, 15, 0, 0, 0, time.FixedZone("CET", 3600)),
	}
}

func commCovValidEndpointParams() sdk.DeliveryEndpointParams {
	return sdk.DeliveryEndpointParams{
		TenantID:            "tenant-alpha",
		WorkspaceID:         "ws-alpha",
		EndpointID:          "ep-01",
		EndpointGeneration:  1,
		EndpointFingerprint: commCovDigest(1),
		Provider:            "slack",
		Transport:           "https/webhook:v1",
	}
}

func TestCommunicationDeliveryEnumVocabulariesCoverage(t *testing.T) {
	t.Run("DeliveryMessageKind", func(t *testing.T) {
		cases := []struct {
			kind sdk.DeliveryMessageKind
			want bool
		}{
			{sdk.DeliveryMessageKindNotice, true},
			{sdk.DeliveryMessageKindAnnouncement, true},
			{sdk.DeliveryMessageKindRequest, true},
			{sdk.DeliveryMessageKindDecisionRequest, true},
			{sdk.DeliveryMessageKindHandoffOffer, true},
			{sdk.DeliveryMessageKindSystem, true},
			{"", false},
			{"NOTICE", false},
			{" notice ", false},
			{"unknown", false},
		}
		for _, tc := range cases {
			if got := tc.kind.Valid(); got != tc.want {
				t.Errorf("DeliveryMessageKind(%q).Valid() = %v, want %v", tc.kind, got, tc.want)
			}
		}
	})

	t.Run("DeliveryUrgency", func(t *testing.T) {
		cases := []struct {
			urgency sdk.DeliveryUrgency
			want    bool
		}{
			{sdk.DeliveryUrgencyNormal, true},
			{sdk.DeliveryUrgencyHigh, true},
			{sdk.DeliveryUrgencyCritical, true},
			{"", false},
			{"HIGH", false},
			{"urgent", false},
		}
		for _, tc := range cases {
			if got := tc.urgency.Valid(); got != tc.want {
				t.Errorf("DeliveryUrgency(%q).Valid() = %v, want %v", tc.urgency, got, tc.want)
			}
		}
	})

	t.Run("DeliveryCapability", func(t *testing.T) {
		cases := []struct {
			cap      sdk.DeliveryCapability
			wantOK   bool
			wantName string
		}{
			{sdk.DeliveryCapabilityWake, true, "wake"},
			{sdk.DeliveryCapabilityReconcile, true, "reconcile"},
			{sdk.DeliveryCapabilityIdempotency, true, "idempotency"},
			{sdk.DeliveryCapabilityActiveTurn, true, "active_turn"},
			{0, false, "invalid"},
			{sdk.DeliveryCapabilityWake | sdk.DeliveryCapabilityReconcile, false, "invalid"},
			{sdk.DeliveryCapability(1 << 7), false, "invalid"},
		}
		for _, tc := range cases {
			if got := tc.cap.Valid(); got != tc.wantOK {
				t.Errorf("DeliveryCapability(%d).Valid() = %v, want %v", tc.cap, got, tc.wantOK)
			}
			if got := tc.cap.String(); got != tc.wantName {
				t.Errorf("DeliveryCapability(%d).String() = %q, want %q", tc.cap, got, tc.wantName)
			}
		}
	})

	t.Run("DeliveryTransmitBoundary", func(t *testing.T) {
		cases := []struct {
			boundary sdk.DeliveryTransmitBoundary
			wantOK   bool
			wantName string
		}{
			{sdk.DeliveryBoundaryUnknown, true, "unknown"},
			{sdk.DeliveryBoundaryCrossed, true, "crossed"},
			{sdk.DeliveryBoundaryNotCrossed, true, "not_crossed"},
			{sdk.DeliveryTransmitBoundary(99), false, "invalid"},
		}
		for _, tc := range cases {
			if got := tc.boundary.Valid(); got != tc.wantOK {
				t.Errorf("DeliveryTransmitBoundary(%d).Valid() = %v, want %v", tc.boundary, got, tc.wantOK)
			}
			if got := tc.boundary.String(); got != tc.wantName {
				t.Errorf("DeliveryTransmitBoundary(%d).String() = %q, want %q", tc.boundary, got, tc.wantName)
			}
		}
	})

	t.Run("DeliveryAttemptOutcome", func(t *testing.T) {
		cases := []struct {
			outcome  sdk.DeliveryAttemptOutcome
			wantOK   bool
			wantName string
		}{
			{sdk.DeliveryAttemptIndeterminate, true, "indeterminate"},
			{sdk.DeliveryAttemptAccepted, true, "accepted"},
			{sdk.DeliveryAttemptRefusedBeforeBoundary, true, "refused_before_boundary"},
			{sdk.DeliveryAttemptOutcome(99), false, "invalid"},
		}
		for _, tc := range cases {
			if got := tc.outcome.Valid(); got != tc.wantOK {
				t.Errorf("DeliveryAttemptOutcome(%d).Valid() = %v, want %v", tc.outcome, got, tc.wantOK)
			}
			if got := tc.outcome.String(); got != tc.wantName {
				t.Errorf("DeliveryAttemptOutcome(%d).String() = %q, want %q", tc.outcome, got, tc.wantName)
			}
		}
	})

	t.Run("DeliveryReconciliationOutcome", func(t *testing.T) {
		cases := []struct {
			outcome  sdk.DeliveryReconciliationOutcome
			wantOK   bool
			wantName string
		}{
			{sdk.DeliveryReconciliationIndeterminate, true, "indeterminate"},
			{sdk.DeliveryReconciliationAccepted, true, "accepted"},
			{sdk.DeliveryReconciliationNotAccepted, true, "not_accepted"},
			{sdk.DeliveryReconciliationOutcome(99), false, "invalid"},
		}
		for _, tc := range cases {
			if got := tc.outcome.Valid(); got != tc.wantOK {
				t.Errorf("DeliveryReconciliationOutcome(%d).Valid() = %v, want %v", tc.outcome, got, tc.wantOK)
			}
			if got := tc.outcome.String(); got != tc.wantName {
				t.Errorf("DeliveryReconciliationOutcome(%d).String() = %q, want %q", tc.outcome, got, tc.wantName)
			}
		}
	})
}

func TestCommunicationDeliveryDispatchValidationAndAccessorsCoverage(t *testing.T) {
	tooLongID := strings.Repeat("a", 513)
	tooLongTok := strings.Repeat("a", 129)
	allZeroDigest := make([]byte, sdk.DeliveryDigestSize)

	cases := []struct {
		name    string
		mutate  func(*sdk.DeliveryDispatchParams)
		wantErr bool
	}{
		{name: "valid full", mutate: func(*sdk.DeliveryDispatchParams) {}, wantErr: false},
		{name: "valid minimal optional fields", mutate: func(p *sdk.DeliveryDispatchParams) {
			p.WorkItemID = ""
			p.AckDueAt = time.Time{}
		}, wantErr: false},
		{name: "empty tenant_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.TenantID = "" }, wantErr: true},
		{name: "whitespace tenant_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.TenantID = " tenant-alpha" }, wantErr: true},
		{name: "control char tenant_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.TenantID = "tenant\x00a" }, wantErr: true},
		{name: "invalid utf8 tenant_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.TenantID = string([]byte{0xff}) }, wantErr: true},
		{name: "oversize tenant_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.TenantID = tooLongID }, wantErr: true},
		{name: "empty workspace_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.WorkspaceID = "" }, wantErr: true},
		{name: "empty delivery_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.DeliveryID = "" }, wantErr: true},
		{name: "empty message_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.MessageID = "" }, wantErr: true},
		{name: "empty dispatch_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.DispatchID = "" }, wantErr: true},
		{name: "empty attempt_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.AttemptID = "" }, wantErr: true},
		{name: "empty endpoint_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.EndpointID = "" }, wantErr: true},
		{name: "zero endpoint_generation", mutate: func(p *sdk.DeliveryDispatchParams) { p.EndpointGeneration = 0 }, wantErr: true},
		{name: "nil endpoint_fingerprint", mutate: func(p *sdk.DeliveryDispatchParams) { p.EndpointFingerprint = nil }, wantErr: true},
		{name: "short endpoint_fingerprint", mutate: func(p *sdk.DeliveryDispatchParams) { p.EndpointFingerprint = []byte{1, 2, 3} }, wantErr: true},
		{name: "all-zero endpoint_fingerprint", mutate: func(p *sdk.DeliveryDispatchParams) { p.EndpointFingerprint = allZeroDigest }, wantErr: true},
		{name: "empty provider", mutate: func(p *sdk.DeliveryDispatchParams) { p.Provider = "" }, wantErr: true},
		{name: "uppercase provider", mutate: func(p *sdk.DeliveryDispatchParams) { p.Provider = "Slack" }, wantErr: true},
		{name: "illegal char provider", mutate: func(p *sdk.DeliveryDispatchParams) { p.Provider = "slack@v1" }, wantErr: true},
		{name: "oversize provider", mutate: func(p *sdk.DeliveryDispatchParams) { p.Provider = tooLongTok }, wantErr: true},
		{name: "empty transport", mutate: func(p *sdk.DeliveryDispatchParams) { p.Transport = "" }, wantErr: true},
		{name: "space in transport", mutate: func(p *sdk.DeliveryDispatchParams) { p.Transport = "https webhook" }, wantErr: true},
		{name: "empty operation_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.OperationID = "" }, wantErr: true},
		{name: "space in operation_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.OperationID = "op 01" }, wantErr: true},
		{name: "nil request_digest", mutate: func(p *sdk.DeliveryDispatchParams) { p.RequestDigest = nil }, wantErr: true},
		{name: "all-zero request_digest", mutate: func(p *sdk.DeliveryDispatchParams) { p.RequestDigest = allZeroDigest }, wantErr: true},
		{name: "invalid message_kind", mutate: func(p *sdk.DeliveryDispatchParams) { p.MessageKind = "bogus" }, wantErr: true},
		{name: "invalid urgency", mutate: func(p *sdk.DeliveryDispatchParams) { p.Urgency = "bogus" }, wantErr: true},
		{name: "space in work_item_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.WorkItemID = "wi 01" }, wantErr: true},
		{name: "oversize work_item_id", mutate: func(p *sdk.DeliveryDispatchParams) { p.WorkItemID = tooLongID }, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := commCovValidDispatchParams()
			tc.mutate(&p)
			d, err := sdk.NewDeliveryDispatch(p)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NewDeliveryDispatch() = nil error, want error")
				}
				if !errors.Is(err, sdk.ErrInvalidDeliveryDispatch) {
					t.Errorf("error %v does not wrap ErrInvalidDeliveryDispatch", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewDeliveryDispatch() unexpected error: %v", err)
			}
			if d.TenantID() != p.TenantID || d.WorkspaceID() != p.WorkspaceID ||
				d.DeliveryID() != p.DeliveryID || d.MessageID() != p.MessageID ||
				d.DispatchID() != p.DispatchID || d.AttemptID() != p.AttemptID ||
				d.EndpointID() != p.EndpointID || d.EndpointGeneration() != p.EndpointGeneration ||
				d.Provider() != p.Provider || d.Transport() != p.Transport ||
				d.OperationID() != p.OperationID || d.MessageKind() != p.MessageKind ||
				d.Urgency() != p.Urgency || d.WorkItemID() != p.WorkItemID {
				t.Errorf("accessor mismatch on constructed dispatch")
			}
			if !p.AckDueAt.IsZero() && d.AckDueAt().Location() != time.UTC {
				t.Errorf("AckDueAt location = %v, want UTC", d.AckDueAt().Location())
			}
			if !bytes.Equal(d.EndpointFingerprint(), p.EndpointFingerprint) {
				t.Errorf("EndpointFingerprint mismatch")
			}
			if !bytes.Equal(d.RequestDigest(), p.RequestDigest) {
				t.Errorf("RequestDigest mismatch")
			}

			// Mutating caller slices and returned slices must not affect d.
			p.EndpointFingerprint[0] ^= 0xff
			p.RequestDigest[0] ^= 0xff
			gotFP := d.EndpointFingerprint()
			gotRD := d.RequestDigest()
			gotFP[1] ^= 0xff
			gotRD[1] ^= 0xff
			if d.EndpointFingerprint()[0] == p.EndpointFingerprint[0] || d.EndpointFingerprint()[1] == gotFP[1] {
				t.Errorf("EndpointFingerprint aliased caller or returned slice")
			}
			if d.RequestDigest()[0] == p.RequestDigest[0] || d.RequestDigest()[1] == gotRD[1] {
				t.Errorf("RequestDigest aliased caller or returned slice")
			}

			rebuilt, err := sdk.NewDeliveryDispatch(d.Params())
			if err != nil {
				t.Fatalf("rebuilding from Params() failed: %v", err)
			}
			if !rebuilt.IdempotencyIdentity().Equal(d.Clone().IdempotencyIdentity()) {
				t.Errorf("rebuilt dispatch does not equal cloned original")
			}
		})
	}
}

func TestCommunicationDeliveryEndpointAndCapabilityWitnessCoverage(t *testing.T) {
	badCases := []struct {
		name   string
		mutate func(*sdk.DeliveryEndpointParams)
	}{
		{"empty tenant", func(p *sdk.DeliveryEndpointParams) { p.TenantID = "" }},
		{"empty workspace", func(p *sdk.DeliveryEndpointParams) { p.WorkspaceID = "" }},
		{"empty endpoint", func(p *sdk.DeliveryEndpointParams) { p.EndpointID = "" }},
		{"zero generation", func(p *sdk.DeliveryEndpointParams) { p.EndpointGeneration = 0 }},
		{"bad fingerprint", func(p *sdk.DeliveryEndpointParams) { p.EndpointFingerprint = []byte{1} }},
		{"bad provider", func(p *sdk.DeliveryEndpointParams) { p.Provider = "BAD" }},
		{"bad transport", func(p *sdk.DeliveryEndpointParams) { p.Transport = "" }},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			p := commCovValidEndpointParams()
			tc.mutate(&p)
			_, err := sdk.NewDeliveryEndpointIdentity(p)
			if !errors.Is(err, sdk.ErrInvalidDeliveryCapabilityWitness) {
				t.Errorf("NewDeliveryEndpointIdentity() err = %v, want ErrInvalidDeliveryCapabilityWitness", err)
			}
		})
	}

	ep, err := sdk.NewDeliveryEndpointIdentity(commCovValidEndpointParams())
	if err != nil {
		t.Fatalf("NewDeliveryEndpointIdentity() unexpected error: %v", err)
	}
	if !ep.Equal(ep.Clone()) {
		t.Errorf("endpoint identity should equal its clone")
	}
	var zeroEP sdk.DeliveryEndpointIdentity
	if ep.Equal(zeroEP) || zeroEP.Equal(ep) || zeroEP.Equal(zeroEP) {
		t.Errorf("invalid/zero endpoint identity must never equal anything")
	}

	caps := sdk.NewDeliveryCapabilities(true, false, true, false)
	if !caps.Wake() || caps.Reconcile() || !caps.Idempotency() || caps.ActiveTurn() {
		t.Errorf("unexpected capability flags: wake=%v rec=%v idem=%v active=%v",
			caps.Wake(), caps.Reconcile(), caps.Idempotency(), caps.ActiveTurn())
	}
	if caps.Has(sdk.DeliveryCapabilityWake | sdk.DeliveryCapabilityIdempotency) {
		t.Errorf("Has(compound) must return false")
	}
	if caps.Has(sdk.DeliveryCapability(1 << 6)) {
		t.Errorf("Has(unknown) must return false")
	}

	witness, err := sdk.NewDeliveryCapabilityWitness(ep, caps)
	if err != nil {
		t.Fatalf("NewDeliveryCapabilityWitness() unexpected error: %v", err)
	}
	if !witness.Matches(ep) {
		t.Errorf("witness must match its bound endpoint")
	}
	if !sdk.UsableDeliveryCapabilityWitness(ep, witness, nil) {
		t.Errorf("UsableDeliveryCapabilityWitness should be true for valid matching witness")
	}
	if sdk.UsableDeliveryCapabilityWitness(ep, witness, errors.New("driver failure")) {
		t.Errorf("UsableDeliveryCapabilityWitness must fail closed when err != nil")
	}
	if norm := sdk.NormalizeDeliveryCapabilityWitness(witness, errors.New("boom")); norm.Validate() == nil {
		t.Errorf("NormalizeDeliveryCapabilityWitness with error must return invalid zero value")
	}
	if norm := sdk.NormalizeDeliveryCapabilityWitness(witness, nil); !norm.Matches(ep) {
		t.Errorf("NormalizeDeliveryCapabilityWitness with nil error must return matching clone")
	}

	otherParams := commCovValidEndpointParams()
	otherParams.EndpointGeneration = 2
	otherEP, err := sdk.NewDeliveryEndpointIdentity(otherParams)
	if err != nil {
		t.Fatalf("NewDeliveryEndpointIdentity(gen2) error: %v", err)
	}
	if witness.Matches(otherEP) || sdk.UsableDeliveryCapabilityWitness(otherEP, witness, nil) {
		t.Errorf("witness for gen 1 must not match gen 2")
	}
}

func TestCommunicationDeliveryIdempotencyAndConflictCoverage(t *testing.T) {
	base, err := sdk.NewDeliveryDispatch(commCovValidDispatchParams())
	if err != nil {
		t.Fatalf("NewDeliveryDispatch(base) error: %v", err)
	}
	baseID := base.IdempotencyIdentity()

	cases := []struct {
		name      string
		mutate    func(*sdk.DeliveryDispatchParams)
		wantEqual bool
		wantSame  bool
		wantConf  bool
	}{
		{"identical", func(*sdk.DeliveryDispatchParams) {}, true, true, false},
		{"different attempt_id same op", func(p *sdk.DeliveryDispatchParams) { p.AttemptID = "att-02" }, false, true, true},
		{"different request_digest same op", func(p *sdk.DeliveryDispatchParams) { p.RequestDigest = commCovDigest(77) }, false, true, true},
		{"different urgency same op", func(p *sdk.DeliveryDispatchParams) { p.Urgency = sdk.DeliveryUrgencyCritical }, false, true, true},
		{"different tenant same op", func(p *sdk.DeliveryDispatchParams) { p.TenantID = "tenant-beta" }, false, false, false},
		{"different op_id same tenant", func(p *sdk.DeliveryDispatchParams) { p.OperationID = "op-02" }, false, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := commCovValidDispatchParams()
			tc.mutate(&p)
			other, err := sdk.NewDeliveryDispatch(p)
			if err != nil {
				t.Fatalf("NewDeliveryDispatch() error: %v", err)
			}
			otherID := other.IdempotencyIdentity()
			if got := baseID.Equal(otherID); got != tc.wantEqual {
				t.Errorf("Equal() = %v, want %v", got, tc.wantEqual)
			}
			if got := baseID.SameOperationKey(otherID); got != tc.wantSame {
				t.Errorf("SameOperationKey() = %v, want %v", got, tc.wantSame)
			}
			if got := baseID.Conflicts(otherID); got != tc.wantConf {
				t.Errorf("Conflicts() = %v, want %v", got, tc.wantConf)
			}
		})
	}

	var zeroID sdk.DeliveryIdempotencyIdentity
	if zeroID.Validate() == nil || baseID.Equal(zeroID) || baseID.SameOperationKey(zeroID) || baseID.Conflicts(zeroID) {
		t.Errorf("zero DeliveryIdempotencyIdentity must fail validation and never match")
	}
}

func TestCommunicationDeliveryAttemptAndReconciliationResultsCoverage(t *testing.T) {
	validReceipt := commCovDigest(9)

	t.Run("DeliveryAttemptResult", func(t *testing.T) {
		cases := []struct {
			name     string
			outcome  sdk.DeliveryAttemptOutcome
			boundary sdk.DeliveryTransmitBoundary
			receipt  []byte
			wantErr  bool
		}{
			{"indeterminate valid", sdk.DeliveryAttemptIndeterminate, sdk.DeliveryBoundaryUnknown, nil, false},
			{"accepted valid", sdk.DeliveryAttemptAccepted, sdk.DeliveryBoundaryCrossed, validReceipt, false},
			{"refused valid", sdk.DeliveryAttemptRefusedBeforeBoundary, sdk.DeliveryBoundaryNotCrossed, nil, false},
			{"indeterminate wrong boundary", sdk.DeliveryAttemptIndeterminate, sdk.DeliveryBoundaryCrossed, nil, true},
			{"indeterminate with receipt", sdk.DeliveryAttemptIndeterminate, sdk.DeliveryBoundaryUnknown, validReceipt, true},
			{"accepted wrong boundary", sdk.DeliveryAttemptAccepted, sdk.DeliveryBoundaryUnknown, validReceipt, true},
			{"accepted missing receipt", sdk.DeliveryAttemptAccepted, sdk.DeliveryBoundaryCrossed, nil, true},
			{"accepted short receipt", sdk.DeliveryAttemptAccepted, sdk.DeliveryBoundaryCrossed, []byte{1, 2}, true},
			{"refused wrong boundary", sdk.DeliveryAttemptRefusedBeforeBoundary, sdk.DeliveryBoundaryUnknown, nil, true},
			{"refused with receipt", sdk.DeliveryAttemptRefusedBeforeBoundary, sdk.DeliveryBoundaryNotCrossed, validReceipt, true},
			{"invalid outcome", sdk.DeliveryAttemptOutcome(42), sdk.DeliveryBoundaryUnknown, nil, true},
			{"invalid boundary", sdk.DeliveryAttemptIndeterminate, sdk.DeliveryTransmitBoundary(42), nil, true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := sdk.NewDeliveryAttemptResult(tc.outcome, tc.boundary, tc.receipt)
				if tc.wantErr {
					if !errors.Is(err, sdk.ErrInvalidDeliveryAttemptResult) {
						t.Errorf("NewDeliveryAttemptResult() err = %v, want ErrInvalidDeliveryAttemptResult", err)
					}
					if res.Outcome() != sdk.DeliveryAttemptIndeterminate || res.Boundary() != sdk.DeliveryBoundaryUnknown {
						t.Errorf("invalid result must fall back to zero indeterminate product")
					}
					return
				}
				if err != nil {
					t.Fatalf("NewDeliveryAttemptResult() unexpected error: %v", err)
				}
				if res.Outcome() != tc.outcome || res.Boundary() != tc.boundary {
					t.Errorf("outcome/boundary mismatch")
				}
				if norm := sdk.NormalizeDeliveryAttemptResult(res, errors.New("io error")); norm.Outcome() != sdk.DeliveryAttemptIndeterminate {
					t.Errorf("NormalizeDeliveryAttemptResult with error must return indeterminate")
				}
				if norm := sdk.NormalizeDeliveryAttemptResult(res, nil); norm.Outcome() != tc.outcome {
					t.Errorf("NormalizeDeliveryAttemptResult with nil error lost outcome")
				}
			})
		}
	})

	t.Run("DeliveryReconciliation", func(t *testing.T) {
		var zeroDispatch sdk.DeliveryDispatch
		if _, err := sdk.NewDeliveryReconciliation(zeroDispatch); !errors.Is(err, sdk.ErrInvalidDeliveryReconciliation) {
			t.Errorf("NewDeliveryReconciliation(zero) err = %v, want ErrInvalidDeliveryReconciliation", err)
		}
		var zeroRec sdk.DeliveryReconciliation
		if err := zeroRec.Validate(); !errors.Is(err, sdk.ErrInvalidDeliveryReconciliation) {
			t.Errorf("zero DeliveryReconciliation.Validate() err = %v, want ErrInvalidDeliveryReconciliation", err)
		}

		dispatch, err := sdk.NewDeliveryDispatch(commCovValidDispatchParams())
		if err != nil {
			t.Fatalf("NewDeliveryDispatch() error: %v", err)
		}
		rec, err := sdk.NewDeliveryReconciliation(dispatch)
		if err != nil {
			t.Fatalf("NewDeliveryReconciliation() error: %v", err)
		}
		if err := rec.Validate(); err != nil {
			t.Errorf("rec.Validate() unexpected error: %v", err)
		}
		if !rec.IdempotencyIdentity().Equal(rec.Clone().Dispatch().IdempotencyIdentity()) {
			t.Errorf("reconciliation clone did not preserve dispatch identity")
		}
	})

	t.Run("DeliveryReconciliationResult", func(t *testing.T) {
		tooLongRef := strings.Repeat("r", 513)
		cases := []struct {
			name        string
			outcome     sdk.DeliveryReconciliationOutcome
			receipt     []byte
			evidenceRef string
			wantErr     bool
		}{
			{"indeterminate valid", sdk.DeliveryReconciliationIndeterminate, nil, "", false},
			{"accepted valid", sdk.DeliveryReconciliationAccepted, validReceipt, "ev-ref-01", false},
			{"not_accepted valid", sdk.DeliveryReconciliationNotAccepted, nil, "ev-ref-02", false},
			{"indeterminate with receipt", sdk.DeliveryReconciliationIndeterminate, validReceipt, "", true},
			{"indeterminate with evidence", sdk.DeliveryReconciliationIndeterminate, nil, "ev-ref", true},
			{"accepted missing receipt", sdk.DeliveryReconciliationAccepted, nil, "ev-ref-01", true},
			{"accepted missing evidence", sdk.DeliveryReconciliationAccepted, validReceipt, "", true},
			{"accepted space evidence", sdk.DeliveryReconciliationAccepted, validReceipt, "ev ref", true},
			{"accepted control evidence", sdk.DeliveryReconciliationAccepted, validReceipt, "ev\nref", true},
			{"accepted oversize evidence", sdk.DeliveryReconciliationAccepted, validReceipt, tooLongRef, true},
			{"accepted invalid utf8 evidence", sdk.DeliveryReconciliationAccepted, validReceipt, string([]byte{0xff}), true},
			{"not_accepted with receipt", sdk.DeliveryReconciliationNotAccepted, validReceipt, "ev-ref-02", true},
			{"not_accepted missing evidence", sdk.DeliveryReconciliationNotAccepted, nil, "", true},
			{"invalid outcome", sdk.DeliveryReconciliationOutcome(99), nil, "", true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := sdk.NewDeliveryReconciliationResult(tc.outcome, tc.receipt, tc.evidenceRef)
				if tc.wantErr {
					if !errors.Is(err, sdk.ErrInvalidDeliveryReconciliationResult) {
						t.Errorf("NewDeliveryReconciliationResult() err = %v, want ErrInvalidDeliveryReconciliationResult", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("NewDeliveryReconciliationResult() unexpected error: %v", err)
				}
				if res.Outcome() != tc.outcome || res.EvidenceRef() != tc.evidenceRef {
					t.Errorf("result fields mismatch")
				}
				if norm := sdk.NormalizeDeliveryReconciliationResult(res, errors.New("net err")); norm.Outcome() != sdk.DeliveryReconciliationIndeterminate {
					t.Errorf("NormalizeDeliveryReconciliationResult with error must return indeterminate")
				}
				if norm := sdk.NormalizeDeliveryReconciliationResult(res, nil); norm.Outcome() != tc.outcome {
					t.Errorf("NormalizeDeliveryReconciliationResult with nil error lost outcome")
				}
			})
		}
	})
}
