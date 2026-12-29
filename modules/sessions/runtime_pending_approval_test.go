// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

func TestRunPendingApprovalIsVisibleOnlyForItsCurrentWait(t *testing.T) {
	fr := &fakeRunner{initSID: dupID}
	clk := &testClock{now: baseTime}
	h, admin, tenant, profile, _ := profiledHTTP(t, fr, clk)
	run, _ := launchProfiledHTTP(t, h, admin, tenant, profile)
	principalForCurrentRun := func() auth.Principal { return currentSessionPrincipal(t, h, admin, tenant, run) }
	assertWaiting := func(want string) {
		t.Helper()
		detail := h.do(http.MethodGet, "/v1/m/sessions/runs/"+run, admin, tenantHdr(tenant))
		if detail.code != http.StatusOK {
			t.Fatalf("detail=%d %s", detail.code, detail.raw)
		}
		rows := itemsOf(t, h.do(http.MethodGet, "/v1/m/sessions/runs", admin, tenantHdr(tenant)))
		if len(rows) != 1 {
			t.Fatalf("runs=%d, want=1", len(rows))
		}
		for _, dto := range []map[string]any{detail.body, rows[0]} {
			got, exists := dto["pending_approval_ref"]
			if want == "" {
				if exists {
					t.Fatalf("completed wait retained pending_approval_ref=%v", got)
				}
			} else if got != want {
				t.Fatalf("pending_approval_ref=%v, want=%q", got, want)
			}
			if dto["process_state"] != "running" {
				t.Fatalf("approval wait changed process state: %v", dto)
			}
		}
	}
	// The person signed in to the console holds no session authority.
	human, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	p := principalForCurrentRun()
	assertWaiting("")
	staleFence, wrongWorkspace, wrongSession := p, p, p
	staleFence.SessionFence++
	wrongWorkspace.SessionWorkspaceID = model.NewID()
	wrongSession.SessionIdentity = "another-session"
	for name, candidate := range map[string]auth.Principal{"human": human, "stale_fence": staleFence, "wrong_workspace": wrongWorkspace, "wrong_session": wrongSession} {
		if end, err := h.m.BeginApprovalWait(t.Context(), candidate, model.NewID().String(), clk.get().Add(time.Minute)); err == nil {
			if end != nil {
				end()
			}
			t.Fatalf("%s attached a wait without current session authority", name)
		}
	}
	assertWaiting("")
	// The live stream carries each change of the wait: the console learns of it at once
	// instead of on its next poll.
	waitFor(t, "managed row", func() bool { d, _ := h.m.getRun(t.Context(), tenant, run); return d.LiveRef != "" })
	managed, err := h.m.getRun(t.Context(), tenant, run)
	if err != nil {
		t.Fatal(err)
	}
	frames, unsubscribe := h.m.broker.subscribeTo(tenant, "", managed.LiveRef, "")
	defer unsubscribe()
	for len(frames) > 0 {
		<-frames
	}
	// A page opened on this run listens by its run_ref: a fresh session's row is not
	// proven yet when the page opens. Another session's frame never reaches it.
	byRun := openRunStream(t, h, admin, tenant, run)
	if err := h.m.onEdge(t.Context(), tenant.String(), sessEdge("sess-other", "file", "/other", sdkmodel.ModeRead, "Read", time.Now())); err != nil {
		t.Fatal(err)
	}
	assertFrame := func(when string) {
		t.Helper()
		select {
		case f := <-frames:
			if f.RunRef != run {
				t.Fatalf("%s: frame run_ref=%q, want=%q", when, f.RunRef, run)
			}
		case <-time.After(testHangBound):
			t.Fatalf("%s: the live stream carried no frame", when)
		}
	}
	ref := model.NewID().String()
	began := time.Now()
	end, err := h.m.BeginApprovalWait(t.Context(), p, ref, clk.get().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	assertStreamedWithin(t, byRun, run, "wait began", began)
	assertFrame("wait began")
	assertWaiting(ref)
	ended := time.Now()
	end() // A decision, cancellation or effective expiry ends the same wait.
	assertStreamedWithin(t, byRun, run, "wait ended", ended)
	assertFrame("wait ended")
	end() // Cleanup is idempotent.
	assertWaiting("")
	first, second := model.NewID().String(), model.NewID().String()
	endFirst, err := h.m.BeginApprovalWait(t.Context(), p, first, clk.get().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	endSecond, err := h.m.BeginApprovalWait(t.Context(), p, second, clk.get().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	assertWaiting(first)
	endFirst()
	assertWaiting(second)
	endSecond()
	assertWaiting("")
	expired := model.NewID().String()
	endExpired, err := h.m.BeginApprovalWait(t.Context(), p, expired, clk.get().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	clk.advance(2 * time.Second)
	assertWaiting("")
	endExpired()
	// Old cleanup may be delayed by cancellation; it cannot clear a resumed wait.
	endOld, err := h.m.BeginApprovalWait(t.Context(), p, model.NewID().String(), clk.get().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+run+"/stop", admin, nil, tenantHdr(tenant)); got.code != http.StatusOK {
		t.Fatalf("stop=%d %s", got.code, got.raw)
	}
	if got := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+run+"/resume", admin, nil, tenantHdr(tenant)); got.code != http.StatusOK {
		t.Fatalf("resume=%d %s", got.code, got.raw)
	}
	old := p
	p = principalForCurrentRun()
	if end, err := h.m.BeginApprovalWait(t.Context(), old, model.NewID().String(), clk.get().Add(time.Minute)); err == nil {
		if end != nil {
			end()
		}
		t.Fatal("retired session generation attached a wait to its successor")
	}
	nextRef := model.NewID().String()
	endNext, err := h.m.BeginApprovalWait(t.Context(), p, nextRef, clk.get().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer endNext()
	endOld()
	assertWaiting(nextRef)
}

// A wait can begin before the session-start frame proves the run's managed row, and
// end after it. Each frame of the wait carries the row the run names when the frame is
// sent, so the page hears the end at once instead of on its next poll.
func TestRunApprovalWaitAnnouncesTheRowTheRunNamesWhenItChanges(t *testing.T) {
	fr := &fakeRunner{initSID: dupID}
	clk := &testClock{now: baseTime}
	h, admin, tenant, profile, _ := profiledHTTP(t, fr, clk)
	run, liveRef := launchProfiledHTTP(t, h, admin, tenant, profile)
	p := currentSessionPrincipal(t, h, admin, tenant, run)
	byRun := openRunStream(t, h, admin, tenant, run)
	// The run as it stands before the session-start path writes its live_ref.
	setRunLiveRef(t, h, tenant, run, "")
	end, err := h.m.BeginApprovalWait(t.Context(), p, model.NewID().String(), clk.get().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	// The session-start path proves the row while the wait is open.
	setRunLiveRef(t, h, tenant, run, liveRef)
	ended := time.Now()
	end()
	assertStreamedWithin(t, byRun, run, "wait ended after the row was proven", ended)
	// The row was written before this wait began: its start is announced too.
	began := time.Now()
	endNext, err := h.m.BeginApprovalWait(t.Context(), p, model.NewID().String(), clk.get().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer endNext()
	assertStreamedWithin(t, byRun, run, "wait began after the row was proven", began)
}

// A live_ref committed after BeginApprovalWait reads the run row and before the wait is
// recorded must still announce the wait immediately, not wait for the
// console's 5 s poll.
func TestBeginApprovalWaitAnnouncesLiveRefCommittedBeforeWaitRecorded(t *testing.T) {
	fr := &fakeRunner{initSID: dupID}
	clk := &testClock{now: baseTime}
	h, admin, tenant, profile, _ := profiledHTTP(t, fr, clk)
	run, liveRef := launchProfiledHTTP(t, h, admin, tenant, profile)
	p := currentSessionPrincipal(t, h, admin, tenant, run)
	byRun := openRunStream(t, h, admin, tenant, run)

	// Start with live_ref cleared, as before captureRegisteredProfiledSessionID commits it.
	setRunLiveRef(t, h, tenant, run, "")

	var hookFired atomic.Bool
	var waitAlreadyRecorded atomic.Bool
	hook := func(hookRun string) {
		if hookRun != run {
			return
		}
		hookFired.Store(true)
		if lr, ok := h.m.rt.getLive(tenant, run); ok {
			lr.mu.Lock()
			waitAlreadyRecorded.Store(len(lr.pendingApprovals) > 0)
			lr.mu.Unlock()
		}
		// Simulate captureRegisteredProfiledSessionID committing live_ref between
		// BeginApprovalWait's pre-read and appending the wait to lr.pendingApprovals.
		setRunLiveRef(t, h, tenant, run, liveRef)
	}
	beforeApprovalWaitRecorded.Store(&hook)
	t.Cleanup(func() { beforeApprovalWaitRecorded.Store(nil) })

	ref := model.NewID().String()
	began := time.Now()
	end, err := h.m.BeginApprovalWait(t.Context(), p, ref, clk.get().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	if !hookFired.Load() {
		t.Fatal("interleaving hook did not fire")
	}
	if waitAlreadyRecorded.Load() {
		t.Fatal("interleaving hook ran after the wait was already recorded")
	}
	assertStreamedWithin(t, byRun, run, "wait began while live_ref arrived concurrently", began)

	detail := h.do(http.MethodGet, "/v1/m/sessions/runs/"+run, admin, tenantHdr(tenant))
	if detail.code != http.StatusOK {
		t.Fatalf("detail=%d %s", detail.code, detail.raw)
	}
	if got := detail.body["pending_approval_ref"]; got != ref {
		t.Fatalf("pending_approval_ref=%v, want=%q", got, ref)
	}
}

// currentSessionPrincipal is the credential the run's current session holds, minted and
// authenticated as the hook path does.
func currentSessionPrincipal(t *testing.T, h *harness, admin string, tenant model.TenantID, run string) auth.Principal {
	t.Helper()
	a := auth.NewAuthenticator(h.st, nil)
	human, err := a.Authenticate(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	issuer := auth.NewSessionCredentials(a, func(ctx context.Context, scope auth.SessionScope) error {
		return h.m.Authority(ctx, scope.TenantID, scope.SessionRef, scope.Holder, scope.Fence)
	})
	lr, ok := h.m.rt.getLive(tenant, run)
	if !ok {
		t.Fatal("launched run is not supervised")
	}
	var workspace model.ID
	if err := h.st.View(t.Context(), tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(t.Context())
		workspace = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	token, err := issuer.Mint(t.Context(), human, auth.SessionScope{TenantID: tenant, WorkspaceID: workspace, FolderRef: run, SessionRef: lr.claim.SID, RunRef: run, Holder: lr.claim.Holder, Fence: lr.claim.Fence})
	if err != nil {
		t.Fatal(err)
	}
	p, err := issuer.Authenticate(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// setRunLiveRef writes the run row's live_ref the way the session-start path does
// ("" clears it), without publishing anything.
func setRunLiveRef(t *testing.T, h *harness, tenant model.TenantID, run, liveRef string) {
	t.Helper()
	if err := h.st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(t.Context(), repo, run)
		if err != nil {
			return err
		}
		if liveRef == "" {
			rec[colRunLiveRef] = nil
		} else {
			rec[colRunLiveRef] = liveRef
		}
		_, err = repo.Update(t.Context(), rec)
		return err
	}); err != nil {
		t.Fatalf("set live_ref of %s to %q: %v", run, liveRef, err)
	}
}

// openRunStream opens the live stream a page opened on run listens to, and returns its
// frames as they arrive. It returns once the stream is subscribed; each frame is stamped
// by its own reader, so nothing the test does after a call counts as delivery time. The
// stream's context is only the hang guard.
func openRunStream(t *testing.T, h *harness, admin string, tenant model.TenantID, run string) <-chan streamArrival {
	t.Helper()
	ts := httptest.NewServer(h.srv.Handler())
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/m/sessions/stream?run_ref="+run, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+admin)
	req.Header.Set("X-Olivares-Tenant", tenant.String())
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	byRun := make(chan streamArrival, 16)
	go readStreamArrivals(ctx, streamConnected(t, res), byRun)
	return byRun
}

// assertStreamedWithin expects run's next frame on byRun within approvalFrameBound of
// since. A frame that arrived before since was not sent by the call and is skipped; a
// frame that never comes is reported as missing at the hang guard.
func assertStreamedWithin(t *testing.T, byRun <-chan streamArrival, run, when string, since time.Time) {
	t.Helper()
	hang := time.After(testHangBound)
	for {
		select {
		case a := <-byRun:
			if a.err != nil {
				t.Fatalf("%s: the run_ref stream carried no frame: %v", when, a.err)
			}
			if a.dto.RunRef != run {
				t.Fatalf("%s: the run_ref stream carried run_ref=%q, want=%q", when, a.dto.RunRef, run)
			}
			if a.at.Before(since) {
				continue
			}
			took := a.at.Sub(since)
			if took > approvalFrameBound {
				t.Fatalf("%s: the run_ref stream carried the frame %s after the call, want at most %s", when, took, approvalFrameBound)
			}
			t.Logf("%s: the run_ref stream carried the frame %s after the call", when, took)
			return
		case <-hang:
			t.Fatalf("%s: the run_ref stream carried no frame", when)
		}
	}
}

// approvalFrameBound is how late the frame of a wait that began or ended may reach the
// page listening on its run: the person is meant to see Approve in under a second.
const approvalFrameBound = time.Second

// streamArrival is one frame of a live stream, stamped when its closing blank line arrived.
type streamArrival struct {
	dto liveDTO
	at  time.Time
	err error
}

// readStreamArrivals reads session frames from an SSE stream on its own goroutine and
// sends each one with its arrival time; comments (the prelude, heartbeats) are skipped.
// It stops after the first error, which it sends, or when ctx ends.
func readStreamArrivals(ctx context.Context, r *bufio.Reader, out chan<- streamArrival) {
	send := func(a streamArrival) bool {
		select {
		case out <- a:
			return a.err == nil
		case <-ctx.Done():
			return false
		}
	}
	var event, data string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			send(streamArrival{err: err})
			return
		}
		switch {
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimSuffix(strings.TrimPrefix(line, "event: "), "\n")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimSuffix(strings.TrimPrefix(line, "data: "), "\n")
		case line == "\n":
			if event == "" && data == "" {
				continue
			}
			a := streamArrival{at: time.Now()}
			if event != "session" {
				a.err = fmt.Errorf("event %q, want session", event)
			} else {
				a.err = json.Unmarshal([]byte(data), &a.dto)
			}
			event, data = "", ""
			if !send(a) {
				return
			}
		default:
			send(streamArrival{err: fmt.Errorf("unexpected stream line %q", line)})
			return
		}
	}
}
