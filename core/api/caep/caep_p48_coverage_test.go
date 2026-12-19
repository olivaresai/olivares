//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package caep

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestEventURIConstantsFormatAndUniquenessP48(t *testing.T) {
	caepURIs := []string{
		EventSessionRevoked,
		EventTokenClaimsChange,
		EventCredentialChange,
		EventDeviceComplianceChange,
	}
	riscURIs := []string{
		EventAccountDisabled,
		EventCredentialCompromise,
	}

	seen := make(map[string]struct{}, len(caepURIs)+len(riscURIs))
	for _, uri := range caepURIs {
		if !strings.HasPrefix(uri, "https://schemas.openid.net/secevent/caep/event-type/") {
			t.Errorf("CAEP URI %q does not carry OpenID CAEP prefix", uri)
		}
		if _, dup := seen[uri]; dup {
			t.Errorf("duplicate event URI %q", uri)
		}
		seen[uri] = struct{}{}
	}
	for _, uri := range riscURIs {
		if !strings.HasPrefix(uri, "https://schemas.openid.net/secevent/risc/event-type/") {
			t.Errorf("RISC URI %q does not carry OpenID RISC prefix", uri)
		}
		if _, dup := seen[uri]; dup {
			t.Errorf("duplicate event URI %q", uri)
		}
		seen[uri] = struct{}{}
	}
}

func TestEventActionConstantsDistinctP48(t *testing.T) {
	actions := []CAEPEventAction{
		ActionSessionRevoke,
		ActionTokenRevoke,
		ActionCredentialRevoke,
		ActionDeviceNonCompliant,
		ActionAccountDisable,
		ActionCredentialCompromise,
		ActionIgnore,
	}

	seen := make(map[CAEPEventAction]struct{}, len(actions))
	for _, act := range actions {
		if strings.TrimSpace(string(act)) == "" {
			t.Errorf("event action constant must be non-empty")
		}
		if _, dup := seen[act]; dup {
			t.Errorf("duplicate event action %q", act)
		}
		seen[act] = struct{}{}
	}
	if len(seen) != 7 {
		t.Fatalf("got %d unique actions, want 7", len(seen))
	}
}

func TestSubjectIdentifierJSONRoundTripP48(t *testing.T) {
	in := SubjectIdentifier{
		Format:  "iss_sub",
		Issuer:  "https://idp.example.com",
		Subject: "sub-42",
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal SubjectIdentifier: %v", err)
	}
	// omitempty fields should be absent when unset.
	if strings.Contains(string(raw), `"email"`) || strings.Contains(string(raw), `"id"`) {
		t.Errorf("unexpected empty fields in marshaled JSON: %s", raw)
	}

	var out SubjectIdentifier
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal SubjectIdentifier: %v", err)
	}
	if out != in {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
	}

	emailSub := SubjectIdentifier{Format: "email", Email: "alice@example.com", ID: "id-1"}
	rawEmail, err := json.Marshal(emailSub)
	if err != nil {
		t.Fatalf("marshal email SubjectIdentifier: %v", err)
	}
	var outEmail SubjectIdentifier
	if err := json.Unmarshal(rawEmail, &outEmail); err != nil {
		t.Fatalf("unmarshal email SubjectIdentifier: %v", err)
	}
	if outEmail != emailSub {
		t.Fatalf("email round-trip mismatch: got %+v, want %+v", outEmail, emailSub)
	}
}

func TestDeviceCompliancePayloadJSONRoundTripP48(t *testing.T) {
	full := DeviceCompliancePayload{
		CurrentStatus:  "not-compliant",
		PreviousStatus: "compliant",
	}
	raw, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal full payload: %v", err)
	}
	var decoded DeviceCompliancePayload
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal full payload: %v", err)
	}
	if decoded != full {
		t.Fatalf("decoded = %+v, want %+v", decoded, full)
	}

	minimal := DeviceCompliancePayload{CurrentStatus: "compliant"}
	rawMin, err := json.Marshal(minimal)
	if err != nil {
		t.Fatalf("marshal minimal payload: %v", err)
	}
	if strings.Contains(string(rawMin), `"previous_status"`) {
		t.Errorf("previous_status should be omitted when empty: %s", rawMin)
	}
}

func TestCommunityInertEditionSeamsP48(t *testing.T) {
	if ErrRequiresBusiness == nil || strings.TrimSpace(ErrRequiresBusiness.Error()) == "" {
		t.Fatal("ErrRequiresBusiness must be a non-empty error")
	}

	events := []string{
		EventSessionRevoked,
		EventTokenClaimsChange,
		EventCredentialChange,
		EventDeviceComplianceChange,
		EventAccountDisabled,
		EventCredentialCompromise,
		"",
		"https://example.invalid/unknown",
	}
	for _, ev := range events {
		if got := ActionForCAEPEvent(ev); got != ActionIgnore {
			t.Errorf("ActionForCAEPEvent(%q) = %q, want %q", ev, got, ActionIgnore)
		}
	}

	payload, err := DecodeDeviceCompliance(json.RawMessage(`{"current_status":"not-compliant"}`))
	if !errors.Is(err, ErrRequiresBusiness) {
		t.Fatalf("DecodeDeviceCompliance err = %v, want ErrRequiresBusiness", err)
	}
	if payload != (DeviceCompliancePayload{}) {
		t.Fatalf("DecodeDeviceCompliance payload = %+v, want zero value", payload)
	}

	sub := SubjectIdentifier{
		Format:  "email",
		Email:   "alice@example.com",
		Issuer:  "https://idp.example.com",
		Subject: "sub-1",
	}
	if got := sub.ResolveSubjectEmail(); got != "" {
		t.Errorf("ResolveSubjectEmail() = %q, want empty string", got)
	}
	if iss, subj := sub.ResolveSubjectIssSub(); iss != "" || subj != "" {
		t.Errorf("ResolveSubjectIssSub() = (%q, %q), want empty strings", iss, subj)
	}
}
