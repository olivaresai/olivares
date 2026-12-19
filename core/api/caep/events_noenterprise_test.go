//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package caep_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api/caep"
)

func TestNoEnterpriseSeamIsInert(t *testing.T) {
	if caep.ErrRequiresBusiness == nil || !strings.Contains(caep.ErrRequiresBusiness.Error(), "Olivares AI Business") {
		t.Fatalf("ErrRequiresBusiness = %v, want refusal naming Olivares AI Business", caep.ErrRequiresBusiness)
	}

	events := []string{
		caep.EventSessionRevoked,
		caep.EventTokenClaimsChange,
		caep.EventCredentialChange,
		caep.EventDeviceComplianceChange,
		caep.EventAccountDisabled,
		caep.EventCredentialCompromise,
		"https://example.com/unknown",
		"",
	}
	for _, ev := range events {
		if got := caep.ActionForCAEPEvent(ev); got != caep.ActionIgnore {
			t.Errorf("ActionForCAEPEvent(%q) = %q, want %q", ev, got, caep.ActionIgnore)
		}
	}

	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"current_status":"not-compliant","previous_status":"compliant"}`),
		json.RawMessage(`{}`),
		json.RawMessage(`not-json`),
		nil,
	} {
		payload, err := caep.DecodeDeviceCompliance(raw)
		if !errors.Is(err, caep.ErrRequiresBusiness) {
			t.Errorf("DecodeDeviceCompliance(%q) err = %v, want ErrRequiresBusiness", raw, err)
		}
		if payload != (caep.DeviceCompliancePayload{}) {
			t.Errorf("DecodeDeviceCompliance(%q) payload = %#v, want zero", raw, payload)
		}
	}

	emailSub := caep.SubjectIdentifier{Format: "email", Email: "alice@example.com"}
	if got := emailSub.ResolveSubjectEmail(); got != "" {
		t.Fatalf("ResolveSubjectEmail() = %q, want empty in non-enterprise seam", got)
	}

	issSub := caep.SubjectIdentifier{Format: "iss_sub", Issuer: "https://idp.example.com", Subject: "u-1"}
	if iss, sub := issSub.ResolveSubjectIssSub(); iss != "" || sub != "" {
		t.Fatalf("ResolveSubjectIssSub() = (%q, %q), want (\"\", \"\") in non-enterprise seam", iss, sub)
	}
}
