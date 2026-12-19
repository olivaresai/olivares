// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package caep_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api/caep"
)

func TestEventTypeURIConstants(t *testing.T) {
	want := map[string]string{
		"session-revoked":          "https://schemas.openid.net/secevent/caep/event-type/session-revoked",
		"token-claims-change":      "https://schemas.openid.net/secevent/caep/event-type/token-claims-change",
		"credential-change":        "https://schemas.openid.net/secevent/caep/event-type/credential-change",
		"device-compliance-change": "https://schemas.openid.net/secevent/caep/event-type/device-compliance-change",
		"account-disabled":         "https://schemas.openid.net/secevent/risc/event-type/account-disabled",
		"credential-compromise":    "https://schemas.openid.net/secevent/risc/event-type/credential-compromise",
	}
	got := map[string]string{
		"session-revoked":          caep.EventSessionRevoked,
		"token-claims-change":      caep.EventTokenClaimsChange,
		"credential-change":        caep.EventCredentialChange,
		"device-compliance-change": caep.EventDeviceComplianceChange,
		"account-disabled":         caep.EventAccountDisabled,
		"credential-compromise":    caep.EventCredentialCompromise,
	}
	seen := map[string]bool{}
	for name, wantURI := range want {
		if got[name] != wantURI {
			t.Errorf("%s URI = %q, want %q", name, got[name], wantURI)
		}
		if seen[got[name]] {
			t.Errorf("duplicate event URI %q", got[name])
		}
		seen[got[name]] = true
	}
}

func TestActionConstantsDistinct(t *testing.T) {
	actions := []caep.CAEPEventAction{
		caep.ActionSessionRevoke,
		caep.ActionTokenRevoke,
		caep.ActionCredentialRevoke,
		caep.ActionDeviceNonCompliant,
		caep.ActionAccountDisable,
		caep.ActionCredentialCompromise,
		caep.ActionIgnore,
	}
	seen := map[caep.CAEPEventAction]bool{}
	for _, a := range actions {
		if a == "" {
			t.Fatal("empty CAEPEventAction constant")
		}
		if seen[a] {
			t.Fatalf("duplicate CAEPEventAction %q", a)
		}
		seen[a] = true
	}
}

func TestSubjectIdentifierJSONRoundTrip(t *testing.T) {
	cases := []struct {
		name     string
		in       caep.SubjectIdentifier
		wantKeys []string
		omitKeys []string
	}{
		{
			name:     "email format",
			in:       caep.SubjectIdentifier{Format: "email", Email: "alice@example.com"},
			wantKeys: []string{"format", "email"},
			omitKeys: []string{"iss", "sub", "id"},
		},
		{
			name:     "iss_sub format",
			in:       caep.SubjectIdentifier{Format: "iss_sub", Issuer: "https://idp.example.com", Subject: "sub-123"},
			wantKeys: []string{"format", "iss", "sub"},
			omitKeys: []string{"email", "id"},
		},
		{
			name:     "opaque format",
			in:       caep.SubjectIdentifier{Format: "opaque", ID: "op-42"},
			wantKeys: []string{"format", "id"},
			omitKeys: []string{"email", "iss", "sub"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("unmarshal map: %v", err)
			}
			for _, k := range tc.wantKeys {
				if _, ok := m[k]; !ok {
					t.Errorf("JSON %s missing key %q", raw, k)
				}
			}
			for _, k := range tc.omitKeys {
				if _, ok := m[k]; ok {
					t.Errorf("JSON %s unexpectedly included omitempty key %q", raw, k)
				}
			}
			var out caep.SubjectIdentifier
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatalf("unmarshal struct: %v", err)
			}
			if !reflect.DeepEqual(out, tc.in) {
				t.Fatalf("round-trip = %#v, want %#v", out, tc.in)
			}
		})
	}
}

func TestDeviceCompliancePayloadJSONRoundTrip(t *testing.T) {
	full := caep.DeviceCompliancePayload{
		CurrentStatus:  "not-compliant",
		PreviousStatus: "compliant",
	}
	raw, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal full: %v", err)
	}
	var got caep.DeviceCompliancePayload
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal full: %v", err)
	}
	if !reflect.DeepEqual(got, full) {
		t.Fatalf("got = %#v, want %#v", got, full)
	}

	minimal := caep.DeviceCompliancePayload{CurrentStatus: "compliant"}
	minRaw, err := json.Marshal(minimal)
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if strings.Contains(string(minRaw), "previous_status") {
		t.Fatalf("minimal JSON should omit previous_status: %s", minRaw)
	}
}
