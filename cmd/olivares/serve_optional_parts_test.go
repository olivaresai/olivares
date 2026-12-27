// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license"
)

// heldServeOpts is a plaintext start whose console and gRPC listeners the test holds, so no
// other program takes their ports.
func heldServeOpts(t *testing.T) serveOptions {
	t.Helper()
	opts := serveOptions{insecure: true, dataDir: t.TempDir(), engine: "sqlite"}
	holdLoopbackListeners(t, &opts)
	return opts
}

// partsLeftOut is what the start over dataDir recorded of the parts it does not serve.
func partsLeftOut(t *testing.T, dataDir string) (parts []struct{ Part, Setting, Cause string }) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dataDir, "console.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		NotListening []struct{ Part, Setting, Cause string } `json:"not_listening"`
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	return record.NotListening
}

// An optional part of the server that cannot use its address is left out of the start, and the
// server serves. A guide gave a part the server's own gRPC port, and the whole server stopped:
// no console and no sessions, and systemd gave up after five tries. The start says which part
// is missing and why: on the service's status line, and to olivares doctor, which fails.
func TestServeStartsWithoutAPartThatCannotListen(t *testing.T) {
	for _, tc := range []struct {
		name, cause string
		addr        func(t *testing.T, grpcListen string) string
	}{
		{"the server's own gRPC address", "listener collision: grpc (--grpc-listen)", func(_ *testing.T, grpcListen string) string { return grpcListen }},
		{"an address another program has", "address already in use", func(t *testing.T, _ string) string {
			_, addr := bindAnnounceOccupy(t)
			return addr
		}},
		{"no port", "unknown port", func(*testing.T, string) string { return "127.0.0.1:no-such-port" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := heldServeOpts(t)
			t.Setenv("OLIVARES_HITL_CONFIG", writeBindAnnounceHITLConfig(t, tc.addr(t, opts.grpcListen)))
			status := listenNotify(t)

			res := runBindAnnounce(t, opts, &bindAnnounceBuffer{}, serveAnnounce(true), nil)
			if res.err != nil || !res.answered {
				t.Fatalf("serve ended with %v, console answered=%v; want the server serving without that part", res.err, res.answered)
			}
			left := partsLeftOut(t, opts.dataDir)
			if len(left) != 1 || left[0].Part != "approvals webhook receiver" ||
				left[0].Setting != "OLIVARES_HITL_CONFIG.listen" || !strings.Contains(left[0].Cause, tc.cause) {
				t.Fatalf("the start recorded %+v, want its approvals webhook receiver left out by %q", left, tc.cause)
			}
			if !slices.ContainsFunc(status(), func(line string) bool {
				return strings.Contains(line, "Serving: the console listens on port ") && strings.Contains(line, "Not listening: approvals webhook receiver")
			}) {
				t.Error("the service's status line does not name the part that is not listening")
			}
			o, deps := doctorFixture(t)
			o.dataDir = opts.dataDir
			report, code, err := runDoctor(t.Context(), o, deps)
			if err != nil {
				t.Fatal(err)
			}
			check := doctorCheckByName(report, "listeners")
			if code != exitcode.Err || check.Status != "fail" || !strings.Contains(check.Detail, "without its approvals webhook receiver") ||
				!strings.Contains(check.Detail, tc.cause) || !strings.Contains(check.Remediation, "file named by OLIVARES_HITL_CONFIG,") {
				t.Fatalf("olivares doctor = %+v (exit %d), want a failure that names the part, the cause and the setting", check, code)
			}
		})
	}
}

// Servers that share a data directory share the record of the last start. Doctor names the server
// that started last when it is another one, and says that the step is for it, so nobody changes the
// settings of the wrong machine. A record of this host, or one that names none, reads as before.
func TestDoctorNamesTheServerWhosePartDoesNotListen(t *testing.T) {
	here, err := os.Hostname()
	if err != nil {
		t.Skip("this host has no name")
	}
	if recorded := newConsoleState(consoleAddress{}, "", "", false).Server; recorded != here {
		t.Errorf("a start on %q records the server %q", here, recorded)
	}
	const step = `set "listen" to an address nothing else on that host listens on, in the file named by OLIVARES_HITL_CONFIG,`
	for server, other := range map[string]bool{"": false, here: false, "another-" + here: true} {
		for _, left := range []string{"", `{"part":"approvals webhook receiver","setting":"OLIVARES_HITL_CONFIG.listen","cause":"address already in use"}`} {
			o, deps := doctorFixture(t)
			record := `{"version":1,"booted_at":"2026-12-25T09:00:00Z","server":"` + server + `","listen":":8443","grpc_listen":":8444","not_listening":[` + left + `]}`
			if err := os.WriteFile(filepath.Join(o.dataDir, consoleStateFile), []byte(record), 0o600); err != nil {
				t.Fatal(err)
			}
			report, _, err := runDoctor(t.Context(), o, deps)
			if err != nil {
				t.Fatal(err)
			}
			check, want, wantStep := doctorCheckByName(report, "listeners"), "pass", ""
			if left != "" {
				want, wantStep = "fail", step
				if other {
					wantStep = "on " + server + ": " + step
				}
			}
			if check.Status != want || strings.HasPrefix(check.Detail, "the engine on "+server+" started at ") != other ||
				!strings.HasPrefix(check.Remediation, wantStep) {
				t.Errorf("the record of %q read on %q = %+v; want %s, the other server named only when it is another one, and the step %q", server, here, check, want, wantStep)
			}
		}
	}
}

// A part that does not listen enforces nothing, and the security posture says that it is off
// instead of on. A stop is as fast as ever: the agent gateway's task sweep, which starts with
// the gateway's server and not with its listener, ends with it.
func TestAPartThatCannotListenIsOffInTheSecurityPosture(t *testing.T) {
	const tenant = "11111111-1111-4111-8111-111111111111"
	opts := heldServeOpts(t)
	_, jwks := mintReviewToken(t, mcpReviewResource, "tools:read")
	gateway := filepath.Join(t.TempDir(), "agent-gateway.json")
	doc := strings.Replace(gatewayDocWithRevisionFields(jwks, "", `"tenant":"`+tenant+`"`), "{", `{"listen":"`+opts.grpcListen+`",`, 1)
	if err := os.WriteFile(gateway, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_AGENT_GATEWAY_CONFIG", gateway)
	writeCodexPEPConfig(t, `{"listen":"`+opts.grpcListen+`","tenant":"`+tenant+`"}`)

	states := map[string]string{}
	announce := func(*bindAnnounceRun) func(context.Context, io.Writer, *engine, consoleAddress) error {
		return func(_ context.Context, _ io.Writer, eng *engine, _ consoleAddress) error {
			if eng.mcpTaskSweepDone == nil {
				t.Error("premise: this gateway starts no task sweep")
			}
			for id, state := range postureStates(t, eng) {
				states[id] = state
			}
			return nil
		}
	}
	var stopping time.Time
	res := runBindAnnounce(t, opts, &bindAnnounceBuffer{}, announce, func(string) { stopping = time.Now() })
	if res.err != nil || !res.answered {
		t.Fatalf("serve ended with %v, console answered=%v; want the server serving without its gateway and its Codex hook server", res.err, res.answered)
	}
	if took := time.Since(stopping); took >= shutdownDrainBudget {
		t.Errorf("the stop took %v, all of its drain budget: the gateway's task sweep was never ended", took)
	}
	if states["mcp_gate"] != "off" || states["codex_hook"] != "off" || states["claude_code_hook"] != "on" {
		t.Errorf("enforcement points = %v, want the MCP gate and the Codex hook off, and the Claude Code hook on", states)
	}
	var parts []string
	for _, left := range partsLeftOut(t, opts.dataDir) {
		parts = append(parts, left.Part)
	}
	if !slices.Equal(parts, []string{"agent gateway", "Codex hook server"}) {
		t.Errorf("the start recorded %v as not listening, want the agent gateway and the Codex hook server", parts)
	}
}

// postureStates is the state of each enforcement point in the security posture that eng's first
// administrator reads.
func postureStates(t *testing.T, eng *engine) map[string]string {
	t.Helper()
	setup, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	h := eng.api.Handler()
	const email, password = "owner@olivares.invalid", "fixture-password-2026!"
	code, created, raw := doDemoViewJSON(t, h, http.MethodPost, "/v1/setup", "", "",
		map[string]any{"token": setup, "email": email, "password": password, "organization": "Posture"})
	if code != http.StatusCreated {
		t.Fatalf("setup = %d: %s", code, raw)
	}
	organization, _ := created["organization"].(map[string]any)
	tenant, _ := organization["tenant_id"].(string)
	_, login, _ := doDemoViewJSON(t, h, http.MethodPost, "/v1/auth/login", "", "", map[string]any{"email": email, "password": password})
	token, _ := login["token"].(string)
	code, _, raw = doDemoViewJSON(t, h, http.MethodGet, "/v1/security/posture", token, tenant, nil)
	var posture struct {
		Enforcement struct {
			Points []struct{ ID, State string }
		}
	}
	if err := json.Unmarshal([]byte(raw), &posture); err != nil || code != http.StatusOK || len(posture.Enforcement.Points) == 0 {
		t.Fatalf("security posture = %d (%v): %s", code, err, raw)
	}
	states := map[string]string{}
	for _, p := range posture.Enforcement.Points {
		states[p.ID] = p.State
	}
	return states
}

// The inference proxy on the server's gRPC port is the line the guide gave. A build that holds
// the proxy leaves it out and serves; a Community build has no proxy to leave out.
func TestTheInferenceProxyOnTheGRPCPortLeavesTheServerServing(t *testing.T) {
	opts := heldServeOpts(t)
	if err := saveNodeModuleSelection(opts.dataDir, append(standardModuleSelection(), "inferenceproxy"), time.Now()); err != nil {
		t.Fatal(err)
	}
	writeInferenceProxyRawConfig(t, `{"surface":"direct","listen":"`+opts.grpcListen+`"}`)
	saved := inferenceProxyEdition
	inferenceProxyEdition = func(*engine) string { return license.EditionEngineer }
	t.Cleanup(func() { inferenceProxyEdition = saved })

	res := runBindAnnounce(t, opts, &bindAnnounceBuffer{}, serveAnnounce(true), nil)
	if res.err != nil || !res.answered {
		t.Fatalf("serve ended with %v, console answered=%v; want the server serving without the inference proxy", res.err, res.answered)
	}
	left := partsLeftOut(t, opts.dataDir)
	if thisEdition.name == "community" {
		if len(left) != 0 {
			t.Fatalf("a Community build recorded %+v as not listening; it has no inference proxy", left)
		}
		return
	}
	if len(left) != 1 || left[0].Part != "inference proxy" || left[0].Setting != "OLIVARES_INFERENCE_PROXY_CONFIG.listen" ||
		!strings.Contains(left[0].Cause, "listener collision: grpc (--grpc-listen)") {
		t.Fatalf("the start recorded %+v, want the inference proxy left out by the gRPC listener", left)
	}
}
