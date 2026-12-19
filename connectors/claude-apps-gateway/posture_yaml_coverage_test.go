// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeappsgateway

import (
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestLoadConfigCoverage(t *testing.T) {
	tests := []struct {
		name         string
		settings     map[string]string
		wantErr      bool
		wantEndpoint string
		wantConfig   string
		wantAudit    string
	}{
		{
			name:     "empty fails",
			settings: map[string]string{},
			wantErr:  true,
		},
		{
			name: "endpoint trims trailing slashes",
			settings: map[string]string{
				cfgEndpoint: "  https://gw.example.test///  ",
			},
			wantEndpoint: "https://gw.example.test",
		},
		{
			name: "config and audit paths trimmed",
			settings: map[string]string{
				cfgConfigPath:   " /etc/gw/gateway.yaml ",
				cfgAuditLogPath: " /var/log/gw/audit.jsonl ",
			},
			wantConfig: "/etc/gw/gateway.yaml",
			wantAudit:  "/var/log/gw/audit.jsonl",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(sdk.Config{Settings: tc.settings})
			if tc.wantErr {
				if err == nil {
					t.Fatal("loadConfig() expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("loadConfig() unexpected error: %v", err)
			}
			if got.endpoint != tc.wantEndpoint || got.configPath != tc.wantConfig || got.auditLogPath != tc.wantAudit {
				t.Errorf("loadConfig() = %+v, want endpoint=%q config=%q audit=%q", got, tc.wantEndpoint, tc.wantConfig, tc.wantAudit)
			}
		})
	}
}

func TestGatewayYAMLStringListAndHelpersCoverage(t *testing.T) {
	t.Run("scalar and sequence stringList forms", func(t *testing.T) {
		raw := []byte(`
oidc:
  allowed_email_domains: example.com
  allowed_groups:
    - eng
    - ""
    - sec
session:
  jwt_secret: ""
`)
		gw, err := parseGatewayYAML(raw)
		if err != nil {
			t.Fatalf("parseGatewayYAML() error: %v", err)
		}
		if !reflect.DeepEqual([]string(gw.OIDC.AllowedEmailDomains), []string{"example.com"}) {
			t.Errorf("AllowedEmailDomains = %v, want [example.com]", gw.OIDC.AllowedEmailDomains)
		}
		if !reflect.DeepEqual([]string(gw.OIDC.AllowedGroups), []string{"eng", "sec"}) {
			t.Errorf("AllowedGroups = %v, want [eng sec]", gw.OIDC.AllowedGroups)
		}
		if len(gw.Session.JWTSecret) != 0 {
			t.Errorf("JWTSecret = %v, want empty", gw.Session.JWTSecret)
		}
		if !gw.usePKCE() {
			t.Errorf("usePKCE() default = false, want true")
		}
		if gw.ttlHours() != 1 {
			t.Errorf("ttlHours() default = %d, want 1", gw.ttlHours())
		}
	})

	t.Run("invalid stringList shapes return error", func(t *testing.T) {
		invalidCases := []string{
			"oidc:\n  allowed_email_domains:\n    nested: true\n",
			"oidc:\n  allowed_groups:\n    - nested: bad\n",
		}
		for _, raw := range invalidCases {
			if _, err := parseGatewayYAML([]byte(raw)); err == nil {
				t.Errorf("parseGatewayYAML(%q) expected error, got nil", raw)
			}
		}
	})

	t.Run("managedPolicy helpers", func(t *testing.T) {
		pSettings := managedPolicy{Settings: map[string]any{"a": 1}}
		if !pSettings.usesSettingsAlias() || !pSettings.isCatchAll() {
			t.Errorf("pSettings flags = (alias=%v, catchAll=%v), want (true, true)", pSettings.usesSettingsAlias(), pSettings.isCatchAll())
		}
		if got := pSettings.effectiveCLI(); got["a"] != 1 {
			t.Errorf("effectiveCLI() = %v, want a=1", got)
		}

		pCLI := managedPolicy{
			Match:    policyMatch{EmailDomain: "example.com"},
			CLI:      map[string]any{"b": 2},
			Settings: map[string]any{"a": 1},
		}
		if pCLI.isCatchAll() {
			t.Errorf("pCLI.isCatchAll() = true, want false")
		}
		if got := pCLI.effectiveCLI(); got["b"] != 2 {
			t.Errorf("effectiveCLI() should prefer CLI over Settings, got %v", got)
		}
	})
}

func TestLiteralSecretAndVersionHelpersCoverage(t *testing.T) {
	t.Run("isLiteralSecret", func(t *testing.T) {
		tests := []struct {
			in   string
			want bool
		}{
			{in: "", want: false},
			{in: "   ", want: false},
			{in: "${ENV_VAR}", want: false},
			{in: "  ${ENV_VAR}  ", want: false},
			{in: "${UNCLOSED", want: true},
			{in: "plaintext-secret", want: true},
		}
		for _, tc := range tests {
			if got := isLiteralSecret(tc.in); got != tc.want {
				t.Errorf("isLiteralSecret(%q) = %v, want %v", tc.in, got, tc.want)
			}
		}
	})

	t.Run("postgresURLHasLiteralPassword", func(t *testing.T) {
		tests := []struct {
			raw  string
			want bool
		}{
			{raw: "", want: false},
			{raw: "${POSTGRES_URL}", want: false},
			{raw: "postgres://user@db.example.test/app", want: false},
			{raw: "postgres://user:${DB_PASS}@db.example.test/app", want: false},
			{raw: "postgres://user:inlinepass@db.example.test/app", want: true},
		}
		for _, tc := range tests {
			if got := postgresURLHasLiteralPassword(tc.raw); got != tc.want {
				t.Errorf("postgresURLHasLiteralPassword(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		}
	})

	t.Run("version helpers", func(t *testing.T) {
		if got := normalizeVersion("gateway 2.1.197-rc1"); got != "2.1.197" {
			t.Errorf("normalizeVersion = %q, want 2.1.197", got)
		}
		if got := normalizeVersion("no-version"); got != "" {
			t.Errorf("normalizeVersion(no-version) = %q, want empty", got)
		}
		if compareDottedVersions("2.1.197", "2.1.198") >= 0 {
			t.Errorf("expected 2.1.197 < 2.1.198")
		}
		if compareDottedVersions("2.1.198", "2.1.198") != 0 {
			t.Errorf("expected 2.1.198 == 2.1.198")
		}
		if compareDottedVersions("2.2.0", "2.1.198") <= 0 {
			t.Errorf("expected 2.2.0 > 2.1.198")
		}

		gwAWS := gatewayYAML{Upstreams: []upstream{{Provider: "anthropicAws"}}}
		if !versionBelowMinApplies(gwAWS, "2.1.100") {
			t.Errorf("expected versionBelowMinApplies true for 2.1.100 with anthropicAws")
		}
		if versionBelowMinApplies(gwAWS, "2.1.198") {
			t.Errorf("expected versionBelowMinApplies false for 2.1.198")
		}
		if versionBelowMinApplies(gatewayYAML{}, "2.1.100") {
			t.Errorf("expected versionBelowMinApplies false without anthropicAws upstream")
		}
	})

	t.Run("normalizeMap and jsonEqual", func(t *testing.T) {
		if got := normalizeMap(nil); len(got) != 0 {
			t.Errorf("normalizeMap(nil) = %v, want empty map", got)
		}
		if !jsonEqual(map[string]any{"a": 1, "b": "x"}, map[string]any{"b": "x", "a": 1}) {
			t.Errorf("jsonEqual should treat equivalent maps as equal")
		}
		if jsonEqual(map[string]any{"a": 1}, map[string]any{"a": 2}) {
			t.Errorf("jsonEqual should treat distinct maps as unequal")
		}
	})
}

func TestPostureFindingsHardenedVsFindingsCoverage(t *testing.T) {
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	pkceTrue := true
	failClosed := true
	ttl := 8

	hardened := gatewayYAML{
		Telemetry:   telemetrySection{ForwardTo: []telemetryDestination{{URL: "https://otlp.example.test", Metrics: true}}},
		Admin:       &adminBlock{},
		Enforcement: enforcement{FailClosedOnError: &failClosed},
		Managed:     &managedBlock{Policies: []managedPolicy{{CLI: map[string]any{"strict": true}}}},
	}
	hardened.OIDC.AllowedEmailDomains = stringList{"example.com"}
	hardened.OIDC.UsePKCE = &pkceTrue
	hardened.Session.TTLHours = &ttl

	findings, err := postureFindings(hardened, config{}, "gw-ref", "2.1.200", at)
	if err != nil {
		t.Fatalf("postureFindings(hardened) error: %v", err)
	}
	if len(findings) != 0 {
		t.Errorf("postureFindings(hardened) = %d findings, want 0", len(findings))
	}

	pkceFalse := false
	longTTL := 24
	noisy := hardened
	noisy.OIDC.AllowedEmailDomains = stringList{"a.example.com", "b.example.com"}
	noisy.OIDC.UsePKCE = &pkceFalse
	noisy.Session.TTLHours = &longTTL
	noisy.Telemetry.ForwardTo = []telemetryDestination{{URL: "https://otlp.example.test", Traces: true}}
	noisy.Enforcement.FailClosedOnError = nil

	got, err := postureFindings(noisy, config{}, "gw-ref", "", at)
	if err != nil {
		t.Fatalf("postureFindings(noisy) error: %v", err)
	}
	kinds := map[string]model.Severity{}
	for _, f := range got {
		kinds[f.Kind] = f.Severity
	}
	wantKinds := []string{
		"gateway_spend_fail_open",
		"gateway_single_issuer_multidomain",
		"gateway_long_session_ttl",
		"gateway_pkce_disabled",
		"gateway_sensitive_signals",
	}
	for _, k := range wantKinds {
		if _, ok := kinds[k]; !ok {
			t.Errorf("expected finding kind %q in %v", k, kinds)
		}
	}
}
