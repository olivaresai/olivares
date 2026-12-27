// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

// openCodeSessionMCPToolCall is the toolCall OpenCode 1.19.6 sent in session/request_permission
// for a call to the tool connection_request of an HTTP MCP server named olivares, recorded
// from the real program under the build agent's rules of «Edit files and run commands»
// (LaunchEnv): the tool's key as the title, kind "other", no input, no location, and the
// model's own call id.
func openCodeSessionMCPToolCall(title string) map[string]any {
	return map[string]any{
		"toolCallId": "call_lab_1", "title": title, "kind": "other", "status": "pending",
		"locations": []any{}, "rawInput": map[string]any{},
	}
}

// A permission request for a tool of the session MCP server names that tool to the
// authority, from what OpenCode builds for the call: its title. Anything that is not that
// shape names no tool, and so stays «another tool».
func TestOpenCodeSessionMCPToolRequestNamesTheTool(t *testing.T) {
	if got := openCodeApprovalForFacts(t, openCodeSessionMCPToolCall("olivares_connection_request")).SessionTool; got != "connection_request" {
		t.Fatalf("SessionTool = %q, want connection_request (OpenCode's title is <server>_<tool>)", got)
	}
	if got := openCodeApprovalForFacts(t, openCodeSessionMCPToolCall("olivares_connections_list")).SessionTool; got != "connections_list" {
		t.Fatalf("SessionTool = %q, want connections_list", got)
	}
	for name, call := range map[string]map[string]any{
		"a tool of another server":   openCodeSessionMCPToolCall("github_create_issue"),
		"a built-in tool":            {"toolCallId": "call_lab_2", "title": "webfetch", "kind": "other"},
		"the server's name alone":    openCodeSessionMCPToolCall("olivares_"),
		"a title that is not a name": openCodeSessionMCPToolCall("olivares_connection request; rm -rf ."),
		"a read":                     {"toolCallId": "call_lab_3", "title": "olivares_connections_list", "kind": "read"},
		"an execute":                 {"toolCallId": "call_lab_4", "title": "olivares_connection_exec", "kind": "execute", "rawInput": map[string]any{"command": "ls"}},
		"other with a path":          {"toolCallId": "call_lab_5", "title": "olivares_connection_query", "kind": "other", "locations": []any{map[string]any{"path": "/workspace/fixture"}}},
		"an upper-case title":        openCodeSessionMCPToolCall("olivares_Connection_request"),
	} {
		if got := openCodeApprovalForFacts(t, call).SessionTool; got != "" {
			t.Errorf("%s: SessionTool = %q, want none", name, got)
		}
	}
}

// Gemini CLI's call id names the tool only when the session MCP server is the only one the
// CLI can start (launchOwnMCPOnly); the title, which the CLI builds from the arguments, is
// never read. A name the CLI cut short names no tool. No other agent's request was measured,
// so none names a tool.
func TestACPSessionToolOfEachAgent(t *testing.T) {
	gemini := acpToolCall{ToolCallID: "mcp_olivares_connection_exec__mcp_olivares_connection_exec_1792146617881_0", Kind: "other", title: "connection_exec(connection: build-01, command: ls)"}
	if got := acpSessionTool(providerDriverGemini, gemini, true); got != "connection_exec" {
		t.Fatalf("Gemini CLI with its own server only: SessionTool = %q, want connection_exec", got)
	}
	if got := acpSessionTool(providerDriverGemini, gemini, false); got != "" {
		t.Fatalf("Gemini CLI that may start another server: SessionTool = %q, want none", got)
	}
	cut := acpToolCall{ToolCallID: "mcp_olivares_a_very_long_tool_name...ng_tool_name_ending__mcp_olivares_x_1_0", Kind: "other"}
	if got := acpSessionTool(providerDriverGemini, cut, true); got != "" {
		t.Fatalf("a tool name Gemini CLI cut short: SessionTool = %q, want none", got)
	}
	opencode := acpToolCall{ToolCallID: "call_1", Kind: "other", title: "olivares_connection_request"}
	for _, driver := range []string{providerDriverGrok, providerDriverCursor, providerDriverAntigravity, providerDriverCodex, providerDriverClaude, "mistral-vibe"} {
		if got := acpSessionTool(driver, opencode, true); got != "" {
			t.Errorf("%s: SessionTool = %q from a request shape nobody measured for it, want none", driver, got)
		}
	}
}

// OpenCode 2 asks for a whole program, not for the tool it calls, so the rules of «Edit files
// and run commands» name this edition's connection tools and nothing else of the session MCP
// server. Every other preset, OpenCode 1 (whose request names the tool) and an edition with no
// connection tool get no such rule.
func TestOpenCode2RulesNameTheSessionsConnectionTools(t *testing.T) {
	saved := SessionConnectionToolNames
	t.Cleanup(func() { SessionConnectionToolNames = saved })
	connections := func() []string { return []string{"connections_list", "connection_request", "Connection Request"} }
	for _, tc := range []struct {
		name, version, preset string
		edition               func() []string
		want                  map[string]string
	}{
		{"edits and commands", "opencode v2.6.6", PresetEditsAndCommands, connections,
			map[string]string{"olivares_connections_list": "allow", "olivares_connection_request": "allow"}},
		{"ask", "opencode v2.6.6", PresetAsk, connections, map[string]string{}},
		{"edits only", "opencode v2.6.6", PresetEditsOnly, connections, map[string]string{}},
		{"read only", "opencode v2.6.6", PresetReadOnly, connections, map[string]string{}},
		{"OpenCode 1", "1.19.6", PresetEditsAndCommands, connections, map[string]string{}},
		{"no connection in the edition", "opencode v2.6.6", PresetEditsAndCommands, nil, map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			SessionConnectionToolNames = tc.edition
			var cfg struct {
				Agent struct {
					Build struct {
						Permission map[string]any `json:"permission"`
					} `json:"build"`
				} `json:"agent"`
			}
			env := openCodeDriver{}.LaunchEnv(DriverLaunch{ToolVersion: tc.version, Preset: tc.preset})
			for _, v := range env {
				if v.Name == envOpenCodeConfigContent {
					if err := json.Unmarshal([]byte(v.Value), &cfg); err != nil {
						t.Fatal(err)
					}
				}
			}
			rules := cfg.Agent.Build.Permission
			if rules["*"] == nil || rules["*"] == "allow" {
				t.Fatalf("the rule for every other tool = %v, want one that does not allow", rules["*"])
			}
			got := map[string]string{}
			for key, rule := range rules {
				if strings.HasPrefix(key, sessionMCPServerName) {
					got[key], _ = rule.(string)
				}
			}
			if !maps.Equal(got, tc.want) {
				t.Fatalf("rules of the session MCP server = %v, want %v", got, tc.want)
			}
		})
	}
}

// «Edit files and run commands» runs the connection tools of this edition without asking,
// as Claude Code names them, and every other tool of the session MCP server stays refused.
// With no connection tool (Community) its rules are the built-in tools alone.
func TestEditsAndCommandsRunsTheSessionsConnectionTools(t *testing.T) {
	saved := SessionConnectionToolNames
	t.Cleanup(func() { SessionConnectionToolNames = saved })

	SessionConnectionToolNames = nil
	if got := editsAndCommandsAllowedTools(); !slices.Equal(got, builtinEditsAndCommandsTools) {
		t.Fatalf("with no connection tool the rules are %v, want the built-in tools alone %v", got, builtinEditsAndCommandsTools)
	}
	if IsSessionConnectionTool("connection_request") {
		t.Fatal("a connection tool was known with no connection tool in the edition")
	}

	SessionConnectionToolNames = func() []string {
		// A name that is not a tool name of the session MCP server never becomes a rule.
		return []string{"connections_list", "connection_request", " connection_request ", "", "Connection Request", "connection_request,Bash"}
	}
	got := editsAndCommandsAllowedTools()
	want := append(slices.Clone(builtinEditsAndCommandsTools), "mcp__olivares__connections_list", "mcp__olivares__connection_request")
	if !slices.Equal(got, want) {
		t.Fatalf("rules = %v, want %v", got, want)
	}
	for _, rule := range got {
		if strings.HasPrefix(rule, "mcp__") && !strings.HasPrefix(rule, "mcp__olivares__connection") {
			t.Fatalf("rule %q opens a tool of the session MCP server that is not a connection tool", rule)
		}
	}
	if !IsSessionConnectionTool("connection_request") || IsSessionConnectionTool("olivares_work_command") || IsSessionConnectionTool("") {
		t.Fatal("IsSessionConnectionTool does not follow the edition's connection tools")
	}
	// What the launch hands Claude Code for it.
	p := CreateRunParams{}
	if err := applyEditsAndCommands(&p); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.AllowedTools, want) || p.PermissionMode != permModeDontAsk || !p.TemplateBuiltin {
		t.Fatalf("launch = mode %q builtin %v tools %v, want dontAsk under %v", p.PermissionMode, p.TemplateBuiltin, p.AllowedTools, want)
	}
}
