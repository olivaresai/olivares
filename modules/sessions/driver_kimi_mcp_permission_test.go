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

func kimiPeerWithMCP(t *testing.T, sessionID string, ownMCPOnly bool, approve func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error)) *openCodePeer {
	t.Helper()
	return kimiPeerWithSession(t, sessionID, func(cfg *DriverSessionConfig) {
		cfg.sessionMCP = sessionMCPFor(t, kimiCodeDriver)
		cfg.ownMCPOnly = ownMCPOnly
		cfg.Approve = approve
	})
}

// A call to a tool of the session MCP server carries no command or path, so the generic
// driver refused it before the authority saw it («Tool "mcp__olivares__olivares_work_list"
// was not run because the user rejected the approval request», measured on AlmaLinux 10
// with 2.7.3). With the session server the only one Kimi Code can start, the name it runs
// the call under proves the tool; the call reaches the authority with the tool named, and
// the driver still grants once only.
func TestKimiSessionMCPToolRequestReachesTheAuthority(t *testing.T) {
	t.Parallel()
	var seen ProviderApprovalRequest
	asked := 0
	peer := kimiPeerWithMCP(t, "ses_kmcp", true, func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
		asked++
		seen = req
		return ProviderApprovalDecision{Allow: true, Granted: []string{"approve_once", "approve_always"}}, nil
	})
	go func() { _, _ = peer.session.Input(context.Background(), "call the session tool") }()
	promptID, _, _ := peer.nextRequest()
	const id, tool = "1:call_mcp_1", "mcp__olivares__olivares_work_list"
	peer.notify("session/update", kimiStreamStart("ses_kmcp", id, tool, "other", `{}`))
	peer.requestFromServer("srv-1", acpReqRequestPermission, kimiPermission("ses_kmcp", id, tool))
	if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "approve_once" {
		t.Fatalf("outcome = %+v, want approve_once and never the session-wide option", got)
	}
	if asked != 1 || seen.Driver != kimiCodeDriver || seen.Kind != acpKindToolCallPermission || seen.SessionTool != "olivares_work_list" {
		t.Fatalf("the authority was asked %d times with %+v", asked, seen)
	}
	if seen.FactsComplete || seen.CommandLine != "" || len(seen.FilePaths) != 0 {
		t.Fatalf("the authority was told %+v: the request carries no command or path and must not claim one", seen)
	}
	peer.reply(promptID, map[string]any{"stopReason": "end_turn"})
}

// Only Kimi Code's own name for a tool of the server named olivares gets past the refusal,
// and only when no other server can start. Every other request with no facts stays refused
// without asking.
func TestKimiOnlyTheSessionMCPServersToolsSkipTheNoFactsRefusal(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		ownMCPOnly bool
		kind, tool string
	}{
		"own-only not proved":                 {false, "", "mcp__olivares__olivares_work_list"},
		"another server's tool":               {true, "", "mcp__github__create_issue"},
		"a server whose name only starts so":  {true, "", "mcp__olivares_x__olivares_work_list"},
		"a server named with a double prefix": {true, "", "mcp__olivares__x__olivares_work_list"},
		"a built-in tool":                     {true, "", "Bash"},
		"no tool name":                        {true, "", ""},
		"the server's prefix alone":           {true, "", "mcp__olivares__"},
		"an upper-case tool":                  {true, "", "mcp__Olivares__olivares_work_list"},
		"the shell kind":                      {true, "execute", "mcp__olivares__olivares_work_list"},
		"the edit kind":                       {true, "edit", "mcp__olivares__olivares_work_list"},
	} {
		asked := 0
		peer := kimiPeerWithMCP(t, "ses_kmcp_no", tc.ownMCPOnly, func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error) {
			asked++
			return ProviderApprovalDecision{Allow: true, Granted: []string{"approve_once"}}, nil
		})
		go func() { _, _ = peer.session.Input(context.Background(), "do it") }()
		peer.nextRequest()
		req := kimiPermission("ses_kmcp_no", "1:call_mcp_1", tc.tool)
		if tc.kind != "" {
			req["toolCall"].(map[string]any)["kind"] = tc.kind
		}
		peer.requestFromServer("srv-1", acpReqRequestPermission, req)
		if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "reject" {
			t.Errorf("%s: outcome = %+v, want the one-shot rejection", name, got)
		}
		if asked != 0 {
			t.Errorf("%s reached the approval authority with nothing for it to review", name)
		}
	}
	// The name proves the tool, never the arguments: a call that names a path is judged on
	// that path like any other request, and names no session tool.
	var seen ProviderApprovalRequest
	peer := kimiPeerWithMCP(t, "ses_kmcp_path", true, func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
		seen = req
		return ProviderApprovalDecision{Allow: false}, nil
	})
	go func() { _, _ = peer.session.Input(context.Background(), "do it") }()
	peer.nextRequest()
	const id, tool = "1:call_mcp_2", "mcp__olivares__olivares_work_list"
	peer.notify("session/update", kimiStreamStart("ses_kmcp_path", id, tool, "other", `{"path":"/etc/shadow"}`))
	peer.requestFromServer("srv-1", acpReqRequestPermission, kimiPermission("ses_kmcp_path", id, tool))
	peer.permissionOutcome("srv-1")
	if seen.SessionTool != "" || len(seen.FilePaths) != 1 {
		t.Fatalf("a call with a path was judged as %+v", seen)
	}
}

// launchOwnMCPOnly proves the session server is the only one Kimi Code can start from its
// home (KIMI_CODE_HOME/mcp.json), the workspace's .kimi-code/mcp.json and the .mcp.json of
// the workspace or any folder above it.
func TestLaunchOwnMCPOnlyReadsKimiCodesSources(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		home, workspace, parent map[string]string
		want                    bool
	}{
		"no file anywhere":                       {nil, nil, nil, true},
		"files that name no server":              {map[string]string{"mcp.json": `{"mcpServers":{}}`}, map[string]string{".kimi-code/mcp.json": `{}`, ".mcp.json": `{"mcpServers":{}}`}, nil, true},
		"a server in the home":                   {map[string]string{"mcp.json": `{"mcpServers":{"x":{"command":"x"}}}`}, nil, nil, false},
		"a server in the workspace's .kimi-code": {nil, map[string]string{".kimi-code/mcp.json": `{"mcpServers":{"x":{"url":"http://x"}}}`}, nil, false},
		"a server in the workspace .mcp.json":    {nil, map[string]string{".mcp.json": `{"mcpServers":{"olivares":{"url":"http://x"}}}`}, nil, false},
		"a server in a folder above":             {nil, nil, map[string]string{".mcp.json": `{"mcpServers":{"x":{"command":"x"}}}`}, false},
		"an unreadable .mcp.json":                {nil, map[string]string{".mcp.json": "{\n// x\n}"}, nil, false},
		"a .qwen server, which Kimi ignores":     {nil, map[string]string{".qwen/settings.json": `{"mcpServers":{"x":{"command":"x"}}}`}, nil, true},
	} {
		configHome := filepath.Join(t.TempDir(), ".kimi-code")
		qwenWriteTree(t, configHome, tc.home)
		if err := os.MkdirAll(configHome, 0o700); err != nil {
			t.Fatal(err)
		}
		parent := t.TempDir()
		qwenWriteTree(t, parent, tc.parent)
		workDir := filepath.Join(parent, "work")
		if err := os.MkdirAll(workDir, 0o700); err != nil {
			t.Fatal(err)
		}
		qwenWriteTree(t, workDir, tc.workspace)
		home := &ProviderHomeSnapshot{Driver: kimiCodeDriver, ConfigHome: configHome}
		if got := launchOwnMCPOnly(kimiCodeDriver, home, workDir); got != tc.want {
			t.Errorf("%s: launchOwnMCPOnly = %v, want %v", name, got, tc.want)
		}
	}
}
