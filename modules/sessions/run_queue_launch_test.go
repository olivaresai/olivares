// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// approvalQueueRun is a session whose launch waits for an approval, with a message
// queued for it: the first message a person types while the launch waits.
type approvalQueueRun struct {
	h      *harness
	runner *fakeRunner
	gate   *controlledLaunchApproval
	admin  string
	tenant model.TenantID
	ref    string
}

func newApprovalQueueRun(t *testing.T, text string) approvalQueueRun {
	t.Helper()
	gate := &controlledLaunchApproval{}
	runner := &fakeRunner{initSID: "approved-queue-session"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()), WithLaunchGate(gate))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "approval-queue")
	created := h.doJSON("POST", "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": ensureRuntimeTestProfileRef(t, m, tenant), "name": "waits", "transport": "stream-json",
	}, tenantHdr(tenant))
	if created.code != http.StatusAccepted || created.body["state"] != stateWaitingApproval {
		t.Fatalf("launch = %d %s, want 202 waiting for its approval", created.code, created.raw)
	}
	q := approvalQueueRun{h: h, runner: runner, gate: gate, admin: admin, tenant: tenant}
	q.ref, _ = created.body["run_ref"].(string)
	if r := h.doJSON("POST", q.path("/queue"), admin, map[string]any{"text": text}, tenantHdr(tenant)); r.code != http.StatusCreated {
		t.Fatalf("queue while the launch waits = %d %s", r.code, r.raw)
	}
	if body := q.queue(t); body["hold"] != queueHoldApproval {
		t.Fatalf("queue while the launch waits = %v, want hold %q", body, queueHoldApproval)
	}
	return q
}

func (q approvalQueueRun) path(suffix string) string { return "/v1/m/sessions/runs/" + q.ref + suffix }

func (q approvalQueueRun) queue(t *testing.T) map[string]any {
	t.Helper()
	r := q.h.do("GET", q.path("/queue"), q.admin, tenantHdr(q.tenant))
	if r.code != http.StatusOK {
		t.Fatalf("queue = %d %s", r.code, r.raw)
	}
	return r.body
}

func queueLen(body map[string]any) int {
	items, _ := body["items"].([]any)
	return len(items)
}

// launchedProc is the runner's newest process, or nil before the first launch.
func launchedProc(r *fakeRunner) *fakeProc {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.procs) == 0 {
		return nil
	}
	return r.procs[len(r.procs)-1]
}

// userTexts is what a child has been given, one user message per entry.
func userTexts(p *fakeProc) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, line := range p.sent {
		var frame struct {
			Type    string `json:"type"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &frame) == nil && frame.Type == "user" {
			out = append(out, frame.Message.Content)
		}
	}
	return out
}

// A message queued while the launch waits for its approval goes to the tool once the
// approved launch runs: no turn ends to send it, and no page has to stay open for it.
func TestAMessageQueuedWhileTheLaunchWaitsGoesOnceTheApprovedSessionRuns(t *testing.T) {
	q := newApprovalQueueRun(t, "READ README.md")
	q.gate.approved.Store(true)
	waitFor(t, "the approved session's tool was given the queued message", func() bool {
		p := launchedProc(q.runner)
		return p != nil && len(userTexts(p)) == 1
	})
	if got := userTexts(launchedProc(q.runner)); got[0] != "READ README.md" {
		t.Fatalf("the tool was given %q, want the queued message", got)
	}
	waitFor(t, "the queue emptied", func() bool { return queueLen(q.queue(t)) == 0 })
}

// engineWritesFail is the module's own data with every write failing while on is set: the
// store the engine sends a queued message through does not answer. A person's requests
// carry their own data handle, so queueing the message still works.
type engineWritesFail struct {
	api.ModuleData
	on *atomic.Bool
}

func (d engineWritesFail) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if d.on.Load() {
		return errors.New("store backend unavailable: context deadline exceeded")
	}
	return d.ModuleData.Mutate(ctx, tenant, fn)
}

// A queued message the engine could not hand to the session (the store did not take its
// claim) stays in the queue, and the queue says it was not sent, so the person sees it
// and can send it again; it is never dropped in silence. Once the store answers, a send
// of it goes and clears the word.
func TestAQueuedMessageTheStoreCouldNotHandOverSaysSoAndCanBeSentAgain(t *testing.T) {
	outage := new(atomic.Bool)
	runner := &fakeRunner{initSID: "queue-outage-session"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()))
	// Wrapped before the server is built, so no goroutine of the module reads Data while
	// it changes; only the flag moves later.
	h := newHarness(t, m, func(*api.Options) { m.Data = engineWritesFail{ModuleData: m.Data, on: outage} })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "queue-outage")
	created := h.doJSON("POST", "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": ensureRuntimeTestProfileRef(t, m, tenant), "name": "outage", "transport": "stream-json",
	}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("launch = %d %s", created.code, created.raw)
	}
	ref, _ := created.body["run_ref"].(string)
	path := "/v1/m/sessions/runs/" + ref
	proc := runner.lastProc()
	if r := h.doJSON("POST", path+"/input", admin, map[string]any{"text": "first"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
		t.Fatalf("first message = %d %s", r.code, r.raw)
	}
	proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
	waitFor(t, "the session waits for the person", func() bool {
		return h.do("GET", path, admin, tenantHdr(tenant)).body["state"] == stateIdle
	})
	queue := func() map[string]any {
		r := h.do("GET", path+"/queue", admin, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("queue = %d %s", r.code, r.raw)
		}
		return r.body
	}

	outage.Store(true)
	// The add answers, then the engine tries the send at once (the session is not busy).
	if r := h.doJSON("POST", path+"/queue", admin, map[string]any{"text": "RUN: id -un"}, tenantHdr(tenant)); r.code != http.StatusCreated {
		t.Fatalf("queue = %d %s", r.code, r.raw)
	}
	body := queue()
	if queueLen(body) != 1 {
		t.Fatalf("queue after the failed send = %v, want the message kept", body)
	}
	if e, _ := body["error"].(string); e == "" || strings.Contains(e, "deadline") {
		t.Fatalf("queue error = %q, want why the message was not sent, in the engine's words and not the store's", body["error"])
	}
	if got := userTexts(proc); len(got) != 1 {
		t.Fatalf("the tool was given %q, want only the first message: the queue still holds the other", got)
	}

	outage.Store(false)
	items, _ := body["items"].([]any)
	id, _ := items[0].(map[string]any)["id"].(string)
	if r := h.doJSON("POST", path+"/queue/"+id+"/steer", admin, nil, tenantHdr(tenant)); r.code != http.StatusAccepted {
		t.Fatalf("send it again = %d %s", r.code, r.raw)
	}
	waitFor(t, "the message sent again reached the tool", func() bool { return len(userTexts(proc)) == 2 })
	if got := userTexts(proc); got[1] != "RUN: id -un" {
		t.Fatalf("the tool was given %q, want the queued message second", got)
	}
	if body = queue(); queueLen(body) != 0 || body["error"] != nil {
		t.Fatalf("queue after the message went = %v, want empty and no error", body)
	}
}
