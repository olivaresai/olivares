// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import (
	"encoding/json"
	"testing"
)

func TestNormalizeFederationAliasP22(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty maps to default", in: "", want: DefaultFederationAlias},
		{name: "whitespace maps to default", in: "   \t\n ", want: DefaultFederationAlias},
		{name: "mixed case folded", in: "Okta-Prod", want: "okta-prod"},
		{name: "surrounding whitespace trimmed", in: "  EntraID  ", want: "entraid"},
		{name: "already canonical", in: "default", want: DefaultFederationAlias},
		{name: "uppercase default", in: "DEFAULT", want: DefaultFederationAlias},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := NormalizeFederationAlias(tc.in); got != tc.want {
				t.Errorf("NormalizeFederationAlias(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeFederationDomainP22(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain lowercase", in: "example.com", want: "example.com"},
		{name: "uppercase and spaces", in: "  Corp.Example.COM  ", want: "corp.example.com"},
		{name: "leading at stripped", in: "@example.org", want: "example.org"},
		{name: "trailing dot stripped", in: "example.net.", want: "example.net"},
		{name: "combined at and trailing dot", in: "  @Sub.Domain.IO. ", want: "sub.domain.io"},
		{name: "empty", in: "", want: ""},
		{name: "only at", in: "@", want: ""},
		{name: "only dot", in: ".", want: ""},
		{name: "at and dot", in: "@.", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := NormalizeFederationDomain(tc.in); got != tc.want {
				t.Errorf("NormalizeFederationDomain(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestUserCustodyScopeP22(t *testing.T) {
	t.Parallel()

	tid := TenantID(NewID())
	cases := []struct {
		name string
		user User
		want TenantID
	}{
		{
			name: "legacy custody returns zero",
			user: User{CredentialCustody: CustodyLegacy, CustodyTenantID: tid},
			want: "",
		},
		{
			name: "tenant custody returns custody tenant",
			user: User{CredentialCustody: CustodyTenant, CustodyTenantID: tid},
			want: tid,
		},
		{
			name: "tenant custody with zero tenant returns zero",
			user: User{CredentialCustody: CustodyTenant},
			want: "",
		},
		{
			name: "deployment custody ignores custody tenant",
			user: User{CredentialCustody: CustodyDeployment, CustodyTenantID: tid},
			want: "",
		},
		{
			name: "holder custody ignores custody tenant",
			user: User{CredentialCustody: CustodyHolder, CustodyTenantID: tid},
			want: "",
		},
		{
			name: "unknown custody returns zero",
			user: User{CredentialCustody: CredentialCustody("custom"), CustodyTenantID: tid},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.user.CustodyScope(); got != tc.want {
				t.Errorf("User.CustodyScope() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEnumsAndAccessEdgeConstantsP22(t *testing.T) {
	t.Parallel()

	p22AssertDistinct := func(t *testing.T, label string, vals ...string) {
		t.Helper()
		seen := make(map[string]bool, len(vals))
		for _, v := range vals {
			if v == "" {
				t.Errorf("%s contains empty constant", label)
			}
			if seen[v] {
				t.Errorf("%s contains duplicate constant %q", label, v)
			}
			seen[v] = true
		}
	}

	p22AssertDistinct(t, "Severity", string(SeverityLow), string(SeverityMedium), string(SeverityHigh), string(SeverityCritical))
	p22AssertDistinct(t, "FindingStatus", string(FindingOpen), string(FindingTriaged), string(FindingResolved), string(FindingDismissed))
	p22AssertDistinct(t, "HealthState", string(HealthUnknown), string(HealthHealthy), string(HealthDegraded), string(HealthDown))
	p22AssertDistinct(t, "LifecycleStatus", string(StatusActive), string(StatusInactive), string(StatusError), string(StatusSuspended))
	p22AssertDistinct(t, "SessionState", string(SessionRunning), string(SessionCompleted), string(SessionFailed))
	p22AssertDistinct(t, "Direction", string(Outgoing), string(Incoming), string(Both))
	p22AssertDistinct(t, "DriftKind", string(DriftUnusedGrant), string(DriftViolation))

	if ACMETokenSecret == "" || ACMESecretPrefix == "" {
		t.Errorf("ACME secret constants must be non-empty")
	}
	if DefaultFederationAlias != "default" {
		t.Errorf("DefaultFederationAlias = %q, want default", DefaultFederationAlias)
	}
}

func TestFederationAssuranceMappingAndSourcePluginRefJSONP22(t *testing.T) {
	t.Parallel()

	mapping := FederationAssuranceMapping{
		AMR:          []string{"hwk", "mfa"},
		ACR:          []string{"urn:example:aal2"},
		SAMLContexts: []string{},
	}
	raw, err := json.Marshal(mapping)
	if err != nil {
		t.Fatalf("json.Marshal(FederationAssuranceMapping) error = %v", err)
	}
	var decoded FederationAssuranceMapping
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(FederationAssuranceMapping) error = %v", err)
	}
	if len(decoded.AMR) != 2 || decoded.AMR[0] != "hwk" || len(decoded.ACR) != 1 {
		t.Errorf("decoded FederationAssuranceMapping = %+v", decoded)
	}
	if decoded.SAMLContexts == nil || len(decoded.SAMLContexts) != 0 {
		t.Errorf("SAMLContexts empty slice not preserved: %#v", decoded.SAMLContexts)
	}

	plugin := SourcePluginRef{
		Path:   "/usr/local/libexec/olivares/connector",
		SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Bundle: "/etc/olivares/connector.sigstore.json",
	}
	pBytes, err := json.Marshal(plugin)
	if err != nil {
		t.Fatalf("json.Marshal(SourcePluginRef) error = %v", err)
	}
	var pMap map[string]any
	if err := json.Unmarshal(pBytes, &pMap); err != nil {
		t.Fatalf("json.Unmarshal(SourcePluginRef map) error = %v", err)
	}
	if _, hasPred := pMap["predicate_types"]; hasPred {
		t.Errorf("empty PredicateTypes should be omitted from JSON: %s", string(pBytes))
	}

	plugin.PredicateTypes = []string{"https://slsa.dev/provenance/v1"}
	pBytes2, err := json.Marshal(plugin)
	if err != nil {
		t.Fatalf("json.Marshal(SourcePluginRef with predicates) error = %v", err)
	}
	var pDecoded SourcePluginRef
	if err := json.Unmarshal(pBytes2, &pDecoded); err != nil {
		t.Fatalf("json.Unmarshal(SourcePluginRef) error = %v", err)
	}
	if len(pDecoded.PredicateTypes) != 1 || pDecoded.PredicateTypes[0] != "https://slsa.dev/provenance/v1" {
		t.Errorf("decoded SourcePluginRef = %+v", pDecoded)
	}
}
