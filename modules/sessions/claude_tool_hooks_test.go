// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// toolHookRun is a live Claude Code session with both hooks, on a scripted tool.
type toolHookRun struct {
	t      *testing.T
	m      *Module
	tenant model.TenantID
	ref    string
	fr     *fakeRunner
}

func toolHookHarness(t *testing.T, fr *fakeRunner) (*Module, model.TenantID) {
	t.Helper()
	useClaudeManagedSettingsDir(t, t.TempDir())
	gate := &spyGate{inner: LaunchDecision{Allowed: true, InjectEnv: []EnvVar{
		{Name: "OLIVARES_HOOK_PEP_URL", Value: "https://127.0.0.1:7/v1/hooks"},
		{Name: "OLIVARES_HOOK_PEP_TOKEN", Value: "pep-token"},
	}}}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()), WithLaunchGate(gate),
		WithClaudeHookPEP(t.TempDir(), "/usr/local/bin/olivares"))
	return m, tenant
}

func startToolHookRun(t *testing.T) *toolHookRun {
	t.Helper()
	fr := &fakeRunner{initSID: "sess-hooks"}
	m, tenant := toolHookHarness(t, fr)
	dto, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU,
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	return &toolHookRun{t: t, m: m, tenant: tenant, ref: dto.RunRef, fr: fr}
}

// ask is Claude Code asking the registered callback about a tool call.
func (r *toolHookRun) ask(request, id, tool, input string) {
	r.t.Helper()
	r.write(fmt.Sprintf(`{"type":"control_request","request_id":%q,"flush":true,"request":{"subtype":"hook_callback","callback_id":%q,"input":%s,"tool_use_id":%q}}`,
		request, claudeToolHookCallback, hookPayload(id, tool, input), id))
}

func (r *toolHookRun) write(line string) {
	r.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(line)}
}

func hookPayload(id, tool, input string) string {
	return fmt.Sprintf(`{"session_id":"s","hook_event_name":"PreToolUse","tool_name":%q,"tool_input":%s,"tool_use_id":%q}`, tool, input, id)
}

// command is the command hook asking the endpoint about a call.
func (r *toolHookRun) command(ctx context.Context, payload string) (context.Context, func([]byte)) {
	return r.m.BeginToolHook(ctx, r.tenant, r.ref, []byte(payload))
}

type hookReply struct{ permission, reason, line string }

// reply waits for what the engine answered to request.
func (r *toolHookRun) reply(request string) hookReply {
	r.t.Helper()
	var got hookReply
	waitFor(r.t, "the answer to "+request, func() bool {
		var ok bool
		got, ok = r.replied(request)
		return ok
	})
	return got
}

func (r *toolHookRun) replied(request string) (hookReply, bool) {
	p := r.fr.lastProc()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, line := range p.sent {
		var f struct {
			Type     string `json:"type"`
			Response struct {
				Subtype   string `json:"subtype"`
				RequestID string `json:"request_id"`
				Response  struct {
					Output struct {
						Event      string `json:"hookEventName"`
						Permission string `json:"permissionDecision"`
						Reason     string `json:"permissionDecisionReason"`
					} `json:"hookSpecificOutput"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &f) != nil || f.Type != "control_response" || f.Response.RequestID != request {
			continue
		}
		if f.Response.Subtype != "success" {
			r.t.Errorf("the answer to %s is %q, want success", request, f.Response.Subtype)
		}
		return hookReply{f.Response.Response.Output.Permission, f.Response.Response.Output.Reason, string(line)}, true
	}
	return hookReply{}, false
}

func hookAnswer(permission string) []byte {
	return []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"` + permission + `","permissionDecisionReason":"decided"}}`)
}

const bashInput = `{"command":"make test","description":"run the tests"}`

// Create and resume register the hooks before the session is running, and the answer
// fills the "/" menu.
func TestClaudeToolHooksAreRegisteredAtEveryStart(t *testing.T) {
	r := startToolHookRun(t)
	check := func(when string) {
		t.Helper()
		var req struct {
			Request struct {
				Hooks map[string][]struct {
					Matcher string   `json:"matcher"`
					IDs     []string `json:"hookCallbackIds"`
					Timeout int      `json:"timeout"`
				} `json:"hooks"`
			} `json:"request"`
		}
		p := r.fr.lastProc()
		p.mu.Lock()
		err := json.Unmarshal(p.registered, &req)
		first := len(p.sent)
		p.mu.Unlock()
		if err != nil {
			t.Fatalf("%s: no registration: %v", when, err)
		}
		if first != 0 {
			t.Fatalf("%s: %d inputs before the registration was confirmed", when, first)
		}
		tool := req.Request.Hooks["PreToolUse"]
		if len(tool) != 1 || tool[0].Matcher != "*" || len(tool[0].IDs) != 1 || tool[0].Timeout != int(ClaudeHookPEPCommandTimeout/time.Second) {
			t.Fatalf("%s: PreToolUse registration = %+v", when, tool)
		}
		if len(req.Request.Hooks["UserPromptSubmit"]) != 1 {
			t.Fatalf("%s: no prompt callback: %+v", when, req.Request.Hooks)
		}
	}
	check("create")
	got, err := r.m.runToolCommands(context.Background(), r.tenant, r.ref)
	if err != nil || len(got.Commands) != 1 || got.Commands[0].Name != "review" {
		t.Fatalf("menu = %+v, %v; want the registration's own answer", got, err)
	}
	if n := r.fr.lastProc().sentCount(); n != 0 {
		t.Fatalf("the menu asked the tool again (%d)", n)
	}
	if _, err := r.m.stopRun(context.Background(), r.tenant, r.ref, actorU, actorKindU); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.resumeRun(context.Background(), r.tenant, r.ref, actorU, actorKindU, ""); err != nil {
		t.Fatal(err)
	}
	check("resume")
}

// A Claude Code that does not confirm the registration does not get a session, and the
// refusal names a version that works.
func TestClaudeToolHooksRefusedStopTheStart(t *testing.T) {
	fr := &fakeRunner{hooks: "refuse"}
	m, tenant := toolHookHarness(t, fr)
	_, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU,
	})
	if statusOf(err) != http.StatusConflict || !strings.Contains(err.Error(), claudeOldestSupported()) {
		t.Fatalf("create = %v, want 409 naming Claude Code %s", err, claudeOldestSupported())
	}
	if !fr.lastProc().finished() {
		t.Fatal("the refused tool still runs")
	}
}

// The prompt callback only proves the registration, and neither question reaches the
// session's stream.
func TestClaudeToolHookQuestionsAreNotPublished(t *testing.T) {
	r := startToolHookRun(t)
	r.write(`{"type":"control_request","request_id":"p1","request":{"subtype":"hook_callback","callback_id":"` + claudePromptHookCallback + `","input":{"hook_event_name":"UserPromptSubmit","prompt":"hi"}}}`)
	if got := r.reply("p1"); got.permission != "" || !strings.Contains(got.line, `"response":{}`) {
		t.Fatalf("prompt answer = %s", got.line)
	}
	r.ask("q1", "toolu_1", "Bash", bashInput)
	_, finish := r.command(context.Background(), hookPayload("toolu_1", "Bash", bashInput))
	finish(hookAnswer("allow"))
	r.reply("q1")
	r.write(`{"type":"system","subtype":"status","note":"after"}`)
	lr, _ := r.m.rt.getLive(r.tenant, r.ref)
	waitFor(t, "the later frame", func() bool {
		frames := lr.ring.readFrom(0).frames
		return len(frames) > 0 && strings.Contains(string(frames[len(frames)-1].Data), "after")
	})
	for _, f := range lr.ring.readFrom(0).frames {
		if strings.Contains(string(f.Data), "hook_callback") || strings.Contains(string(f.Data), commandsRequestPrefix) {
			t.Fatalf("published: %s", f.Data)
		}
	}
}

// The decision the command hook got is the one Claude Code reads here, whichever of the
// two asks first, with the input the policy put in place of the tool's.
func TestClaudeToolHookGivesTheSameDecision(t *testing.T) {
	rewritten := []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"make test --dry-run"}}}`)
	for _, c := range []struct {
		name, permission string
		answer           []byte
	}{{"allow", "allow", hookAnswer("allow")}, {"deny", "deny", hookAnswer("deny")}, {"rewrite", "allow", rewritten}} {
		for _, first := range []string{"command", "callback"} {
			t.Run(c.name+", "+first+" first", func(t *testing.T) {
				r := startToolHookRun(t)
				if first == "callback" {
					r.ask("q1", "toolu_1", "Bash", bashInput)
					time.Sleep(20 * time.Millisecond)
				}
				_, finish := r.command(context.Background(), hookPayload("toolu_1", "Bash", `{ "description":"run the tests", "command":"make test" }`))
				if first == "command" {
					r.ask("q1", "toolu_1", "Bash", bashInput)
				}
				time.Sleep(20 * time.Millisecond)
				if _, early := r.replied("q1"); early {
					t.Fatal("answered before the decision")
				}
				finish(c.answer)
				got := r.reply("q1")
				if got.permission != c.permission {
					t.Fatalf("answer = %+v, want %s", got, c.permission)
				}
				if c.name == "rewrite" && !strings.Contains(got.line, `"updatedInput":{"command":"make test --dry-run"}`) {
					t.Fatalf("the rewritten input is missing: %s", got.line)
				}
			})
		}
	}
}

// The command hook sends the path it resolved and, beside it, the path the tool wrote: the
// call is the tool's.
func TestClaudeToolHookKnowsAResolvedPath(t *testing.T) {
	r := startToolHookRun(t)
	payload := `{"hook_event_name":"PreToolUse","tool_name":"Edit","tool_use_id":"toolu_1","tool_input":{"file_path":"/srv/real/a.txt","old_string":"a","new_string":"b"},"olivares_original_paths":{"file_path":"/srv/link/a.txt"}}`
	_, finish := r.command(context.Background(), payload)
	finish(hookAnswer("allow"))
	r.ask("q1", "toolu_1", "Edit", `{"file_path":"/srv/link/a.txt","old_string":"a","new_string":"b"}`)
	if got := r.reply("q1"); got.permission != "allow" {
		t.Fatalf("answer = %+v, want allow", got)
	}
}
