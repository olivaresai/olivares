// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A session's bearer is used by its own session only (CS-02 row 3). Two sessions run on a
// booted engine, each a stand-in tool that calls the engine's session listener its launch
// names: the session MCP endpoint and the hook decision endpoint. A presents its own bearer
// and is served by both. B presents A's real bearer, which the test hands it, and both refuse
// it: they take a bearer only from the session it was issued to.
//
// Placement: Community (ci/edition-paths.tsv names no pattern for it), as the binding is. It
// calls hookCredentials().bindEndpoint, which is in a file placed for Business and exported to
// Community as edition debt (ci/edition-export-debt.txt), as cmd_serve.go, a Community file,
// calls it to bind the same listener: it compiles wherever cmd_serve.go does.
func TestSessionMCPServesABearerOnlyToItsOwnSession(t *testing.T) {
	withoutEditionRouteGate(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	folderA, folderB, home, profileHome, bin := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	for _, name := range []string{"OLIVARES_SOURCES_CONFIG", "OLIVARES_AGENT_GATEWAY_CONFIG", "OLIVARES_HOOK_PEP_CONFIG", "OLIVARES_COMMUNICATION_ACTIVATION", envSessionTokenFile, envSessionRuntimeWIF} {
		t.Setenv(name, "")
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	agent := filepath.Join(bin, "agent.py")
	if err := os.WriteFile(agent, []byte("#!"+python+"\n"+sessionBearerProbeAgent), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envSessionClaudeBin, agent)
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	pep, err := buildClaudeHookPEPServer(eng, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pep.Close() })
	if err := eng.hookCredentials().bindEndpoint(listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	go func() { _ = pep.Serve(listener) }()
	var admin, tenant string
	do := func(method, path string, body any, status int) map[string]any {
		t.Helper()
		code, result, _ := doDemoViewJSON(t, eng.api.Handler(), method, path, admin, tenant, body)
		if code != status {
			t.Fatalf("%s %s = %d, want %d", method, path, code, status)
		}
		return result
	}
	setup, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	setupResult := do("POST", "/v1/setup", map[string]any{"token": setup, "email": "bearer-binding@olivares.ai", "password": "fixture-password-2026!", "organization": "Bearer binding test"}, http.StatusCreated)
	login := do("POST", "/v1/auth/login", map[string]any{"email": "bearer-binding@olivares.ai", "password": "fixture-password-2026!"}, http.StatusOK)
	admin, _ = login["token"].(string)
	organization, _ := setupResult["organization"].(map[string]any)
	tenant, _ = organization["tenant_id"].(string)
	if admin == "" || tenant == "" {
		t.Fatal("setup did not create the organization and its administrator")
	}
	snapshot := do("GET", "/v1/console/mcp-gateway", nil, http.StatusOK)
	do("PUT", "/v1/console/mcp-gateway/session-tools", map[string]any{"version": snapshot["version"], "enabled": true}, http.StatusOK)
	profile := do("POST", "/v1/m/sessions/provider-profiles", map[string]any{"driver": "claude", "config_home": profileHome, "user_home": profileHome, "auth_source": "provider_account_home", "session_tools": []string{}, "session_permission_mode": "default", "display_name": "Bearer probe stub"}, http.StatusCreated)
	start := func(folder, name string) string {
		t.Helper()
		workspace := do("POST", "/v1/m/sessions/workspaces", map[string]any{"root_path": folder, "name": name}, http.StatusCreated)
		run := do("POST", "/v1/m/sessions/runs", map[string]any{"name": name, "transport": "stream-json", "permission_mode": "default", "isolation": "native", "workspace_ref": workspace["workspace_ref"], "provider_profile_ref": profile["profile_ref"]}, http.StatusCreated)
		ref, _ := run["run_ref"].(string)
		t.Cleanup(func() {
			doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/m/sessions/runs/"+ref+"/stop", admin, tenant, map[string]any{})
		})
		return ref
	}
	wait := func(path string) []byte {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
				return raw
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s was not written", path)
		return nil
	}
	// call returns the status of the session MCP endpoint and of the hook decision endpoint.
	call := func(ref, folder string) (int, int) {
		t.Helper()
		result := filepath.Join(folder, "bearer-result.json")
		_ = os.Remove(result)
		do("POST", "/v1/m/sessions/runs/"+ref+"/input", map[string]any{"message": map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "Call the session MCP endpoint."}}}, http.StatusAccepted)
		var out struct {
			Status     int    `json:"status"`
			HookStatus int    `json:"hook_status"`
			Error      string `json:"error"`
		}
		if err := json.Unmarshal(wait(result), &out); err != nil || out.Error != "" {
			t.Fatalf("the session's call did not complete: %v %s", err, out.Error)
		}
		return out.Status, out.HookStatus
	}

	runA := start(folderA, "A's session")
	bearerA := strings.TrimSpace(string(wait(filepath.Join(folderA, "own-bearer"))))
	if !strings.HasPrefix(bearerA, "olvsess_") {
		t.Fatalf("A's session holds no session bearer: %q", bearerA)
	}
	if mcp, hook := call(runA, folderA); mcp != http.StatusOK || hook != http.StatusOK {
		t.Fatalf("A presenting its own bearer: session MCP %d, hook decision %d; want 200 and 200", mcp, hook)
	}
	runB := start(folderB, "B's session")
	if bearerB := strings.TrimSpace(string(wait(filepath.Join(folderB, "own-bearer")))); bearerB == bearerA || !strings.HasPrefix(bearerB, "olvsess_") {
		t.Fatal("B's session holds no bearer of its own")
	}
	// B gets A's real bearer, as if it had leaked, and presents it in place of its own.
	if err := os.WriteFile(filepath.Join(folderB, "present-bearer"), []byte(bearerA), 0o600); err != nil {
		t.Fatal(err)
	}
	mcp, hook := call(runB, folderB)
	if mcp != http.StatusForbidden {
		t.Errorf("B presenting A's bearer to the session MCP endpoint = %d, want 403", mcp)
	}
	if hook != http.StatusForbidden {
		t.Errorf("B presenting A's bearer to the hook decision endpoint = %d, want 403", hook)
	}
	// A is still served with the same bearer afterwards.
	if mcp, hook := call(runA, folderA); mcp != http.StatusOK || hook != http.StatusOK {
		t.Fatalf("A presenting its own bearer after B's attempt: session MCP %d, hook decision %d; want 200 and 200", mcp, hook)
	}
}

// sessionBearerProbeAgent is the session's tool: it writes the bearer its launch gave it in its
// folder (for the test to hand over), and at each message it calls initialize on the session
// MCP endpoint its settings name and reports a finished Read to the hook decision endpoint its
// launch names (PostToolUse: no approval to wait for), with its own bearer or, when its folder
// holds present-bearer, with that one. It writes only the answers' statuses.
const sessionBearerProbeAgent = claudeStandInTurns + `import json, os, sys, urllib.request, urllib.error
print(json.dumps({'type':'system','subtype':'init','session_id':'bearer-probe'}),flush=True)
with open('own-bearer','w') as f: f.write(os.environ.get('OLIVARES_HOOK_PEP_TOKEN',''))
for line in turns():
    out = {}
    try:
        config = sys.argv[sys.argv.index('--mcp-config')+1]
        with open(config) as f: server = json.load(f)['mcpServers']['olivares']
        headers = {k:os.path.expandvars(v) for k,v in server['headers'].items()}
        if os.path.exists('present-bearer'):
            with open('present-bearer') as f: headers['Authorization'] = 'Bearer ' + f.read().strip()
        headers['Content-Type'] = 'application/json'
        body = json.dumps({'jsonrpc':'2.0','id':1,'method':'initialize','params':{'protocolVersion':'2025-11-25','capabilities':{},'clientInfo':{'name':'bearer-probe','version':'1'}}}).encode()
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        try:
            with opener.open(urllib.request.Request(server['url'],data=body,headers=headers),timeout=10) as response: out['status'] = response.status
        except urllib.error.HTTPError as response:
            out['status'] = response.code
        hook = urllib.request.Request(os.environ['OLIVARES_HOOK_PEP_URL'],data=json.dumps({'session_id':'bearer-probe','hook_event_name':'PostToolUse','tool_name':'Read','tool_input':{'file_path':'README.md'},'tool_response':{},'cwd':os.getcwd()}).encode(),headers={'Content-Type':'application/json','Authorization':headers['Authorization']})
        try:
            with opener.open(hook,timeout=10) as response: out['hook_status'] = response.status
        except urllib.error.HTTPError as response:
            out['hook_status'] = response.code
    except Exception as error:
        out['error'] = repr(error)
    with open('bearer-result.json','w') as f: json.dump(out,f)
`
