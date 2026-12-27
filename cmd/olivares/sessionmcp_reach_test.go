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
// rest of the session. A message to it asks nobody, and what is no session of theirs is not found.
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

	t.Run("a message to another session asks nobody, and says no more of it", func(t *testing.T) {
		r := r.in(t)
		before := r.approvals()
		for _, mode := range []string{"auto", "queue"} {
			if status, _, raw := r.call(r.h, bearer, "olivares_session_send", map[string]any{"run_ref": other, "text": "go on", "mode": mode}); status != http.StatusOK {
				t.Errorf("a %s message = %d %s; want it sent", mode, status, raw)
			}
		}
		stopped := r.launch("default")
		r.stop(stopped)
		_, body, raw := r.call(r.h, bearer, "olivares_session_send", map[string]any{"run_ref": stopped, "text": "go on"})
		resume, _ := body["resume"].(map[string]any)
		if run, _ := resume["body"].(map[string]any); resume["http_status"] != float64(http.StatusOK) || len(run) != 2 || run["run_ref"] != stopped || !live(run) || !live(r.run(stopped)) {
			t.Errorf("a message to a stopped session = %s; want it resumed, and of it only its run_ref and state", raw)
		}
		if after := r.approvals(); after != before {
			t.Errorf("the messages asked the person %d times", after-before)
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
		for _, sender := range []string{child, grandchild} {
			if status, _, raw := r.call(r.h, r.bearer(sender), "olivares_session_send", map[string]any{"run_ref": caller, "text": "done"}); status != http.StatusOK {
				t.Errorf("a message from a session it started = %d %s", status, raw)
			}
		}
		if after := r.approvals(); after != before {
			t.Errorf("its own sessions' work asked the person %d times", after-before)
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
// rights. Another session changes or runs one, wider than it or not, only once the person
// approves it, each time; its own, and those of a session it started that holds no more than it
// does, as before. Pausing or deleting one starts nothing and asks nobody.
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
		t.Cleanup(func() { r.call(r.h, bearer, scheduleDeleteTool, map[string]any{"scheduled_task_id": id}) })
		return id
	}
	schedule := func(t *testing.T, id string) map[string]any {
		t.Helper()
		_, list, raw := r.in(t).call(r.h, bearer, scheduleListTool, map[string]any{"scheduled_task_id": id})
		items, _ := list["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("read schedule %s = %s", id, raw)
		}
		return items[0].(map[string]any)
	}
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
	}{{"the finished timer of a stopped session", timer}, {"a schedule of new sessions", nightly}} {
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
				runs, args := r.runs(), with(id, use.args)

				ask, status, _, raw := r.asked(bearer, use.tool, args, reject)
				review, _ := ask["review"].(map[string]any)
				text, _ := review["text"].(string)
				if ask["may_decide"] != true || ask["session_scope_allowed"] != nil || ask["session_ref"] != r.run(caller)["canonical_sid"] || review["tool"] != use.tool ||
					!strings.Contains(text, "run_ref: "+maker+"\n") || !strings.Contains(text, "\npermission mode: acceptEdits\n") || !strings.HasSuffix(text, "\nprompt: "+use.prompt) {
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

	t.Run("its own schedule, and pausing or deleting any, asks nobody", func(t *testing.T) {
		r := r.in(t)
		others, before := made(t, r.bearer(r.launch("acceptEdits")), nightly), r.approvals()
		own := made(t, bearer, nightly)
		for _, call := range []struct {
			tool string
			args map[string]any
		}{
			{scheduleUpdateTool, with(own, map[string]any{"prompt": ours})},
			{scheduleRunNowTool, with(own, nil)},
			{scheduleUpdateTool, with(others, map[string]any{"enabled": false})},
			{scheduleDeleteTool, with(others, nil)},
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
	})

	t.Run("the person approves the schedule they read, though it ran meanwhile, and no other", func(t *testing.T) {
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
		_, status, _, raw = r.asked(bearer, scheduleUpdateTool, change, approve, func() {
			if fired, err := r.eng.SweepDueSessionSchedules(t.Context(), r.tenant, time.Now().UTC().Add(2*time.Minute)); err != nil || fired != 1 {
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
