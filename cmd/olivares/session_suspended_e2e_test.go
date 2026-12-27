// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The circuit breaker the engine built holds a running session at each door of the composition: its
// next tool call, its provider's approvals, its next message and its resume. Another session of the
// same person starts, and the breaker can ask which agent runs a session.
func TestTheEnginesCircuitBreakerHoldsARunningSession(t *testing.T) {
	breaker := newSuspendingBreaker(nil)
	var deps circuitBreakerDeps
	saved := thisEdition.circuitBreakerEngine
	thisEdition.circuitBreakerEngine = func(_ func(string) string, d circuitBreakerDeps, _ *slog.Logger) circuitBreakerEngine {
		deps = d
		return breaker
	}
	t.Cleanup(func() { thisEdition.circuitBreakerEngine = saved })
	stand := newToolCallStand(t, "sqlite")
	session := stand.start("a suspended session")
	principal, scope, err := stand.eng.sessionHooks.ResolveRun(t.Context(), stand.tT, session.run)
	if err != nil {
		t.Fatal(err)
	}
	if agent, known, err := deps.SessionAgent(t.Context(), stand.tT, scope.SessionRef); err != nil || !known || agent != "" {
		t.Fatalf("the breaker reads agent %q of the session (known %v, %v); want a session no agent runs", agent, known, err)
	}
	if decision, reason := session.call("Read"); decision != "allow" {
		t.Fatalf("a read before the suspension = %s %q, want allow", decision, reason)
	}

	breaker.hold("session:" + scope.SessionRef)
	if decision, reason := session.call("Read"); decision != "deny" || reason != sessionSuspended {
		t.Errorf("a read of the suspended session = %s %q, want the refusal %q", decision, reason, sessionSuspended)
	}
	approval, err := stand.eng.sessionsMod.ProviderApprovalPolicy(t.Context(), stand.tT, sessions.ProviderApprovalRequest{
		Driver: "codex", RunRef: session.run, SessionRef: scope.SessionRef, Principal: principal,
		Method: "item/commandExecution/requestApproval", Kind: "command_execution", CommandLine: "go test ./...", FactsComplete: true,
	})
	if err != nil || approval.Disposition != sessions.ProviderApprovalDeny || approval.Reason != sessionSuspended {
		t.Errorf("a provider approval of the suspended session = %+v, %v; want the refusal %q", approval, err, sessionSuspended)
	}
	message := map[string]any{"text": "go on"}
	if sent := stand.do(http.MethodPost, "/v1/m/sessions/runs/"+session.run+"/input", stand.admin, stand.tT, message); sent.code != http.StatusForbidden || !strings.Contains(sent.raw, "message not sent: "+sessionSuspended) {
		t.Errorf("a message to the suspended session = %d %s; want 403 for %q", sent.code, sent.raw, sessionSuspended)
	}
	if stopped := stand.do(http.MethodPost, "/v1/m/sessions/runs/"+session.run+"/stop", stand.admin, stand.tT, nil); stopped.code != http.StatusOK {
		t.Fatalf("stop = %d %s", stopped.code, stopped.raw)
	}
	if resumed := stand.do(http.MethodPost, "/v1/m/sessions/runs/"+session.run+"/resume", stand.admin, stand.tT, nil); resumed.code != http.StatusForbidden || !strings.Contains(resumed.raw, "launch denied: "+sessionSuspended) {
		t.Errorf("resume = %d %s; want 403 for %q", resumed.code, resumed.raw, sessionSuspended)
	}
	stand.start("another session of the same person")
}

// toolCallStand is a booted engine with its hook listener and a stand-in Claude Code whose
// tool calls a test chooses. The calls come from the session's own process with the session's own
// bearer, as Claude Code's do.
type toolCallStand struct {
	*consentEstate
	profile string
}

func newToolCallStand(t *testing.T, engineName string) *toolCallStand {
	t.Helper()
	confine.RequireProcessView(t) // a session starts only where the host gives a user namespace
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME", "OLIVARES_HOOK_PEP_CONFIG"} {
		t.Setenv(name, "")
	}
	t.Setenv("HOME", t.TempDir())
	tool := filepath.Join(t.TempDir(), "claude.py")
	if err := os.WriteFile(tool, []byte("#!"+python+"\n"+toolCallAgent), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envSessionClaudeBin, tool)
	e := bootConsentEstate(t, engineName)
	if err := e.eng.rt.Start(t.Context()); err != nil { // the estate boots without its subscribers
		t.Fatal(err)
	}
	e.eng.sessionsMod.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	hook, err := buildClaudeHookPEPServer(e.eng, discardLog())
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hook.Close() })
	if err := e.eng.hookCredentials().bindEndpoint(listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	go func() { _ = hook.Serve(listener) }()
	home := t.TempDir()
	profile := e.do(http.MethodPost, "/v1/m/sessions/provider-profiles", e.admin, e.tT, map[string]any{
		"driver": "claude", "auth_source": "provider_account_home", "config_home": home, "user_home": home,
		"session_tools": []string{}, "session_permission_mode": "default", "display_name": "tool call stand",
	})
	ref, _ := profile.body["profile_ref"].(string)
	if profile.code != http.StatusCreated || ref == "" {
		t.Fatalf("profile = %d %s", profile.code, profile.raw)
	}
	return &toolCallStand{consentEstate: e, profile: ref}
}

// toolCallSession is one running session of the stand.
type toolCallSession struct {
	t           *testing.T
	run, folder string
	calls       int
}

func (s *toolCallStand) start(name string) *toolCallSession {
	s.t.Helper()
	folder := s.t.TempDir()
	workspace := s.do(http.MethodPost, "/v1/m/sessions/workspaces", s.admin, s.tT, map[string]any{"root_path": folder, "name": name})
	if workspace.code != http.StatusCreated {
		s.t.Fatalf("folder of %q = %d %s", name, workspace.code, workspace.raw)
	}
	run := s.do(http.MethodPost, "/v1/m/sessions/runs", s.admin, s.tT, map[string]any{
		"name": name, "transport": "stream-json", "permission_mode": "default", "isolation": "native",
		"workspace_ref": workspace.body["workspace_ref"], "provider_profile_ref": s.profile,
	})
	ref, _ := run.body["run_ref"].(string)
	if run.code != http.StatusCreated || ref == "" {
		s.t.Fatalf("start of %q = %d %s", name, run.code, run.raw)
	}
	s.t.Cleanup(func() { s.do(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", s.admin, s.tT, nil) })
	return &toolCallSession{t: s.t, run: ref, folder: folder}
}

// call makes the session's tool ask the hook about one call of the named tool, and returns the
// answer it got.
func (s *toolCallSession) call(tool string) (decision, reason string) {
	s.t.Helper()
	ask := filepath.Join(s.folder, fmt.Sprintf("call-%d", s.calls))
	answer := filepath.Join(s.folder, fmt.Sprintf("answer-%d", s.calls))
	s.calls++
	if err := os.WriteFile(ask+".tmp", []byte(tool), 0o600); err != nil {
		s.t.Fatal(err)
	}
	if err := os.Rename(ask+".tmp", ask); err != nil {
		s.t.Fatal(err)
	}
	for deadline := time.Now().Add(testHangBound); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		raw, err := os.ReadFile(answer)
		if err != nil {
			continue
		}
		var out struct {
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			s.t.Fatalf("answer to %s: %v", tool, err)
		}
		return out.Decision, out.Reason
	}
	s.t.Fatalf("the session's %s call was never answered", tool)
	return "", ""
}

// toolCallAgent asks the hook about each call-<n> it finds in its folder and writes answer-<n>. It
// declares an agent, which is only the caller's word: it frees nobody from a suspension. It
// confirms the start of the session and answers no message. Asked for anything else than a session
// (its version, its sign-in), it answers nothing.
const toolCallAgent = `import json, os, sys, threading, time, urllib.request
` + claudeStandInTurns + `
if 'OLIVARES_HOOK_PEP_URL' not in os.environ: sys.exit(0)
print(json.dumps({'type':'system','subtype':'init','session_id':'tool-call-stand'}),flush=True)
threading.Thread(target=lambda: list(turns()),daemon=True).start()
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
n = 0
while True:
    if not os.path.exists('call-%d' % n):
        time.sleep(0.02)
        continue
    with open('call-%d' % n) as f: tool = f.read()
    given = {'command':'terraform apply'} if tool == 'Bash' else {'file_path':'README.md'}
    body = json.dumps({'session_id':'tool-call-stand','hook_event_name':'PreToolUse','tool_name':tool,'tool_input':given,'cwd':os.getcwd()}).encode()
    hook = urllib.request.Request(os.environ['OLIVARES_HOOK_PEP_URL'],data=body,headers={'Content-Type':'application/json','Authorization':'Bearer '+os.environ['OLIVARES_HOOK_PEP_TOKEN'],'X-Olivares-Hook-Agent':'declared-agent'})
    try:
        with opener.open(hook,timeout=30) as response: answer = json.load(response)['hookSpecificOutput']
    except Exception as error:
        answer = {'permissionDecision':'no answer','permissionDecisionReason':repr(error)}
    with open('answer.tmp','w') as f: json.dump(answer,f)
    os.rename('answer.tmp','answer-%d' % n)
    n += 1
`
