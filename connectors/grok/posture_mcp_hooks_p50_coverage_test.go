// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package grok

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestProfileFindingAllProfilesAndUnknownP50(t *testing.T) {
	at := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	s := New()

	known := perfilesConocidos()
	wantKnown := []string{"devbox", "off", "read-only", "strict", "workspace"}
	if !slices.Equal(known, wantKnown) {
		t.Fatalf("perfilesConocidos = %v, want %v", known, wantKnown)
	}

	cases := []struct {
		name     string
		profile  string
		wantSev  model.Severity
		wantText string
	}{
		{"empty default", "", model.SeverityInfo, "does not set [sandbox] profile"},
		{"off high", "OFF", model.SeverityHigh, "network ALLOWED"},
		{"workspace medium", "workspace", model.SeverityMedium, "network ALLOWED"},
		{"devbox medium", "devbox", model.SeverityMedium, "network ALLOWED"},
		{"read-only info", "read-only", model.SeverityInfo, "network BLOCKED"},
		{"strict info", "strict", model.SeverityInfo, "network BLOCKED"},
		{"unrecognized medium", "custom-mode", model.SeverityMedium, "Unrecognized Grok Build sandbox profile"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := s.profileFinding(tc.profile, at)
			if f.Severity != tc.wantSev || !strings.Contains(f.Title, tc.wantText) || !f.OccurredAt.Equal(at) {
				t.Fatalf("profileFinding(%q) = %+v, want sev=%q text=%q", tc.profile, f, tc.wantSev, tc.wantText)
			}
		})
	}
}

func TestEnforcementFindingAllStatesP50(t *testing.T) {
	at := time.Date(2026, 7, 20, 9, 0, 0, 0, time.UTC)
	s := New()

	var withProfile grokConfig
	withProfile.Sandbox.Profile = "strict"
	enforced := s.enforcementFinding(withProfile, configRead, at)
	if enforced.Severity != model.SeverityInfo || !strings.Contains(enforced.Title, "ENFORCED") {
		t.Fatalf("enforced finding = %+v", enforced)
	}

	noProfile := s.enforcementFinding(grokConfig{}, configRead, at)
	if noProfile.Severity != model.SeverityMedium || !strings.Contains(noProfile.Title, "does NOT set [sandbox] profile") {
		t.Fatalf("no-profile finding = %+v", noProfile)
	}

	unreadable := s.enforcementFinding(grokConfig{}, configUnreadable, at)
	if unreadable.Severity != model.SeverityMedium || !strings.Contains(unreadable.Title, "could NOT be read") {
		t.Fatalf("unreadable finding = %+v", unreadable)
	}

	absent := s.enforcementFinding(grokConfig{}, configAbsent, at)
	if absent.Severity != model.SeverityMedium || !strings.Contains(absent.Title, "NOT enforced") {
		t.Fatalf("absent finding = %+v", absent)
	}
}

func TestDisabledHooksReaderAndFindingP50(t *testing.T) {
	at := time.Date(2026, 7, 20, 10, 0, 0, 0, time.UTC)
	dir := t.TempDir()

	// Absent file.
	s := &Source{agentRef: "grok-1", disabledHooksPath: filepath.Join(dir, "missing")}
	names, st := s.disabledHooks()
	if st != configAbsent || len(names) != 0 {
		t.Fatalf("absent disabledHooks = (%v, %v), want empty/configAbsent", names, st)
	}
	fAbsent := s.disabledHooksFinding(names, st, at)
	if fAbsent.Severity != model.SeverityInfo || !strings.Contains(fAbsent.Title, "There is no") {
		t.Fatalf("absent disabledHooksFinding = %+v", fAbsent)
	}

	// File with comments, blank lines, and unsorted hook names.
	hooksPath := filepath.Join(dir, "disabled-hooks")
	if err := os.WriteFile(hooksPath, []byte("# comment\n\n  zeta-hook  \nalpha-hook\n# another\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.disabledHooksPath = hooksPath
	names, st = s.disabledHooks()
	if st != configRead || !slices.Equal(names, []string{"alpha-hook", "zeta-hook"}) {
		t.Fatalf("disabledHooks = (%v, %v), want [alpha-hook zeta-hook]/configRead", names, st)
	}
	fDisabled := s.disabledHooksFinding(names, st, at)
	if fDisabled.Severity != model.SeverityHigh || !strings.Contains(fDisabled.Title, "alpha-hook, zeta-hook") {
		t.Fatalf("disabledHooksFinding(non-empty) = %+v", fDisabled)
	}

	// Empty-list read vs unreadable.
	fEmpty := s.disabledHooksFinding(nil, configRead, at)
	if fEmpty.Severity != model.SeverityInfo || !strings.Contains(fEmpty.Title, "disables no hooks") {
		t.Fatalf("disabledHooksFinding(empty read) = %+v", fEmpty)
	}
	fUnreadable := s.disabledHooksFinding(nil, configUnreadable, at)
	if fUnreadable.Severity != model.SeverityMedium || !strings.Contains(fUnreadable.Title, "could NOT be read") {
		t.Fatalf("disabledHooksFinding(unreadable) = %+v", fUnreadable)
	}
}

func TestMCPFindingsAndSortedNamesP50(t *testing.T) {
	at := time.Date(2026, 7, 20, 11, 0, 0, 0, time.UTC)
	s := New()

	gotNames := sortedNames(map[string]struct{}{"zeta": {}, " ": {}, "alpha": {}})
	if !slices.Equal(gotNames, []string{"alpha", "zeta"}) {
		t.Fatalf("sortedNames = %v, want [alpha zeta]", gotNames)
	}

	cfg := grokConfig{MCPServers: map[string]struct{}{"docs": {}, "git": {}}}
	req := grokConfig{MCPServers: map[string]struct{}{"git": {}}}
	out := s.mcpFindings(cfg, configRead, req, configRead, at)
	if len(out) != 3 {
		t.Fatalf("len(mcpFindings) = %d, want 3", len(out))
	}
	if !strings.Contains(out[0].Title, "docs, git") || out[0].Severity != model.SeverityInfo {
		t.Fatalf("unexpected user MCP finding: %+v", out[0])
	}
	if !strings.Contains(out[1].Title, "PINNED") || out[1].Severity != model.SeverityInfo {
		t.Fatalf("unexpected pinned MCP finding: %+v", out[1])
	}

	unreadableOut := s.mcpFindings(grokConfig{}, configUnreadable, grokConfig{}, configUnreadable, at)
	if unreadableOut[0].Severity != model.SeverityMedium || unreadableOut[1].Severity != model.SeverityMedium {
		t.Fatalf("unreadable MCP findings must be Medium: %+v", unreadableOut)
	}
}

func TestReadTOMLAndExpandHomeP50(t *testing.T) {
	if got, err := expandHome("/etc/grok/requirements.toml"); err != nil || got != "/etc/grok/requirements.toml" {
		t.Fatalf("expandHome(abs) = (%q, %v)", got, err)
	}

	dir := t.TempDir()
	validPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(validPath, []byte("[sandbox]\nprofile = \" strict \"\n[mcp_servers.docs]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	badPath := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(badPath, []byte("[sandbox\nprofile = bad"), 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Source{configPath: validPath, requirementsPath: badPath}
	cfg, st, err := s.readConfig()
	if err != nil || st != configRead || cfg.Sandbox.Profile != "strict" {
		t.Fatalf("readConfig(valid) = (%+v, %v, %v)", cfg, st, err)
	}
	if _, ok := cfg.MCPServers["docs"]; !ok {
		t.Fatalf("expected docs in MCPServers, got %+v", cfg.MCPServers)
	}

	_, reqSt, err := s.readRequirements()
	if err != nil || reqSt != configUnreadable {
		t.Fatalf("readRequirements(malformed) = (%v, %v), want configUnreadable/nil", reqSt, err)
	}

	desc := s.Descriptor()
	if desc.Name != Name || len(desc.ConfigFields) == 0 {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
}
