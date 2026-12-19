// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeappsgateway

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestHasCatchAllPolicyAndTelemetrySensitiveSignalsP51(t *testing.T) {
	if hasCatchAllPolicy(gatewayYAML{}) {
		t.Fatal("empty gateway should not have catch-all policy")
	}
	scopedOnly := gatewayYAML{
		Managed: &managedBlock{
			Policies: []managedPolicy{
				{Match: policyMatch{EmailDomain: "example.com"}},
				{Match: policyMatch{Groups: stringList{"eng"}}},
			},
		},
	}
	if hasCatchAllPolicy(scopedOnly) {
		t.Fatal("scoped-only policies should not count as catch-all")
	}
	withCatchAll := gatewayYAML{
		Managed: &managedBlock{
			Policies: []managedPolicy{
				{Match: policyMatch{Groups: stringList{"eng"}}},
				{Match: policyMatch{}},
			},
		},
	}
	if !hasCatchAllPolicy(withCatchAll) {
		t.Fatal("expected catch-all policy to be detected")
	}

	if telemetryCarriesSensitiveSignals(gatewayYAML{}) {
		t.Fatal("empty telemetry should not carry sensitive signals")
	}
	metricsOnly := gatewayYAML{
		Telemetry: telemetrySection{
			ForwardTo: []telemetryDestination{{URL: "http://127.0.0.1:4318", Metrics: true}},
		},
	}
	if telemetryCarriesSensitiveSignals(metricsOnly) {
		t.Fatal("metrics-only telemetry should not carry sensitive signals")
	}
	withLogs := gatewayYAML{
		Telemetry: telemetrySection{
			ForwardTo: []telemetryDestination{{URL: "http://127.0.0.1:4318", Logs: true}},
		},
	}
	if !telemetryCarriesSensitiveSignals(withLogs) {
		t.Fatal("logs-enabled telemetry should carry sensitive signals")
	}
	withTraces := gatewayYAML{
		Telemetry: telemetrySection{
			ForwardTo: []telemetryDestination{{URL: "http://127.0.0.1:4318", Traces: true}},
		},
	}
	if !telemetryCarriesSensitiveSignals(withTraces) {
		t.Fatal("traces-enabled telemetry should carry sensitive signals")
	}
}

func TestLiteralSecretFieldsAndPostgresURLP51(t *testing.T) {
	if isLiteralSecret("") || isLiteralSecret("   ") {
		t.Fatal("empty value should not be a literal secret")
	}
	if isLiteralSecret("${OIDC_CLIENT_SECRET}") {
		t.Fatal("env placeholder should not be a literal secret")
	}
	if !isLiteralSecret("plaintext-secret") {
		t.Fatal("plaintext value should be a literal secret")
	}

	if postgresURLHasLiteralPassword("") || postgresURLHasLiteralPassword("${PG_URL}") {
		t.Fatal("empty or placeholder postgres URL should not report literal password")
	}
	if postgresURLHasLiteralPassword("postgres://user@db.internal:5432/gw") {
		t.Fatal("postgres URL without password should not report literal password")
	}
	if postgresURLHasLiteralPassword("postgres://user:${PG_PASS}@db.internal:5432/gw") {
		t.Fatal("postgres URL with placeholder password should not report literal password")
	}
	if !postgresURLHasLiteralPassword("postgres://user:hardcoded@db.internal:5432/gw") {
		t.Fatal("postgres URL with literal password should be detected")
	}

	var gw gatewayYAML
	gw.OIDC.ClientSecret = "literal-oidc"
	gw.Session.JWTSecret = stringList{"${JWT_A}", "literal-jwt"}
	gw.Store.PostgresURL = "postgres://u:p@localhost:5432/db"
	gw.Store.Password = "literal-store-pass"

	got := literalSecretFields(gw)
	want := []string{
		"oidc.client_secret",
		"session.jwt_secret[1]",
		"store.password",
		"store.postgres_url.password",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("literalSecretFields = %v, want %v", got, want)
	}
}

func TestVersionHelpersAndHasAnthropicAWSP51(t *testing.T) {
	if hasAnthropicAWS(gatewayYAML{Upstreams: []upstream{{Provider: "direct", Name: "main"}}}) {
		t.Fatal("non-anthropicAws upstream should return false")
	}
	if !hasAnthropicAWS(gatewayYAML{Upstreams: []upstream{{Provider: " AnthropicAWS "}}}) {
		t.Fatal("case-insensitive provider match should return true")
	}
	if !hasAnthropicAWS(gatewayYAML{Upstreams: []upstream{{Name: "anthropicAws"}}}) {
		t.Fatal("name match should return true")
	}

	if got := normalizeVersion("gateway 2.1.197.4-rc1"); got != "2.1.197" {
		t.Fatalf("normalizeVersion = %q, want 2.1.197", got)
	}
	if got := normalizeVersion("dev-build"); got != "" {
		t.Fatalf("normalizeVersion(dev-build) = %q, want empty", got)
	}
	if got := compareDottedVersions("2.1.197", "2.1.198"); got != -1 {
		t.Fatalf("compareDottedVersions(2.1.197, 2.1.198) = %d, want -1", got)
	}
	if got := compareDottedVersions("2.1.198", "2.1.198"); got != 0 {
		t.Fatalf("compareDottedVersions(2.1.198, 2.1.198) = %d, want 0", got)
	}
	if got := compareDottedVersions("2.2.0", "2.1.198"); got != 1 {
		t.Fatalf("compareDottedVersions(2.2.0, 2.1.198) = %d, want 1", got)
	}

	awsGW := gatewayYAML{Upstreams: []upstream{{Provider: "anthropicAws"}}}
	if !versionBelowMinApplies(awsGW, "2.1.197") {
		t.Fatal("expected versionBelowMinApplies true for 2.1.197 with anthropicAws")
	}
	if versionBelowMinApplies(awsGW, "2.1.198") {
		t.Fatal("expected versionBelowMinApplies false for 2.1.198")
	}
	if versionBelowMinApplies(gatewayYAML{}, "2.1.197") {
		t.Fatal("expected versionBelowMinApplies false without anthropicAws")
	}
}

func TestPolicyDriftFindingsAndStringListYAMLUnmarshalingP51(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	dir := t.TempDir()

	if _, err := policyDriftFindings(gatewayYAML{}, filepath.Join(dir, "missing.json"), "gw:1", now); err == nil {
		t.Fatal("expected error for missing declared settings path")
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := policyDriftFindings(gatewayYAML{}, badPath, "gw:1", now); err == nil {
		t.Fatal("expected error for invalid JSON declared settings")
	}

	declPath := filepath.Join(dir, "declared.json")
	if err := os.WriteFile(declPath, []byte(`{"b_key":true,"a_key":"strict"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	gw := gatewayYAML{
		Managed: &managedBlock{
			Policies: []managedPolicy{
				{CLI: map[string]any{"a_key": "strict", "b_key": true}},
				{Settings: map[string]any{"a_key": "loose"}},
			},
		},
	}
	findings, err := policyDriftFindings(gw, declPath, "gw:1", now)
	if err != nil {
		t.Fatalf("policyDriftFindings error = %v", err)
	}
	if len(findings) != 1 || !strings.Contains(findings[0].Title, "a_key, b_key") {
		t.Fatalf("unexpected drift findings: %+v", findings)
	}

	var sl stringList
	if err := yaml.Unmarshal([]byte(`""`), &sl); err != nil || sl != nil {
		t.Fatalf("empty scalar stringList = (%v, %v), want (nil, nil)", sl, err)
	}
	if err := yaml.Unmarshal([]byte(`"single"`), &sl); err != nil || !reflect.DeepEqual([]string(sl), []string{"single"}) {
		t.Fatalf("scalar stringList = (%v, %v), want ([single], nil)", sl, err)
	}
	if err := yaml.Unmarshal([]byte(`["one", "", "two"]`), &sl); err != nil || !reflect.DeepEqual([]string(sl), []string{"one", "two"}) {
		t.Fatalf("sequence stringList = (%v, %v), want ([one two], nil)", sl, err)
	}
	if err := yaml.Unmarshal([]byte(`{k: v}`), &sl); err == nil {
		t.Fatal("expected error when unmarshaling mapping into stringList")
	}
	if err := yaml.Unmarshal([]byte(`[{nested: map}]`), &sl); err == nil {
		t.Fatal("expected error when unmarshaling non-scalar sequence item into stringList")
	}
}
