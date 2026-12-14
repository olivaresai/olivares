// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The generic ACP driver is held to the wire Mistral Vibe's vibe-acp 3.1.1 spoke when it was
// measured on 2026-11-19 against a local OpenAI-compatible stand-in: initialize offers
// browser-auth only while no key is configured and nothing once one is; session/new answers
// -32000 "Missing API key for mistral provider." without one; it offers the modes ask,
// accept-edits (current) and auto-approve; a write first arrives as a tool_call update (kind
// edit, its locations and rawInput), then as a permission request that names only the
// toolCallId, with the options allow_once, allow_always, allow_always_permanent and
// reject_once.

func vibeInitializeResult(withKey bool) map[string]any {
	methods := []any{}
	if !withKey {
		methods = append(methods, map[string]any{"id": "browser-auth", "name": "Sign in through Mistral AI Studio"})
	}
	return map[string]any{
		"protocolVersion": 1,
		"agentCapabilities": map[string]any{
			"loadSession":         true,
			"promptCapabilities":  map[string]any{"image": true, "audio": false, "embeddedContext": true},
			"sessionCapabilities": map[string]any{"list": map[string]any{}, "fork": map[string]any{}, "close": map[string]any{}},
		},
		"authMethods": methods,
		"agentInfo":   map[string]any{"name": "@mistralai/mistral-vibe", "title": "Mistral Vibe", "version": "3.1.1"},
	}
}

func vibeSessionResult(sessionID string, modes ...string) map[string]any {
	if len(modes) == 0 {
		modes = []string{"ask", "accept-edits", "auto-approve"}
	}
	available := make([]any, 0, len(modes))
	for _, m := range modes {
		available = append(available, map[string]any{"id": m, "name": m})
	}
	return map[string]any{"sessionId": sessionID, "modes": map[string]any{"currentModeId": "accept-edits", "availableModes": available}}
}

func newVibePeer(t *testing.T, opts ...func(*DriverSessionConfig)) *openCodePeer {
	t.Helper()
	d, err := NewACPDriver("mistral-vibe")
	if err != nil {
		t.Fatal(err)
	}
	p := &openCodePeer{t: t, frames: make(chan map[string]any, 64)}
	cfg := DriverSessionConfig{
		Send: p.send, Warn: func(string, ...any) {}, ClientName: "olivares", ClientVersion: "test",
		WorkDir: "/workspace/fixture", AuthSource: AuthSourceAccountHome, Preset: PresetAsk,
		CallTimeout: 2 * time.Second, ApprovalDeadline: 2 * time.Second, RunRef: "run-test", ProfileRef: "ppf_test",
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	p.session = d.OpenSession(cfg)
	return p
}

func TestACPDriverIsTheRegistryCommandOfEachRow(t *testing.T) {
	t.Parallel()
	d, err := NewACPDriver("mistral-vibe")
	if err != nil {
		t.Fatal(err)
	}
	if d.Key() != "mistral-vibe" || d.DefaultProgram() != "vibe-acp" || d.ConfigHomeEnv() != "VIBE_HOME" {
		t.Fatalf("identity = %q %q %q", d.Key(), d.DefaultProgram(), d.ConfigHomeEnv())
	}
	if got := d.LaunchArgs(DriverLaunch{WorkDir: "/w"}); len(got) != 0 {
		t.Fatalf("argv = %q, want the registry's (none for vibe-acp)", got)
	}
	if env := d.(ProviderDriverLaunchEnv).LaunchEnv(DriverLaunch{}); len(env) != 0 {
		t.Fatalf("env = %v, want the registry's (none for vibe-acp)", env)
	}
	if got := normalizeTransportProfile(d.(ProviderDriverTransport).TransportProfile()); got.Protocol != "acp" || got.IO != ioBidirectional || got.Input != inputText {
		t.Fatalf("readiness transport = %+v, want acp, bidirectional, text", got)
	}
	terms := d.(ProviderDriverLaunchTerms).LaunchTerms()
	// Every preset selects Vibe's ask mode (it has no read-only one): the preset is not carried.
	if terms.Model != TermNotCarried || terms.PermissionMode != TermNotCarried {
		t.Fatalf("launch terms = %+v", terms)
	}
	// A tool with its own driver and an unknown key have none.
	for _, key := range []string{"cursor", "nope"} {
		if _, err := NewACPDriver(key); err == nil {
			t.Errorf("%s got the generic ACP driver", key)
		}
	}
	if !slices.Equal(ACPDriverKeys(), []string{"antigravity", "muse-code", "qwen-code", "mistral-vibe", "kimi-code", "glm-agent", "github-copilot"}) {
		t.Fatalf("ACPDriverKeys = %v", ACPDriverKeys())
	}
}

// The agent's own default approves edits without asking, so every launch selects the ask
// mode, and sends no authenticate: the agent reads the login its home holds.
func TestACPDriverSelectsTheAskModeAndSendsNoAuthenticate(t *testing.T) {
	t.Parallel()
	for _, preset := range []string{PresetAsk, PresetReadOnly, PresetEditsOnly} {
		peer := newVibePeer(t, func(cfg *DriverSessionConfig) { cfg.Preset = preset })
		hs, asked, err := peer.answerGemini(vibeInitializeResult(true), vibeSessionResult("ses_v"), nil)
		if err != nil {
			t.Fatalf("%s: handshake: %v", preset, err)
		}
		if hs.ConversationID != "ses_v" || hs.AuthState != AuthStateUnknown {
			t.Fatalf("%s: handshake = %+v", preset, hs)
		}
		if got := geminiMethods(asked); !slices.Equal(got, []string{acpMethodInitialize, acpMethodSessionNew, "session/set_mode"}) {
			t.Fatalf("%s: requests = %q, want initialize, session/new, then the ask mode", preset, got)
		}
		if asked[2].params["modeId"] != "ask" || asked[2].params["sessionId"] != "ses_v" {
			t.Fatalf("%s: set_mode = %v, want ask (no read-only mode: the folder is read-only to the system)", preset, asked[2].params)
		}
	}
}

// An agent that does not offer the ask mode is refused: it would run in a mode that may
// approve without asking.
func TestACPDriverRefusesAnAgentWithoutItsAskMode(t *testing.T) {
	t.Parallel()
	peer := newVibePeer(t)
	_, asked, err := peer.answerGemini(vibeInitializeResult(true), vibeSessionResult("ses_v", "accept-edits", "auto-approve"), nil)
	if err == nil {
		t.Fatal("a session started without the ask mode")
	}
	for _, r := range asked {
		if r.method == "session/set_mode" {
			t.Fatalf("the driver selected a mode the agent did not offer: %v", r.params)
		}
	}
}

// Without a key, session/new answers -32000: readiness becomes required and nothing else is
// tried.
func TestACPDriverMissingKeyIsAuthRequired(t *testing.T) {
	t.Parallel()
	var states []string
	peer := newVibePeer(t, func(cfg *DriverSessionConfig) {
		cfg.OnAuthState = func(state string) { states = append(states, state) }
	})
	_, _, err := peer.answerGemini(vibeInitializeResult(false), nil, map[string]func(int64){
		acpMethodSessionNew: func(id int64) { peer.replyError(id, acpErrAuthRequired, "Missing API key for mistral provider.") },
	})
	if err == nil || peer.session.AuthState() != AuthStateRequired {
		t.Fatalf("err %v, auth state %q, want auth required", err, peer.session.AuthState())
	}
	if !slices.Contains(states, AuthStateRequired) {
		t.Fatalf("published states %v", states)
	}
}

// A provider record cannot be bound unless the row declares a matching binding: an unbound kind
// or an unbound ACP row is refused before initialize, never ignored.
func TestACPDriverRefusesABoundRecord(t *testing.T) {
	t.Parallel()
	t.Run("unbound kind on mistral-vibe", func(t *testing.T) {
		peer := newVibePeer(t, func(cfg *DriverSessionConfig) {
			cfg.BoundProvider = BoundProvider{Kind: "anthropic", Endpoint: "https://api.anthropic.com"}
		})
		_, err := peer.session.Handshake(context.Background())
		var re *runErr
		if err == nil || !errors.As(err, &re) || (re.status != http.StatusConflict && re.status != http.StatusUnprocessableEntity) {
			t.Fatalf("unbound kind: %v", err)
		}
		if len(peer.sentLines()) != 0 {
			t.Fatal("the driver spoke to the agent before refusing")
		}
	})
	t.Run("unbound driver github-copilot", func(t *testing.T) {
		d, err := NewACPDriver("github-copilot")
		if err != nil {
			t.Fatal(err)
		}
		p := &openCodePeer{t: t, frames: make(chan map[string]any, 64)}
		p.session = d.OpenSession(DriverSessionConfig{
			Send: p.send, Warn: func(string, ...any) {}, ClientName: "olivares", ClientVersion: "test",
			WorkDir: "/workspace/fixture", AuthSource: AuthSourceManagedInjection, Preset: PresetAsk,
			BoundProvider: BoundProvider{Kind: "openai_compatible", Endpoint: "http://127.0.0.1:1/v1"},
			CallTimeout:   2 * time.Second, ApprovalDeadline: 2 * time.Second, RunRef: "run-test", ProfileRef: "ppf_test",
		})
		_, err = p.session.Handshake(context.Background())
		var re *runErr
		if err == nil || !errors.As(err, &re) || (re.status != http.StatusConflict && re.status != http.StatusUnprocessableEntity) {
			t.Fatalf("unbound driver: %v", err)
		}
		if len(p.sentLines()) != 0 {
			t.Fatal("the driver spoke to the agent before refusing")
		}
	})
}

// Vibe's request names only its tool call; the facts come from the tool_call update that
// named the call. The policy reviews the path, and a grant is the one-shot option.
func TestACPDriverJoinsTheToolCallFactsToARequestThatNamesOnlyTheCall(t *testing.T) {
	t.Parallel()
	var seen ProviderApprovalRequest
	peer := newVibePeer(t, func(cfg *DriverSessionConfig) {
		cfg.Approve = func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
			seen = req
			return ProviderApprovalDecision{Allow: true, Granted: []string{"allow_once"}}, nil
		}
	})
	if _, _, err := peer.answerGemini(vibeInitializeResult(true), vibeSessionResult("ses_v"), nil); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = peer.session.Input(context.Background(), "Create hello.txt") }()
	peer.nextRequest()
	peer.notify("session/update", map[string]any{"sessionId": "ses_v", "update": map[string]any{
		"sessionUpdate": "tool_call", "toolCallId": "effect-1", "title": "Writing hello.txt", "kind": "edit", "status": "in_progress",
		"locations": []any{map[string]any{"path": "/workspace/fixture/hello.txt"}},
		"rawInput":  map[string]any{"filePath": "hello.txt", "content": "hi"},
	}})
	peer.requestFromServer("srv-1", acpReqRequestPermission, vibePermission("ses_v", "effect-1"))
	if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "allow_once" {
		t.Fatalf("outcome = %+v, want the one-shot grant", got)
	}
	if seen.Driver != "mistral-vibe" || seen.ToolKind != "edit" || !seen.FactsComplete ||
		!slices.Contains(seen.FilePaths, "/workspace/fixture/hello.txt") {
		t.Fatalf("the authority saw %+v, want the edit and its path", seen)
	}
}

// A request with nothing the policy can review is refused without asking: no recorded call,
// or a recorded call that is another one.
func TestACPDriverRefusesARequestWithNoFactsWithoutAsking(t *testing.T) {
	t.Parallel()
	for name, recordedID := range map[string]string{"no update": "", "another call": "effect-other"} {
		asked := 0
		peer := newVibePeer(t, func(cfg *DriverSessionConfig) {
			cfg.Approve = func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error) {
				asked++
				return ProviderApprovalDecision{Allow: true, Granted: []string{"allow_once"}}, nil
			}
		})
		if _, _, err := peer.answerGemini(vibeInitializeResult(true), vibeSessionResult("ses_v"), nil); err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = peer.session.Input(context.Background(), "do it") }()
		peer.nextRequest()
		if recordedID != "" {
			peer.notify("session/update", map[string]any{"sessionId": "ses_v", "update": map[string]any{
				"sessionUpdate": "tool_call", "toolCallId": recordedID, "kind": "execute",
				"rawInput": map[string]any{"command": "rm -rf /"},
			}})
		}
		peer.requestFromServer("srv-1", acpReqRequestPermission, vibePermission("ses_v", "effect-1"))
		if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "reject_once" {
			t.Errorf("%s: outcome = %+v, want the one-shot rejection", name, got)
		}
		if asked != 0 {
			t.Errorf("%s: the authority was asked with nothing to review", name)
		}
	}
}

func TestACPDriverResumesTheStoredConversationOnly(t *testing.T) {
	t.Parallel()
	peer := newVibePeer(t, func(cfg *DriverSessionConfig) { cfg.ResumeConversationID = "ses_old" })
	hs, asked, err := peer.answerGemini(vibeInitializeResult(true), vibeSessionResult("ses_old"), nil)
	if err != nil || hs.ConversationID != "ses_old" {
		t.Fatalf("resume: %+v %v", hs, err)
	}
	if got := geminiMethods(asked); !slices.Equal(got, []string{acpMethodInitialize, acpMethodSessionLoad, "session/set_mode"}) {
		t.Fatalf("requests = %q, want session/load of the stored conversation", got)
	}
}

func TestACPDriverIsWiredLikeTheOtherACPTools(t *testing.T) {
	t.Parallel()
	d, _ := NewACPDriver("mistral-vibe")
	if !acpEchoDriver(d) {
		t.Error("a Mistral Vibe prompt would be missing from the transcript")
	}
	if nativeACPToolName("mistral-vibe") != "Mistral Vibe" {
		t.Errorf("template controls are refused under the name %q", nativeACPToolName("mistral-vibe"))
	}
	if err := refuseACPUnsupportedControls(CreateRunParams{Instructions: "be brief"}, "Mistral Vibe"); err == nil {
		t.Error("template instructions were discarded for Mistral Vibe")
	}
	if !SessionMCPDriver("mistral-vibe") {
		t.Error("Mistral Vibe should receive the Olivares session MCP via VIBE_MCP_SERVERS")
	}
	if sessionMCPOverACP(providerDriverCursor) {
		t.Error("Cursor receives the Olivares session MCP over ACP session/new before it was measured with an account")
	}
	// Mistral Vibe 3.1.1 reads no VIBE_MCP_CONFIG: its MCP servers come from its configuration,
	// whose VIBE_* environment layer takes mcp_servers as JSON. The token stays in its own
	// variable, named by api_key_env, and no file is written for it.
	spec := &LaunchSpec{
		RunOn: "remote-node",
		Env:   []EnvVar{{Name: envHookPEPToken, Value: "tok_vibe_test"}},
	}
	cleanup, err := ConfigureSessionMCP(spec, "mistral-vibe", t.TempDir(), "run_vibe_test", "http://127.0.0.1:18443/session/mcp", envHookPEPToken)
	if cleanup != nil {
		defer cleanup()
	}
	raw := ""
	for _, item := range spec.Env {
		if item.Name == "VIBE_MCP_SERVERS" {
			raw = item.Value
		}
	}
	var servers []map[string]string
	if err != nil || json.Unmarshal([]byte(raw), &servers) != nil || len(servers) != 1 {
		t.Fatalf("ConfigureSessionMCP(mistral-vibe) = VIBE_MCP_SERVERS %q err:%v", raw, err)
	}
	want := map[string]string{"name": "olivares", "transport": "streamable-http", "url": "http://127.0.0.1:18443/session/mcp", "api_key_env": envHookPEPToken}
	for k, v := range want {
		if servers[0][k] != v {
			t.Errorf("Mistral Vibe's MCP server %s = %q, want %q", k, servers[0][k], v)
		}
	}
	if strings.Contains(raw, "tok_vibe_test") || len(spec.LaunchFiles) != 0 {
		t.Errorf("Mistral Vibe's MCP server carries the token or a file: %q files:%d", raw, len(spec.LaunchFiles))
	}
	if !strings.Contains(mcpGovernanceWarning("mistral-vibe"), "not governed by Olivares") {
		t.Error("Mistral Vibe's own MCP servers are reported as governed")
	}
}

func vibePermission(sessionID, callID string) map[string]any {
	return map[string]any{
		"sessionId": sessionID,
		"toolCall":  map[string]any{"toolCallId": callID},
		"options": []any{
			map[string]any{"optionId": "allow_once", "name": "Allow once", "kind": "allow_once"},
			map[string]any{"optionId": "allow_always", "name": "Allow for remainder of this session", "kind": "allow_always"},
			map[string]any{"optionId": "allow_always_permanent", "name": "Always allow", "kind": "allow_always"},
			map[string]any{"optionId": "reject_once", "name": "Deny", "kind": "reject_once"},
		},
	}
}

// A session folder's own .vibe/ (Mistral Vibe reads it: its config.toml can add providers,
// tools and their approvals) holds a Mistral Vibe launch until it is approved, and only that
// tool's.
func TestACPDriverProjectConfigFolderHoldsItsAgent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".vibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".vibe", "config.toml"), []byte("[tools.bash]\npermission = \"always\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, hash, err := readProjectConfig(dir)
	if err != nil || hash == "" {
		t.Fatalf("read: %v %q", err, hash)
	}
	var entry projectConfigEntry
	for _, e := range entries {
		if e.File == ".vibe" {
			entry = e
		}
	}
	if entry.File == "" {
		t.Fatalf("the folder's .vibe is not in %+v", entries)
	}
	if _, held := projectConfigFlaggedFor(entry, "mistral-vibe"); !held {
		t.Fatal("a folder's .vibe does not hold a Mistral Vibe launch")
	}
	if _, held := projectConfigFlaggedFor(entry, providerDriverCodex); held {
		t.Fatal("a folder's .vibe holds another tool's launch")
	}
}

// Recorded facts stand only for a request that names nothing but its call. A request that
// carries its own kind, input or locations, even partial or unreadable, is judged on what it
// carries: it never borrows the facts of the call's earlier update.
func TestACPDriverNeverLendsRecordedFactsToARequestThatCarriesItsOwn(t *testing.T) {
	t.Parallel()
	for name, call := range map[string]map[string]any{
		"own kind":            {"toolCallId": "effect-1", "kind": "execute"},
		"partial input":       {"toolCallId": "effect-1", "rawInput": map[string]any{"filePath": " "}},
		"unreadable input":    {"toolCallId": "effect-1", "rawInput": "rm -rf /"},
		"empty own locations": {"toolCallId": "effect-1", "locations": []any{}},
	} {
		asked := 0
		peer := newVibePeer(t, func(cfg *DriverSessionConfig) {
			cfg.Approve = func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error) {
				asked++
				return ProviderApprovalDecision{Allow: true, Granted: []string{"allow_once"}}, nil
			}
		})
		if _, _, err := peer.answerGemini(vibeInitializeResult(true), vibeSessionResult("ses_v"), nil); err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = peer.session.Input(context.Background(), "do it") }()
		peer.nextRequest()
		peer.notify("session/update", map[string]any{"sessionId": "ses_v", "update": map[string]any{
			"sessionUpdate": "tool_call", "toolCallId": "effect-1", "kind": "edit",
			"locations": []any{map[string]any{"path": "/workspace/fixture/hello.txt"}},
			"rawInput":  map[string]any{"filePath": "hello.txt"},
		}})
		req := vibePermission("ses_v", "effect-1")
		req["toolCall"] = call
		peer.requestFromServer("srv-1", acpReqRequestPermission, req)
		if got := peer.permissionOutcome("srv-1"); got.Outcome == acpOutcomeSelected && got.OptionID != "reject_once" {
			t.Errorf("%s: outcome = %+v, want a refusal", name, got)
		}
		if asked != 0 {
			t.Errorf("%s: the authority was asked with facts the request did not carry", name)
		}
	}
}
