// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p28Sink struct {
	obs []model.Observation
	err error
}

func (s *p28Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

func p28BoolPtr(b bool) *bool    { return &b }
func p28StrPtr(s string) *string { return &s }

func TestStripJSONCAndTrailingCommasP28(t *testing.T) {
	input := `{
		// line comment
		"url": "https://example.com//keep/*not-a-comment*/",
		"escaped": "quote \"// still string\",",
		/* block
		   comment */
		"arr": [1, 2, ],
	}`
	cleaned := stripJSONC([]byte(input))
	var parsed map[string]any
	if err := json.Unmarshal(cleaned, &parsed); err != nil {
		t.Fatalf("stripJSONC output invalid JSON: %v\n%s", err, string(cleaned))
	}
	if parsed["url"] != "https://example.com//keep/*not-a-comment*/" {
		t.Fatalf("url corrupted: %v", parsed["url"])
	}
	if arr, ok := parsed["arr"].([]any); !ok || len(arr) != 2 {
		t.Fatalf("unexpected arr: %#v", parsed["arr"])
	}
}

func TestConfigUnmarshalAndMergeP28(t *testing.T) {
	globalJSONC := `{
		// global settings
		"permission": {
			"edit": "ask",
			"bash": { "git *": "allow", "rm *": "deny" },
		},
		"mcp": {
			"docs": { "type": "local", "command": ["npx", "docs-mcp"], "enabled": true },
			"remote": { "url": "https://mcp.example", "enabled": true },
		},
		"provider": {
			"openai": { "options": { "apiKey": "{env:OPENAI_API_KEY}", "baseURL": "https://api.openai.com" } },
		},
		"mode": {
			"reviewer": { "mode": "primary", "tools": { "read": true } },
		},
		"tools": { "grep": true, "bash": false },
		"experimental": { "openTelemetry": true },
		"autoupdate": "notify",
	}`
	projectJSONC := `{
		"permission": {
			"bash": "deny",
		},
		"mcp": {
			"docs": { "command": "docs-bin", "enabled": true },
			"remote": { "enabled": false },
		},
		"provider": {
			"openai": { "options": { "apiKey": "sk-` + `literal-exposed" }, "models": { "gpt-5": {} } },
		},
		"agent": {
			"reviewer": { "tools": { "write": true } },
			"helper": { "permission": "allow", "tools": { "search": true } },
		},
		"experimental": { "continue_loop_on_deny": true },
		"autoupdate": true,
		"share": "auto",
	}`

	gCfg, err := parseConfig([]byte(globalJSONC))
	if err != nil {
		t.Fatalf("parse global: %v", err)
	}
	pCfg, err := parseConfig([]byte(projectJSONC))
	if err != nil {
		t.Fatalf("parse project: %v", err)
	}

	if gCfg.Autoupdate == nil || gCfg.Autoupdate.Value != "notify" || gCfg.autoupdateEnabled() {
		t.Fatalf("unexpected global autoupdate: %+v", gCfg.Autoupdate)
	}
	if !gCfg.Permission.actionGated("bash") || !gCfg.Permission.actionGated("edit") {
		t.Fatalf("expected global bash and edit to be gated")
	}

	merged := gCfg.merge(pCfg)
	if !merged.otelEnabled() || !merged.continueLoopOnDeny() {
		t.Fatalf("expected merged experimental flags true")
	}
	if !merged.autoupdateEnabled() || merged.autoupdateLabel() != "true" {
		t.Fatalf("unexpected merged autoupdate: enabled=%v label=%q", merged.autoupdateEnabled(), merged.autoupdateLabel())
	}
	if merged.shareMode() != "auto" {
		t.Fatalf("shareMode = %q, want auto", merged.shareMode())
	}
	if !merged.credentialInConfig() {
		t.Fatalf("expected credentialInConfig true after literal apiKey overlay")
	}
	if gCfg.credentialInConfig() {
		t.Fatalf("expected global {env:...} token not to trigger credentialInConfig")
	}

	mcps := merged.enabledMCPServers()
	if len(mcps) != 1 || mcps["docs"] != "docs-bin" {
		t.Fatalf("unexpected enabledMCPServers: %+v", mcps)
	}
	wantTools := []string{"grep", "read", "search", "write"}
	if got := merged.enabledTools(); !reflect.DeepEqual(got, wantTools) {
		t.Fatalf("enabledTools = %v, want %v", got, wantTools)
	}
	if got := merged.blanketAllowSubjects(); !reflect.DeepEqual(got, []string{"agent.helper"}) {
		t.Fatalf("blanketAllowSubjects = %v", got)
	}
}

func TestConfigGovernanceQueriesP28(t *testing.T) {
	empty := config{}
	if empty.primaryAgentName() != "build" {
		t.Errorf("empty primaryAgentName = %q, want build", empty.primaryAgentName())
	}
	if !empty.hasPermissiveDefault() || empty.permissionMode() != "permissive-default" {
		t.Errorf("empty permissionMode = %q", empty.permissionMode())
	}
	if empty.shareMode() != "manual" || empty.autoupdateLabel() != "unset" {
		t.Errorf("unexpected empty defaults: share=%q autoupdate=%q", empty.shareMode(), empty.autoupdateLabel())
	}

	planOnly := config{DefaultAgent: p28StrPtr("plan")}
	if planOnly.permissionMode() != "object" || planOnly.hasPermissiveDefault() {
		t.Errorf("expected plan default permission to be object-gated")
	}

	scalarAllow := config{
		Permission: &permissionConfig{Set: true, Scalar: "allow"},
		Agent: map[string]agentConfig{
			"build":   {Mode: p28StrPtr("primary")},
			"custom1": {Mode: p28StrPtr("subagent")},
			"off":     {Disable: p28BoolPtr(true)},
		},
	}
	if scalarAllow.permissionMode() != "allow" || scalarAllow.Permission.actionGated("bash") {
		t.Errorf("unexpected scalar allow posture")
	}
	if got := scalarAllow.blanketAllowSubjects(); !reflect.DeepEqual(got, []string{"top-level"}) {
		t.Errorf("blanketAllowSubjects = %v", got)
	}
	if got := scalarAllow.customAgents(); !reflect.DeepEqual(got, []string{"custom1"}) {
		t.Errorf("customAgents = %v, want [custom1]", got)
	}

	if !isUnresolvedToken("{env:FOO}") || !isUnresolvedToken("{file:/etc/key}") || isUnresolvedToken("plain-key") {
		t.Errorf("unexpected isUnresolvedToken results")
	}
	if !isBuiltinAgent("plan") || !isBuiltinAgent("compaction") || isBuiltinAgent("custom-agent") {
		t.Errorf("unexpected isBuiltinAgent results")
	}
	if got := compactStrings([]string{" a ", "", "  ", "b"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("compactStrings = %v", got)
	}
}

func TestSourceLifecycleAndGatherP28(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "global.jsonc")
	projectPath := filepath.Join(dir, "project.jsonc")
	if err := os.WriteFile(globalPath, []byte(`{"permission":"ask","mcp":{"srv":{"url":"https://mcp.example"}}}`), 0o600); err != nil {
		t.Fatalf("write global: %v", err)
	}
	if err := os.WriteFile(projectPath, []byte(`{invalid-json`), 0o600); err != nil {
		t.Fatalf("write project: %v", err)
	}

	s := New()
	s.now = func() time.Time { return time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC) }
	if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeSource {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref":           "opencode-ci",
		"global_config_path":  globalPath,
		"project_config_path": projectPath,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p28Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) == 0 {
		t.Fatalf("expected observations from Gather")
	}

	// Sink error propagation.
	if err := s.Gather(context.Background(), &p28Sink{err: errors.New("sink err")}); err == nil {
		t.Fatalf("expected sink error propagation")
	}

	// Missing optional files are benign (no error).
	sMissing := New()
	_ = sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"global_config_path": filepath.Join(dir, "absent.json"),
	}})
	if err := sMissing.Gather(context.Background(), &p28Sink{}); err != nil {
		t.Fatalf("Gather with missing file: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
