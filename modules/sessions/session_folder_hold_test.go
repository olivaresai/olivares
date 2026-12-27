// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// passes makes the sweep's own question about the owner's account a yes, so what a pass
// stops is stopped by the folder.
func (k *folderKill) passes() {
	k.f.m.SetSessionAccessCheck(func(context.Context, model.TenantID, string) (auth.SessionScope, string, error) {
		return auth.SessionScope{}, "", nil
	})
}

// After a change to who reaches a folder, a session whose right cannot be read is stopped:
// nobody can say it still stands. Another organization's change asks nothing of it.
func TestAChangeWhoseAnswerCannotBeReadStopsTheSession(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	outage := k.outage()
	run := k.start(k.elena, k.accounting, "default")
	other := k.f.createOrg(k.admin, "another-organization")

	outage.down.Store(true)
	if n := k.f.m.StopForLostFolders(t.Context(), other); n != 0 || run.proc.finished() {
		t.Fatalf("a change in another organization stopped %d sessions (this one finished %v); want none", n, run.proc.finished())
	}
	if n := k.f.m.StopForLostFolders(t.Context(), k.tenant); n != 1 {
		t.Errorf("a change whose answer cannot be read stopped %d sessions, want the one", n)
	}
	k.stopped("the change", run)
	if n := k.f.m.StopForLostFolders(t.Context(), k.tenant); n != 0 {
		t.Errorf("a later change stopped %d sessions, want none: the one there ended", n)
	}
}

// A right the sweep cannot read is asked again at every pass and stops the session once it
// has gone unread for the grace, not before; one answer in between starts the grace again.
func TestTheSweepStopsASessionWhoseFolderRightStaysUnread(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	clock := &testClock{now: time.Now()}
	WithClock(clock)(k.f.m)
	k.passes()
	outage := k.outage()
	run := k.start(k.elena, k.accounting, "default")
	pass := func(what string, after time.Duration) {
		t.Helper()
		clock.advance(after)
		k.f.m.sweepSessionAccess(t.Context())
		if run.proc.finished() {
			t.Fatalf("%s: the session was stopped", what)
		}
	}

	outage.down.Store(true)
	pass("the first pass that cannot read", 0)
	pass("a pass inside the grace", ownerAccessReadGrace-time.Second)
	outage.down.Store(false)
	pass("a pass that reads the right", time.Second)
	outage.down.Store(true)
	pass("the first pass of a second outage", 0)
	pass("a pass inside its grace", ownerAccessReadGrace-time.Second)

	clock.advance(time.Second)
	k.f.m.sweepSessionAccess(t.Context())
	k.stopped("the pass at the end of the grace", run)
}

// A folder disabled with no act on this node stops the sessions in it at the next pass.
func TestTheSweepStopsASessionInADisabledFolder(t *testing.T) {
	k := newFolderKill(t, license.EditionCommunity)
	k.passes()
	run, elsewhere := k.start(k.elena, k.accounting, "default"), k.start(k.elena, k.legal, "default")
	k.setState(k.accounting, wsDisabled)

	k.f.m.sweepSessionAccess(t.Context())
	k.stopped("the pass", run)
	k.works("her session in another folder", k.elena, elsewhere)
}

// A person who leaves the organization loses their folders by the same act. Whoever finds the
// folder gone first, the session ends as one whose person's access ended, never as one that
// lost its folder, and its terminal audit is given that cause.
func TestASessionOfAPersonWhoLeftEndsForThatAndNotForItsFolder(t *testing.T) {
	for name, find := range map[string]func(k *folderKill, run folderKillRun, leave func(), leaveAfterTheCheck func()){
		"the pass after a change of the directory": func(k *folderKill, _ folderKillRun, leave, _ func()) {
			leave()
			k.f.m.DirectoryChanged([]model.TenantID{k.tenant})
		},
		"the pass after a change of the rights": func(k *folderKill, _ folderKillRun, leave, _ func()) {
			leave()
			k.f.m.StopForLostFolders(k.t.Context(), k.tenant)
		},
		"their next instruction": func(k *folderKill, run folderKillRun, leave, _ func()) {
			leave()
			k.refusesInput("after they left", k.elena, run)
		},
		"a sweep that asked about them just before they left": func(k *folderKill, _ folderKillRun, _, leaveAfterTheCheck func()) {
			leaveAfterTheCheck()
			k.f.m.sweepSessionAccess(k.t.Context())
		},
	} {
		t.Run(name, func(t *testing.T) {
			k := newFolderKill(t, license.EditionBusiness)
			var left, leavesNext atomic.Bool
			leave := func() {
				k.forbid(k.elenaID, permWsWrite)
				left.Store(true)
			}
			k.f.m.SetSessionAccessCheck(func(context.Context, model.TenantID, string) (auth.SessionScope, string, error) {
				if left.Load() {
					return auth.SessionScope{}, "Elena", auth.ErrSessionAccessEnded
				}
				if leavesNext.Swap(false) {
					leave() // this answer was read before
				}
				return auth.SessionScope{}, "", nil
			})
			run := k.start(k.elena, k.accounting, "default")
			lr, live := k.f.m.rt.getLive(k.tenant, run.ref)
			if !live {
				t.Fatal("fixture: the session is not live")
			}

			find(k, run, leave, func() { leavesNext.Store(true) })

			select {
			case <-run.proc.stopped:
			case <-time.After(folderKillPrompt):
				t.Fatalf("the session of a person who left still runs %s later", folderKillPrompt)
			}
			waitFor(t, "the session to be recorded as stopped", func() bool {
				view, err := k.f.m.getRun(t.Context(), k.tenant, run.ref)
				return err == nil && view.ProcessState == "stopped"
			})
			if view, err := k.f.m.getRun(t.Context(), k.tenant, run.ref); err != nil || view.Reason != "Access ended for Elena" {
				t.Errorf("the session ended with %q (%v), want that her access ended", view.Reason, err)
			}
			lr.mu.Lock()
			defer lr.mu.Unlock()
			if lr.accessStopCause != accessStopOwnerEnded {
				t.Errorf("the terminal audit is given the cause %d, want the owner's ended access (%d)", lr.accessStopCause, accessStopOwnerEnded)
			}
		})
	}
}

// A folder that is lost stops its session at once also when nobody can say whether its person
// is still there: the session says that it lost its folder.
func TestALostFolderStopsTheSessionWhenItsPersonCannotBeRead(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	k.f.m.SetSessionAccessCheck(func(context.Context, model.TenantID, string) (auth.SessionScope, string, error) {
		return auth.SessionScope{}, "", errors.New("the account cannot be read")
	})
	run := k.start(k.elena, k.accounting, "default")
	k.forbid(k.elenaID, permWsWrite)
	if n := k.f.m.StopForLostFolders(t.Context(), k.tenant); n != 1 {
		t.Errorf("the change stopped %d sessions, want the one", n)
	}
	k.stopped("the change", run)
}

// staleRights is the engine's authorizer, and once held is set, one that first answers from
// rows read before a change: yes to the first held.stale questions, the first of which waits
// for held.goOn.
type staleRights struct {
	WorkAuthorizer
	asked atomic.Int64
	held  atomic.Pointer[heldRights]
}

type heldRights struct {
	stale       int64
	asked       atomic.Int64
	began, goOn chan struct{}
}

func (s *staleRights) Authorize(ctx context.Context, q auth.Request) auth.Decision {
	s.asked.Add(1)
	held := s.held.Load()
	if held == nil {
		return s.WorkAuthorizer.Authorize(ctx, q)
	}
	n := held.asked.Add(1)
	if n == 1 {
		close(held.began)
		<-held.goOn
	}
	if n <= held.stale {
		return auth.Decision{Allow: true}
	}
	return s.WorkAuthorizer.Authorize(ctx, q)
}

// A role or a group changed while an earlier change is still being asked is asked again
// after it: the answers of the pass under way were read before.
func TestAChangeDuringAPassIsAskedAfterIt(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	rights := &staleRights{WorkAuthorizer: k.f.m.WorkAuthorizer}
	k.f.m.WorkAuthorizer = rights
	run := k.start(k.elena, k.accounting, "default")
	lr, live := k.f.m.rt.getLive(k.tenant, run.ref)
	if !live {
		t.Fatal("fixture: the session is not live")
	}
	before := rights.asked.Load()
	if err := k.f.m.askFolderHold(t.Context(), lr); err != nil {
		t.Fatal(err)
	}
	held := &heldRights{stale: rights.asked.Load() - before, began: make(chan struct{}), goOn: make(chan struct{})}
	rights.held.Store(held)

	k.f.m.DirectoryChanged([]model.TenantID{k.tenant})
	<-held.began
	k.forbid(k.elenaID, permWsWrite)
	k.f.m.DirectoryChanged([]model.TenantID{k.tenant})
	close(held.goOn)

	k.stopped("the second change", run)
	waitFor(t, "the passes to end", func() bool {
		k.f.m.rt.folderRights.mu.Lock()
		defer k.f.m.rt.folderRights.mu.Unlock()
		return len(k.f.m.rt.folderRights.passes) == 0
	})
}

// changeAtLaunch runs change while the tool is being started.
type changeAtLaunch struct {
	*fakeRunner
	change func()
}

func (r changeAtLaunch) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	r.change()
	return r.fakeRunner.Launch(ctx, spec)
}

// A right that goes while a session starts, after the launch asked it and before the session
// is among the live ones the change is asked of, stops the session too.
func TestARightLostWhileTheSessionStartsStopsIt(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	WithRunner(changeAtLaunch{fakeRunner: k.runner, change: func() {
		k.forbid(k.elenaID, permWsWrite)
		if n := k.f.m.StopForLostFolders(context.Background(), k.tenant); n != 0 {
			t.Errorf("fixture: the change found %d live sessions, want none yet", n)
		}
	}})(k.f.m)

	r := k.launch(k.elena, k.accounting)
	proc := k.runner.lastProc()
	select {
	case <-proc.stopped:
	case <-time.After(folderKillPrompt):
		t.Errorf("the launch answered %d and its session runs %s later, in a folder its person lost as it started", r.code, folderKillPrompt)
	}
}

// resumed is run, stopped if it runs and resumed by token on a process of its own.
func (k *folderKill) resumed(token string, run folderKillRun) folderKillRun {
	k.t.Helper()
	if !run.proc.finished() {
		if r := k.f.doJSON("POST", "/v1/m/sessions/runs/"+run.ref+"/stop", k.elena, nil, k.hdr); r.code != http.StatusOK {
			k.t.Fatalf("stop = %d %s", r.code, r.raw)
		}
	}
	if r := k.f.doJSON("POST", "/v1/m/sessions/runs/"+run.ref+"/resume", token, nil, k.hdr); r.code != http.StatusOK {
		k.t.Fatalf("resume = %d %s", r.code, r.raw)
	}
	return folderKillRun{ref: run.ref, proc: k.runner.lastProc()}
}

// A session an administrator resumed is still its launcher's: it stops when the launcher
// loses the folder. One whose launcher had lost it before is the administrator's to continue.
func TestASessionResumedByAnotherPersonStillFollowsItsLauncher(t *testing.T) {
	t.Run("the launcher loses the folder", func(t *testing.T) {
		k := newFolderKill(t, license.EditionBusiness)
		k.f.m.rt.SteerOthers = steerOthersLicensed
		run := k.resumed(k.marta, k.start(k.elena, k.accounting, "default"))
		k.works("the resumed session", k.marta, run)
		k.revoke(k.elenaID, k.accounting, auth.RoleEditor)
		k.stopped("the revoke of its launcher's grant", run)
	})
	t.Run("the person who resumed it loses the folder", func(t *testing.T) {
		k := newFolderKill(t, license.EditionBusiness)
		k.f.m.rt.SteerOthers = steerOthersLicensed
		run := k.resumed(k.marta, k.start(k.elena, k.accounting, "default"))
		k.forbid(k.userID(t, k.marta), permWsWrite)
		k.f.m.StopForLostFolders(t.Context(), k.tenant)
		k.stopped("the policy on the person who resumed it", run)
	})
	t.Run("the launcher had lost it before", func(t *testing.T) {
		k := newFolderKill(t, license.EditionBusiness)
		k.f.m.rt.SteerOthers = steerOthersLicensed
		run := k.start(k.elena, k.accounting, "default")
		k.revoke(k.elenaID, k.accounting, auth.RoleEditor)
		k.stopped("the revoke", run)
		run = k.resumed(k.marta, run)
		k.f.m.StopForLostFolders(t.Context(), k.tenant)
		k.works("the session the administrator continues", k.marta, run)
	})
}

// An administrator who may steer another person's session and may not use its folder is
// refused, and the session goes on: the refusal says nothing about its own person.
func TestARefusedActOfAnotherPersonLeavesTheSession(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	k.f.m.rt.SteerOthers = steerOthersLicensed
	run := k.start(k.elena, k.accounting, "default")
	k.works("fixture: the administrator steers it", k.marta, run)

	k.forbid(k.userID(t, k.marta), permWsWrite)
	k.refusesInput("the administrator without the folder", k.marta, run)
	k.works("its own person", k.elena, run)
}

// An administrator steers a session in its person's own folder by that permission, since no
// grant opens such a folder to anyone else. Once the folder is disabled they do not either.
func TestSteeringInAPersonsOwnFolderEndsWhenItIsDisabled(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	k.f.m.rt.SteerOthers = steerOthersLicensed
	k.f.m.CommunicationAuthority = NewCommunicationRequestAuthority(k.f.authr, k.f.authz)
	own := mkWorkspace(t, k.f.m, k.tenant, CreateWorkspaceParams{Name: "elena", Owner: personalOwnerPrefix + k.elenaID})
	run := k.start(k.elena, own, "default")
	queue := func(what string, want int) {
		t.Helper()
		if r := k.f.doJSON("POST", "/v1/m/sessions/runs/"+run.ref+"/queue", k.marta, map[string]any{"text": "and then summarize"}, k.hdr); r.code != want {
			t.Errorf("%s: the administrator's queued message = %d %s; want %d", what, r.code, r.raw, want)
		}
	}

	queue("in her own folder", http.StatusCreated)
	k.setState(own, wsDisabled)
	queue("in her disabled folder", http.StatusForbidden)
	k.stopped("the refused message", run)
}

// A message queued to a Read only session is sent when the turn ends to a person who may
// only read the folder now: reading is all the session does.
func TestAMessageQueuedToAReadOnlySessionOfAReaderIsSent(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	k.f.m.CommunicationAuthority = NewCommunicationRequestAuthority(k.f.authr, k.f.authz)
	run := k.start(k.elena, k.accounting, "plan")
	if r := k.f.doJSON("POST", "/v1/m/sessions/runs/"+run.ref+"/queue", k.elena, map[string]any{"text": "and then summarize"}, k.hdr); r.code != http.StatusCreated {
		t.Fatalf("queue = %d %s", r.code, r.raw)
	}
	k.forbid(k.elenaID, permWsWrite)

	sent := run.proc.sentCount()
	run.proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
	waitFor(t, "the queued message to reach the session", func() bool { return run.proc.sentCount() == sent+1 })
}

// Both of the engine's input ports ask the same of the session before they write to it.
func TestTheInputPortsAskTheFolderRight(t *testing.T) {
	for name, deliver := range map[string]func(*managedStopFixture, RuntimeInputRequest) (RuntimeInputResult, error){
		"DeliverRuntimeInput": func(f *managedStopFixture, request RuntimeInputRequest) (RuntimeInputResult, error) {
			return f.m.DeliverRuntimeInput(context.Background(), request)
		},
		"DeliverRuntimeInputChecked": func(f *managedStopFixture, request RuntimeInputRequest) (RuntimeInputResult, error) {
			ctx, cancel := context.WithTimeout(context.Background(), CheckedRuntimeInputCeiling()/2)
			defer cancel()
			return f.m.DeliverRuntimeInputChecked(ctx, request, runtimeInputChecksAllowForTest())
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, proc, request := runtimeInputRawFixture(t)
			lr, live := f.m.rt.getLive(f.tenant, request.Target.RunRef)
			if !live {
				t.Fatal("fixture: the session is not live")
			}
			folder := mkWorkspace(t, f.m, f.tenant, CreateWorkspaceParams{Name: "accounting"})
			var answer error = errFolderUndecided
			lr.folderHold = folderHold{ref: folder.WorkspaceRef, held: func(context.Context, string, bool) error { return answer }}

			if result, err := deliver(f, request); err == nil || result.Attempted || proc.sentCount() != 0 {
				t.Errorf("while the right cannot be read = %+v %v, want refused", result, err)
			}
			if proc.finished() {
				t.Fatal("a right that could not be read once stopped the session")
			}
			answer = errFolderReadOnly
			if result, err := deliver(f, request); err == nil || result.Attempted || proc.sentCount() != 0 {
				t.Errorf("once the right is lost = %+v %v, want refused", result, err)
			}
			waitFor(t, "the session to stop", proc.finished)
		})
	}
}

// A checked delivery asks the folder once it holds the session, as every other instruction
// does: one that waited for the session while the right went is refused.
func TestACheckedDeliveryThatWaitedAsksTheFolderRightThen(t *testing.T) {
	const window = 10 * time.Second
	t.Cleanup(SetTestCheckedRuntimeInputCeiling(window))
	f, proc, request := runtimeInputRawFixture(t)
	lr, live := f.m.rt.getLive(f.tenant, request.Target.RunRef)
	if !live {
		t.Fatal("fixture: the session is not live")
	}
	folder := mkWorkspace(t, f.m, f.tenant, CreateWorkspaceParams{Name: "accounting"})
	var lost atomic.Bool
	lr.folderHold = folderHold{ref: folder.WorkspaceRef, held: func(context.Context, string, bool) error {
		if lost.Load() {
			return errFolderReadOnly
		}
		return nil
	}}
	// deliver is a delivery that waits for the session until meanwhile returns.
	deliver := func(meanwhile func()) (result RuntimeInputResult, err error) {
		t.Helper()
		key := liveKey(f.tenant, request.Target.RunRef)
		release := f.m.rt.lockRun(key)
		answered := make(chan struct{})
		go func() {
			defer close(answered)
			ctx, cancel := context.WithTimeout(context.Background(), window)
			defer cancel()
			result, err = f.m.DeliverRuntimeInputChecked(ctx, request, runtimeInputChecksAllowForTest())
		}()
		waitOpRefs(t, f.m.rt, key, 2)
		meanwhile()
		release()
		<-answered
		return result, err
	}

	if result, err := deliver(func() {}); err != nil || !result.Attempted || proc.sentCount() != 1 {
		t.Fatalf("fixture: a delivery that waited while the right stood = %+v %v, %d sent; want it sent", result, err, proc.sentCount())
	}
	result, err := deliver(func() { lost.Store(true) })
	if !errors.Is(err, errFolderReadOnly) || result.Attempted || proc.sentCount() != 1 {
		t.Errorf("a delivery that waited while the right went = %+v %v, %d sent; want it refused", result, err, proc.sentCount())
	}
	waitFor(t, "the session to stop", proc.finished)
}
