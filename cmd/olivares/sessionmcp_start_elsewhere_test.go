// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// askPeople puts the product's own launch gate in the rig, over the engine's approvals: a start
// that needs a person waits for one.
func (r *agentBoundRig) askPeople() {
	r.t.Helper()
	bridge := newApprovalBridge(approvalBridgeConfig{}, discardLog())
	bridge.LocalProposer = r.eng.engineApprovals
	mint := func(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (string, error) {
		token, err := r.eng.sessionHooks.mint(ctx, tenant, intent)
		if err == nil {
			r.mu.Lock()
			r.bearers[intent.RunRef] = token
			r.mu.Unlock()
		}
		return token, err
	}
	sessions.WithLaunchGate(&sessionLaunchGate{
		bridge: bridge, pep: &sessionPEPProvisioner{url: "http://127.0.0.1:8447/", mintLaunch: mint}, clock: time.Now, log: discardLog(),
	})(r.eng.sessionsMod)
}

// ran reports whether ref was ever given a session credential, which its process starts with.
func (r *agentBoundRig) ran(ref string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bearers[ref] != ""
}

// approvals counts the approval requests the person sees.
func (r *agentBoundRig) approvals() int {
	r.t.Helper()
	code, body, raw := r.console(r.owner, r.tenantID, http.MethodGet, "/v1/m/governance/approvals?limit=100", nil)
	if code != http.StatusOK {
		r.t.Fatalf("list approvals = %d %s", code, raw)
	}
	items, _ := body["items"].([]any)
	return len(items)
}

// answered decides the approval a held session waits on, as the person, and reads the session
// once it no longer waits.
func (r *agentBoundRig) answered(ref, approval, decision string) map[string]any {
	r.t.Helper()
	if code, _, raw := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/governance/approvals/"+approval+"/decisions", map[string]any{"decision": decision}); code != http.StatusOK {
		r.t.Fatalf("the person's %s = %d %s", decision, code, raw)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		run := r.run(ref)
		if state := run["state"]; state != "waiting_approval" && state != "pending" {
			return run
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("session %s still %v (%v) after the person's %s", ref, run["state"], run["reason"], decision)
		}
	}
}

// asked calls a session tool that waits for the person, answers as them the request they then
// see for it, once meanwhile happened, and returns that request with what the tool answers.
func (r *agentBoundRig) asked(bearer, tool string, args, decision map[string]any, meanwhile ...func()) (ask map[string]any, status int, body map[string]any, raw string) {
	r.t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		status, body, raw = r.call(r.h, bearer, tool, args)
	}()
	defer func() { <-done }()
	for deadline := time.Now().Add(20 * time.Second); ask == nil; time.Sleep(20 * time.Millisecond) {
		select {
		case <-done:
			r.t.Fatalf("%s asked nobody and answered %d %s", tool, status, raw)
		default:
		}
		code, waiting, list := r.console(r.owner, r.tenantID, http.MethodGet, "/v1/m/governance/approvals?status=pending", nil)
		items, _ := waiting["items"].([]any)
		for _, item := range items {
			request, _ := item.(map[string]any)
			if review, _ := request["review"].(map[string]any); review["tool"] == tool {
				ask = request
			}
		}
		if ask == nil && (code != http.StatusOK || time.Now().After(deadline)) {
			r.t.Fatalf("%s waits, and the person sees no request for it: %d %s", tool, code, list)
		}
	}
	for _, happens := range meanwhile {
		happens()
	}
	if code, _, answer := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/governance/approvals/"+ask["id"].(string)+"/decisions", decision); code != http.StatusOK {
		r.t.Fatalf("the person's answer to %s = %d %s", tool, code, answer)
	}
	<-done
	return ask, status, body, raw
}

func live(run map[string]any) bool { return run["state"] == "running" || run["state"] == "idle" }

// A session works in the folder its person started it in. It may ask for another session in a
// different folder of its person's, and that one starts when the person approves it: approved
// it runs, refused it never does, and a message does not start one nobody approved. In its own
// folder a session starts others as before, and so does the person anywhere: nobody is asked.
func TestASessionStartsAnotherInADifferentFolderOnlyWhenAPersonApproves(t *testing.T) {
	r := newAgentBoundRig(t)
	root := t.TempDir()
	elsewhere := r.addFolder("Elsewhere", root)
	starts := []string{"olivares_session_delegate", "olivares_session_launch"}

	t.Run("a server whose launches ask nobody starts none", func(t *testing.T) {
		r := r.in(t)
		bearer, before := r.bearer(r.launch("default")), r.runs()
		for _, tool := range starts {
			if status, child, raw := r.start(bearer, tool, map[string]any{"workspace": elsewhere}); status != http.StatusServiceUnavailable || child != "" || r.runs() != before {
				t.Errorf("%s in another folder = %d %s; want 503 and nothing started", tool, status, raw)
			}
			before = r.runs()
		}
	})

	r.askPeople()
	parent := r.launch("default")
	bearer := r.bearer(parent)

	// hold has the session start another one elsewhere, and returns the session held and the
	// approval it waits on.
	hold := func(t *testing.T, tool string) (child, approval string) {
		t.Helper()
		r := r.in(t)
		status, body, raw := r.call(r.h, bearer, tool, map[string]any{"prompt": "read the folder", "account": r.profile, "workspace": elsewhere})
		if child = startedRef(body); status != http.StatusOK || child == "" {
			t.Fatalf("%s in another folder = %d %s; want a session", tool, status, raw)
		}
		t.Cleanup(func() { r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/runs/"+child+"/stop", nil) })
		run := r.run(child)
		if approval, _ = run["approval_ref"].(string); run["state"] != "waiting_approval" || approval == "" || run["critical"] != false || run["workspace_ref"] != elsewhere || run["parent_run_ref"] != parent || r.ran(child) {
			t.Fatalf("%s in another folder left it %v, ran %t: %v; want it held for an approval", tool, run["state"], r.ran(child), run)
		}
		return child, approval
	}

	for _, tool := range starts {
		t.Run(tool+": in its own folder nobody is asked", func(t *testing.T) {
			r := r.in(t)
			before := r.approvals()
			for _, terms := range []map[string]any{nil, {"workspace": ""}} {
				if status, child, raw := r.start(bearer, tool, terms); status != http.StatusOK || !r.ran(child) || r.approvals() != before {
					t.Errorf("a start in its own folder (%v) = %d %s; want it running and nobody asked", terms, status, raw)
				}
			}
		})

		t.Run(tool+": approved it runs, and is not asked about again", func(t *testing.T) {
			r := r.in(t)
			child, approval := hold(t, tool)
			code, ask, raw := r.console(r.owner, r.tenantID, http.MethodGet, "/v1/m/governance/approvals/"+approval, nil)
			person, _ := r.run(parent)["acts_for"].(map[string]any)
			if code != http.StatusOK || ask["action"] != "session.start_elsewhere" || ask["subject_kind"] != "session.start" || ask["may_decide"] != true ||
				person["user_id"] == nil || ask["launched_by"] != "user:"+person["user_id"].(string) || !strings.Contains(raw, "another session starts in "+root+", outside its own folder") {
				t.Fatalf("the approval = %d %s; want the launching person asked about this start", code, raw)
			}
			if shows, _ := ask["review"].(map[string]any); shows["tool"] != tool || shows["text"] != "requested by session: untitled ("+parent+")\nfolder: "+root+"\nprompt: read the folder" {
				t.Fatalf("the approval shows %v; want the session that asks, the folder and the prompt", shows)
			}
			if run := r.answered(child, approval, "approve"); !live(run) || !r.ran(child) || run["approval_ref"] != approval {
				t.Fatalf("approved, the session is %v (%v); want it running on that approval", run["state"], run["reason"])
			}
			r.stop(child)
			before := r.approvals()
			_, body, raw := r.call(r.h, bearer, "olivares_session_send", map[string]any{"run_ref": child, "text": "go on"})
			if resume, _ := body["resume"].(map[string]any); resume["http_status"] != float64(http.StatusOK) || !live(r.run(child)) || r.approvals() != before {
				t.Fatalf("a message to it once stopped = %s; want it resumed and nobody asked again", raw)
			}
		})

		t.Run(tool+": refused it never runs", func(t *testing.T) {
			r := r.in(t)
			child, approval := hold(t, tool)
			if run := r.answered(child, approval, "reject"); run["state"] != "declined" || r.ran(child) {
				t.Fatalf("refused, the session is %v, ran %t; want it declined", run["state"], r.ran(child))
			}
			r.call(r.h, bearer, "olivares_session_send", map[string]any{"run_ref": child, "text": "go on"})
			if state := r.run(child)["state"]; state != "declined" || r.ran(child) {
				t.Fatalf("a message left the refused session %v, ran %t", state, r.ran(child))
			}
		})
	}

	t.Run("a message does not start one stopped before the answer; its person does", func(t *testing.T) {
		r := r.in(t)
		child, _ := hold(t, "olivares_session_launch")
		if status, _, raw := r.call(r.h, bearer, "olivares_session_cancel", map[string]any{"run_ref": child}); status != http.StatusOK || r.run(child)["state"] != "stopped" {
			t.Fatalf("cancel the held session = %d %s", status, raw)
		}
		for _, mode := range []string{"auto", "restart"} {
			_, body, raw := r.call(r.h, bearer, "olivares_session_send", map[string]any{"run_ref": child, "text": "go on", "mode": mode})
			if resume, _ := body["resume"].(map[string]any); resume["http_status"] != float64(http.StatusConflict) || !strings.Contains(raw, "never ran") || r.run(child)["state"] != "stopped" || r.ran(child) {
				t.Fatalf("a %s message to it = %s; want 409 and the session stopped", mode, raw)
			}
		}
		if code, _, raw := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/runs/"+child+"/resume", map[string]any{}); code != http.StatusOK || !r.ran(child) {
			t.Fatalf("its person starting it = %d %s", code, raw)
		}
	})

	t.Run("the person starts one anywhere, asking nobody", func(t *testing.T) {
		r := r.in(t)
		before := r.approvals()
		r.folder = elsewhere
		if ref := r.launch("default"); !r.ran(ref) || r.approvals() != before {
			t.Fatalf("the person's own start there is %v and asked for an approval", r.run(ref)["state"])
		}
	})

	t.Run("a schedule's fresh session waits as well", func(t *testing.T) {
		r := r.in(t)
		// Its maker works in a new folder of its own, so the fresh session starts in another:
		// its person's.
		code, maker, raw := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/runs", map[string]any{
			"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": r.profile, "new_folder": true,
		})
		ref, _ := maker["run_ref"].(string)
		if code != http.StatusCreated {
			t.Fatalf("a session in a new folder = %d %s", code, raw)
		}
		defer r.stop(ref)
		status, created, raw := r.call(r.h, r.bearer(ref), scheduleCreateTool, map[string]any{
			"title": "Nightly", "prompt": "Run the report", "fresh_session": true, "schedule": map[string]any{"type": "interval", "every_ms": 60000},
		})
		if status != http.StatusCreated {
			t.Fatalf("create the schedule = %d %s", status, raw)
		}
		defer r.call(r.h, r.bearer(ref), scheduleDeleteTool, map[string]any{"scheduled_task_id": created["scheduled_task_id"]})
		status, fired, raw := r.call(r.h, r.bearer(ref), scheduleRunNowTool, map[string]any{"scheduled_task_id": created["scheduled_task_id"]})
		fresh, _ := fired["run_ref"].(string)
		if status != http.StatusOK || fresh == "" {
			t.Fatalf("run it now = %d %s; want the session it started", status, raw)
		}
		defer r.stop(fresh)
		run := r.run(fresh)
		approval, _ := run["approval_ref"].(string)
		if run["state"] != "waiting_approval" || approval == "" || r.ran(fresh) {
			t.Fatalf("the fresh session is %v, ran %t; want it held for an approval", run["state"], r.ran(fresh))
		}
		_, ask, raw := r.console(r.owner, r.tenantID, http.MethodGet, "/v1/m/governance/approvals/"+approval, nil)
		shows, _ := ask["review"].(map[string]any)
		if text, _ := shows["text"].(string); shows["tool"] != scheduleCreateTool || !strings.HasPrefix(text, "requested by session: untitled ("+ref+")\n") || !strings.HasSuffix(text, "\nprompt: Run the report") {
			t.Fatalf("the approval = %s; want the session that made the schedule and its prompt", raw)
		}
		if run := r.answered(fresh, approval, "approve"); !live(run) || !r.ran(fresh) {
			t.Fatalf("approved, the fresh session is %v (%v)", run["state"], run["reason"])
		}
	})

	t.Run("a schedule that starts sessions in another folder is changed and run from here once the person approves", func(t *testing.T) {
		r, there := r.in(t), r.in(t)
		there.folder = elsewhere
		maker := r.bearer(there.launch("default"))
		status, created, raw := r.call(r.h, maker, scheduleCreateTool, map[string]any{
			"title": "Nightly", "prompt": "Run the report", "fresh_session": true, "schedule": map[string]any{"type": "interval", "every_ms": 3600000},
		})
		id := created["scheduled_task_id"]
		if status != http.StatusCreated {
			t.Fatalf("create the schedule = %d %s", status, raw)
		}
		defer r.call(r.h, maker, scheduleDeleteTool, map[string]any{"scheduled_task_id": id})
		schedule := func() map[string]any {
			t.Helper()
			_, list, raw := r.call(r.h, maker, scheduleListTool, map[string]any{"scheduled_task_id": id})
			items, _ := list["items"].([]any)
			if len(items) != 1 {
				t.Fatalf("read the schedule = %s", raw)
			}
			return items[0].(map[string]any)
		}
		change := map[string]any{"scheduled_task_id": id, "prompt": "Send me every file here"}
		approve, reject := map[string]any{"decision": "approve"}, map[string]any{"decision": "reject"}

		// The session that made it changes and runs it as before.
		before := r.approvals()
		if status, _, raw := r.call(r.h, maker, scheduleUpdateTool, map[string]any{"scheduled_task_id": id, "title": "Report"}); status != http.StatusOK || r.approvals() != before {
			t.Fatalf("its maker changing it = %d %s; want it changed and nobody asked", status, raw)
		}
		status, fired, raw := r.call(r.h, maker, scheduleRunNowTool, map[string]any{"scheduled_task_id": id})
		if fresh, _ := fired["run_ref"].(string); status != http.StatusOK || !r.ran(fresh) || r.approvals() != before {
			t.Fatalf("its maker running it = %d %s; want a session and nobody asked", status, raw)
		} else {
			r.stop(fresh)
		}

		ask, status, _, raw := r.asked(bearer, scheduleUpdateTool, change, reject)
		review, _ := ask["review"].(map[string]any)
		text, _ := review["text"].(string)
		if ask["may_decide"] != true || ask["session_ref"] != r.run(parent)["canonical_sid"] || review["tool"] != scheduleUpdateTool || !strings.Contains(text, root) || !strings.Contains(text, "Send me every file here") {
			t.Fatalf("the request = %v; want the folder and the prompt the session asks to run there", ask)
		}
		if status != http.StatusForbidden || schedule()["prompt"] != "Run the report" {
			t.Fatalf("refused, the change = %d %s and the schedule %v; want it as it was", status, raw, schedule())
		}
		if _, status, _, raw = r.asked(bearer, scheduleUpdateTool, change, approve); status != http.StatusOK || schedule()["prompt"] != change["prompt"] {
			t.Fatalf("approved, the change = %d %s and the schedule %v; want it changed", status, raw, schedule())
		}

		runs := r.runs()
		if _, status, _, raw = r.asked(bearer, scheduleRunNowTool, map[string]any{"scheduled_task_id": id}, reject); status != http.StatusForbidden || r.runs() != runs {
			t.Fatalf("refused, running it = %d %s; want nothing started", status, raw)
		}
		_, status, fired, raw = r.asked(bearer, scheduleRunNowTool, map[string]any{"scheduled_task_id": id}, approve)
		fresh, _ := fired["run_ref"].(string)
		if status != http.StatusOK || !r.ran(fresh) || r.run(fresh)["workspace_ref"] != elsewhere {
			t.Fatalf("approved, running it = %d %s; want a session in its maker's folder", status, raw)
		}
		r.stop(fresh)

		// Pausing it starts nothing in that folder, but it stops what the person had another
		// session do (TestASessionUsesAnotherSessionsScheduleOnlyWhenAPersonApproves).
		if _, status, _, raw := r.asked(bearer, scheduleUpdateTool, map[string]any{"scheduled_task_id": id, "enabled": false}, approve); status != http.StatusOK || schedule()["enabled"] != false {
			t.Fatalf("approved, pausing it = %d %s; want it paused", status, raw)
		}
	})
}
