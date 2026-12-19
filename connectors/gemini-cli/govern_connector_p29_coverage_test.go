// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package geminicli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p29Sink struct {
	findings []model.FindingReport
	edges    []model.EdgeObservation
	err      error
}

func (p *p29Sink) Emit(_ context.Context, obs model.Observation) error {
	if p.err != nil {
		return p.err
	}
	switch v := obs.(type) {
	case model.FindingReport:
		p.findings = append(p.findings, v)
	case model.EdgeObservation:
		p.edges = append(p.edges, v)
	}
	return nil
}

func TestDescriptorAndLifecycleP29(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref":               "fleet-host-1",
		"system_settings_path":    "/tmp/sys.json",
		"system_defaults_path":    "/tmp/defaults.json",
		"user_settings_path":      "/tmp/user.json",
		"workspace_settings_path": "/tmp/ws.json",
		"admin_policy_dir":        "/tmp/policies",
		"user_policy_dir":         "/tmp/user-policies",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.agentRef != "fleet-host-1" || s.systemPath != "/tmp/sys.json" || s.userPolicy != "/tmp/user-policies" {
		t.Fatalf("unexpected Open fields: ref=%q sys=%q userPolicy=%q", s.agentRef, s.systemPath, s.userPolicy)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestGatherLockedDownAndPolicyEngineP29(t *testing.T) {
	dir := t.TempDir()
	sysPath := filepath.Join(dir, "system-settings.json")
	userPath := filepath.Join(dir, "user-settings.json")
	policyDir := filepath.Join(dir, "policies")
	if err := os.MkdirAll(policyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(policyDir, "01-deny-shell.toml"), []byte("[[rule]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Hardened system settings: YOLO disabled, telemetry on/local, logPrompts=false,
	// privacy usage stats disabled, auth pinned, tool & MCP allowlists set.
	if err := os.WriteFile(sysPath, []byte(`{
		"security": {
			"disableYoloMode": true,
			"auth": {
				"enforcedType": "vertex-ai",
				"selectedType": "vertex-ai"
			}
		},
		"telemetry": {
			"enabled": true,
			"target": "local",
			"logPrompts": false
		},
		"privacy": {
			"usageStatisticsEnabled": false
		},
		"general": {
			"defaultApprovalMode": "default"
		},
		"tools": {
			"core": ["read_file", "grep"],
			"allowed": ["grep", "list_dir"]
		},
		"mcp": {
			"allowed": ["internal-docs"]
		},
		"mcpServers": {
			"internal-docs": {"url": "https://mcp.internal.example"}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Invalid user layer should emit an invalidLayerFinding without aborting Gather.
	if err := os.WriteFile(userPath, []byte(`{bad json`), 0o600); err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 6, 15, 16, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixedNow }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref":            "hardened-dev",
		"system_settings_path": sysPath,
		"system_defaults_path": filepath.Join(dir, "missing-defaults.json"),
		"user_settings_path":   userPath,
		"admin_policy_dir":     policyDir,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p29Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}

	// Edges: 1 MCP server + 3 deduplicated tools (grep, list_dir, read_file) = 4 edges.
	if len(sink.edges) != 4 {
		t.Fatalf("got %d edges, want 4: %+v", len(sink.edges), sink.edges)
	}

	// Findings: 1 invalid user layer + 0 posture gaps + 1 inventory + 1 coverage (info/local) + 1 policy engine (active) = 4.
	if len(sink.findings) != 4 {
		t.Fatalf("got %d findings, want 4: %+v", len(sink.findings), sink.findings)
	}

	var sawInvalid, sawInventory, sawCoverage, sawPolicy bool
	for _, f := range sink.findings {
		if !f.OccurredAt.Equal(fixedNow) {
			t.Errorf("finding OccurredAt = %v, want %v", f.OccurredAt, fixedNow)
		}
		switch {
		case f.SubjectRef == "settings.invalid.user":
			sawInvalid = true
		case f.Kind == "inventory" && strings.Contains(f.Title, "telemetry=on/local") && strings.Contains(f.Title, "system_layer=true"):
			sawInventory = true
		case f.Kind == "coverage" && f.Severity == model.SeverityInfo:
			sawCoverage = true
		case f.SubjectKind == subjectPolicy && f.Severity == model.SeverityInfo && strings.Contains(f.Title, "1 rule file(s)"):
			sawPolicy = true
		}
	}
	if !sawInvalid || !sawInventory || !sawCoverage || !sawPolicy {
		t.Fatalf("missing expected findings: invalid=%v inventory=%v coverage=%v policy=%v",
			sawInvalid, sawInventory, sawCoverage, sawPolicy)
	}
}

func TestGatherGapsGCPTelemetryAndEmptyPolicyDirP29(t *testing.T) {
	dir := t.TempDir()
	wsPath := filepath.Join(dir, "ws-settings.json")
	emptyPolicyDir := filepath.Join(dir, "empty-policies")
	if err := os.MkdirAll(emptyPolicyDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Workspace enables telemetry to GCP with default logPrompts (true) and auto_edit approval mode.
	if err := os.WriteFile(wsPath, []byte(`{
		"telemetry": {
			"enabled": true,
			"target": "gcp"
		},
		"general": {
			"defaultApprovalMode": "auto_edit"
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"system_settings_path":    filepath.Join(dir, "missing-sys.json"),
		"system_defaults_path":    filepath.Join(dir, "missing-def.json"),
		"workspace_settings_path": wsPath,
		"admin_policy_dir":        emptyPolicyDir,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p29Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}

	byRef := make(map[string]model.FindingReport)
	for _, f := range sink.findings {
		byRef[f.SubjectRef] = f
	}
	for _, wantRef := range []string{
		"system_settings",
		"security.disableYoloMode",
		"telemetry.logPrompts",
		"general.defaultApprovalMode",
		"tools.allowlist",
		"mcp.allowed",
		"security.auth.enforcedType",
		"privacy.usageStatisticsEnabled",
		"policy_engine",
	} {
		if _, ok := byRef[wantRef]; !ok {
			t.Errorf("expected finding with SubjectRef=%q, not found", wantRef)
		}
	}
	if byRef["policy_engine"].Severity != model.SeverityLow {
		t.Errorf("empty policy_engine severity = %q, want low", byRef["policy_engine"].Severity)
	}

	// Coverage finding should be Low for target=gcp.
	foundGCPCoverage := false
	for _, f := range sink.findings {
		if f.Kind == "coverage" && f.Severity == model.SeverityLow && strings.Contains(f.Title, "Google Cloud") {
			foundGCPCoverage = true
		}
	}
	if !foundGCPCoverage {
		t.Fatalf("expected Low severity GCP coverage finding in %+v", sink.findings)
	}

	// Sink error propagation.
	wantErr := errors.New("sink failure")
	if err := s.Gather(context.Background(), &p29Sink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather(sink err) = %v, want %v", err, wantErr)
	}
}

func TestGovernHelpersP29(t *testing.T) {
	if got := boolState(false, false, ""); !strings.Contains(got, "unset") {
		t.Errorf("boolState(unset) = %q", got)
	}
	if got := boolState(true, true, "system"); got != "true at scope system" {
		t.Errorf("boolState(set) = %q", got)
	}
	if got := logPromptsState(false, false, ""); !strings.Contains(got, "runtime default true") {
		t.Errorf("logPromptsState(unset) = %q", got)
	}
	if got := logPromptsState(true, false, "system"); got != "false at scope system" {
		t.Errorf("logPromptsState(set) = %q", got)
	}
	if got := telState(false, "gcp"); got != "off" {
		t.Errorf("telState(off) = %q", got)
	}
	if got := telState(true, ""); got != "on/local" {
		t.Errorf("telState(default) = %q", got)
	}
	if got := telState(true, "gcp"); got != "on/gcp" {
		t.Errorf("telState(gcp) = %q", got)
	}
	if firstNonEmpty("", "a", "b") != "a" || firstNonEmpty("", "") != "" {
		t.Error("firstNonEmpty mismatch")
	}

	// Policy presence returns false when adminPolicy is empty or absent.
	sEmpty := New()
	sEmpty.adminPolicy = ""
	if _, ok := sEmpty.policyPresenceFinding(); ok {
		t.Error("policyPresenceFinding(empty) = true, want false")
	}
	sMissing := New()
	sMissing.adminPolicy = filepath.Join(t.TempDir(), "nonexistent")
	if _, ok := sMissing.policyPresenceFinding(); ok {
		t.Error("policyPresenceFinding(missing) = true, want false")
	}
}
