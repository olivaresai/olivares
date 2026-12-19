// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestPDPConstantsAndVocabularies(t *testing.T) {
	t.Parallel()

	if sdk.ProtocolVersion != "olivares.pdp.inference.v1" {
		t.Errorf("ProtocolVersion = %q, want olivares.pdp.inference.v1", sdk.ProtocolVersion)
	}
	if sdk.DelegationSchemeHandle != "handle" || sdk.DelegationSchemeActAsToken != "actas-token" {
		t.Errorf("unexpected delegation schemes: %q / %q", sdk.DelegationSchemeHandle, sdk.DelegationSchemeActAsToken)
	}

	failureClasses := []sdk.FailureClass{
		sdk.FailureNone,
		sdk.FailurePolicyDeny,
		sdk.FailurePlaneUnavailable,
		sdk.FailurePolicyReadFault,
		sdk.FailureDelegationInvalid,
		sdk.FailureReplay,
		sdk.FailureClassificationFault,
		sdk.FailureReservationFault,
		sdk.FailureEvidenceFault,
		sdk.FailureCapabilityUnmet,
		sdk.FailureProtocolError,
	}
	seenFailure := make(map[sdk.FailureClass]bool, len(failureClasses))
	for _, fc := range failureClasses {
		if seenFailure[fc] {
			t.Errorf("duplicate FailureClass %q", fc)
		}
		seenFailure[fc] = true
	}

	outcomes := []sdk.Outcome{sdk.OutcomeForwarded, sdk.OutcomeBlocked, sdk.OutcomeError}
	for _, o := range outcomes {
		if o == "" {
			t.Error("expected non-empty Outcome constant")
		}
	}

	acks := []sdk.AckStatus{sdk.AckApplied, sdk.AckFailed, sdk.AckNotApplicable}
	for _, a := range acks {
		if a == "" {
			t.Error("expected non-empty AckStatus constant")
		}
	}

	phases := []sdk.ObligationPhase{sdk.PhasePreForward, sdk.PhaseResponse}
	for _, p := range phases {
		if p == "" {
			t.Error("expected non-empty ObligationPhase constant")
		}
	}
}

func TestPDPDecisionPhasesJSONRoundTrip(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 1, 14, 0, 0, 0, time.UTC)

	t.Run("decision_request", func(t *testing.T) {
		req := sdk.DecisionRequest{
			ProtocolVersion: sdk.ProtocolVersion,
			SubjectHint:     sdk.SubjectHint{Type: "user", ID: "user-42"},
			Delegation:      sdk.DelegationProof{Scheme: sdk.DelegationSchemeHandle, Token: []byte("opaque")},
			Tenant:          "tenant-a",
			Operation:       sdk.OperationRef{Kind: "messages", Model: "claude-sonnet-4", Stream: true},
			Content: sdk.ContentEnvelope{
				Inline:    []byte(`{"model":"claude-sonnet-4"}`),
				SHA256:    "abc123",
				Size:      27,
				MediaType: "application/json",
			},
			Nonce:        "nonce-1",
			IssuedAt:     now,
			Capabilities: sdk.PEPCapabilities{BufferRequest: true, BufferResponse: true, Streaming: true},
		}
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatalf("marshal DecisionRequest: %v", err)
		}
		var out sdk.DecisionRequest
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal DecisionRequest: %v", err)
		}
		if out.ProtocolVersion != req.ProtocolVersion || out.SubjectHint != req.SubjectHint || out.Operation != req.Operation || out.Nonce != req.Nonce {
			t.Fatalf("DecisionRequest round-trip mismatch: got %+v", out)
		}
		if !out.Capabilities.BufferRequest || !out.Capabilities.Streaming || out.Capabilities.Batch {
			t.Fatalf("Capabilities mismatch: %+v", out.Capabilities)
		}
	})

	t.Run("activation_and_receipt", func(t *testing.T) {
		act := sdk.DecisionActivation{
			DecisionID:      "dec-99",
			Nonce:           "nonce-1",
			EffectiveDigest: "digest-after-rewrite",
			Obligations: []sdk.ObligationAck{
				{ObligationID: "ob-1", Status: sdk.AckApplied, ResultDigest: "digest-after-rewrite"},
			},
		}
		raw, err := json.Marshal(act)
		if err != nil {
			t.Fatalf("marshal DecisionActivation: %v", err)
		}
		var outAct sdk.DecisionActivation
		if err := json.Unmarshal(raw, &outAct); err != nil {
			t.Fatalf("unmarshal DecisionActivation: %v", err)
		}
		if outAct.DecisionID != act.DecisionID || len(outAct.Obligations) != 1 || outAct.Obligations[0].Status != sdk.AckApplied {
			t.Fatalf("DecisionActivation round-trip mismatch: %+v", outAct)
		}

		receipt := sdk.ActivationReceipt{
			DecisionID:           "dec-99",
			Activated:            true,
			ReservationExpiresAt: now.Add(5 * time.Minute),
		}
		rRaw, err := json.Marshal(receipt)
		if err != nil {
			t.Fatalf("marshal ActivationReceipt: %v", err)
		}
		var outRec sdk.ActivationReceipt
		if err := json.Unmarshal(rRaw, &outRec); err != nil {
			t.Fatalf("unmarshal ActivationReceipt: %v", err)
		}
		if !outRec.Activated || !outRec.ReservationExpiresAt.Equal(receipt.ReservationExpiresAt) {
			t.Fatalf("ActivationReceipt round-trip mismatch: %+v", outRec)
		}
	})

	t.Run("postflight_request_and_verdict", func(t *testing.T) {
		pfReq := sdk.PostflightRequest{
			DecisionID: "dec-99",
			Nonce:      "nonce-1",
			Response: sdk.ContentEnvelope{
				Ref:       "blob://resp-1",
				SHA256:    "resp-sha",
				Size:      1024,
				MediaType: "application/json",
			},
			UpstreamStatus: 200,
		}
		raw, err := json.Marshal(pfReq)
		if err != nil {
			t.Fatalf("marshal PostflightRequest: %v", err)
		}
		var outReq sdk.PostflightRequest
		if err := json.Unmarshal(raw, &outReq); err != nil {
			t.Fatalf("unmarshal PostflightRequest: %v", err)
		}
		if outReq.UpstreamStatus != 200 || outReq.Response.Ref != "blob://resp-1" {
			t.Fatalf("PostflightRequest round-trip mismatch: %+v", outReq)
		}

		pfVerdict := sdk.PostflightVerdict{
			DecisionID:   "dec-99",
			Decision:     sdk.DecisionDeny,
			FailureClass: sdk.FailurePolicyDeny,
			ReasonCode:   "response_dlp_blocked",
			Reason:       "sensitive data detected",
			Assessment: &sdk.ContentAssessment{
				Direction:         "response",
				ContentDigest:     "resp-sha",
				Classes:           []string{"pii"},
				ClassifierVersion: "v2",
				EvidenceRef:       "ev-1",
			},
			EvidenceRef: "ev-2",
		}
		vRaw, err := json.Marshal(pfVerdict)
		if err != nil {
			t.Fatalf("marshal PostflightVerdict: %v", err)
		}
		var outVerdict sdk.PostflightVerdict
		if err := json.Unmarshal(vRaw, &outVerdict); err != nil {
			t.Fatalf("unmarshal PostflightVerdict: %v", err)
		}
		if outVerdict.Decision != sdk.DecisionDeny || outVerdict.Assessment == nil || len(outVerdict.Assessment.Classes) != 1 {
			t.Fatalf("PostflightVerdict round-trip mismatch: %+v", outVerdict)
		}
	})

	t.Run("outcome_and_receipt", func(t *testing.T) {
		outcome := sdk.DecisionOutcome{
			DecisionID:      "dec-99",
			Nonce:           "nonce-1",
			ReservationID:   "res-1",
			Outcome:         sdk.OutcomeForwarded,
			ForwardedDigest: "digest-after-rewrite",
			Usage: sdk.Usage{
				InputTokens:      1200,
				OutputTokens:     450,
				CacheReadTokens:  300,
				CacheWriteTokens: 100,
				CostMicroUSD:     15000,
				ServiceTier:      "standard",
			},
		}
		raw, err := json.Marshal(outcome)
		if err != nil {
			t.Fatalf("marshal DecisionOutcome: %v", err)
		}
		if !strings.Contains(string(raw), `"cost_micro_usd":15000`) {
			t.Errorf("expected cost_micro_usd wire key in %s", raw)
		}
		var outOutcome sdk.DecisionOutcome
		if err := json.Unmarshal(raw, &outOutcome); err != nil {
			t.Fatalf("unmarshal DecisionOutcome: %v", err)
		}
		if outOutcome.Usage != outcome.Usage || outOutcome.Outcome != sdk.OutcomeForwarded {
			t.Fatalf("DecisionOutcome round-trip mismatch: %+v", outOutcome)
		}

		receipt := sdk.OutcomeReceipt{
			DecisionID:  "dec-99",
			Settled:     "committed",
			EvidenceRef: "ev-3",
		}
		rRaw, err := json.Marshal(receipt)
		if err != nil {
			t.Fatalf("marshal OutcomeReceipt: %v", err)
		}
		var outReceipt sdk.OutcomeReceipt
		if err := json.Unmarshal(rRaw, &outReceipt); err != nil {
			t.Fatalf("unmarshal OutcomeReceipt: %v", err)
		}
		if outReceipt != receipt {
			t.Fatalf("OutcomeReceipt round-trip mismatch: got %+v, want %+v", outReceipt, receipt)
		}
	})
}

func TestPDPDecisionVerdictFailClosedCases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		verdict sdk.DecisionVerdict
		want    bool
	}{
		{
			name:    "zero_value",
			verdict: sdk.DecisionVerdict{},
			want:    false,
		},
		{
			name:    "explicit_deny",
			verdict: sdk.DecisionVerdict{Decision: sdk.DecisionDeny, FailureClass: sdk.FailurePolicyDeny},
			want:    false,
		},
		{
			name:    "uppercase_allow_fails_closed",
			verdict: sdk.DecisionVerdict{Decision: sdk.Decision("ALLOW")},
			want:    false,
		},
		{
			name:    "allow_permitted",
			verdict: sdk.DecisionVerdict{Decision: sdk.DecisionAllow, EvidenceRef: "ev-1"},
			want:    true,
		},
		{
			name: "modify_permitted",
			verdict: sdk.DecisionVerdict{
				Decision: sdk.DecisionModify,
				Presentation: sdk.PresentationHints{
					Status:    200,
					ErrorType: "",
					Headers:   map[string]string{"X-Policy": "applied"},
				},
			},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.verdict.IsAllowed(); got != tc.want {
				t.Errorf("IsAllowed() = %v, want %v", got, tc.want)
			}
		})
	}
}
