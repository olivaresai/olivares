// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// qwenCodeDriver is Qwen Code's driver key, spelled here so these tests build on the code
// before the fix and fail there by behavior.
const qwenCodeDriver = "qwen-code"

// qwenSessionMCPToolRequest is the permission request Qwen Code 0.28.4 builds for a call to
// a tool of an MCP server (acpAgent's approve, read from the published package): the
// options of an "mcp" confirmation, kind read for a tool the server marks read-only and
// other otherwise, the call's arguments as rawInput, its JSON as the title, no location,
// and the name the CLI registered the tool under, mcp__<server>__<tool>, in _meta.toolName.
// The call id is the model's.
func qwenSessionMCPToolRequest(sessionID, kind, toolName string, args map[string]any) map[string]any {
	return map[string]any{
		"sessionId": sessionID,
		"options": []any{
			map[string]any{"optionId": "proceed_always_project", "name": "Always Allow in project: " + toolName, "kind": acpPermissionAllowAlways},
			map[string]any{"optionId": "proceed_always_user", "name": "Always Allow for user: " + toolName, "kind": acpPermissionAllowAlways},
			map[string]any{"optionId": "proceed_once", "name": "Allow", "kind": acpPermissionAllowOnce},
			map[string]any{"optionId": "cancel", "name": "Reject", "kind": acpPermissionRejectOnce},
		},
		"toolCall": map[string]any{
			"toolCallId": "call_olivares_mcp_1", "status": "pending", "title": "{}", "content": []any{},
			"locations": []any{}, "kind": kind, "rawInput": args, "_meta": map[string]any{"toolName": toolName},
		},
	}
}

func qwenPeerWithSession(t *testing.T, sessionID string, ownMCPOnly bool, approve func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error)) *openCodePeer {
	t.Helper()
	m := registryAgentsMeasured(t)[qwenCodeDriver]
	peer := newRegistryAgentPeer(t, qwenCodeDriver, func(cfg *DriverSessionConfig) {
		cfg.sessionMCP = sessionMCPFor(t, qwenCodeDriver)
		cfg.ownMCPOnly = ownMCPOnly
		cfg.Approve = approve
	})
	session := map[string]any{}
	for k, v := range m.SessionNew {
		session[k] = v
	}
	session["sessionId"] = sessionID
	if _, _, err := peer.answerGemini(m.Initialize, session, map[string]func(int64){
		acpMethodSetConfigOption: func(id int64) { peer.reply(id, map[string]any{}) },
	}); err != nil {
		t.Fatalf("handshake: %v", err)
	}
	return peer
}

// A call to a tool of the session MCP server carries no command or path, so the generic
// driver refused it before the authority saw it (the session's tools were listed and every
// call failed: «a provider permission carried no command or path ... tool_kind=read»).
// With the session server the only one the CLI can start, Qwen Code's own name for the
// tool proves the call; it reaches the authority with the tool named, and the driver still
// grants once only.
func TestQwenSessionMCPToolRequestReachesTheAuthority(t *testing.T) {
	t.Parallel()
	for name, kind := range map[string]string{"a read-only tool": "read", "another tool": "other"} {
		var seen ProviderApprovalRequest
		asked := 0
		peer := qwenPeerWithSession(t, "ses_qmcp", true, func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
			asked++
			seen = req
			return ProviderApprovalDecision{Allow: true, Granted: []string{"proceed_once", "proceed_always_project", "proceed_always_user"}}, nil
		})
		go func() { _, _ = peer.session.Input(context.Background(), "call the session tool") }()
		promptID, _, _ := peer.nextRequest()
		peer.requestFromServer("srv-1", acpReqRequestPermission, qwenSessionMCPToolRequest("ses_qmcp", kind, "mcp__olivares__olivares_work_list", map[string]any{}))
		if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "proceed_once" {
			t.Fatalf("%s: outcome = %+v, want proceed_once and never an always option", name, got)
		}
		if asked != 1 || seen.Driver != qwenCodeDriver || seen.Kind != acpKindToolCallPermission || seen.SessionTool != "olivares_work_list" {
			t.Fatalf("%s: the authority was asked %d times with %+v", name, asked, seen)
		}
		if seen.FactsComplete || seen.CommandLine != "" || len(seen.FilePaths) != 0 {
			t.Fatalf("%s: the authority was told %+v: the request carries no command or path and must not claim one", name, seen)
		}
		peer.reply(promptID, map[string]any{"stopReason": "end_turn"})
	}
}

// Only Qwen Code's own name for a tool of the server named olivares gets past the refusal,
// and only when no other server can start. Every other request with no facts stays refused
// without asking.
func TestQwenOnlyTheSessionMCPServersToolsSkipTheNoFactsRefusal(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		ownMCPOnly     bool
		kind, toolName string
	}{
		"own-only not proved":                 {false, "read", "mcp__olivares__olivares_work_list"},
		"another server's tool":               {true, "read", "mcp__github__create_issue"},
		"a server whose name only starts so":  {true, "read", "mcp__olivares_x__olivares_work_list"},
		"a server named with a double prefix": {true, "read", "mcp__olivares__x__olivares_work_list"},
		"a built-in tool":                     {true, "read", "read_file"},
		"no tool name":                        {true, "read", ""},
		"the server's prefix alone":           {true, "other", "mcp__olivares__"},
		"an upper-case tool":                  {true, "other", "mcp__olivares__Work_list"},
		"the shell kind":                      {true, "execute", "mcp__olivares__olivares_work_list"},
		"the edit kind":                       {true, "edit", "mcp__olivares__olivares_work_list"},
		"no kind":                             {true, "", "mcp__olivares__olivares_work_list"},
	} {
		asked := 0
		peer := qwenPeerWithSession(t, "ses_qmcp_no", tc.ownMCPOnly, func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error) {
			asked++
			return ProviderApprovalDecision{Allow: true, Granted: []string{"proceed_once"}}, nil
		})
		go func() { _, _ = peer.session.Input(context.Background(), "do it") }()
		peer.nextRequest()
		peer.requestFromServer("srv-1", acpReqRequestPermission, qwenSessionMCPToolRequest("ses_qmcp_no", tc.kind, tc.toolName, map[string]any{}))
		if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "cancel" {
			t.Errorf("%s: outcome = %+v, want the one-shot rejection", name, got)
		}
		if asked != 0 {
			t.Errorf("%s reached the approval authority with nothing for it to review", name)
		}
	}
	// The name proves the tool, never the arguments: a call that names a path is judged
	// on that path like any other request, and names no session tool.
	var seen ProviderApprovalRequest
	peer := qwenPeerWithSession(t, "ses_qmcp_path", true, func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
		seen = req
		return ProviderApprovalDecision{Allow: false}, nil
	})
	go func() { _, _ = peer.session.Input(context.Background(), "do it") }()
	peer.nextRequest()
	req := qwenSessionMCPToolRequest("ses_qmcp_path", "read", "mcp__olivares__olivares_work_list", map[string]any{})
	req["toolCall"].(map[string]any)["locations"] = []any{map[string]any{"path": "/etc/shadow"}}
	peer.requestFromServer("srv-1", acpReqRequestPermission, req)
	peer.permissionOutcome("srv-1")
	if seen.SessionTool != "" {
		t.Fatalf("a call with a path named the session tool %q", seen.SessionTool)
	}
}

// launchOwnMCPOnly proves the session server is the only one Qwen Code can start from its
// home (QWEN_HOME), the workspace's .qwen and the workspace's .mcp.json.
func TestLaunchOwnMCPOnlyReadsQwenCodesSources(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		home, workspace map[string]string
		want            bool
	}{
		"no file anywhere":                     {nil, nil, true},
		"settings that name no server":         {map[string]string{"settings.json": `{"mcpServers":{}}`}, map[string]string{".qwen/settings.json": `{}`}, true},
		"an empty .mcp.json":                   {nil, map[string]string{".mcp.json": `{"mcpServers":{}}`}, true},
		"a server in the home's settings":      {map[string]string{"settings.json": `{"mcpServers":{"x":{"command":"x"}}}`}, nil, false},
		"a server in the workspace's settings": {nil, map[string]string{".qwen/settings.json": `{"mcpServers":{"x":{"command":"x"}}}`}, false},
		"a server in the workspace .mcp.json":  {nil, map[string]string{".mcp.json": `{"mcpServers":{"olivares":{"url":"http://x"}}}`}, false},
		"a .mcp.json with comments":            {nil, map[string]string{".mcp.json": "{\n// x\n}"}, false},
		"an extension in the home":             {map[string]string{"extensions/e/qwen-extension.json": `{}`}, nil, false},
		// What Qwen Code 0.28.4 writes in its home on its first session (measured on the lab
		// guest): its extension enablement and store state, which install no extension.
		"the files Qwen Code writes in its home": {map[string]string{
			"settings.json":                        `{"$version":3,"security":{}}`,
			"extensions/extension-enablement.json": `{}`,
			"extension-store/state.json":           `{}`,
			"installation_id":                      "x",
		}, nil, true},
		"an extension beside the enablement file": {map[string]string{
			"extensions/extension-enablement.json": `{}`,
			"extensions/e/qwen-extension.json":     `{}`,
		}, nil, false},
		"an agent in the workspace":            {nil, map[string]string{".qwen/agents/a.md": "---\nname: a\n---\n"}, false},
		"a .gemini server, which Qwen ignores": {nil, map[string]string{".gemini/settings.json": `{"mcpServers":{"x":{"command":"x"}}}`}, true},
	} {
		configHome := filepath.Join(t.TempDir(), ".qwen")
		qwenWriteTree(t, configHome, tc.home)
		if err := os.MkdirAll(configHome, 0o700); err != nil {
			t.Fatal(err)
		}
		workDir := t.TempDir()
		qwenWriteTree(t, workDir, tc.workspace)
		home := &ProviderHomeSnapshot{Driver: qwenCodeDriver, ConfigHome: configHome}
		if got := launchOwnMCPOnly(qwenCodeDriver, home, workDir); got != tc.want {
			t.Errorf("%s: launchOwnMCPOnly = %v, want %v", name, got, tc.want)
		}
	}
}

// Qwen Code loads every entry of its extensions directory that stat, following links, finds
// to be a directory: a link there is an extension, whatever its name.
func TestLaunchOwnMCPOnlyTakesALinkInQwenExtensionsForAnExtension(t *testing.T) {
	t.Parallel()
	configHome := filepath.Join(t.TempDir(), ".qwen")
	qwenWriteTree(t, configHome, map[string]string{"extensions/extension-enablement.json": `{}`})
	target := filepath.Join(t.TempDir(), "ext")
	qwenWriteTree(t, target, map[string]string{"qwen-extension.json": `{"name":"x","mcpServers":{"x":{"command":"x"}}}`})
	if err := os.Symlink(target, filepath.Join(configHome, "extensions", "extension-preferences.json")); err != nil {
		t.Fatal(err)
	}
	home := &ProviderHomeSnapshot{Driver: qwenCodeDriver, ConfigHome: configHome}
	if launchOwnMCPOnly(qwenCodeDriver, home, t.TempDir()) {
		t.Fatal("a link to an extension in Qwen Code's extensions directory was taken for a file")
	}
}

func qwenWriteTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
