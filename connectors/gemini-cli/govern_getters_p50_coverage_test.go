// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package geminicli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func boolPtrP50(v bool) *bool { return &v }

func TestSettingsGettersNilAndPopulatedP50(t *testing.T) {
	var empty settings
	if getDisableYolo(empty) != nil || getTelemetryEnabled(empty) != nil || getLogPrompts(empty) != nil || getUsageStats(empty) != nil {
		t.Fatal("nil sub-structs must return nil bool pointers")
	}
	if getTelemetryTarget(empty) != "" || getEnforcedAuth(empty) != "" || getSelectedAuth(empty) != "" || getApprovalMode(empty) != "" {
		t.Fatal("nil sub-structs must return empty strings")
	}
	if getToolsCore(empty) != nil || getToolsAllowed(empty) != nil || getMCPAllowed(empty) != nil {
		t.Fatal("nil sub-structs must return nil slices")
	}

	full := settings{
		Security: &securityCfg{
			DisableYoloMode: boolPtrP50(true),
			Auth:            &authCfg{EnforcedType: "vertex-ai", SelectedType: "oauth-personal"},
		},
		Telemetry: &telemetryCfg{
			Enabled:    boolPtrP50(true),
			Target:     "local",
			LogPrompts: boolPtrP50(false),
		},
		Privacy: &privacyCfg{UsageStatisticsEnabled: boolPtrP50(false)},
		General: &generalCfg{DefaultApprovalMode: "plan"},
		Tools:   &toolsCfg{Core: []string{"read_file"}, Allowed: []string{"grep"}},
		MCP:     &mcpCfg{Allowed: []string{"corp-mcp"}},
	}

	if v := getDisableYolo(full); v == nil || !*v {
		t.Fatalf("getDisableYolo = %v, want true", v)
	}
	if v := getTelemetryEnabled(full); v == nil || !*v {
		t.Fatalf("getTelemetryEnabled = %v, want true", v)
	}
	if v := getLogPrompts(full); v == nil || *v {
		t.Fatalf("getLogPrompts = %v, want false", v)
	}
	if v := getUsageStats(full); v == nil || *v {
		t.Fatalf("getUsageStats = %v, want false", v)
	}
	if getTelemetryTarget(full) != "local" || getEnforcedAuth(full) != "vertex-ai" || getSelectedAuth(full) != "oauth-personal" || getApprovalMode(full) != "plan" {
		t.Fatal("populated string getters mismatch")
	}
	if !slices.Equal(getToolsCore(full), []string{"read_file"}) || !slices.Equal(getToolsAllowed(full), []string{"grep"}) || !slices.Equal(getMCPAllowed(full), []string{"corp-mcp"}) {
		t.Fatal("populated slice getters mismatch")
	}
}

func TestAllowedToolsUnionDedupAndSortP50(t *testing.T) {
	s := New()
	ls := layers{
		{
			scope:   scopeUser,
			present: true,
			s: settings{
				Tools: &toolsCfg{
					Core:    []string{"  shell ", "read_file", "", "   "},
					Allowed: []string{"read_file", "grep", "shell"},
				},
			},
		},
	}
	got := s.allowedTools(ls)
	want := []string{"grep", "read_file", "shell"}
	if !slices.Equal(got, want) {
		t.Fatalf("allowedTools = %v, want %v", got, want)
	}
}

func TestCoverageAndInventoryFindingsP50(t *testing.T) {
	fixed := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	s := &Source{agentRef: "host-a", now: func() time.Time { return fixed }}

	// Telemetry off -> Medium.
	off := s.coverageFinding(layers{{scope: scopeUser, present: true, s: settings{}}})
	if off.Severity != model.SeverityMedium || !strings.Contains(off.Title, "telemetry off") || !off.OccurredAt.Equal(fixed) {
		t.Fatalf("unexpected telemetry-off coverage finding: %+v", off)
	}

	// Telemetry on + target=gcp -> Low.
	gcpLayers := layers{{
		scope:   scopeSystem,
		present: true,
		s:       settings{Telemetry: &telemetryCfg{Enabled: boolPtrP50(true), Target: "gcp"}},
	}}
	gcp := s.coverageFinding(gcpLayers)
	if gcp.Severity != model.SeverityLow || !strings.Contains(gcp.Title, "Google Cloud") {
		t.Fatalf("unexpected gcp coverage finding: %+v", gcp)
	}

	// Telemetry on + target=local -> Info.
	localLayers := layers{{
		scope:   scopeSystem,
		present: true,
		s: settings{
			Telemetry:  &telemetryCfg{Enabled: boolPtrP50(true), Target: "local"},
			General:    &generalCfg{DefaultApprovalMode: "plan"},
			Security:   &securityCfg{Auth: &authCfg{EnforcedType: "vertex-ai", SelectedType: "vertex-ai"}},
			MCPServers: map[string]mcpServerCfg{"docs": {URL: "https://mcp.example"}},
		},
	}}
	loc := s.coverageFinding(localLayers)
	if loc.Severity != model.SeverityInfo || !strings.Contains(loc.Title, "telemetry local") {
		t.Fatalf("unexpected local coverage finding: %+v", loc)
	}

	inv := s.inventoryFinding(localLayers)
	if inv.Kind != "inventory" || inv.Severity != model.SeverityInfo || inv.SubjectRef != "host-a" {
		t.Fatalf("unexpected inventory finding: %+v", inv)
	}
	for _, sub := range []string{"auth=vertex-ai", "enforced=vertex-ai", "approval=plan", "mcp_servers=1", "system_layer=true"} {
		if !strings.Contains(inv.Title, sub) {
			t.Errorf("inventory title %q missing %q", inv.Title, sub)
		}
	}
}

func TestPolicyPresenceFindingP50(t *testing.T) {
	fixed := time.Date(2026, 7, 15, 13, 0, 0, 0, time.UTC)

	// Empty path -> ok=false.
	sEmpty := &Source{agentRef: "host-a", adminPolicy: "", now: func() time.Time { return fixed }}
	if _, ok := sEmpty.policyPresenceFinding(); ok {
		t.Fatal("empty adminPolicy must return ok=false")
	}

	// Missing directory -> ok=false.
	sMissing := &Source{agentRef: "host-a", adminPolicy: filepath.Join(t.TempDir(), "missing"), now: func() time.Time { return fixed }}
	if _, ok := sMissing.policyPresenceFinding(); ok {
		t.Fatal("missing adminPolicy dir must return ok=false")
	}

	// Regular file (not a dir) -> ok=false.
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sFile := &Source{agentRef: "host-a", adminPolicy: filePath, now: func() time.Time { return fixed }}
	if _, ok := sFile.policyPresenceFinding(); ok {
		t.Fatal("non-directory adminPolicy must return ok=false")
	}

	// Existing empty dir -> Low finding.
	emptyDir := t.TempDir()
	sEmptyDir := &Source{agentRef: "host-a", adminPolicy: emptyDir, now: func() time.Time { return fixed }}
	f, ok := sEmptyDir.policyPresenceFinding()
	if !ok || f.Severity != model.SeverityLow || !strings.Contains(f.Title, "empty") {
		t.Fatalf("empty adminPolicy dir = (%+v, %v), want Low empty finding", f, ok)
	}

	// Dir with .toml rule file -> Info finding.
	if err := os.WriteFile(filepath.Join(emptyDir, "rules.toml"), []byte("# rule\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f2, ok := sEmptyDir.policyPresenceFinding()
	if !ok || f2.Severity != model.SeverityInfo {
		t.Fatalf("populated adminPolicy dir = (%+v, %v), want Info finding", f2, ok)
	}
}
