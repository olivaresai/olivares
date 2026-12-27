// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// waitOnAnApproval makes the live run wait on a person's approval of one tool call, as
// BeginApprovalWait records it, and gives the request to queue.
func waitOnAnApproval(t *testing.T, m *Module, tenant model.TenantID, runRef string, queue *cutApprovalQueue) {
	t.Helper()
	m.rt.CutSessionApprovals = queue.cut
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		t.Fatal("the run is not live")
	}
	rec, err := m.loadRun(context.Background(), tenant, runRef)
	if err != nil {
		t.Fatal(err)
	}
	refs := runApprovalSessionRefs(rec)
	if len(refs) == 0 {
		t.Fatal("the run names no session its requests are kept under")
	}
	queue.mu.Lock()
	queue.pending[refs[0]] = []string{"tool-call-approval"}
	queue.mu.Unlock()
	lr.mu.Lock()
	lr.pendingApprovals = append(lr.pendingApprovals, &runApprovalWait{ref: "tool-call-approval", expiresAt: m.now().Add(time.Hour)})
	lr.mu.Unlock()
}

// A restart while a tool call waits on a person's approval ends the wait where everybody can
// see it: the request is closed, the stopped run says why, the tool's continuation says that
// the request was not approved and to ask again, and the resumed run still tells the person.
func TestACleanStopSaysThatItClosedTheApprovalATurnWaitedOn(t *testing.T) {
	ctx := context.Background()
	queue := &cutApprovalQueue{pending: map[string][]string{}}
	var previous *Module
	var tenant model.TenantID
	var ref string
	var stopped runDTO
	m, runner, _, _ := cutTurnRunWith(t, func(m *Module, _ store.Store, tn model.TenantID, runRef string) {
		previous, tenant, ref = m, tn, runRef
		waitOnAnApproval(t, m, tn, runRef, queue)
	}, func(*Module, *fakeRunner) {
		var err error
		if stopped, err = previous.getRun(ctx, tenant, ref); err != nil {
			t.Fatal(err)
		}
	}, func(d runDTO, _ *fakeRunner) bool { return d.ProcessState == stateRunning })
	if n := queue.withdrawnCount(); n != 1 {
		t.Fatalf("the stop closed %d requests, want the one the turn waited on", n)
	}
	if stopped.State != stateStopped || !strings.HasPrefix(stopped.Reason, engineStoppedReason) || !strings.Contains(stopped.Reason, approvalCutDetail) {
		t.Fatalf("the stopped run = %q %q, want it to say that the request was closed", stopped.State, stopped.Reason)
	}
	proc := runner.lastProc()
	waitFor(t, "a message reached the resumed child", func() bool { return proc.sentCount() >= 1 })
	if first := sentFrame(proc, 0); !strings.Contains(first, "it was not approved") {
		t.Fatalf("first message after the restart = %s, want it to say that the request was not approved", first)
	}
	if d, err := m.getRun(ctx, tenant, ref); err != nil || !strings.Contains(d.Reason, approvalCutDetail) {
		t.Fatalf("the resumed run's reason = %q (%v), want it to say that the request was closed", d.Reason, err)
	}
	if turn := lastTurnOf(t, m, tenant, ref); turn.Source != "continuation" {
		t.Fatalf("turn after the restart = %+v, want the continuation", turn)
	}
}

// A clean stop with nobody asked says nothing of an approval, and closes no request.
func TestACleanStopWithNoWaitSaysNothingOfAnApproval(t *testing.T) {
	queue := &cutApprovalQueue{pending: map[string][]string{}}
	m, _, tenant, ref := cutTurnRun(t, func(m *Module, _ store.Store, _ model.TenantID, _ string) {
		m.rt.CutSessionApprovals = queue.cut
	})
	d, err := m.getRun(context.Background(), tenant, ref)
	if err != nil || strings.Contains(d.Reason, "approval") {
		t.Fatalf("the resumed run's reason = %q (%v), want no approval in it", d.Reason, err)
	}
}

// A run that a restart cut on an approval lists the turn that bounds its notice, live as stopped.
func TestTheListCarriesTheTurnOfARunWhoseApprovalARestartClosed(t *testing.T) {
	fr := &fakeRunner{initSID: dupID}
	h, admin, tenant, profile, _ := profiledHTTP(t, fr, &testClock{now: baseTime})
	run, _ := launchProfiledHTTP(t, h, admin, tenant, profile)
	if err := h.m.sendTextInput(t.Context(), tenant, run, "run the long command"); err != nil {
		t.Fatal(err)
	}
	listed := func() any {
		rows := itemsOf(t, h.do(http.MethodGet, "/v1/m/sessions/runs", admin, tenantHdr(tenant)))
		if len(rows) != 1 {
			t.Fatalf("runs = %d, want 1", len(rows))
		}
		return rows[0]["last_turn"]
	}
	if turn := listed(); turn != nil {
		t.Fatalf("an ordinary live run lists last_turn = %v, want none", turn)
	}
	mutateRunForCredentialTest(t, h.m.Data, tenant, run, func(rec model.Record) { rec[colReason] = "resumed; " + approvalCutDetail })
	if turn := listed(); turn == nil {
		t.Fatal("the live run whose approval a restart closed lists no last_turn")
	}
}
