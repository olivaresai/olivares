// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codexmanagedconfig

import (
	"reflect"
	"testing"
)

func boolPtrP54(v bool) *bool { return &v }

func intPtrP54(v int) *int { return &v }

func TestExporterValueP54(t *testing.T) {
	if got := exporterValue("   ", "https://collector.example/v1/logs", ""); got != nil {
		t.Fatalf("blank exporter = %#v, want nil", got)
	}
	if got := exporterValue(OTELExporterNone, "", ""); got != OTELExporterNone {
		t.Fatalf("none exporter = %#v, want %q", got, OTELExporterNone)
	}
	if got := exporterValue(OTELExporterStatsig, "", ""); got != OTELExporterStatsig {
		t.Fatalf("statsig exporter = %#v, want %q", got, OTELExporterStatsig)
	}
	if got := exporterValue(OTELExporterOTLPHTTP, "", ""); got != nil {
		t.Fatalf("struct exporter without endpoint = %#v, want nil", got)
	}

	gotDefault := exporterValue(OTELExporterOTLPHTTP, "https://collector.example/v1/logs", "")
	wantDefault := map[string]any{
		OTELExporterOTLPHTTP: map[string]any{
			"endpoint": "https://collector.example/v1/logs",
			"protocol": OTELProtocolBinary,
		},
	}
	if !reflect.DeepEqual(gotDefault, wantDefault) {
		t.Fatalf("otlp-http default protocol = %#v, want %#v", gotDefault, wantDefault)
	}

	gotJSON := exporterValue(OTELExporterOTLPGRPC, "https://collector.example:4317", OTELProtocolJSON)
	wantJSON := map[string]any{
		OTELExporterOTLPGRPC: map[string]any{
			"endpoint": "https://collector.example:4317",
			"protocol": OTELProtocolJSON,
		},
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("otlp-grpc json protocol = %#v, want %#v", gotJSON, wantJSON)
	}
}

func TestOtelToMapP54(t *testing.T) {
	empty := otelToMap(OTELConfig{})
	if len(empty) != 0 {
		t.Fatalf("empty otelToMap = %#v, want empty", empty)
	}

	m := otelToMap(OTELConfig{
		Environment:     "prod",
		LogUserPrompt:   boolPtrP54(false),
		Endpoint:        "https://otel.example/v1/logs",
		MetricsExporter: OTELExporterStatsig,
		TraceExporter:   OTELExporterOTLPGRPC,
		Protocol:        OTELProtocolJSON,
	})
	if m["environment"] != "prod" || m["log_user_prompt"] != false {
		t.Fatalf("unexpected scalar fields in otelToMap: %#v", m)
	}
	if m["metrics_exporter"] != OTELExporterStatsig {
		t.Fatalf("metrics_exporter = %#v, want %q", m["metrics_exporter"], OTELExporterStatsig)
	}
	wantLogs := map[string]any{
		OTELExporterOTLPHTTP: map[string]any{
			"endpoint": "https://otel.example/v1/logs",
			"protocol": OTELProtocolJSON,
		},
	}
	if !reflect.DeepEqual(m["exporter"], wantLogs) {
		t.Fatalf("defaulted logs exporter = %#v, want %#v", m["exporter"], wantLogs)
	}
	if m["trace_exporter"] == nil {
		t.Fatal("expected trace_exporter to be populated")
	}
}

func TestNetworkToMapAndMCPServersToMapP54(t *testing.T) {
	netMap := networkToMap(NetworkConfig{
		Enabled:                   boolPtrP54(true),
		AllowedDomains:            []string{"api.example.com"},
		DeniedDomains:             []string{"bad.example.com"},
		ManagedAllowedDomainsOnly: true,
		HTTPPort:                  intPtrP54(8080),
		SocksPort:                 intPtrP54(1080),
		UnixSockets:               []string{"/run/z.sock", "/run/a.sock"},
		AllowLocalBinding:         boolPtrP54(false),
	})
	if netMap["enabled"] != true || netMap["managed_allowed_domains_only"] != true || netMap["allow_local_binding"] != false {
		t.Fatalf("unexpected network bool fields: %#v", netMap)
	}
	if netMap["http_port"] != 8080 || netMap["socks_port"] != 1080 {
		t.Fatalf("unexpected network ports: %#v", netMap)
	}
	if !reflect.DeepEqual(netMap["unix_sockets"], []any{"/run/a.sock", "/run/z.sock"}) {
		t.Fatalf("unix_sockets not sorted: %#v", netMap["unix_sockets"])
	}

	if emptyLockdown := mcpServersToMap([]MCPServer{}); len(emptyLockdown) != 0 {
		t.Fatalf("empty lockdown mcpServersToMap = %#v, want empty map", emptyLockdown)
	}

	mcpMap := mcpServersToMap([]MCPServer{
		{Name: "   ", Command: "/bin/ignored"},
		{Name: "matcher-only", Command: "/bin/ignored", MatcherForm: true},
		{Name: "local-tool", Command: "/usr/local/bin/tool"},
		{Name: "remote-tool", URL: "https://mcp.example.com/sse"},
	})
	if len(mcpMap) != 2 {
		t.Fatalf("mcpServersToMap len = %d, want 2: %#v", len(mcpMap), mcpMap)
	}
	wantLocal := map[string]any{"identity": map[string]any{"command": "/usr/local/bin/tool"}}
	wantRemote := map[string]any{"identity": map[string]any{"url": "https://mcp.example.com/sse"}}
	if !reflect.DeepEqual(mcpMap["local-tool"], wantLocal) || !reflect.DeepEqual(mcpMap["remote-tool"], wantRemote) {
		t.Fatalf("unexpected mcpServersToMap entries: %#v", mcpMap)
	}
}

func TestRequirementsToMapAndManagedConfigToMapP54(t *testing.T) {
	emptySearch := []string{}
	emptyMCP := []MCPServer{}
	profiles := map[string]bool{" default ": true, "untrusted": false}

	reqMap := requirementsToMap(Requirements{
		AllowedApprovalPolicies:              []string{ApprovalOnRequest},
		AllowedSandboxModes:                  []string{SandboxWorkspaceWrite},
		AllowedWebSearchModes:                &emptySearch,
		AllowedPermissionProfiles:            &profiles,
		EnforceResidency:                     "us",
		WindowsAllowedSandboxImplementations: []string{"unelevated", "elevated"},
		RemoteSandboxConfigs: []RemoteSandboxConfig{
			{HostnamePatterns: []string{"b.example", "a.example"}, AllowedSandboxModes: []string{SandboxReadOnly}},
		},
		AllowRemoteControl:     boolPtrP54(false),
		AllowAppshots:          boolPtrP54(false),
		AllowLockedComputerUse: boolPtrP54(false),
		AllowManagedHooksOnly:  true,
		DefaultPermissions:     ":workspace",
		DenyRead:               []string{"~/.ssh"},
		AllowedMCPServers:      &emptyMCP,
		Marketplaces: &MarketplacesRequirement{
			RestrictToAllowedSources: true,
			AllowedSources: map[string]MarketplaceSource{
				"corp": {Source: "git", URL: "https://git.example.com/plugins.git", Ref: "main"},
			},
		},
		PrefixRules: []PrefixRule{
			{
				Pattern:       []PatternToken{{Token: "rm"}, {AnyOf: []string{"-rf", "-fr"}}},
				Decision:      "forbidden",
				Justification: "block recursive delete",
			},
		},
	})

	if !reflect.DeepEqual(reqMap["allowed_web_search_modes"], []any{}) {
		t.Fatalf("expected empty lockdown slice for allowed_web_search_modes, got %#v", reqMap["allowed_web_search_modes"])
	}
	if !reflect.DeepEqual(reqMap["mcp_servers"], map[string]any{}) {
		t.Fatalf("expected empty lockdown map for mcp_servers, got %#v", reqMap["mcp_servers"])
	}
	if reqMap["allow_managed_hooks_only"] != true || reqMap["enforce_residency"] != "us" {
		t.Fatalf("unexpected requirement scalar fields: %#v", reqMap)
	}
	if _, ok := reqMap["marketplaces"]; !ok {
		t.Fatal("expected marketplaces block in requirementsToMap")
	}
	if _, ok := reqMap["rules"]; !ok {
		t.Fatal("expected rules block in requirementsToMap")
	}

	cfgMap := managedConfigToMap(ManagedConfig{
		ApprovalPolicy: ApprovalOnRequest,
		SandboxMode:    SandboxWorkspaceWrite,
		WebSearch:      WebSearchCached,
		NetworkAccess:  boolPtrP54(false),
		WritableRoots:  []string{"/workspace"},
		OTEL:           &OTELConfig{Exporter: OTELExporterNone},
	})
	if cfgMap["approval_policy"] != ApprovalOnRequest || cfgMap["sandbox_mode"] != SandboxWorkspaceWrite || cfgMap["web_search"] != WebSearchCached {
		t.Fatalf("unexpected managedConfigToMap scalars: %#v", cfgMap)
	}
	sb, ok := cfgMap["sandbox_workspace_write"].(map[string]any)
	if !ok || sb["network_access"] != false {
		t.Fatalf("unexpected sandbox_workspace_write: %#v", cfgMap["sandbox_workspace_write"])
	}
}
