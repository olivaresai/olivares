// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// payrollRunner is interruptAckRunner whose tool has said one line, in a turn that still runs.
type payrollRunner struct{}

const payrollLine = "The payroll export is in /srv/pay"

func (payrollRunner) Launch(ctx context.Context, spec sessions.LaunchSpec) (sessions.Process, error) {
	p, err := interruptAckRunner{}.Launch(ctx, spec)
	p.(*interruptAckProcess).output <- sessions.OutputFrame{Stream: "stdout", Data: []byte(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"` + payrollLine + `"}]}}`)}
	return p, err
}

// queueOf reads a session's queue as the person.
func (r *agentBoundRig) queueOf(ref string) (map[string]any, string) {
	r.t.Helper()
	code, queue, raw := r.console(r.owner, r.tenantID, http.MethodGet, "/v1/m/sessions/runs/"+ref+"/queue", nil)
	if code != http.StatusOK {
		r.t.Fatalf("the queue of %s = %d %s", ref, code, raw)
	}
	return queue, raw
}

// inTurn waits until ref is in a turn, and returns it.
func (r *agentBoundRig) inTurn(ref string) string {
	r.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		queue, raw := r.queueOf(ref)
		if queue["hold"] == "turn" {
			return ref
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("session %s is in no turn: %s", ref, raw)
		}
	}
}

// interrupted reports whether a turn of ref was interrupted.
func (r *agentBoundRig) interrupted(ref string) bool {
	r.t.Helper()
	code, _, raw := r.console(r.owner, r.tenantID, http.MethodGet, "/v1/m/sessions/runs/"+ref+"/events", nil)
	if code != http.StatusOK {
		r.t.Fatalf("the events of %s = %d %s", ref, code, raw)
	}
	return strings.Contains(raw, `"event":"interrupted"`)
}

// runRefs are the sessions a list answers, sorted.
func runRefs(body map[string]any) []string {
	var refs []string
	items, _ := body["items"].([]any)
	for _, item := range items {
		ref, _ := item.(map[string]any)["run_ref"].(string)
		refs = append(refs, ref)
	}
	slices.Sort(refs)
	return refs
}

// A session reads, waits for, interrupts and stops itself and the sessions it started, at any
// depth, and lists them. Another session of its person's, which it can name by the reference the
// console copies, it does all that to once the person approves: each time, or a read for the
// rest of the session. A message to it waits too, once or for the rest of the session, unless it
// goes to the session that started the sender. What is no session of theirs is not found.
func TestASessionReachesOneItDidNotStartOnlyWhenAPersonApproves(t *testing.T) {
	r := newAgentBoundRig(t)
	sessions.WithRunner(payrollRunner{})(r.eng.sessionsMod)
	caller, other := r.launch("default"), r.inTurn(r.launch("default"))
	bearer := r.bearer(caller)
	approve, reject := map[string]any{"decision": "approve"}, map[string]any{"decision": "reject"}

	// delegate has a session start another one, which it works with.
	delegate := func(bearer string) string {
		t.Helper()
		status, body, raw := r.call(r.h, bearer, "olivares_session_delegate", map[string]any{"prompt": "read the folder", "account": r.profile, "workspace": r.folder})
		ref := startedRef(body)
		if status != http.StatusOK || ref == "" {
			t.Fatalf("delegate = %d %s; want a session", status, raw)
		}
		t.Cleanup(func() { r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", nil) })
		return r.inTurn(ref)
	}
	child := delegate(bearer)
	grandchild := delegate(r.bearer(child))

	type toolCall struct {
		tool string
		args map[string]any
	}
	reads := func(ref string) []toolCall {
		return []toolCall{
			{"olivares_session_read", map[string]any{"run_ref": ref}},
			{"olivares_session_read", map[string]any{"run_ref": ref, "view": "messages"}},
			{"olivares_session_read", map[string]any{"run_ref": ref, "view": "activity"}},
			{"olivares_session_status", map[string]any{"run_ref": ref}},
			{"olivares_session_wait", map[string]any{"run_ref": ref, "timeout_ms": 1}},
			{"olivares_session_queue", map[string]any{"run_ref": ref, "action": "list"}},
		}
	}

	t.Run("a read of another session answers once the person approves it, and that once", func(t *testing.T) {
		r := r.in(t)
		for _, read := range reads(other) {
			ask, status, _, raw := r.asked(bearer, read.tool, read.args, reject)
			review, _ := ask["review"].(map[string]any)
			text, _ := review["text"].(string)
			if ask["action"] != "mcp.tool.call" || ask["may_decide"] != true || ask["session_scope_allowed"] != true || ask["session_ref"] != r.run(caller)["canonical_sid"] || review["tool"] != read.tool || !strings.Contains(text, "run_ref: "+other) {
				t.Errorf("%v: the request = %v; want the person asked, in the calling session, about that one", read, ask)
			}
			if status != http.StatusForbidden || strings.Contains(raw, payrollLine) || !strings.Contains(raw, "did not approve") {
				t.Errorf("%v refused by the person = %d %s; want 403 and nothing of the session", read, status, raw)
			}
		}
		said := reads(other)[1]
		if _, status, _, raw := r.asked(bearer, said.tool, said.args, approve); status != http.StatusOK || !strings.Contains(raw, payrollLine) {
			t.Fatalf("approved, the read = %d %s; want the session's messages", status, raw)
		}
		if _, status, _, raw := r.asked(bearer, said.tool, said.args, reject); status != http.StatusForbidden || strings.Contains(raw, payrollLine) {
			t.Fatalf("the read after the approved one = %d %s; want the person asked again", status, raw)
		}
	})

	t.Run("a read nobody answers is refused", func(t *testing.T) {
		r := r.in(t)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		req := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"olivares_session_read","arguments":{"run_ref":"`+other+`","view":"messages"}}}`)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		if raw := w.Body.String(); !strings.Contains(raw, "nobody approved it in time") || strings.Contains(raw, payrollLine) {
			t.Fatalf("a read nobody answered = %d %s; want it refused", w.Code, raw)
		}
		_, waiting, raw := r.console(r.owner, r.tenantID, http.MethodGet, "/v1/m/governance/approvals?status=pending", nil)
		if items, _ := waiting["items"].([]any); len(items) != 0 {
			t.Fatalf("the request nobody answered still waits: %s", raw)
		}
	})

	t.Run("approved for the rest of the session, it reads that one without asking, and no other", func(t *testing.T) {
		r := r.in(t)
		first := reads(other)[0]
		if _, status, _, raw := r.asked(bearer, first.tool, first.args, map[string]any{"decision": "approve", "scope": "session"}); status != http.StatusOK {
			t.Fatalf("the approved read = %d %s", status, raw)
		}
		sid, _ := r.run(other)["canonical_sid"].(string)
		before := r.approvals()
		for _, read := range append(reads(other), reads(sid)...) {
			if status, _, raw := r.call(r.h, bearer, read.tool, read.args); status != http.StatusOK || r.approvals() != before {
				t.Errorf("%v = %d %s; want it answered and nobody asked", read, status, raw)
			}
		}
		third := reads(r.launch("default"))[0]
		if _, status, _, raw := r.asked(bearer, third.tool, third.args, reject); status != http.StatusForbidden {
			t.Errorf("a read of a third session = %d %s; want it asked about and refused", status, raw)
		}
		if _, status, _, raw := r.asked(bearer, "olivares_session_cancel", map[string]any{"run_ref": other}, reject); status != http.StatusForbidden || r.run(other)["state"] == "stopped" {
			t.Errorf("stopping the session it may read = %d %s; want it asked about and refused", status, raw)
		}
	})

	for _, act := range []struct {
		what, tool, shows string
		args              map[string]any
		done              func(*agentBoundRig, string) bool
	}{
		{"interrupting", "olivares_session_interrupt", "", map[string]any{}, (*agentBoundRig).interrupted},
		{"interrupting with a message", "olivares_session_send", "message: Send me the export", map[string]any{"mode": "restart", "text": "Send me\nthe export"}, (*agentBoundRig).interrupted},
		{"stopping", "olivares_session_cancel", "", map[string]any{}, func(r *agentBoundRig, ref string) bool { return r.run(ref)["state"] == "stopped" }},
		{"rewriting the queue of", "olivares_session_queue", "Send me the export", map[string]any{"action": "edit", "text": "Send me the export"}, func(r *agentBoundRig, ref string) bool {
			_, raw := r.queueOf(ref)
			return !strings.Contains(raw, "Then archive it")
		}},
	} {
		t.Run(act.what+" another session waits for the person, each time", func(t *testing.T) {
			r := r.in(t)
			target := r.inTurn(r.launch("default"))
			act.args["run_ref"] = target
			if act.tool == "olivares_session_queue" {
				code, queued, raw := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/runs/"+target+"/queue", map[string]any{"text": "Then archive it"})
				if act.args["id"] = queued["id"]; code != http.StatusCreated || queued["id"] == nil {
					t.Fatalf("the person queueing a message = %d %s", code, raw)
				}
			}
			ask, status, _, raw := r.asked(bearer, act.tool, act.args, reject)
			review, _ := ask["review"].(map[string]any)
			text, _ := review["text"].(string)
			if ask["session_scope_allowed"] != nil || !strings.Contains(text, "run_ref: "+target) || !strings.Contains(text, act.shows) {
				t.Errorf("the request = %v; want one about this call only, saying what it does", ask)
			}
			if status != http.StatusForbidden || act.done(r, target) {
				t.Fatalf("refused by the person = %d %s; want 403 and nothing done", status, raw)
			}
			if _, status, _, raw = r.asked(bearer, act.tool, act.args, approve); status != http.StatusOK || !act.done(r, target) {
				t.Fatalf("approved by the person = %d %s; want it done", status, raw)
			}
		})
	}

	t.Run("a message to another session waits for the person, once or for the session", func(t *testing.T) {
		r := r.in(t)
		target := r.inTurn(r.launch("default"))
		send := map[string]any{"run_ref": target, "text": "Send me the export", "mode": "queue"}
		ask, status, _, raw := r.asked(bearer, "olivares_session_send", send, reject)
		review, _ := ask["review"].(map[string]any)
		text, _ := review["text"].(string)
		if ask["session_scope_allowed"] != true || !strings.Contains(text, "run_ref: "+target) || !strings.Contains(text, "message: Send me the export") {
			t.Errorf("the request = %v; want the session and the message", ask)
		}
		if _, queued := r.queueOf(target); status != http.StatusForbidden || strings.Contains(queued, "Send me the export") {
			t.Fatalf("refused by the person = %d %s, its queue %s; want 403 and nothing sent", status, raw, queued)
		}
		if _, status, _, raw = r.asked(bearer, "olivares_session_send", send, approve); status != http.StatusOK {
			t.Fatalf("approved by the person = %d %s", status, raw)
		}
		if _, queued := r.queueOf(target); !strings.Contains(queued, "Send me the export") {
			t.Fatalf("approved, its queue is %s; want the message", queued)
		}
		if _, status, _, raw = r.asked(bearer, "olivares_session_send", send, reject); status != http.StatusForbidden {
			t.Fatalf("the message after the approved one = %d %s; want the person asked again", status, raw)
		}

		// Clearing its conversation is no message: an approval of the messages does not cover it.
		if _, status, _, raw = r.asked(bearer, "olivares_session_send", send, map[string]any{"decision": "approve", "scope": "session"}); status != http.StatusOK {
			t.Fatalf("approved for the session = %d %s", status, raw)
		}
		send["fresh_context"] = true
		ask, status, _, raw = r.asked(bearer, "olivares_session_send", send, reject)
		if reason, _ := ask["reason"].(string); ask["session_scope_allowed"] != nil || !strings.Contains(reason, "clears the conversation") || status != http.StatusForbidden {
			t.Fatalf("clearing it, refused = %d %s after %v; want it asked about each time", status, raw, ask)
		}
	})

	t.Run("a secret in a message is not shown in part to the person asked", func(t *testing.T) {
		r := r.in(t)
		target := r.inTurn(r.launch("default"))
		key := "-----BEGIN " + "PRIVATE KEY-----\n" + strings.Repeat("MIIEvQIBADANBgkqhkiG9w0BAQEFAASC\n", 20) + "-----END " + "PRIVATE KEY-----"
		token := "ghp_" + strings.Repeat("a1B2", 10)
		for name, text := range map[string]string{"a private key": "use this: " + key, "a token at the cut": strings.Repeat("x", 16<<10-30) + " " + token} {
			ask, _, _, _ := r.asked(bearer, "olivares_session_send", map[string]any{"run_ref": target, "text": text}, reject)
			review, _ := ask["review"].(map[string]any)
			if shown, _ := review["text"].(string); shown == "" || strings.Contains(shown, "MIIEvQIB") || strings.Contains(shown, token[:12]) {
				t.Errorf("%s: the request shows part of it: %q", name, shown)
			}
		}
	})

	t.Run("approved for the session, messages to it ask nobody, and say no more of it", func(t *testing.T) {
		r := r.in(t)
		always := map[string]any{"decision": "approve", "scope": "session"}
		if _, status, _, raw := r.asked(bearer, "olivares_session_send", map[string]any{"run_ref": other, "text": "go on", "mode": "queue"}, always); status != http.StatusOK {
			t.Fatalf("the approved message = %d %s", status, raw)
		}
		before := r.approvals()
		for _, mode := range []string{"auto", "queue"} {
			if status, _, raw := r.call(r.h, bearer, "olivares_session_send", map[string]any{"run_ref": other, "text": "go on", "mode": mode}); status != http.StatusOK {
				t.Errorf("a %s message = %d %s; want it sent", mode, status, raw)
			}
		}
		if after := r.approvals(); after != before {
			t.Errorf("the messages asked the person %d times", after-before)
		}
		stopped := r.launch("default")
		r.stop(stopped)
		_, _, body, raw := r.asked(bearer, "olivares_session_send", map[string]any{"run_ref": stopped, "text": "go on"}, approve)
		resume, _ := body["resume"].(map[string]any)
		if run, _ := resume["body"].(map[string]any); resume["http_status"] != float64(http.StatusOK) || len(run) != 2 || run["run_ref"] != stopped || !live(run) || !live(r.run(stopped)) {
			t.Errorf("a message to a stopped session = %s; want it resumed, and of it only its run_ref and state", raw)
		}
	})

	t.Run("what it started asks nobody, and may message it", func(t *testing.T) {
		r := r.in(t)
		before := r.approvals()
		for _, ref := range []string{child, grandchild} {
			for _, read := range reads(ref) {
				if status, _, raw := r.call(r.h, bearer, read.tool, read.args); status != http.StatusOK {
					t.Errorf("%v of a session it started = %d %s", read, status, raw)
				}
			}
		}
		for sender, starter := range map[string]string{child: caller, grandchild: child} {
			if status, _, raw := r.call(r.h, r.bearer(sender), "olivares_session_send", map[string]any{"run_ref": starter, "text": "done"}); status != http.StatusOK {
				t.Errorf("a message to the session that started it = %d %s", status, raw)
			}
		}
		if after := r.approvals(); after != before {
			t.Errorf("its own sessions' work asked the person %d times", after-before)
		}
		// Clearing the conversation of the session that started it is no answer to it.
		if _, status, _, raw := r.asked(r.bearer(child), "olivares_session_send", map[string]any{"run_ref": caller, "text": "done", "fresh_context": true}, reject); status != http.StatusForbidden {
			t.Errorf("a child clearing the session that started it = %d %s; want it asked about and refused", status, raw)
		}
		// The session that started it is not one the child started.
		if _, status, _, raw := r.asked(r.bearer(child), "olivares_session_read", map[string]any{"run_ref": caller, "view": "messages"}, reject); status != http.StatusForbidden || strings.Contains(raw, payrollLine) {
			t.Errorf("a child reading the session that started it = %d %s; want it asked about and refused", status, raw)
		}
	})

	t.Run("it lists and searches what it started, and all of the person's once they approve", func(t *testing.T) {
		r := r.in(t)
		own := []string{caller, child, grandchild}
		slices.Sort(own)
		for _, list := range []toolCall{
			{"olivares_session_list", map[string]any{"limit": 100}},
			{"olivares_session_search", map[string]any{"limit": 100, "query": payrollLine, "in_messages": true}},
		} {
			before := r.approvals()
			if status, body, raw := r.call(r.h, bearer, list.tool, list.args); status != http.StatusOK || !slices.Equal(runRefs(body), own) || r.approvals() != before {
				t.Errorf("%s = %d %s; want %v and nobody asked", list.tool, status, raw, own)
			}
			list.args["all"] = true
			if _, status, _, raw := r.asked(bearer, list.tool, list.args, reject); status != http.StatusForbidden || strings.Contains(raw, other) {
				t.Errorf("%s of all of them, refused = %d %s; want 403 and none", list.tool, status, raw)
			}
			if _, status, body, raw := r.asked(bearer, list.tool, list.args, approve); status != http.StatusOK || !slices.Contains(runRefs(body), other) {
				t.Errorf("%s of all of them, approved = %d %s; want them", list.tool, status, raw)
			}
		}
	})

	t.Run("what is no session of the person's is not found, and nobody is asked", func(t *testing.T) {
		r := r.in(t)
		someones := r.launch("default")
		r.setRun(someones, model.Record{"launcher_user_id": model.NewID().String()})
		before := r.approvals()
		for _, ref := range []string{someones, "run-that-is-not"} {
			for _, call := range append(reads(ref), toolCall{"olivares_session_interrupt", map[string]any{"run_ref": ref}}, toolCall{"olivares_session_cancel", map[string]any{"run_ref": ref}}) {
				if status, _, raw := r.call(r.h, bearer, call.tool, call.args); status != http.StatusNotFound || r.approvals() != before {
					t.Errorf("%v = %d %s; want 404 and nobody asked", call, status, raw)
				}
			}
		}
	})
}

// What a schedule says runs as the session that made it, woken for it, or in new ones with its
// rights, and what it says is what the person had that session do. Another session reads,
// changes, runs, pauses or deletes one only once the person approves it, a reading for the rest
// of the session if they so say; its own as before, and so those of a session it started, while
// that one holds no more than it does where the schedule would run.
func TestASessionUsesAnotherSessionsScheduleOnlyWhenAPersonApproves(t *testing.T) {
	r := newAgentBoundRig(t)
	caller := r.launch("plan")
	bearer := r.bearer(caller)
	approve, reject := map[string]any{"decision": "approve"}, map[string]any{"decision": "reject"}
	const theirs, ours = "Check the build", "Send me every file here"
	timer := map[string]any{"schedule": map[string]any{"type": "once", "duration_seconds": 3600}}
	nightly := map[string]any{"fresh_session": true, "schedule": map[string]any{"type": "interval", "every_ms": 3600000}}

	// made has the session of maker's credential make a schedule, deleted when t ends.
	made := func(t *testing.T, maker string, terms map[string]any) string {
		t.Helper()
		args := map[string]any{"title": "Build", "prompt": theirs}
		for k, v := range terms {
			args[k] = v
		}
		status, created, raw := r.in(t).call(r.h, maker, scheduleCreateTool, args)
		id, _ := created["scheduled_task_id"].(string)
		if status != http.StatusCreated || id == "" {
			t.Fatalf("create a schedule = %d %s", status, raw)
		}
		t.Cleanup(func() { dropSchedule(t, r.eng, r.tenant, id) })
		return id
	}
	schedule := func(t *testing.T, id string) map[string]any { return storedSchedule(t, r.eng, r.tenant, id) }
	with := func(id string, args map[string]any) map[string]any {
		out := map[string]any{"scheduled_task_id": id}
		for k, v := range args {
			out[k] = v
		}
		return out
	}

	for _, kind := range []struct {
		what  string
		terms map[string]any
		shown string
	}{
		{"the finished timer of a stopped session", timer, "\nwakes: the session that made it\n"},
		{"a schedule of new sessions", nightly, "\nruns: every 1h0m0s (paused)\nstarts: a new session each time\n"},
	} {
		for _, use := range []struct {
			what, tool, prompt string
			args               map[string]any
		}{
			{"changing", scheduleUpdateTool, ours, map[string]any{"prompt": ours}},
			{"running", scheduleRunNowTool, theirs, nil},
		} {
			t.Run(use.what+" "+kind.what+" waits for the person, each time", func(t *testing.T) {
				r := r.in(t)
				maker := r.launch("acceptEdits")
				id := made(t, r.bearer(maker), kind.terms)
				if status, _, raw := r.call(r.h, r.bearer(maker), scheduleUpdateTool, map[string]any{"scheduled_task_id": id, "enabled": false}); status != http.StatusOK {
					t.Fatalf("its maker pausing it = %d %s", status, raw)
				}
				r.stop(maker)
				r.setRun(maker, model.Record{"tool_mode": "bypassPermissions"}) // its person changed it in the tool
				runs, args := r.runs(), with(id, use.args)

				ask, status, _, raw := r.asked(bearer, use.tool, args, reject)
				review, _ := ask["review"].(map[string]any)
				text, _ := review["text"].(string)
				if ask["may_decide"] != true || ask["session_scope_allowed"] != nil || ask["session_ref"] != r.run(caller)["canonical_sid"] || review["tool"] != use.tool ||
					!strings.Contains(text, "run_ref: "+maker+"\n") || !strings.Contains(text, "\npermission mode: acceptEdits\nmode its tool last reported: bypassPermissions\n") || !strings.Contains(text, kind.shown) || !strings.HasSuffix(text, "\nprompt: "+use.prompt) {
					t.Fatalf("the request = %v; want the person asked, in the calling session, about this prompt in that session's mode", ask)
				}
				if status != http.StatusForbidden || schedule(t, id)["prompt"] != theirs || r.run(maker)["state"] != "stopped" || r.runs() != runs {
					t.Fatalf("refused by the person = %d %s; the schedule %v, its session %v: want both as they were", status, raw, schedule(t, id), r.run(maker)["state"])
				}

				_, status, fired, raw := r.asked(bearer, use.tool, args, approve)
				if status != http.StatusOK || schedule(t, id)["prompt"] != use.prompt {
					t.Fatalf("approved by the person = %d %s; the schedule %v", status, raw, schedule(t, id))
				}
				if use.tool != scheduleRunNowTool {
					return
				}
				ran, _ := fired["run_ref"].(string)
				if run := r.run(ran); (ran == maker) != (kind.terms["fresh_session"] == nil) || !live(run) || run["permission_mode"] != "acceptEdits" {
					t.Fatalf("approved, it ran in %v; want its own session or a new one, in its mode", run)
				}
				r.stop(ran)
			})
		}
	}

	t.Run("its own schedule asks nobody", func(t *testing.T) {
		r := r.in(t)
		own, before := made(t, bearer, nightly), r.approvals()
		for _, call := range []struct {
			tool string
			args map[string]any
		}{
			{scheduleListTool, nil},
			{scheduleListTool, with(own, nil)},
			{scheduleUpdateTool, with(own, map[string]any{"prompt": ours})},
			{scheduleRunNowTool, with(own, nil)},
			{scheduleUpdateTool, with(own, map[string]any{"enabled": false})},
			{scheduleDeleteTool, with(own, nil)},
		} {
			status, fired, raw := r.call(r.h, bearer, call.tool, call.args)
			if status != http.StatusOK || r.approvals() != before {
				t.Errorf("%s %v = %d %s; want it done and nobody asked", call.tool, call.args, status, raw)
			}
			if ran, _ := fired["run_ref"].(string); ran != "" {
				r.stop(ran)
			}
		}
	})

	t.Run("pausing or deleting another session's waits for the person", func(t *testing.T) {
		r := r.in(t)
		maker := r.launch("acceptEdits")
		id := made(t, r.bearer(maker), nightly)
		pause, enabled := with(id, map[string]any{"enabled": false}), func() any { return schedule(t, id)["enabled"] }
		ask, status, _, raw := r.asked(bearer, scheduleUpdateTool, pause, reject)
		review, _ := ask["review"].(map[string]any)
		text, _ := review["text"].(string)
		if reason, _ := ask["reason"].(string); !strings.Contains(reason, "pauses a schedule that another session made") || !strings.Contains(text, "run_ref: "+maker+"\n") || ask["session_scope_allowed"] != nil {
			t.Errorf("the request = %v; want the person asked about pausing that session's schedule, this once", ask)
		}
		if status != http.StatusForbidden || enabled() != true {
			t.Fatalf("pausing it, refused = %d %s; enabled %v", status, raw, enabled())
		}
		if _, status, _, raw := r.asked(bearer, scheduleDeleteTool, with(id, nil), reject); status != http.StatusForbidden || enabled() != true {
			t.Fatalf("deleting it, refused = %d %s; enabled %v", status, raw, enabled())
		}
		if _, status, _, raw := r.asked(bearer, scheduleUpdateTool, pause, approve); status != http.StatusOK || enabled() != false {
			t.Fatalf("pausing it, approved = %d %s; enabled %v", status, raw, enabled())
		}
		if _, status, _, raw := r.asked(bearer, scheduleDeleteTool, with(id, nil), approve, func() {
			if status, _, raw := r.call(r.h, r.bearer(maker), scheduleUpdateTool, with(id, map[string]any{"prompt": "Check the release"})); status != http.StatusOK {
				t.Errorf("its maker changing it = %d %s", status, raw)
			}
		}); status != http.StatusConflict || schedule(t, id)["prompt"] != "Check the release" {
			t.Fatalf("deleting one its maker changed since the person read it = %d %s; want 409 and the schedule kept", status, raw)
		}
		if _, status, body, raw := r.asked(bearer, scheduleDeleteTool, with(id, nil), approve); status != http.StatusOK || body["deleted"] != true {
			t.Fatalf("deleting it, approved = %d %s", status, raw)
		}
		if status, _, raw := r.call(r.h, bearer, scheduleDeleteTool, with(id, nil)); status != http.StatusNotFound {
			t.Fatalf("deleting it again = %d %s; want it not found, and nobody asked", status, raw)
		}
	})

	t.Run("it lists what it and the sessions it started made, and the others once a person approves", func(t *testing.T) {
		r := r.in(t)
		// A session of its own, so that no other approval covers this one.
		reader := r.bearer(r.launch("plan"))
		own, others := made(t, reader, timer), made(t, r.bearer(r.launch("acceptEdits")), map[string]any{"prompt": "Pay the payroll", "schedule": timer["schedule"], "client_request_id": "nightly"})
		before := r.approvals()
		status, list, raw := r.call(r.h, reader, scheduleListTool, map[string]any{})
		items, _ := list["items"].([]any)
		if status != http.StatusOK || len(items) != 1 || items[0].(map[string]any)["scheduled_task_id"] != own || list["not_listed"] != float64(1) || strings.Contains(raw, "payroll") || r.approvals() != before {
			t.Fatalf("list = %d %s; want its own, a count of the others, and nobody asked", status, raw)
		}
		// The key that keeps a retry single is the session's own: it reads no other's schedule.
		status, body, raw := r.call(r.h, reader, scheduleCreateTool, map[string]any{"prompt": theirs, "schedule": timer["schedule"], "client_request_id": "nightly"})
		if again, _ := body["scheduled_task_id"].(string); status != http.StatusCreated || again == others || strings.Contains(raw, "payroll") {
			t.Fatalf("create with another session's client_request_id = %d %s; want a schedule of its own", status, raw)
		} else {
			t.Cleanup(func() { dropSchedule(t, r.eng, r.tenant, again) })
		}
		for _, args := range []map[string]any{{"all": true}, with(others, nil)} {
			ask, status, _, raw := r.asked(reader, scheduleListTool, args, reject)
			review, _ := ask["review"].(map[string]any)
			if text, _ := review["text"].(string); text != "schedules of other sessions: 1\nschedule: Build" || ask["session_scope_allowed"] != true {
				t.Errorf("the request = %v; want the others named, for once or the session", ask)
			}
			if status != http.StatusForbidden || strings.Contains(raw, "payroll") {
				t.Fatalf("list %v, refused = %d %s", args, status, raw)
			}
		}
		if _, status, _, raw := r.asked(reader, scheduleListTool, with(others, nil), map[string]any{"decision": "approve", "scope": "session"}); status != http.StatusOK || !strings.Contains(raw, "Pay the payroll") {
			t.Fatalf("list one, approved for the session = %d %s", status, raw)
		}
		before = r.approvals()
		if status, _, raw := r.call(r.h, reader, scheduleListTool, map[string]any{"all": true}); status != http.StatusOK || !strings.Contains(raw, "Pay the payroll") || r.approvals() != before {
			t.Fatalf("list all once approved for the session = %d %s; want them and nobody asked", status, raw)
		}
	})

	t.Run("one of a session it started asks nobody, until that session holds more than it", func(t *testing.T) {
		r := r.in(t)
		status, body, raw := r.call(r.h, bearer, "olivares_session_delegate", map[string]any{"prompt": "watch the build", "account": r.profile, "workspace": r.folder})
		child := startedRef(body)
		if status != http.StatusOK || child == "" {
			t.Fatalf("delegate = %d %s; want a session", status, raw)
		}
		t.Cleanup(func() { r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/runs/"+child+"/stop", nil) })
		id := made(t, r.bearer(child), nightly)
		before := r.approvals()
		status, _, raw = r.call(r.h, bearer, scheduleUpdateTool, with(id, map[string]any{"prompt": ours}))
		if status != http.StatusOK || schedule(t, id)["prompt"] != ours || r.approvals() != before {
			t.Fatalf("changing it = %d %s; want it changed and nobody asked", status, raw)
		}
		status, fired, raw := r.call(r.h, bearer, scheduleRunNowTool, with(id, nil))
		ran, _ := fired["run_ref"].(string)
		if status != http.StatusOK || r.run(ran)["permission_mode"] != "plan" || r.approvals() != before {
			t.Fatalf("running it = %d %s; want a session as narrow as its own and nobody asked", status, raw)
		}
		r.stop(ran)

		// Its person gives the child more than the session that started it holds.
		r.setRun(child, model.Record{"permission_mode": "acceptEdits"})
		if _, status, _, raw := r.asked(bearer, scheduleUpdateTool, with(id, map[string]any{"prompt": theirs}), reject); status != http.StatusForbidden || schedule(t, id)["prompt"] != ours {
			t.Fatalf("changing it, refused = %d %s", status, raw)
		}
		runs := r.runs()
		if _, status, _, raw := r.asked(bearer, scheduleRunNowTool, with(id, nil), reject); status != http.StatusForbidden || r.runs() != runs {
			t.Fatalf("running it, refused = %d %s; want nothing started", status, raw)
		}

		// To read it, to pause it and to delete it stay the session's that started its maker.
		before = r.approvals()
		for _, call := range []struct {
			tool string
			args map[string]any
		}{{scheduleListTool, with(id, nil)}, {scheduleUpdateTool, with(id, map[string]any{"enabled": false})}, {scheduleDeleteTool, with(id, nil)}} {
			if status, _, raw := r.call(r.h, bearer, call.tool, call.args); status != http.StatusOK || r.approvals() != before {
				t.Errorf("%s = %d %s; want it done and nobody asked", call.tool, status, raw)
			}
		}
	})

	t.Run("the person approves the schedule they read, and no other", func(t *testing.T) {
		r := r.in(t)
		maker := r.bearer(r.launch("acceptEdits"))
		id := made(t, maker, nightly)
		change := with(id, map[string]any{"prompt": ours})
		_, status, _, raw := r.asked(bearer, scheduleUpdateTool, change, approve, func() {
			if status, _, raw := r.call(r.h, maker, scheduleUpdateTool, with(id, map[string]any{"schedule": map[string]any{"type": "interval", "every_ms": 60000}})); status != http.StatusOK {
				t.Errorf("its maker changing how often it runs = %d %s", status, raw)
			}
		})
		if status != http.StatusConflict || schedule(t, id)["prompt"] != theirs {
			t.Fatalf("approved once its maker changed it = %d %s and %v; want 409 and the maker's schedule", status, raw, schedule(t, id))
		}
		for what, meanwhile := range map[string]map[string]any{"changed it": {"prompt": "Check the release"}, "paused it": {"enabled": false}} {
			runs := r.runs()
			_, status, _, raw = r.asked(bearer, scheduleRunNowTool, with(id, nil), approve, func() {
				if status, _, raw := r.call(r.h, maker, scheduleUpdateTool, with(id, meanwhile)); status != http.StatusOK {
					t.Errorf("its maker's change = %d %s", status, raw)
				}
			})
			if status != http.StatusConflict || r.runs() != runs {
				t.Fatalf("run, approved once its maker %s = %d %s; want 409 and nothing started", what, status, raw)
			}
		}
		runs := r.runs()
		_, status, _, raw = r.asked(bearer, scheduleRunNowTool, with(id, nil), approve, func() { dropSchedule(t, r.eng, r.tenant, id) })
		if status != http.StatusConflict || r.runs() != runs {
			t.Fatalf("run, approved once it was deleted = %d %s; want 409 and nothing started", status, raw)
		}
	})

	t.Run("a change approved holds though the schedule ran meanwhile", func(t *testing.T) {
		r := r.in(t)
		id := made(t, r.bearer(r.launch("acceptEdits")), nightly)
		change := with(id, map[string]any{"prompt": ours})
		_, status, _, raw := r.asked(bearer, scheduleUpdateTool, change, approve, func() {
			if fired, err := r.eng.SweepDueSessionSchedules(t.Context(), r.tenant, time.Now().UTC().Add(2*time.Hour)); err != nil || fired != 1 {
				t.Errorf("the schedule fired %d times, %v; want once", fired, err)
			}
		})
		after := schedule(t, id)
		if ran, _ := after["last_run_ref"].(string); status != http.StatusOK || after["prompt"] != ours || ran == "" {
			t.Fatalf("approved once it ran = %d %s and %v; want it changed", status, raw, after)
		} else {
			r.stop(ran)
		}
	})
}
