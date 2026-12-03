// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// nativeWorkRefusal is the error a refused MCP work probe carries in its structured body; the
// zero value is the answer of a probe that is served. Each build's file declares
// nativeWorkProbeStatus and nativeWorkProbeRefusal: what that build's work port answers.
type nativeWorkRefusal struct {
	Code       string `json:"code"`
	Edition    string `json:"edition"`
	Capability string `json:"capability"`
}

// Run locally through heavy-job: this starts the production native runner with
// a provider-protocol fixture. The credential reaches the test only through a FIFO in
// the session's own folder, a channel its confinement keeps (a confined session runs
// behind its own network boundary, so a loopback server of this test is out of its
// reach); it passes through the kernel's pipe and is never written to disk or stdout.
func TestTaskIdentityNativeMCPAndInference(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			python, err := exec.LookPath("python3")
			if err != nil {
				t.Fatal("native identity qualification requires python3")
			}
			folder, home := t.TempDir(), t.TempDir()
			handback := filepath.Join(folder, ".task-credential")
			if err := syscall.Mkfifo(handback, 0o600); err != nil {
				t.Fatal(err)
			}
			// Opening a FIFO's read end waits for its writer: if the child never writes, this
			// opens the write end once so the reader below returns.
			t.Cleanup(func() {
				if w, err := os.OpenFile(handback, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					_ = w.Close()
				}
			})
			credentials := make(chan string, 1)
			go func() {
				f, err := os.Open(handback)
				if err != nil {
					return
				}
				defer f.Close()
				line, _ := bufio.NewReader(f).ReadString('\n')
				if credential := strings.TrimSpace(line); strings.HasPrefix(credential, sessionHookTokenPrefix) {
					credentials <- credential
				}
			}()
			agent := filepath.Join(t.TempDir(), "identity-agent.py")
			// The engine also runs the tool for its own reads, which carry no session credential:
			// its sign-in status (`auth status --json`) and its model catalog (a --print run with
			// no session persistence, modules/sessions/provider_catalog_tools.go). They answer and
			// exit; only the session hands its credential back.
			fixture := "#!" + python + "\nimport json, os, sys\n" +
				"if sys.argv[1:2] == ['auth']:\n    print(json.dumps({'loggedIn': True}), flush=True)\n    sys.exit(0)\n" +
				"if '--no-session-persistence' in sys.argv[1:]:\n    print(json.dumps({'type':'system','subtype':'init','session_id':'catalog-read'}), flush=True)\n    sys.exit(0)\n" +
				"with open(" + `"` + handback + `"` + ", 'w') as handback:\n    handback.write(os.environ['OLIVARES_HOOK_PEP_TOKEN'] + '\\n')\n" +
				"print(json.dumps({'type':'system','subtype':'init','session_id':'task-identity-native'}), flush=True)\n" +
				"for line in sys.stdin:\n    pass\n"
			if err := os.WriteFile(agent, []byte(fixture), 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"OLIVARES_SOURCES_CONFIG", "OLIVARES_AGENT_GATEWAY_CONFIG", "OLIVARES_HOOK_PEP_CONFIG", "OLIVARES_COMMUNICATION_ACTIVATION", envSessionTokenFile, envSessionRuntimeWIF} {
				t.Setenv(name, "")
			}
			t.Setenv(envSessionClaudeBin, agent)
			cfg := bootConfig{DataDir: t.TempDir(), Engine: backend, Version: "test", Logger: discardLog()}
			if backend == "postgres" {
				pg := enginetest.IsolatedPostgresSplitOwner(t)
				cfg.DSN, cfg.OwnerDSN, cfg.AdminDSN = pg.App, pg.Owner, pg.Admin
			}
			eng, err := boot(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = eng.Close() })
			entitled(t) // the inference proxy is licensed in the Business build
			if _, err := eng.authr.BootstrapSuperadmin(t.Context(), "native-identity@example.invalid", "native-identity-fixture-123"); err != nil {
				t.Fatal(err)
			}
			admin, _, err := eng.authr.Login(t.Context(), "native-identity@example.invalid", "native-identity-fixture-123", "fixture")
			if err != nil {
				t.Fatal(err)
			}
			var tenant string
			do := func(method, path string, body any, want int) map[string]any {
				t.Helper()
				code, result, raw := doDemoViewJSON(t, eng.api.Handler(), method, path, admin, tenant, body)
				if code != want {
					t.Fatalf("%s %s: HTTP %d, want %d: %s", method, path, code, want, raw)
				}
				return result
			}
			tenant = createOrganizationFixture(t, eng.store, "Native task identity", "native-task-identity").TenantID.String()
			policy := map[string]any{"record_mandatory": true, "gate_model_access": false, "gate_budget": false, "gate_residency": false, "gate_context_window": false, "gate_dlp_request": false, "gate_dlp_response": false}
			// The inference proxy is Olivares AI Engineer's (EDITIONS.md P10): the Messages half
			// of the task runs where the build carries the proxy, and the MCP half everywhere.
			proxied := thisEdition.name != "community"
			if proxied {
				do(http.MethodPut, "/v1/m/inferenceproxy/config", policy, http.StatusOK)
			}
			var forwards atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				forwards.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"msg_native_identity","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"fixture response"}],"stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":2}}`)
			}))
			t.Cleanup(upstream.Close)
			config, _ := json.Marshal(map[string]string{"listen": "127.0.0.1:0", "surface": "direct", "tenant": tenant, "base_url": upstream.URL, "upstream_key": "fixture-provider-key"})
			configPath := filepath.Join(t.TempDir(), "inferenceproxy.json")
			if err := os.WriteFile(configPath, config, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("OLIVARES_INFERENCE_PROXY_CONFIG", configPath)
			proxy, err := buildClaudeMessagesProxyServer(eng, discardLog(), "https://console.example.test")
			if err != nil || (proxy != nil) != proxied {
				t.Fatalf("build inference listener: %v (built %v, the edition includes the proxy %v)", err, proxy != nil, proxied)
			}
			var inference *httptest.Server
			if proxy != nil {
				inference = httptest.NewServer(proxy.Handler)
				t.Cleanup(inference.Close)
			}
			eng.gatewayConfig = &mcpgateway.Config{Listen: "127.0.0.1:0", SessionTools: true}
			gateway, err := buildAgentGatewayServer(eng, discardLog())
			if err != nil || gateway == nil {
				t.Fatalf("build MCP listener: %v", err)
			}
			mcp := httptest.NewServer(gateway.Handler)
			t.Cleanup(mcp.Close)
			pep, err := buildClaudeHookPEPServer(eng, discardLog())
			if err != nil || pep == nil {
				t.Fatalf("build launch hook listener: %v", err)
			}
			hooks := httptest.NewServer(pep.Handler)
			t.Cleanup(hooks.Close)
			if err := eng.hookCredentials().bindEndpoint(hooks.Listener.Addr().String()); err != nil {
				t.Fatal(err)
			}
			workspace := do(http.MethodPost, "/v1/m/sessions/workspaces", map[string]any{"root_path": folder, "name": "identity folder"}, http.StatusCreated)
			profile := do(http.MethodPost, "/v1/m/sessions/provider-profiles", map[string]any{"driver": "claude", "auth_source": "provider_account_home", "config_home": home, "user_home": home, "display_name": "identity fixture"}, http.StatusCreated)
			run := do(http.MethodPost, "/v1/m/sessions/runs", map[string]any{"name": "Native task identity", "transport": "stream-json", "permission_mode": "default", "isolation": "native", "workspace_ref": workspace["workspace_ref"], "provider_profile_ref": profile["profile_ref"]}, http.StatusCreated)
			if run["state"] != "running" {
				t.Fatalf("native fixture did not launch: %v", run)
			}
			runRef := run["run_ref"].(string)
			t.Cleanup(func() { do(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/stop", nil, http.StatusOK) })
			var bearer string
			select {
			case bearer = <-credentials:
			case <-time.After(testHangBound):
				t.Fatal("the native child did not receive its task credential")
			}
			principal, scope, err := eng.sessionHooks.Resolve(t.Context(), bearer)
			if err != nil {
				t.Fatalf("resolve native task credential: %v", err)
			}
			if scope.RunRef != runRef || principal.SessionRunRef != runRef || scope.SessionRef == "" || principal.SessionIdentity != scope.SessionRef || scope.Fence <= 0 || principal.SessionFence != scope.Fence {
				t.Fatal("native launch lost its session identity or claim fence")
			}
			// A human-launched run has a distinct session identity. AgentIdentity
			// is populated only when an authenticated agent drove the launch.
			if principal.Superadmin || principal.AgentIdentity != scope.AgentRef || scope.TenantID.String() != tenant || principal.SessionWorkspaceID != scope.WorkspaceID {
				t.Fatal("native launch changed its principal or tenant/workspace scope")
			}
			if scope.FolderPath != folder {
				t.Fatal("native launch lost its folder boundary")
			}
			call := func(endpoint, body string, want int, isMCP bool) {
				t.Helper()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+bearer)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("anthropic-version", "2023-06-01")
				if isMCP {
					// The session MCP endpoint takes the bearer only from its session: the test
					// calls it as the session's own proxy would, with the run's stamp.
					if stamp, ok := eng.sessionsMod.RunStamp(model.TenantID(tenant), runRef); ok {
						req.Header.Set(egress.OriginHeader, stamp)
					}
				}
				response, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				raw, err := io.ReadAll(response.Body)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(raw), bearer) {
					t.Fatal("native task response exposed its credential")
				}
				if response.StatusCode != want {
					t.Fatalf("%s: HTTP %d, want %d: %s", req.URL.Path, response.StatusCode, want, raw)
				}
				if isMCP && want == http.StatusOK {
					var result struct {
						Error  json.RawMessage `json:"error"`
						Result struct {
							IsError           bool `json:"isError"`
							StructuredContent struct {
								Status int `json:"http_status"`
								Body   struct {
									Error nativeWorkRefusal `json:"error"`
								} `json:"body"`
							} `json:"structuredContent"`
						} `json:"result"`
					}
					if err := json.Unmarshal(raw, &result); err != nil || len(result.Error) > 0 || result.Result.IsError != (nativeWorkProbeStatus >= 400) || result.Result.StructuredContent.Status != nativeWorkProbeStatus {
						t.Fatalf("native MCP work operation failed: %s", raw)
					}
					// A refusal is the work port's own, after the bearer was admitted: an
					// admission failure answers forbidden, not the edition refusal. The whole
					// refusal is held (code, edition and capability), and an answer that is not a
					// refusal carries no error at all.
					if got := result.Result.StructuredContent.Body.Error; got != nativeWorkProbeRefusal {
						t.Fatalf("native MCP work operation answered the refusal %+v, want %+v: %s", got, nativeWorkProbeRefusal, raw)
					}
				}
			}
			const workList = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"olivares_work_list","arguments":{"kind":"work","limit":5}}}`
			const message = `{"model":"claude-sonnet-4-6","max_tokens":16,"messages":[{"role":"user","content":[{"type":"text","text":"fixture"}]}]}`
			call(mcp.URL+"/session/mcp", workList, http.StatusOK, true)
			if inference != nil {
				call(inference.URL+"/v1/messages", message, http.StatusOK, false)
			}
			t.Log("native task: real MCP work operation and Messages accepted its provisioned bearer")
			beforeStop := forwards.Load()
			if inference != nil && beforeStop == 0 {
				t.Fatal("native task did not reach its inference provider")
			}
			do(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/stop", nil, http.StatusOK)
			deadline := time.Now().Add(10 * time.Second)
			for {
				ended := do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, nil, http.StatusOK)
				if ended["state"] == "stopped" {
					if ended["pid"] != nil {
						t.Fatal("stopped task still advertises its child process")
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("authorized native stop did not finish")
				}
				time.Sleep(10 * time.Millisecond)
			}
			call(mcp.URL+"/session/mcp", workList, http.StatusUnauthorized, true)
			if inference != nil {
				call(inference.URL+"/v1/messages", message, http.StatusUnauthorized, false)
			}
			if forwards.Load() != beforeStop {
				t.Fatal("stopped native task reached its inference provider")
			}
			t.Log("authorized native stop: MCP work and Messages refused the retained bearer")
		})
	}
}
