// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package connectv1

import (
	"strings"
	"testing"
)

func TestValidDeploymentIDAndPathsCoverage(t *testing.T) {
	valid := []string{"a", "dep_01-ABC", strings.Repeat("z", 80)}
	for _, id := range valid {
		if !ValidDeploymentID(id) {
			t.Fatalf("ValidDeploymentID(%q) = false, want true", id)
		}
		rp, err := RotateKeyPath(id)
		if err != nil || rp != PathDeployments+"/"+id+"/rotate-key" {
			t.Fatalf("RotateKeyPath(%q) = (%q, %v)", id, rp, err)
		}
		dp, err := DeploymentPath(id)
		if err != nil || dp != PathDeployments+"/"+id {
			t.Fatalf("DeploymentPath(%q) = (%q, %v)", id, dp, err)
		}
	}

	invalid := []string{"", strings.Repeat("a", 81), "dep/1", "../escape", "has space", "dep.1"}
	for _, id := range invalid {
		if ValidDeploymentID(id) {
			t.Fatalf("ValidDeploymentID(%q) = true, want false", id)
		}
		if _, err := RotateKeyPath(id); err == nil {
			t.Fatalf("RotateKeyPath(%q) expected error", id)
		}
		if _, err := DeploymentPath(id); err == nil {
			t.Fatalf("DeploymentPath(%q) expected error", id)
		}
	}
}

func TestIntendedRouteCoverage(t *testing.T) {
	cases := []struct {
		op         string
		target     string
		wantMethod string
		wantPath   string
		wantErr    bool
	}{
		{OpBindPending, "", "POST", PathDeployments, false},
		{OpBind, "", "POST", PathDeployments, false},
		{OpRefresh, "", "POST", PathRefresh, false},
		{OpAptRefresh, "", "POST", PathAptRefresh, false},
		{OpDnfRefresh, "", "POST", PathDnfRefresh, false},
		{OpRotateKey, "dep-1", "POST", "/connect/deployments/dep-1/rotate-key", false},
		{OpRecover, "dep-2", "POST", "/connect/deployments/dep-2/rotate-key", false},
		{OpReactivate, "dep-3", "POST", "/connect/deployments/dep-3/rotate-key", false},
		{OpDelete, "dep-4", "DELETE", "/connect/deployments/dep-4", false},
		{OpRotateKey, "../bad", "", "", true},
		{OpDelete, "", "", "", true},
		{"unknown-op", "dep-1", "", "", true},
	}
	for _, tc := range cases {
		m, p, err := IntendedRoute(tc.op, tc.target)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("IntendedRoute(%q, %q) expected error, got (%q, %q)", tc.op, tc.target, m, p)
			}
			continue
		}
		if err != nil || m != tc.wantMethod || p != tc.wantPath {
			t.Fatalf("IntendedRoute(%q, %q) = (%q, %q, %v), want (%q, %q, nil)", tc.op, tc.target, m, p, err, tc.wantMethod, tc.wantPath)
		}
	}
}

func TestRefusalReasonAndActiveServerCoverage(t *testing.T) {
	if got := RefusalReason(map[string]any{"reason": "subscription_past_due"}); got != "subscription_past_due" {
		t.Fatalf("RefusalReason valid = %q", got)
	}
	for _, bad := range []map[string]any{
		nil,
		{},
		{"reason": 123},
		{"reason": "UpperCase"},
		{"reason": "has space"},
		{"reason": strings.Repeat("a", 65)},
	} {
		if got := RefusalReason(bad); got != "" {
			t.Fatalf("RefusalReason(%v) = %q, want empty", bad, got)
		}
	}

	srv, since := RefusalActiveServer(map[string]any{
		"active_server": "prod-eu-01.example:8443",
		"active_since":  "2026-06-15T14:05:30+02:00",
	})
	if srv != "prod-eu-01.example:8443" || since != "2026-06-15 12:05 UTC" {
		t.Fatalf("RefusalActiveServer = (%q, %q)", srv, since)
	}

	srv, since = RefusalActiveServer(map[string]any{
		"active_server": "node-1",
		"active_since":  "not-a-timestamp",
	})
	if srv != "node-1" || since != "" {
		t.Fatalf("RefusalActiveServer bad time = (%q, %q)", srv, since)
	}

	for _, bad := range []map[string]any{
		nil,
		{},
		{"active_server": " leading-space"},
		{"active_server": "trailing-space "},
		{"active_server": "bad/slash"},
		{"active_server": "-starts-with-dash"},
	} {
		if s, t0 := RefusalActiveServer(bad); s != "" || t0 != "" {
			t.Fatalf("RefusalActiveServer(%v) = (%q, %q), want empty", bad, s, t0)
		}
	}
}

func TestErrorCodeKnownDisplayActionAndEndsInstanceLeaseCoverage(t *testing.T) {
	allKnown := []ErrorCode{
		ErrApprovalRequired,
		ErrRecoveryRequired,
		ErrCredentialReissueRequired,
		ErrOrderFormPolicyRequired,
		ErrProofRequired,
		ErrProofInvalid,
		ErrAuthorityDenied,
		ErrBindingDenied,
		ErrLicenseDenied,
		ErrOperationConflict,
		ErrGenerationStale,
		ErrQuotaExhausted,
		ErrBodyInvalid,
		ErrProtocolInvalid,
		ErrAuthorityUnavailable,
		ErrProviderAdapterMissing,
		ErrTrustUnavailable,
		ErrSecuritySetUnresolved,
		ErrLicenseActiveElsewhere,
		ErrReleaseNotOffered,
	}
	for _, code := range allKnown {
		if !code.Known() {
			t.Fatalf("code %q should be known", code)
		}
		if code.Display() != code {
			t.Fatalf("Display(%q) = %q", code, code.Display())
		}
		if code.Action() == "" || strings.Contains(code.Action(), "unrecognized") {
			t.Fatalf("Action(%q) = %q", code, code.Action())
		}
	}

	unknown := ErrorCode("fabricated_server_code")
	if unknown.Known() {
		t.Fatal("unknown code should not be Known")
	}
	if unknown.Display() != ErrorCodeUnknown {
		t.Fatalf("Display(unknown) = %q, want %q", unknown.Display(), ErrorCodeUnknown)
	}
	if !strings.Contains(unknown.Action(), "unrecognized") {
		t.Fatalf("Action(unknown) = %q", unknown.Action())
	}

	if !EndsInstanceLease(403, ErrAuthorityDenied) {
		t.Fatal("expected 403 + ErrAuthorityDenied to end lease")
	}
	if !EndsInstanceLease(403, ErrBindingDenied) {
		t.Fatal("expected 403 + ErrBindingDenied to end lease")
	}
	for _, tc := range []struct {
		status int
		code   ErrorCode
	}{
		{401, ErrAuthorityDenied},
		{409, ErrBindingDenied},
		{403, ErrCredentialReissueRequired},
		{403, ErrLicenseDenied},
		{403, unknown},
		{200, ErrAuthorityDenied},
	} {
		if EndsInstanceLease(tc.status, tc.code) {
			t.Fatalf("EndsInstanceLease(%d, %q) = true, want false", tc.status, tc.code)
		}
	}
}
