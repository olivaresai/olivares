// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package ssf

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestSubjectIDRefPriority(t *testing.T) {
	tests := []struct {
		name string
		sub  *subjectID
		want string
	}{
		{name: "nil subject", sub: nil, want: ""},
		{name: "id takes precedence", sub: &subjectID{ID: "  id-1  ", Email: "a@b.example", URI: "urn:1", Sub: "sub-1"}, want: "id-1"},
		{name: "email fallback", sub: &subjectID{ID: "  ", Email: "alice@corp.example", URI: "urn:1"}, want: "alice@corp.example"},
		{name: "uri fallback", sub: &subjectID{URI: "https://spiffe.example/a", Sub: "sub-1"}, want: "https://spiffe.example/a"},
		{name: "sub fallback", sub: &subjectID{Sub: "  sub-42  "}, want: "sub-42"},
		{name: "all blank", sub: &subjectID{Format: "opaque", Iss: "https://idp.example"}, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.sub.ref(); got != tc.want {
				t.Errorf("subjectID.ref() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClassifyCAEPAndIsRevocation(t *testing.T) {
	tests := []struct {
		name      string
		eventType string
		ev        caepEvent
		wantKind  string
		wantSev   model.Severity
	}{
		{
			name:      "session revoked",
			eventType: evtSessionRevoked,
			wantKind:  "caep_session_revoked",
			wantSev:   model.SeverityHigh,
		},
		{
			name:      "credential change revoke",
			eventType: evtCredentialChange,
			ev:        caepEvent{ChangeType: " REVOKE "},
			wantKind:  "caep_credential_revoked",
			wantSev:   model.SeverityHigh,
		},
		{
			name:      "credential change delete",
			eventType: evtCredentialChange,
			ev:        caepEvent{ChangeType: "Delete"},
			wantKind:  "caep_credential_revoked",
			wantSev:   model.SeverityHigh,
		},
		{
			name:      "credential change create",
			eventType: evtCredentialChange,
			ev:        caepEvent{ChangeType: "create"},
			wantKind:  "caep_credential_change",
			wantSev:   model.SeverityMedium,
		},
		{
			name:      "token claims change",
			eventType: evtTokenClaimsChange,
			wantKind:  "caep_token_claims_change",
			wantSev:   model.SeverityMedium,
		},
		{
			name:      "assurance level change",
			eventType: evtAssuranceLevelChange,
			wantKind:  "caep_assurance_change",
			wantSev:   model.SeverityMedium,
		},
		{
			name:      "device compliance change",
			eventType: evtDeviceComplianceChange,
			wantKind:  "caep_device_compliance_change",
			wantSev:   model.SeverityMedium,
		},
		{
			name:      "risk level change",
			eventType: evtRiskLevelChange,
			wantKind:  "caep_risk_level_change",
			wantSev:   model.SeverityMedium,
		},
		{
			name:      "session established",
			eventType: evtSessionEstablished,
			wantKind:  "caep_session_event",
			wantSev:   model.SeverityInfo,
		},
		{
			name:      "session presented",
			eventType: evtSessionPresented,
			wantKind:  "caep_session_event",
			wantSev:   model.SeverityInfo,
		},
		{
			name:      "unknown event type",
			eventType: "https://schemas.openid.net/secevent/risc/event-type/account-disabled",
			wantKind:  "",
			wantSev:   "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kind, sev, label := classifyCAEP(tc.eventType, tc.ev)
			if kind != tc.wantKind || sev != tc.wantSev {
				t.Errorf("classifyCAEP() = (%q, %q), want (%q, %q)", kind, sev, tc.wantKind, tc.wantSev)
			}
			if tc.wantKind != "" && label == "" {
				t.Error("expected non-empty label for classified CAEP event")
			}
		})
	}

	if !isRevocation("revoke") || !isRevocation("DELETE") || isRevocation("update") || isRevocation("") {
		t.Error("isRevocation() returned unexpected result")
	}
}

func TestDeriveFindingFallbackSubjectTimestampAndUnknown(t *testing.T) {
	fallback := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	setSub := &subjectID{Email: "agent@corp.example"}

	// Uses SET-level subject fallback and fallback timestamp when event fields are absent.
	f, ok := deriveFinding(evtTokenClaimsChange, caepEvent{}, setSub, testIssuer, "jti-10", fallback)
	if !ok {
		t.Fatal("deriveFinding(token-claims-change) ok = false, want true")
	}
	if f.SubjectRef != "agent@corp.example" {
		t.Errorf("SubjectRef = %q, want agent@corp.example", f.SubjectRef)
	}
	if !f.OccurredAt.Equal(fallback) {
		t.Errorf("OccurredAt = %v, want %v", f.OccurredAt, fallback)
	}
	if !strings.Contains(f.Title, "token-claims-change") {
		t.Errorf("Title = %q, want slug token-claims-change", f.Title)
	}

	// Event timestamp overrides fallback when positive.
	evTime := int64(1781000000)
	f2, ok := deriveFinding(evtRiskLevelChange, caepEvent{
		Subject:        &subjectID{ID: "ev-sub"},
		EventTimestamp: evTime,
	}, setSub, testIssuer, "jti-11", fallback)
	if !ok {
		t.Fatal("deriveFinding(risk-level-change) ok = false, want true")
	}
	if f2.SubjectRef != "ev-sub" {
		t.Errorf("SubjectRef = %q, want ev-sub", f2.SubjectRef)
	}
	if !f2.OccurredAt.Equal(time.Unix(evTime, 0).UTC()) {
		t.Errorf("OccurredAt = %v, want %v", f2.OccurredAt, time.Unix(evTime, 0).UTC())
	}

	// Unknown event type returns ok=false.
	if _, ok := deriveFinding("https://example.com/unknown", caepEvent{}, setSub, testIssuer, "jti-12", fallback); ok {
		t.Fatal("deriveFinding(unknown) ok = true, want false")
	}

	// slug trims caepBase prefix and leaves non-CAEP URIs intact.
	if got := slug(evtSessionRevoked); got != "session-revoked" {
		t.Errorf("slug(evtSessionRevoked) = %q, want session-revoked", got)
	}
	if got := slug("custom-event"); got != "custom-event" {
		t.Errorf("slug(custom-event) = %q, want custom-event", got)
	}
}

func TestDecodeCAEPEventAndTransmitterErrors(t *testing.T) {
	ev, err := decodeCAEPEvent(nil)
	if err != nil || ev.Subject != nil || ev.EventTimestamp != 0 {
		t.Fatalf("decodeCAEPEvent(nil) = (%+v, %v), want zero value", ev, err)
	}
	if _, err := decodeCAEPEvent(json.RawMessage(`{invalid`)); err == nil {
		t.Fatal("decodeCAEPEvent(invalid) = nil, want error")
	}

	signJWK, _ := testKeys(t)
	now := fixedNow()

	tests := []struct {
		name    string
		tx      Transmitter
		wantErr string
	}{
		{
			name:    "missing issuer",
			tx:      Transmitter{Audience: testReceiver, Key: signJWK},
			wantErr: "issuer and an audience",
		},
		{
			name:    "missing audience",
			tx:      Transmitter{Issuer: testIssuer, Key: signJWK},
			wantErr: "issuer and an audience",
		},
		{
			name:    "missing signing key algorithm",
			tx:      Transmitter{Issuer: testIssuer, Audience: testReceiver, Key: jose.JSONWebKey{Key: signJWK.Key}},
			wantErr: "no algorithm",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.tx.Build(evtSessionRevoked, subjectID{ID: "a1"}, caepEvent{}, now, "jti-err")
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Transmitter.Build() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	// audience.MarshalJSON serializes as a JSON array.
	rawAud, err := audience{"https://a.example", "https://b.example"}.MarshalJSON()
	if err != nil {
		t.Fatalf("audience.MarshalJSON: %v", err)
	}
	if string(rawAud) != `["https://a.example","https://b.example"]` {
		t.Errorf("audience.MarshalJSON = %s, want JSON array", rawAud)
	}
}
