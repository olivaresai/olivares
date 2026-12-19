// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudemanagedagents

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func boolPtr(b bool) *bool { return &b }

func TestWorkQueueHelpersCoverage(t *testing.T) {
	at := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)

	envTests := []struct {
		name     string
		cfgType  string
		wantSelf bool
	}{
		{name: "self_hosted", cfgType: "self_hosted", wantSelf: true},
		{name: "cloud", cfgType: "cloud", wantSelf: false},
		{name: "empty", cfgType: "", wantSelf: false},
	}
	for _, tc := range envTests {
		t.Run(tc.name, func(t *testing.T) {
			var env Environment
			env.ID = "env_1"
			env.Config.Type = tc.cfgType
			if got := env.selfHosted(); got != tc.wantSelf {
				t.Errorf("selfHosted() = %v, want %v", got, tc.wantSelf)
			}
		})
	}

	edge := environmentEdge(Environment{ID: "env_123"}, "", at)
	if edge.OriginKind != originWorkspace || edge.OriginRef != "workspace" || edge.ResourceKind != kindEnvironment || edge.ResourceRef != "env_123" || edge.Source != model.SignalCMA {
		t.Errorf("unexpected environmentEdge: %+v", edge)
	}

	var emptyItem WorkItem
	if _, ok := workItemEdge(emptyItem, at); ok {
		t.Error("workItemEdge with empty session ID should return ok=false")
	}

	var validItem WorkItem
	validItem.ID = "work_1"
	validItem.EnvironmentID = "env_1"
	validItem.Data.ID = "sess_1"
	wEdge, ok := workItemEdge(validItem, at)
	if !ok {
		t.Fatal("workItemEdge with valid session ID should return ok=true")
	}
	if wEdge.OriginKind != originEnvironment || wEdge.OriginRef != "env_1" || wEdge.ResourceKind != kindManagedAgent || wEdge.ResourceRef != "sess_1" || wEdge.ToolRef != "work_1" || wEdge.Mode != model.ModeReadWrite {
		t.Errorf("unexpected workItemEdge: %+v", wEdge)
	}

	queueTests := []struct {
		name      string
		stats     WorkQueueStats
		threshold int
		wantOK    bool
		wantSev   model.Severity
	}{
		{
			name:      "below threshold emits nothing",
			stats:     WorkQueueStats{Depth: 2, WorkersPolling: 0},
			threshold: 5,
			wantOK:    false,
		},
		{
			name:      "at threshold with workers polling is low severity",
			stats:     WorkQueueStats{Depth: 5, Pending: 1, WorkersPolling: 2},
			threshold: 5,
			wantOK:    true,
			wantSev:   model.SeverityLow,
		},
		{
			name:      "at threshold with zero workers polling is high severity",
			stats:     WorkQueueStats{Depth: 5, Pending: 0, WorkersPolling: 0},
			threshold: 5,
			wantOK:    true,
			wantSev:   model.SeverityHigh,
		},
	}
	for _, tc := range queueTests {
		t.Run(tc.name, func(t *testing.T) {
			f, ok := workQueueFinding("env_1", tc.stats, tc.threshold, at)
			if ok != tc.wantOK {
				t.Fatalf("workQueueFinding ok = %v, want %v", ok, tc.wantOK)
			}
			if tc.wantOK {
				if f.Severity != tc.wantSev || f.Kind != findingPosture || f.SubjectKind != kindEnvironment || f.SubjectRef != "env_1" || f.DetailHash == "" {
					t.Errorf("unexpected finding: %+v", f)
				}
			}
		})
	}
}

func TestEffectiveToolConfigAndOverridesCoverage(t *testing.T) {
	tests := []struct {
		name        string
		def         ToolConfig
		override    *NamedToolConfig
		wantEnabled bool
		wantPolicy  string
	}{
		{
			name:        "nil default enabled means enabled",
			def:         ToolConfig{PermissionPolicy: PermissionPolicy{Type: policyAlwaysAllow}},
			override:    nil,
			wantEnabled: true,
			wantPolicy:  policyAlwaysAllow,
		},
		{
			name:        "explicit false default disabled",
			def:         ToolConfig{Enabled: boolPtr(false), PermissionPolicy: PermissionPolicy{Type: policyAlwaysAsk}},
			override:    nil,
			wantEnabled: false,
			wantPolicy:  policyAlwaysAsk,
		},
		{
			name: "override re-enables and switches policy",
			def:  ToolConfig{Enabled: boolPtr(false), PermissionPolicy: PermissionPolicy{Type: policyAlwaysAsk}},
			override: &NamedToolConfig{
				Name:             "read",
				Enabled:          boolPtr(true),
				PermissionPolicy: PermissionPolicy{Type: policyAlwaysAllow},
			},
			wantEnabled: true,
			wantPolicy:  policyAlwaysAllow,
		},
		{
			name: "override with empty policy inherits default policy",
			def:  ToolConfig{Enabled: boolPtr(true), PermissionPolicy: PermissionPolicy{Type: policyAlwaysAsk}},
			override: &NamedToolConfig{
				Name:    "bash",
				Enabled: boolPtr(false),
			},
			wantEnabled: false,
			wantPolicy:  policyAlwaysAsk,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotEnabled, gotPolicy := effectiveToolConfig(tc.def, tc.override)
			if gotEnabled != tc.wantEnabled || gotPolicy != tc.wantPolicy {
				t.Errorf("effectiveToolConfig() = (%v, %q), want (%v, %q)", gotEnabled, gotPolicy, tc.wantEnabled, tc.wantPolicy)
			}
		})
	}

	if got := overrideIndex(nil); got != nil {
		t.Errorf("overrideIndex(nil) = %v, want nil", got)
	}
	idx := overrideIndex([]NamedToolConfig{
		{Name: "", Enabled: boolPtr(false)},
		{Name: "bash", Enabled: boolPtr(true)},
		{Name: "bash", Enabled: boolPtr(false)},
	})
	if len(idx) != 1 || idx["bash"] == nil || *idx["bash"].Enabled != false {
		t.Errorf("overrideIndex last-entry-wins failed: %+v", idx)
	}
}

func TestAgentToolAndRosterEdgesCoverage(t *testing.T) {
	at := time.Date(2026, 7, 1, 11, 0, 0, 0, time.UTC)

	if got := agentToolEdges(Agent{}, at); got != nil {
		t.Errorf("agentToolEdges with empty agent ID = %v, want nil", got)
	}

	agent := Agent{
		ID: "agent_1",
		Tools: []AgentTool{
			{
				Type:          toolsetBuiltin,
				DefaultConfig: ToolConfig{Enabled: boolPtr(false)},
				Configs: []NamedToolConfig{
					{Name: "read", Enabled: boolPtr(true)},
				},
			},
			{
				Type:          toolsetMCP,
				MCPServerName: "github",
				DefaultConfig: ToolConfig{Enabled: boolPtr(true)},
				Configs: []NamedToolConfig{
					{Name: "list_prs", Enabled: boolPtr(true)},
					{Name: "delete_repo", Enabled: boolPtr(false)},
				},
			},
			{
				Type: toolsetCustom,
				Name: "lookup_ticket",
			},
		},
		Multiagent: &MultiagentRoster{
			Type: "coordinator",
			Agents: []RosterEntry{
				{Type: "self", ID: "agent_1"},
				{Type: "agent", ID: ""},
				{Type: "agent", ID: "agent_sub_1"},
			},
		},
	}

	edges := agentToolEdges(agent, at)
	// Expect: 1 builtin (read) + 1 mcp.server (github) + 1 mcp.tool (github/list_prs) + 1 custom (lookup_ticket) = 4
	if len(edges) != 4 {
		t.Fatalf("agentToolEdges() len = %d, want 4 (%+v)", len(edges), edges)
	}

	roster := rosterEdges(agent, at)
	if len(roster) != 1 || roster[0].ResourceKind != kindAgentDef || roster[0].ResourceRef != "agent_sub_1" {
		t.Errorf("rosterEdges() = %+v, want 1 edge to agent_sub_1", roster)
	}

	f := toolConfirmationFinding("sess_9", 2, at)
	if f.Kind != findingGovernance || f.Severity != model.SeverityLow || f.SubjectKind != kindManagedAgent || f.SubjectRef != "sess_9" {
		t.Errorf("unexpected toolConfirmationFinding: %+v", f)
	}
	pe := permissionPolicyEdge("sess_9", at)
	if pe.OriginKind != originSession || pe.ResourceKind != kindPermPolicy || pe.ResourceRef != policyAlwaysAsk {
		t.Errorf("unexpected permissionPolicyEdge: %+v", pe)
	}
}

func TestParseTimeAndLabelRefCoverage(t *testing.T) {
	if got := parseTime(""); !got.IsZero() {
		t.Errorf("parseTime empty = %v, want zero", got)
	}
	if got := parseTime("not-a-time"); !got.IsZero() {
		t.Errorf("parseTime invalid = %v, want zero", got)
	}
	if got := parseTime("2026-07-01T12:34:56Z"); got.Year() != 2026 || got.Month() != 7 || got.Day() != 1 {
		t.Errorf("parseTime RFC3339 = %v", got)
	}
	if got := parseTime("2026-07-01T12:34:56.123456Z"); got.Nanosecond() != 123456000 {
		t.Errorf("parseTime RFC3339Nano = %v", got)
	}

	if got := labelRef("   ", "fallback"); got != "fallback" {
		t.Errorf("labelRef blank = %q, want fallback", got)
	}
	if got := labelRef("env_1", "fallback"); got != "env_1" {
		t.Errorf("labelRef non-blank = %q, want env_1", got)
	}
}
