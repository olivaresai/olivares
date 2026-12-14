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

// vibeDriver is Mistral Vibe's driver key, spelled here so these tests build on the code
// before the fix and fail there by behavior.
const vibeDriver = "mistral-vibe"

func vibePeerWithMCP(t *testing.T, sessionID string, ownMCPOnly bool, approve func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error)) *openCodePeer {
	t.Helper()
	peer := newVibePeer(t, func(cfg *DriverSessionConfig) {
		cfg.ownMCPOnly = ownMCPOnly
		cfg.Approve = approve
	})
	if _, _, err := peer.answerGemini(vibeInitializeResult(true), vibeSessionResult(sessionID), nil); err != nil {
		t.Fatal(err)
	}
	return peer
}

// vibeEffect is the tool_call Mistral Vibe 3.1.1 sends for an effect (_effect_start): its
// title, its ACP kind, the effect's input as rawInput, and in _meta the tool the effect
// runs and the effect's own kind. A call to an MCP tool is kind tool, ACP kind other, and
// its tool is <group>.<tool> (measured on Debian 13: mcp_olivares.olivares_work_list).
func vibeEffect(sessionID, callID, tool, kind, effectKind string, input map[string]any) map[string]any {
	return map[string]any{"sessionId": sessionID, "update": map[string]any{
		"sessionUpdate": "tool_call", "toolCallId": callID, "title": tool, "kind": kind, "status": "pending",
		"rawInput": input, "_meta": map[string]any{"tool_name": tool, "effect_kind": effectKind},
	}}
}

// A call to a tool of the session MCP server carries no command or path, and Vibe's request
// names only the call, so the generic driver refused it before the authority saw it
// («run_typescript failed: … Tool execution denied by approval callback», measured on
// Debian 13 and AlmaLinux 10 with 3.1.1). With the session server the only one Vibe can
// start, the tool its effect runs proves the tool; the call reaches the authority with the
// tool named, and the driver grants once only.
func TestVibeSessionMCPToolRequestReachesTheAuthority(t *testing.T) {
	t.Parallel()
	var seen ProviderApprovalRequest
	asked := 0
	peer := vibePeerWithMCP(t, "ses_vmcp", true, func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
		asked++
		seen = req
		return ProviderApprovalDecision{Allow: true, Granted: []string{"allow_once", "allow_always"}}, nil
	})
	go func() { _, _ = peer.session.Input(context.Background(), "call the session tool") }()
	promptID, _, _ := peer.nextRequest()
	peer.notify("session/update", vibeEffect("ses_vmcp", "effect-9", "mcp_olivares.olivares_work_list", "other", "tool",
		map[string]any{"kind": "work", "limit": 1}))
	peer.requestFromServer("srv-1", acpReqRequestPermission, vibePermission("ses_vmcp", "effect-9"))
	if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "allow_once" {
		t.Fatalf("outcome = %+v, want allow_once and never the session-wide option", got)
	}
	if asked != 1 || seen.Driver != vibeDriver || seen.Kind != acpKindToolCallPermission || seen.SessionTool != "olivares_work_list" {
		t.Fatalf("the authority was asked %d times with %+v", asked, seen)
	}
	if seen.FactsComplete || seen.CommandLine != "" || len(seen.FilePaths) != 0 {
		t.Fatalf("the authority was told %+v: the request carries no command or path and must not claim one", seen)
	}
	peer.reply(promptID, map[string]any{"stopReason": "end_turn"})
}

// Only Vibe's own name for a tool of the server named olivares gets past the refusal, and
// only when no other server can start. Every other request with no facts stays refused
// without asking.
func TestVibeOnlyTheSessionMCPServersToolsSkipTheNoFactsRefusal(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		ownMCPOnly             bool
		tool, kind, effectKind string
	}{
		"own-only not proved":                     {false, "mcp_olivares.olivares_work_list", "other", "tool"},
		"another server's tool":                   {true, "mcp_github.create_issue", "other", "tool"},
		"a server whose name only starts so":      {true, "mcp_olivares_x.olivares_work_list", "other", "tool"},
		"a server's group given a suffix":         {true, "mcp_olivares_1a2b3c4d.olivares_work_list", "other", "tool"},
		"a tool name with a dot":                  {true, "mcp_olivares.olivares.work_list", "other", "tool"},
		"an upper-case tool":                      {true, "mcp_olivares.Olivares_work_list", "other", "tool"},
		"the group alone":                         {true, "mcp_olivares.", "other", "tool"},
		"a built-in tool":                         {true, "vibe.todo", "other", "tool"},
		"no tool name":                            {true, "", "other", "tool"},
		"the shell kind":                          {true, "mcp_olivares.olivares_work_list", "execute", "shell"},
		"the edit kind":                           {true, "mcp_olivares.olivares_work_list", "edit", "tool"},
		"an effect of another kind":               {true, "mcp_olivares.olivares_work_list", "other", "todo"},
		"an effect that names no kind of its own": {true, "mcp_olivares.olivares_work_list", "other", ""},
	} {
		asked := 0
		peer := vibePeerWithMCP(t, "ses_vmcp_no", tc.ownMCPOnly, func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error) {
			asked++
			return ProviderApprovalDecision{Allow: true, Granted: []string{"allow_once"}}, nil
		})
		go func() { _, _ = peer.session.Input(context.Background(), "do it") }()
		peer.nextRequest()
		peer.notify("session/update", vibeEffect("ses_vmcp_no", "effect-1", tc.tool, tc.kind, tc.effectKind, map[string]any{"kind": "work"}))
		peer.requestFromServer("srv-1", acpReqRequestPermission, vibePermission("ses_vmcp_no", "effect-1"))
		if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "reject_once" {
			t.Errorf("%s: outcome = %+v, want the one-shot rejection", name, got)
		}
		if asked != 0 {
			t.Errorf("%s reached the approval authority with nothing for it to review", name)
		}
	}
	// The name proves the tool, never the arguments: a call that names a path is judged on
	// that path like any other request, and names no session tool.
	var seen ProviderApprovalRequest
	peer := vibePeerWithMCP(t, "ses_vmcp_path", true, func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
		seen = req
		return ProviderApprovalDecision{Allow: false}, nil
	})
	go func() { _, _ = peer.session.Input(context.Background(), "do it") }()
	peer.nextRequest()
	peer.notify("session/update", vibeEffect("ses_vmcp_path", "effect-2", "mcp_olivares.olivares_work_list", "other", "tool",
		map[string]any{"path": "/etc/shadow"}))
	peer.requestFromServer("srv-1", acpReqRequestPermission, vibePermission("ses_vmcp_path", "effect-2"))
	peer.permissionOutcome("srv-1")
	if seen.SessionTool != "" || len(seen.FilePaths) != 1 {
		t.Fatalf("a call with a path was judged as %+v", seen)
	}
	// A request for another call than the one the update named is refused without asking.
	asked := 0
	other := vibePeerWithMCP(t, "ses_vmcp_other", true, func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error) {
		asked++
		return ProviderApprovalDecision{Allow: true, Granted: []string{"allow_once"}}, nil
	})
	go func() { _, _ = other.session.Input(context.Background(), "do it") }()
	other.nextRequest()
	other.notify("session/update", vibeEffect("ses_vmcp_other", "effect-3", "mcp_olivares.olivares_work_list", "other", "tool", nil))
	other.requestFromServer("srv-1", acpReqRequestPermission, vibePermission("ses_vmcp_other", "effect-4"))
	if got := other.permissionOutcome("srv-1"); got.OptionID != "reject_once" || asked != 0 {
		t.Fatalf("a request for another call: outcome %+v, asked %d", got, asked)
	}
}

// launchOwnMCPOnly proves the session server is the only one Mistral Vibe can start: its
// VIBE_HOME holds only what Vibe keeps there itself, and no folder from the workspace up
// to the one that holds VIBE_HOME holds a .vibe. The workspace here is under that folder,
// so the walk ends inside the test's own directory.
func TestLaunchOwnMCPOnlyReadsMistralVibesSources(t *testing.T) {
	t.Parallel()
	measured := map[string]string{
		"logs/vibe.log": "x", "logs/session/unified/s/meta.json": "{}", "vibehistory": "x",
		"trusted_folders.toml": "trusted = []\nuntrusted = []\n",
	}
	for name, tc := range map[string]struct {
		home, workspace, parent map[string]string
		want                    bool
	}{
		"an empty home":                          {nil, nil, nil, true},
		"what Vibe keeps after its sessions":     {measured, nil, nil, true},
		"a config.toml in the home":              {map[string]string{"config.toml": "active_model = \"x\"\n"}, nil, nil, false},
		"a .env in the home":                     {map[string]string{".env": "VIBE_MCP_SERVERS=[]\n"}, nil, nil, false},
		"a plugin in the home":                   {map[string]string{"plugins/p/plugin.toml": "x"}, nil, nil, false},
		"an agent profile in the home":           {map[string]string{"agents/a.toml": "x"}, nil, nil, false},
		"the cached managed configuration":       {map[string]string{"managed_config_cache.json": "{}"}, nil, nil, false},
		"the cached connectors":                  {map[string]string{"connector_bootstrap_cache.json": "{}"}, nil, nil, false},
		"logs that are a file":                   {map[string]string{"logs": "x"}, nil, nil, false},
		"vibehistory that is a folder":           {map[string]string{"vibehistory/x": "x"}, nil, nil, false},
		"a config.toml in the workspace's .vibe": {nil, map[string]string{".vibe/config.toml": "x"}, nil, false},
		"an empty .vibe in the workspace":        {nil, map[string]string{".vibe/.keep": ""}, nil, false},
		"a .vibe in a folder above":              {nil, nil, map[string]string{".vibe/plugins/p/x": "x"}, false},
		"a .qwen server, which Vibe ignores":     {nil, map[string]string{".qwen/settings.json": `{"mcpServers":{"x":{"command":"x"}}}`}, nil, true},
	} {
		userHome := t.TempDir()
		configHome := filepath.Join(userHome, ".vibe")
		qwenWriteTree(t, configHome, tc.home)
		if err := os.MkdirAll(configHome, 0o700); err != nil {
			t.Fatal(err)
		}
		parent := filepath.Join(userHome, "srv")
		if err := os.MkdirAll(parent, 0o700); err != nil {
			t.Fatal(err)
		}
		qwenWriteTree(t, parent, tc.parent)
		workDir := filepath.Join(parent, "work")
		if err := os.MkdirAll(workDir, 0o700); err != nil {
			t.Fatal(err)
		}
		qwenWriteTree(t, workDir, tc.workspace)
		home := &ProviderHomeSnapshot{Driver: vibeDriver, ConfigHome: configHome}
		if got := launchOwnMCPOnly(vibeDriver, home, workDir); got != tc.want {
			t.Errorf("%s: launchOwnMCPOnly = %v, want %v", name, got, tc.want)
		}
	}
	// A link in VIBE_HOME is not what Vibe keeps there, whatever it points to.
	configHome := filepath.Join(t.TempDir(), ".vibe")
	if err := os.MkdirAll(configHome, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "history")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(configHome, "vibehistory")); err != nil {
		t.Fatal(err)
	}
	if launchOwnMCPOnly(vibeDriver, &ProviderHomeSnapshot{Driver: vibeDriver, ConfigHome: configHome}, filepath.Dir(configHome)) {
		t.Fatal("a link named vibehistory in VIBE_HOME was taken for Vibe's own history")
	}
}

// The runtime runs the proof for a Mistral Vibe launch that carries the session's server in
// VIBE_MCP_SERVERS, as it does for a server handed over ACP: before, it ran it only for the
// latter, so Vibe's calls to the session's tools were refused whatever its home held
// (own_mcp_only=false, measured on Debian 13).
func TestOpenDriverSessionProvesVibesOwnMCPOnlyFromItsLaunch(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		home    map[string]string
		servers string
		want    bool
	}{
		"a clean Vibe launch with the session's server": {nil, `[{"name":"olivares"}]`, true},
		"a Vibe launch whose home holds a config.toml":  {map[string]string{"config.toml": "x"}, `[{"name":"olivares"}]`, false},
		"a Vibe launch without the session's server":    {nil, "", false},
	} {
		userHome := t.TempDir()
		configHome := filepath.Join(userHome, ".vibe")
		qwenWriteTree(t, configHome, tc.home)
		if err := os.MkdirAll(configHome, 0o700); err != nil {
			t.Fatal(err)
		}
		workDir := filepath.Join(userHome, "work")
		if err := os.MkdirAll(workDir, 0o700); err != nil {
			t.Fatal(err)
		}
		spec := LaunchSpec{Dir: workDir, Env: []EnvVar{{Name: envWorkToken, Value: "t"}}}
		if tc.servers != "" {
			spec.Env = append(spec.Env, EnvVar{Name: "VIBE_MCP_SERVERS", Value: tc.servers})
		}
		session := newFakeTurnSession()
		driver := fakeTurnDriver{session: session}
		m := New(WithProviderDriver(driver))
		home := &ProviderHomeSnapshot{Driver: vibeDriver, ConfigHome: configHome}
		m.openDriverSession(&liveRun{runRef: "run-vibe-own-mcp"}, driver, CreateRunParams{ProviderHome: home}, spec, "")
		if got := session.cfg.ownMCPOnly; got != tc.want {
			t.Errorf("%s: ownMCPOnly = %v, want %v", name, got, tc.want)
		}
	}
}
