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

func TestCAEPAndRISCEventConstants(t *testing.T) {
	events := []struct {
		name   string
		uri    string
		prefix string
	}{
		{name: "session-revoked", uri: EventSessionRevoked, prefix: "https://schemas.openid.net/secevent/caep/event-type/"},
		{name: "token-claims-change", uri: EventTokenClaimsChange, prefix: "https://schemas.openid.net/secevent/caep/event-type/"},
		{name: "credential-change", uri: EventCredentialChange, prefix: "https://schemas.openid.net/secevent/caep/event-type/"},
		{name: "device-compliance-change", uri: EventDeviceComplianceChange, prefix: "https://schemas.openid.net/secevent/caep/event-type/"},
		{name: "account-disabled", uri: EventAccountDisabled, prefix: "https://schemas.openid.net/secevent/risc/event-type/"},
		{name: "credential-compromise", uri: EventCredentialCompromise, prefix: "https://schemas.openid.net/secevent/risc/event-type/"},
	}

	seen := make(map[string]struct{}, len(events))
	for _, tc := range events {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.HasPrefix(tc.uri, tc.prefix) {
				t.Errorf("URI %q does not have prefix %q", tc.uri, tc.prefix)
			}
			if _, dup := seen[tc.uri]; dup {
				t.Errorf("duplicate event URI %q", tc.uri)
			}
			seen[tc.uri] = struct{}{}
		})
	}
}

func TestCAEPEventActionDistinctValues(t *testing.T) {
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
	for _, a := range actions {
		if a == "" {
			t.Fatal("encountered empty CAEPEventAction constant")
		}
		if _, dup := seen[a]; dup {
			t.Errorf("duplicate CAEPEventAction %q", a)
		}
		seen[a] = struct{}{}
	}
}

func TestNoEnterpriseStubsReturnInertDefaults(t *testing.T) {
	t.Run("ActionForCAEPEvent always ignores in community build", func(t *testing.T) {
		uris := []string{
			"",
			"unknown",
			EventSessionRevoked,
			EventTokenClaimsChange,
			EventCredentialChange,
			EventDeviceComplianceChange,
			EventAccountDisabled,
			EventCredentialCompromise,
		}
		for _, uri := range uris {
			if got := ActionForCAEPEvent(uri); got != ActionIgnore {
				t.Errorf("ActionForCAEPEvent(%q) = %q, want %q", uri, got, ActionIgnore)
			}
		}
	})

	t.Run("DecodeDeviceCompliance returns ErrRequiresBusiness", func(t *testing.T) {
		inputs := []json.RawMessage{
			nil,
			json.RawMessage(`{}`),
			json.RawMessage(`{"current_status":"non-compliant","previous_status":"compliant"}`),
			json.RawMessage(`not-json`),
		}
		for _, raw := range inputs {
			got, err := DecodeDeviceCompliance(raw)
			if !errors.Is(err, ErrRequiresBusiness) {
				t.Errorf("DecodeDeviceCompliance(%q) err = %v, want ErrRequiresBusiness", string(raw), err)
			}
			if got != (DeviceCompliancePayload{}) {
				t.Errorf("DecodeDeviceCompliance(%q) = %+v, want zero payload", string(raw), got)
			}
		}
	})

	t.Run("SubjectIdentifier resolvers return empty in community build", func(t *testing.T) {
		cases := []SubjectIdentifier{
			{},
			{Format: "email", Email: "alice@example.com"},
			{Format: "iss_sub", Issuer: "https://idp.example.com", Subject: "sub-123"},
			{Format: "opaque", ID: "opaque-1"},
		}
		for _, sub := range cases {
			if got := sub.ResolveSubjectEmail(); got != "" {
				t.Errorf("%+v.ResolveSubjectEmail() = %q, want empty", sub, got)
			}
			iss, s := sub.ResolveSubjectIssSub()
			if iss != "" || s != "" {
				t.Errorf("%+v.ResolveSubjectIssSub() = (%q, %q), want (\"\", \"\")", sub, iss, s)
			}
		}
	})
}

func TestWireTypesJSONRoundTrip(t *testing.T) {
	t.Run("SubjectIdentifier", func(t *testing.T) {
		in := SubjectIdentifier{
			Format:  "iss_sub",
			Email:   "bob@example.com",
			Issuer:  "https://issuer.example.com",
			Subject: "user-42",
			ID:      "id-99",
		}
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("Marshal(SubjectIdentifier): %v", err)
		}
		var out SubjectIdentifier
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("Unmarshal(SubjectIdentifier): %v", err)
		}
		if out != in {
			t.Errorf("round-trip = %+v, want %+v", out, in)
		}
	})

	t.Run("DeviceCompliancePayload", func(t *testing.T) {
		in := DeviceCompliancePayload{
			CurrentStatus:  "non-compliant",
			PreviousStatus: "compliant",
		}
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("Marshal(DeviceCompliancePayload): %v", err)
		}
		var out DeviceCompliancePayload
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("Unmarshal(DeviceCompliancePayload): %v", err)
		}
		if out != in {
			t.Errorf("round-trip = %+v, want %+v", out, in)
		}
	})
}
