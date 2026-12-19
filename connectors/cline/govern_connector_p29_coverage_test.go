// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cline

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

func TestDescriptorAndVariantLabelsP29(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
	if s.variantLabel() != "Cline" || s.prefix() != "cline." {
		t.Fatalf("default variantLabel=%q prefix=%q", s.variantLabel(), s.prefix())
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref": "dev-kilo",
		"variant":   variantKiloCode,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.agentRef != "dev-kilo" || s.variantLabel() != "Kilo Code" || s.prefix() != "kilocode." {
		t.Fatalf("kilocode variant state: ref=%q label=%q prefix=%q", s.agentRef, s.variantLabel(), s.prefix())
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestGatherFullGovernanceAndAgentsMDP29(t *testing.T) {
	root := t.TempDir()
	wsDir := filepath.Join(root, ".vscode")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Place AGENTS.md in workspace parent directory.
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# Agent Rules\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	wsSettings := filepath.Join(wsDir, "settings.json")
	if err := os.WriteFile(wsSettings, []byte(`{
		"kilocode.autoApprove": ["read", "write"],
		"kilocode.apiProvider": "anthropic",
		"kilocode.apiModelId": "claude-`+`sonnet-4-6",
		"kilocode.apiKey": "sk-`+`ant-`+`exposed-in-settings",
		"kilocode.customInstructions": "Always follow repo rules",
		"kilocode.mcpServers": {
			"github": {"url": "https://mcp.github.example"},
			"local-fs": {"command": "npx"},
			"disabled-srv": {"url": "https://disabled.example", "disabled": true}
		},
		"kilocode.allowedTools": ["read_file", "list_files", "read_file"]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	userSettings := filepath.Join(root, "user-settings.json")
	if err := os.WriteFile(userSettings, []byte(`{invalid-json`), 0o600); err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 6, 15, 14, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixedNow }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref":               "kilo-workstation",
		"variant":                 variantKiloCode,
		"workspace_settings_path": wsSettings,
		"user_settings_path":      userSettings,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p29Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}

	// Expected edges: 2 enabled MCP servers + 2 deduplicated allowed tools = 4 edges.
	if len(sink.edges) != 4 {
		t.Fatalf("got %d edges, want 4: %+v", len(sink.edges), sink.edges)
	}
	for _, e := range sink.edges {
		if e.OriginRef != "kilo-workstation" || !e.ObservedAt.Equal(fixedNow) {
			t.Errorf("unexpected edge metadata: %+v", e)
		}
	}

	// Expected findings:
	// 1 invalid user layer + 5 posture (autoApprove, mcp.allowlist, apiKey, customInstructions, telemetry)
	// + 1 inventory + 1 coverage = 8 findings.
	if len(sink.findings) != 8 {
		t.Fatalf("got %d findings, want 8: %+v", len(sink.findings), sink.findings)
	}

	foundInvalid := false
	foundInventory := false
	foundCoverage := false
	for _, f := range sink.findings {
		if f.SubjectRef == "settings.invalid.user" {
			foundInvalid = true
		}
		if f.Kind == "inventory" && strings.Contains(f.Title, "agents_md=true") && strings.Contains(f.Title, "provider=anthropic") {
			foundInventory = true
		}
		if f.Kind == "coverage" && strings.Contains(f.Title, "Kilo Code: no native OTEL") {
			foundCoverage = true
		}
		// Never leak the raw API key in any finding title.
		if strings.Contains(f.Title, "sk-"+"ant-exposed") {
			t.Fatalf("finding title leaked API key: %q", f.Title)
		}
	}
	if !foundInvalid || !foundInventory || !foundCoverage {
		t.Fatalf("missing expected findings: invalid=%v inventory=%v coverage=%v", foundInvalid, foundInventory, foundCoverage)
	}
}

func TestGatherMissingPathsUnpinnedModelAndSinkErrorP29(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"user_settings_path": filepath.Join(t.TempDir(), "does-not-exist.json"),
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p29Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather(missing file): %v", err)
	}
	// Missing file -> unpinned provider/model posture + telemetry posture + inventory + coverage = 4 findings.
	if len(sink.findings) != 4 {
		t.Fatalf("got %d findings, want 4: %+v", len(sink.findings), sink.findings)
	}

	// Sink emit error propagates.
	wantErr := errors.New("sink broken")
	if err := s.Gather(context.Background(), &p29Sink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather(sink err) = %v, want %v", err, wantErr)
	}

	// Helper edge cases.
	if agentsMDPresent("") || agentsMDPresent("settings.json") || agentsMDPresent("/settings.json") {
		t.Error("agentsMDPresent should be false for empty or shallow paths")
	}
	if dirOf("noslash") != "" || dirOf("/a/b/c") != "/a/b" {
		t.Error("dirOf returned unexpected result")
	}
	if firstNonEmpty("", "x", "y") != "x" || firstNonEmpty("", "") != "" {
		t.Error("firstNonEmpty returned unexpected result")
	}
}
