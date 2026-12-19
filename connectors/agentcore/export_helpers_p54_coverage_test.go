// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package agentcore

import (
	"strings"
	"testing"
)

func TestKindCodeAndSubjectClaimKeyP54(t *testing.T) {
	cases := map[string]string{
		exportKindGrant:       "g",
		" " + exportKindGrant: "g",
		exportKindModelAccess: "ma",
		exportKindSourceScope: "ss",
		"custom_unknown_kind": "x",
		"":                    "x",
	}
	for in, want := range cases {
		if got := kindCode(in); got != want {
			t.Fatalf("kindCode(%q) = %q, want %q", in, got, want)
		}
	}

	if got := subjectClaimKey("group", "eng-platform"); got != "group:eng-platform" {
		t.Fatalf("subjectClaimKey() = %q, want %q", got, "group:eng-platform")
	}
}

func TestTenantSlugP54(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "acme-corp.prod", want: "acme_corp_prod"},
		{in: "Tenant_01/EU", want: "Tenant_01_EU"},
		{in: "abcdefghijklmnopqrstuv", want: "abcdefghijklmnop"},
		{in: "", want: ""},
	}
	for _, tc := range cases {
		if got := tenantSlug(tc.in); got != tc.want {
			t.Fatalf("tenantSlug(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHex64AndNormalizeEnforcementModeP54(t *testing.T) {
	validLower := strings.Repeat("a1b2c3d4", 8)
	validUpper := strings.Repeat("ABCDEF09", 8)
	if !hex64(validLower) || !hex64(validUpper) {
		t.Fatal("expected valid 64-char hex strings to pass hex64")
	}
	for _, bad := range []string{
		"",
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		strings.Repeat("a", 63) + "g",
		strings.Repeat("0", 63) + "Z",
	} {
		if hex64(bad) {
			t.Fatalf("hex64(%q) = true, want false", bad)
		}
	}

	if got := normalizeEnforcementMode("log_only"); got != enforcementModeLogOnly {
		t.Fatalf("normalizeEnforcementMode(log_only) = %q, want %q", got, enforcementModeLogOnly)
	}
	if got := normalizeEnforcementMode("  LOG_ONLY  "); got != enforcementModeLogOnly {
		t.Fatalf("normalizeEnforcementMode(trimmed LOG_ONLY) = %q, want %q", got, enforcementModeLogOnly)
	}
	for _, activeInput := range []string{"", "ACTIVE", "active", "unexpected"} {
		if got := normalizeEnforcementMode(activeInput); got != enforcementModeActive {
			t.Fatalf("normalizeEnforcementMode(%q) = %q, want %q", activeInput, got, enforcementModeActive)
		}
	}
}

func TestParseExportMarkerAndCedarStrP54(t *testing.T) {
	stmt := `permit(principal is AgentCore::OAuthUser, action in [AgentCore::Action::"invoke"], resource == AgentCore::Gateway::"arn:aws:bedrock:us-east-1:123456789012:gateway/gw-1");`
	marker := exportMarker("tenant-alpha", stmt)
	tenant, fp, ok := parseExportMarker(marker)
	if !ok {
		t.Fatalf("parseExportMarker(%q) failed", marker)
	}
	if tenant != "tenant-alpha" {
		t.Fatalf("tenant = %q, want %q", tenant, "tenant-alpha")
	}
	if fp != sha256Hex(stmt) {
		t.Fatalf("fingerprint = %q, want %q", fp, sha256Hex(stmt))
	}

	for _, bad := range []string{
		"unrelated description",
		"olivares-export v1 tenant=alpha",
		"olivares-export v1 tenant=alpha sha256=not-a-hex-digest",
	} {
		if _, _, ok := parseExportMarker(bad); ok {
			t.Fatalf("expected parseExportMarker(%q) to return ok=false", bad)
		}
	}

	got := cedarStr(`a\b"c`)
	want := `"a\\b\"c"`
	if got != want {
		t.Fatalf("cedarStr() = %q, want %q", got, want)
	}
}
