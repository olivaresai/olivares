// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codexmanagedconfig

import (
	"reflect"
	"strings"
	"testing"
)

func TestValidateEnumListAndPermissionProfilesVersionLineP51(t *testing.T) {
	known := func(s string) bool { return s == "read-only" || s == "workspace-write" }
	if got := validateEnumList("allowed_sandbox_modes", []string{"read-only", " workspace-write "}, known, "read-only|workspace-write"); len(got) != 0 {
		t.Fatalf("expected 0 issues for valid enums, got %v", got)
	}
	issues := validateEnumList("allowed_sandbox_modes", []string{"read-only", "bad-mode", "other"}, known, "read-only|workspace-write")
	if len(issues) != 2 {
		t.Fatalf("expected 2 issues for unknown enums, got %d: %v", len(issues), issues)
	}

	line := permissionProfilesVersionLine()
	if line.Scope != "permission-profiles-version" || !strings.Contains(line.Note, MinPermissionProfilesCodexVersion) {
		t.Fatalf("unexpected permissionProfilesVersionLine: %+v", line)
	}
}

func TestOtelEndpointAndSlotFieldHelpersP51(t *testing.T) {
	if got := otelEndpoint(nil); got != "" {
		t.Fatalf("otelEndpoint(nil) = %q, want empty", got)
	}
	if got := findEndpoint("not-a-map"); got != "" {
		t.Fatalf("findEndpoint(string) = %q, want empty", got)
	}

	otelMap := map[string]any{
		"environment": "  prod  ",
		"non_string":  42,
		"exporter": map[string]any{
			"otlp-http": map[string]any{
				"endpoint": "  http://127.0.0.1:4318/v1/logs  ",
				"protocol": " json ",
			},
		},
		"trace_exporter": map[string]any{
			"otlp-grpc": map[string]any{
				"endpoint": "http://127.0.0.1:4317",
			},
		},
		"metrics_exporter": "none",
	}

	if got := stringFromMap(otelMap, "environment"); got != "prod" {
		t.Fatalf("stringFromMap(environment) = %q, want prod", got)
	}
	if got := stringFromMap(otelMap, "non_string"); got != "" {
		t.Fatalf("stringFromMap(non_string) = %q, want empty", got)
	}
	if got := otelEndpoint(otelMap); got != "http://127.0.0.1:4318/v1/logs" {
		t.Fatalf("otelEndpoint = %q, want exporter endpoint first", got)
	}
	if got := otelSlotEndpoint(otelMap, "exporter"); got != "http://127.0.0.1:4318/v1/logs" {
		t.Fatalf("otelSlotEndpoint(exporter) = %q", got)
	}
	if got := otelSlotProtocol(otelMap, "exporter"); got != "json" {
		t.Fatalf("otelSlotProtocol(exporter) = %q, want json", got)
	}
	if got := otelSlotEndpoint(otelMap, "trace_exporter"); got != "http://127.0.0.1:4317" {
		t.Fatalf("otelSlotEndpoint(trace_exporter) = %q", got)
	}
	if got := otelSlotEndpoint(otelMap, "metrics_exporter"); got != "" {
		t.Fatalf("otelSlotEndpoint(bare string) = %q, want empty", got)
	}
}

func TestWireConvertersP51(t *testing.T) {
	if got := (requirementsWire{}).windowsSandboxImplementations(); got != nil {
		t.Fatalf("nil windows should return nil, got %v", got)
	}
	w := requirementsWire{
		Windows: &windowsWire{AllowedSandboxImplementations: []string{"elevated"}},
	}
	if got := w.windowsSandboxImplementations(); !reflect.DeepEqual(got, []string{"elevated"}) {
		t.Fatalf("windowsSandboxImplementations = %v, want [elevated]", got)
	}

	remotes := remoteSandboxConfigsFromWire([]remoteSandboxConfigWire{
		{HostnamePatterns: []string{"*.example.com"}, AllowedSandboxModes: []string{"read-only"}},
	})
	if len(remotes) != 1 || !reflect.DeepEqual(remotes[0].HostnamePatterns, []string{"*.example.com"}) {
		t.Fatalf("remoteSandboxConfigsFromWire = %+v", remotes)
	}

	if got := prefixRulesFromWire(nil); got != nil {
		t.Fatalf("prefixRulesFromWire(nil) = %v, want nil", got)
	}
	rules := prefixRulesFromWire(&rulesWire{
		PrefixRules: []prefixRuleWire{
			{
				Pattern:       []patternTokenWire{{Token: " git "}, {AnyOf: []string{"push", "force"}}},
				Decision:      " forbidden ",
				Justification: " no direct push ",
			},
		},
	})
	if len(rules) != 1 || rules[0].Decision != "forbidden" || rules[0].Justification != "no direct push" || rules[0].Pattern[0].Token != "git" {
		t.Fatalf("prefixRulesFromWire = %+v", rules)
	}

	if got := networkFromWire(nil); got.ManagedAllowedDomainsOnly || got.Enabled != nil {
		t.Fatalf("networkFromWire(nil) = %+v", got)
	}
	yes := true
	port := 8080
	netCfg := networkFromWire(&expNetworkWire{
		Enabled:                   &yes,
		AllowedDomains:            []string{"api.example.com"},
		ManagedAllowedDomainsOnly: &yes,
		HTTPPort:                  &port,
	})
	if !netCfg.ManagedAllowedDomainsOnly || netCfg.Enabled == nil || !*netCfg.Enabled || netCfg.HTTPPort == nil || *netCfg.HTTPPort != 8080 {
		t.Fatalf("networkFromWire = %+v", netCfg)
	}
}

func TestValidateManagedConfigStructVariantExportersP51(t *testing.T) {
	if got := ValidateManagedConfigTOML([]byte("   ")); len(got) != 1 {
		t.Fatalf("empty managed_config should yield 1 issue, got %v", got)
	}
	if got := ValidateManagedConfigTOML([]byte("[otel\nbroken")); len(got) != 1 {
		t.Fatalf("malformed TOML should yield 1 issue, got %v", got)
	}

	missingEndpoint := []byte(`
[otel]
exporter = "otlp-http"
trace_exporter = "otlp-grpc"
`)
	issues := ValidateManagedConfigTOML(missingEndpoint)
	if len(issues) != 2 {
		t.Fatalf("expected 2 missing-endpoint issues, got %d: %v", len(issues), issues)
	}

	badProto := []byte(`
[otel.exporter.otlp-http]
endpoint = "http://127.0.0.1:4318/v1/logs"
protocol = "xml"
`)
	protoIssues := ValidateManagedConfigTOML(badProto)
	if len(protoIssues) != 1 || !strings.Contains(protoIssues[0], "protocol") {
		t.Fatalf("expected 1 invalid protocol issue, got %v", protoIssues)
	}

	valid := []byte(`
approval_policy = "on-request"
sandbox_mode = "workspace-write"
web_search = "cached"
[otel.exporter.otlp-http]
endpoint = "http://127.0.0.1:4318/v1/logs"
protocol = "binary"
`)
	if got := ValidateManagedConfigTOML(valid); len(got) != 0 {
		t.Fatalf("expected 0 issues for valid managed_config, got %v", got)
	}
}
