// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person's stop of a session that the server has stopped by itself keeps the server from starting the
// session again. The tests here press Stop while something is in its way: the server's own stop of the
// process, a page that closes before the answer, a slow or refusing database, the session's approvals.

// person is who presses Stop in a page: the one the session belongs to.
func (s *outageServer) person() auth.Principal {
	return auth.Principal{Kind: auth.KindUser, UserID: s.launcher}
}

// stopFromAPage presses Stop as the console does, over a connection of its own. leave closes the page, and
// that connection with it. answer gets the status once the server is done with the request.
func (s *outageServer) stopFromAPage() (answer chan int, leave func()) {
	s.t.Helper()
	answer = make(chan int, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := chi.NewRouteContext()
		route.URLParams.Add("ref", s.run)
		ctx := context.WithValue(context.WithValue(r.Context(), chi.RouteCtxKey, route), personsStop{}, true)
		got := httptest.NewRecorder()
		s.m.handleStopRun(got, r.WithContext(ctx), api.ModuleContext{Tenant: s.tenant, Principal: s.person()})
		w.WriteHeader(got.Code)
		answer <- got.Code
	}))
	s.t.Cleanup(srv.Close)
	ctx, leave := context.WithCancel(context.Background())
	s.t.Cleanup(leave)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	go func() {
		if res, err := srv.Client().Do(req); err == nil {
			_ = res.Body.Close()
		}
	}()
	return answer, leave
}

// closed waits for ch.
func closed(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(testHangBound):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// answered is the status a page gets for its stop.
func answered(t *testing.T, answer chan int) int {
	t.Helper()
	select {
	case code := <-answer:
		return code
	case <-time.After(testHangBound):
		t.Fatal("the stop has no answer")
		return 0
	}
}

// slowEnd is a process that takes its time to end once it is stopped: ending is closed when its stop
// begins, and it ends with release.
type slowEnd struct {
	ending  chan struct{}
	release func()
	stop    func() // what the process does when it is stopped
}

func newSlowEnd(t *testing.T) *slowEnd {
	end := make(chan struct{})
	e := &slowEnd{ending: make(chan struct{}), release: sync.OnceFunc(func() { close(end) })}
	t.Cleanup(e.release) // a wait that fails leaves nothing blocked
	begins := sync.OnceFunc(func() { close(e.ending) })
	e.stop = func() { begins(); <-end }
	return e
}

// ended takes the emergency stop's answer away until the row says that the server ended the session by
// itself. The stop still cannot be read then, so nothing starts it again yet.
func (s *outageServer) ended(t *testing.T) {
	t.Helper()
	s.stop.unread.Store(true)
	waitFor(t, "the row to say that the server ended the session", func() bool {
		return s.row(s.run).String(colState) == stateStopped && s.reason() == stopUnreadReason
	})
}

// heldFor is the reason of the row once the person's stop has it.
func (s *outageServer) heldFor() string {
	return stopReasonOf(s.row(s.run).String(colRunLauncherUserID), s.person().Actor())
}

// staysStopped lets the server read the emergency stop again and does what its next start does. The session
// stays stopped for the reason of the person who stopped it, and no session is launched.
func (s *outageServer) staysStopped(t *testing.T) {
	t.Helper()
	before := launchCount(s.runner.fakeRunner)
	s.stop.unread.Store(false)
	time.Sleep(100 * time.Millisecond) // the sweep reads the emergency stop again
	s.m.resumeTenantsEngineStoppedRuns(context.Background(), []model.TenantID{s.tenant})
	if n := launchCount(s.runner.fakeRunner); n != before {
		t.Errorf("the server launched %d session(s) after the stop", n-before)
	}
	if state, got, want := s.row(s.run).String(colState), s.reason(), s.heldFor(); state != stateStopped || got != want {
		t.Errorf("the session is %q, %q; want it stopped, %q", state, got, want)
	}
}

// The server holds the session while it stops its process by itself, so a stop that a person presses then
// waits. The page may close before the process has ended.
func TestAStopThatWaitsForTheServersOwnHoldsWhenItsPageCloses(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			first bool // the server's own stop is under way when the person presses
		}{
			{"pressed while the server stops the session", true},
			{"pressed before the server stops it", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := newOutageServer(t)
				key := liveKey(s.tenant, s.run)
				end := newSlowEnd(t)
				s.runner.lastProc().onStop = end.stop
				var (
					answer chan int
					leave  func()
				)
				if tc.first {
					s.stop.unread.Store(true)
					closed(t, "the server to stop the session by itself", end.ending)
					answer, leave = s.stopFromAPage()
					waitOpRefs(t, s.m.rt, key, 2)
				} else {
					release := s.m.rt.lockRun(key) // something else has the session: both stops wait for it, in order
					s.stop.unread.Store(true)
					waitOpRefs(t, s.m.rt, key, 2)
					answer, leave = s.stopFromAPage()
					waitOpRefs(t, s.m.rt, key, 3)
					release()
					closed(t, "the server to stop the session by itself", end.ending)
				}
				leave()
				time.Sleep(100 * time.Millisecond) // a stop that ends with its page has ended
				end.release()
				answered(t, answer) // nobody reads it
				s.staysStopped(t)
			})
		}
	})
}

// A stop that nobody waits for any more is not taken from a session that goes on.
func TestAStopWhoseCallerLeavesBeforeItIsTakenIsTakenBack(t *testing.T) {
	s := newOutageServer(t)
	key := liveKey(s.tenant, s.run)
	release := s.m.rt.lockRun(key)
	answer, leave := s.stopFromAPage()
	waitOpRefs(t, s.m.rt, key, 2)
	leave()
	answered(t, answer)
	release()
	time.Sleep(50 * time.Millisecond)
	if !s.runsHere(s.run) {
		t.Errorf("the session is %q, %q; want it to go on", s.row(s.run).String(colState), s.reason())
	}
}

// The row may already say that the server ended the session, also when that server has started again since
// and has no process of it. The page closes while the stop is on its way to that row.
func TestAStopOfASessionThatTheServerEndedHoldsWhenItsPageCloses(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		for _, tc := range []struct {
			name string
			slow func(*heldWrites, func(context.Context) error)
		}{
			{"while the session is read", func(d *heldWrites, slow func(context.Context) error) { d.reading.Store(&slow) }},
			{"while the stop is written", func(d *heldWrites, slow func(context.Context) error) { d.before.Store(&slow) }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := newOutageServer(t)
				s.ended(t)
				s.m.rt.dropLive(s.tenant, s.run) // a server that has just started knows only what the row says
				asked, left := make(chan struct{}), make(chan struct{})
				goes := sync.OnceFunc(func() { close(left) })
				t.Cleanup(goes)
				once := sync.OnceFunc(func() { close(asked) })
				tc.slow(s.writes, func(ctx context.Context) error {
					if ctx.Value(personsStop{}) != nil {
						once()
						<-left
					}
					return nil
				})
				answer, leave := s.stopFromAPage()
				closed(t, "the stop to reach the database", asked)
				leave()
				time.Sleep(100 * time.Millisecond) // a stop that ends with its page has ended
				goes()
				answered(t, answer) // nobody reads it
				s.staysStopped(t)
			})
		}
	})
}

// The server's resume of the session waits for its turn, and a stop cancels it there. That leaves the row as
// it was, and the server would try again, so the stop goes on although its page has closed.
func TestAStopThatCancelsTheServersResumeHoldsWhenItsPageCloses(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		s := newOutageServer(t)
		s.ended(t)
		s.m.rt.dropLive(s.tenant, s.run)
		resumed := s.m.rt.starts.reserve(liveKey(s.tenant, s.run)) // what the resume does while it is prepared
		ctx, leave := context.WithCancel(context.Background())
		leave()
		answer := make(chan error, 1)
		go func() {
			_, err := s.m.stopRun(ctx, s.tenant, s.run, s.person().Actor(), s.person().ActorKind())
			answer <- err
		}()
		select {
		case err := <-answer:
			t.Errorf("the stop ended with its page: %v", err)
			resumed()
		case <-time.After(100 * time.Millisecond):
			resumed()
			if err := recvErr(t, "the stop to end", answer); err != nil {
				t.Errorf("the stop fails: %v", err)
			}
		}
		s.staysStopped(t)
	})
}

// The server may need longer to write that a session ended than a stop waits for it. The stop answers 409
// then, and the server keeps it: nothing starts the session before the row has it.
func TestAStopThatIsNotRecordedYetIsKept(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		// kept is a session whose stop answered 409, and whose row says since that the server ended it.
		kept := func(t *testing.T) *outageServer {
			s := newOutageServer(t, WithStopWaitDelay(50*time.Millisecond))
			s.m.stopDeferredSettlementWorker() // the settlement comes when this test asks for it
			lr := s.handle()
			end := holdTheEnd(t, s.writes, lr, func() bool { return true })
			s.stop.unread.Store(true)
			end.await(t)
			answer, _ := s.stopFromAPage()
			if code := answered(t, answer); code != http.StatusConflict {
				t.Fatalf("the stop answers %d while the server still writes the end, want 409", code)
			}
			end.release()
			awaitFinalized(t, lr)
			if got := s.reason(); got != stopUnreadReason {
				t.Fatalf("the row says %q, want what the server wrote, %q", got, stopUnreadReason)
			}
			if !s.m.rt.awaitsSettlement(lr) {
				t.Error("the server forgets the stop with the session's process")
			}
			return s
		}
		ctx := context.Background()
		for _, tc := range []struct {
			name string
			then func(*testing.T, *outageServer)
		}{
			{"the server's resume finds it", func(_ *testing.T, s *outageServer) {
				s.m.resumeTenantsEngineStoppedRuns(ctx, []model.TenantID{s.tenant})
			}},
			{"a start of the server with no room for the session finds it", func(t *testing.T, s *outageServer) {
				if s.m.hibernateBootOverflowRun(ctx, s.tenant, s.row(s.run), false, false) {
					t.Error("the session waits for a message now, and that starts it again")
				}
			}},
			{"the settlement records it", func(_ *testing.T, s *outageServer) { s.m.sweepDeferredSettlements(ctx) }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := kept(t)
				tc.then(t, s)
				if got, want := s.reason(), s.heldFor(); got != want {
					t.Errorf("the row says %q, want %q", got, want)
				}
				if n := s.m.deferredSettlementCount(); n != 0 {
					t.Errorf("%d stop(s) still wait to be recorded", n)
				}
				s.staysStopped(t)
			})
		}
		t.Run("the database refuses it once more", func(t *testing.T) {
			s := kept(t)
			refuse := func(context.Context) error { return store.ErrStoreUnavailable }
			s.writes.before.Store(&refuse)
			s.m.resumeTenantsEngineStoppedRuns(ctx, []model.TenantID{s.tenant})
			if n := launchCount(s.runner.fakeRunner); n != 1 {
				t.Errorf("%d launches, want the one the person asked for", n)
			}
			s.writes.before.Store(nil)
			s.staysStopped(t)
		})
		t.Run("a person starts the session again", func(t *testing.T) {
			s := kept(t)
			s.m.rt.mu.Lock()
			clear(s.m.rt.unreadStops) // the server does not ask by itself
			s.m.rt.mu.Unlock()
			s.stop.unread.Store(false)
			if _, err := s.m.resumeRun(ctx, s.tenant, s.run, actorU, actorKindU, ""); err != nil {
				t.Fatal(err)
			}
			s.m.sweepDeferredSettlements(ctx)
			if n := s.m.deferredSettlementCount(); n != 0 || !s.runsHere(s.run) {
				t.Errorf("%d stop(s) wait, and the session is %q; the old stop is not of this start", n, s.row(s.run).String(colState))
			}
		})
		t.Run("a person deletes the session", func(t *testing.T) {
			s := kept(t)
			if _, err := s.m.cleanupRun(ctx, s.tenant, s.run, actorU, actorKindU); err != nil {
				t.Fatal(err)
			}
			if err := s.m.deleteRun(ctx, s.tenant, s.run, actorU, actorKindU); err != nil {
				t.Fatal(err)
			}
			if n := s.m.sweepDeferredSettlements(ctx); n != 0 {
				t.Errorf("%d stop(s) wait for a session that is gone", n)
			}
		})
	})
}

// The server stops before it could record the stop. It does that as it stops, so that its next start does
// not continue the session.
func TestAStopThatIsNotRecordedYetIsRecordedWhenTheServerStops(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		ctx := context.Background()
		s := newOutageServer(t)
		s.m.stopDeferredSettlementWorker()
		s.outage()
		s.data.away.Store(false)
		refuse := func(context.Context) error { return store.ErrStoreUnavailable }
		s.writes.before.Store(&refuse)
		answer, _ := s.stopFromAPage()
		if code := answered(t, answer); code == http.StatusOK {
			t.Fatal("the stop answers that it is done, and the database refused it")
		}
		s.writes.before.Store(nil)
		if err := s.m.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		if got, want := s.reason(), s.heldFor(); got != want {
			t.Errorf("the server has stopped and the row says %q, want %q", got, want)
		}

		s.stop.unread.Store(false)
		next := s.nextHAServer("server-c")
		next.election.lead(3)
		next.start()
		next.m.resumeTenantsEngineStoppedRuns(ctx, []model.TenantID{s.tenant})
		if n := launchCount(next.runner.fakeRunner); n != 0 || next.row(s.run).String(colState) != stateStopped {
			t.Errorf("%d launches after the restart, and the session is %q; want none, stopped", n, next.row(s.run).String(colState))
		}
	})
}

// The approvals of the session cannot be closed. The answer says so, and the stop holds all the same: no
// process waits for them.
func TestAStopHoldsWhenTheApprovalsOfTheSessionCannotBeClosed(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			press func(*testing.T, *outageServer) int
		}{
			{"after the session ended", func(t *testing.T, s *outageServer) int {
				s.outage()
				s.data.away.Store(false)
				answer, _ := s.stopFromAPage()
				return answered(t, answer)
			}},
			{"while its process still ends", func(t *testing.T, s *outageServer) int {
				lr, tool := s.handle(), s.runner.lastProc()
				tool.stopLeavesLive = true
				defer tool.finish(sigtermExit)
				s.stop.unread.Store(true)
				waitFor(t, "the server to stop the session by itself", lr.engineStopped)
				answer, _ := s.stopFromAPage()
				waitFor(t, "the server to have the stop or to answer it", func() bool {
					_, taken := lr.replacedStop()
					return taken || len(answer) == 1
				})
				tool.finish(sigtermExit)
				return answered(t, answer)
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := newOutageServer(t)
				s.m.stopDeferredSettlementWorker()
				s.m.rt.CancelSessionApprovals = func(context.Context, model.TenantID, []string, string, string) error {
					return errors.New("the approvals cannot be closed")
				}
				if code := tc.press(t, s); code == http.StatusOK {
					t.Error("the answer does not say that the approvals are still open")
				}
				s.m.sweepDeferredSettlements(context.Background())
				s.staysStopped(t)
			})
		}
	})
}

// A stop reaches the sessions that the agent of the stopped one started, also when the database took the end
// of that one late, or never took who stopped it.
func TestAStopThatIsRecordedLateReachesTheSessionsItsAgentStarted(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		ctx := context.Background()
		refuse := func(context.Context) error { return store.ErrStoreUnavailable }
		// endedBoth is what the server's own stop leaves of the session and of child. Only the row of child
		// says so: the database was away when the session itself ended.
		endedBoth := func(t *testing.T, s *outageServer, child string) {
			s.outage()
			waitFor(t, "the other session to end", func() bool {
				lr, ok := s.m.rt.getLive(s.tenant, child)
				return !ok || lr.ended(lr.launchID)
			})
			s.data.away.Store(false)
			s.m.sweepDeferredSettlements(ctx)
			if got := s.row(child).String(colReason); got != stopUnreadReason {
				t.Fatalf("the other session says %q, want %q", got, stopUnreadReason)
			}
		}
		for _, tc := range []struct {
			name string
			stop func(*testing.T, *outageServer, string)
		}{
			{"the settlement records the stop", func(t *testing.T, s *outageServer, _ string) {
				s.outage()
				s.data.away.Store(false)
				s.writes.before.Store(&refuse)
				answer, _ := s.stopFromAPage()
				if code := answered(t, answer); code == http.StatusOK {
					t.Fatal("the stop answers that it is done, and the database refused it")
				}
				s.writes.before.Store(nil)
				s.m.sweepDeferredSettlements(ctx)
			}},
			{"the row lost who stopped the session, and the person stops it again", func(t *testing.T, s *outageServer, child string) {
				endedBoth(t, s, child)
				s.m.rt.dropLive(s.tenant, s.run)
				if err := s.m.Data.Mutate(ctx, s.tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(runKind)
					if err != nil {
						return err
					}
					rec, err := findRunRec(ctx, repo, s.run)
					if err != nil {
						return err
					}
					rec[colReason] = endUnrecordedDetail
					_, err = repo.Update(ctx, rec)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				answer, _ := s.stopFromAPage()
				if code := answered(t, answer); code != http.StatusOK {
					t.Fatalf("the stop answers %d", code)
				}
			}},
			{"the database went away during a stop of a session at work", func(t *testing.T, s *outageServer, _ string) {
				lr := s.handle()
				ends := func(ctx context.Context) error {
					if ctx.Value(personsStop{}) != nil {
						return nil
					}
					return store.ErrStoreUnavailable
				}
				s.writes.before.Store(&ends)
				answer, _ := s.stopFromAPage()
				answered(t, answer)
				awaitFinalized(t, lr)
				s.writes.before.Store(nil)
				s.m.sweepDeferredSettlements(ctx)
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := newOutageServer(t)
				child := s.child()
				s.m.stopDeferredSettlementWorker()
				tc.stop(t, s, child)
				waitFor(t, "the stop to reach the session its agent started", func() bool {
					s.m.sweepDeferredSettlements(ctx) // that one's end may wait for the database too
					row := s.row(child)
					return row.String(colState) == stateStopped && !endedByTheEngine(row.String(colReason))
				})
				launches := launchCount(s.runner.fakeRunner)
				s.stop.unread.Store(false)
				time.Sleep(100 * time.Millisecond)
				s.m.resumeTenantsEngineStoppedRuns(ctx, []model.TenantID{s.tenant})
				if n := launchCount(s.runner.fakeRunner); n != launches {
					t.Errorf("the server launched %d session(s) after the stop", n-launches)
				}
			})
		}
	})
}

// steppedUp signs the person in again, with a step-up that lasts d.
func (f *managedStopFixture) steppedUp(t *testing.T, email string, d time.Duration) auth.Principal {
	t.Helper()
	ctx := context.Background()
	token, session, err := f.authr.Login(ctx, email, "operatorpass1", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.authr.Authenticate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.authr.ElevateSession(ctx, p, "webauthn", auth.AAL3); err != nil {
		t.Fatal(err)
	}
	if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
		s, err := as.Sessions().Get(ctx, session.ID)
		if err != nil {
			return err
		}
		until := model.NewTimestamp(time.Now().Add(d))
		s.AALExpiresAt = &until
		_, err = as.Sessions().Update(ctx, s)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if p, err = f.authr.Authenticate(ctx, token); err != nil {
		t.Fatal(err)
	}
	return p
}

// A managed stop that waits while the server stops the session by itself holds too, whatever ends before the
// session: its caller leaves, or the time to admit it or the caller's step-up is over. Who may stop the
// session was decided before the wait. It does not hold for a caller whose rights changed since.
func TestAManagedStopThatWaitsForTheServersOwnHoldsWhenItsCallerLeaves(t *testing.T) {
	const email = "waiting@w2.test"
	for _, be := range managedStopBackends(t) {
		for _, tc := range []struct {
			name              string
			admission, stepUp time.Duration
			leaves, lowered   bool
			waits             time.Duration
		}{
			{name: "its caller leaves", admission: 10 * time.Second, stepUp: time.Minute, leaves: true, waits: 100 * time.Millisecond},
			{name: "the time to admit it ends", admission: 3 * time.Second, stepUp: time.Minute, waits: 3 * time.Second},
			{name: "the step-up of its caller ends", admission: 20 * time.Second, stepUp: 3 * time.Second, waits: 3 * time.Second},
			{name: "its caller leaves and may stop it no longer", admission: 10 * time.Second, stepUp: time.Minute, leaves: true, lowered: true, waits: 100 * time.Millisecond},
		} {
			t.Run(be.name+"/"+tc.name, func(t *testing.T) {
				f, runner := newScriptedStopFixture(t, be.config(t), tc.admission)
				admin := f.admin()
				f.operator(email, auth.RoleEditor, true, 2*time.Minute)
				dto, lr := f.plainRun(t, "agent:w2-waiting")
				end := newSlowEnd(t)
				runner.setStopHook(end.stop)
				swept := make(chan struct{})
				go func() {
					defer close(swept)
					f.m.terminateForKillSwitch(context.Background(), lr, stopStateUnreadable)
				}()
				closed(t, "the server to stop the session by itself", end.ending)

				op := f.steppedUp(t, email, tc.stepUp)
				call := f.requestAsLauncher(op, dto, lr.launchID, "while-the-server-stops-it")
				ctx, leave := context.WithCancel(context.Background())
				defer leave()
				answer := make(chan ManagedStopResult, 1)
				go func() {
					res, err := f.m.StopManagedRun(ctx, f.tenant, call.Question, call.ManagedStopRequest)
					if err != nil {
						t.Errorf("the stop fails: %v", err)
					}
					answer <- res
				}()
				waitOpRefs(t, f.m.rt, liveKey(f.tenant, dto.RunRef), 2)
				if tc.leaves {
					leave()
				}
				if tc.lowered {
					if _, err := f.authr.GrantMembership(context.Background(), admin, op.UserID, f.tenant, auth.RoleViewer, ""); err != nil {
						t.Fatal(err)
					}
				}
				time.Sleep(tc.waits) // a stop that ends with its caller has ended
				end.release()
				var res ManagedStopResult
				select {
				case res = <-answer:
				case <-time.After(testHangBound):
					t.Fatal("the stop has no answer")
				}
				closed(t, "the server to be done with its own stop", swept)
				awaitFinalized(t, lr)
				if !tc.lowered {
					f.stoppedFor(t, dto.RunRef, call.Reason)
					return
				}
				if res.Attempted || res.Outcome != ManagedStopAuthorityUnavailable {
					t.Errorf("the stop answers %+v, want it refused: its caller's rights changed", res)
				}
				f.stoppedFor(t, dto.RunRef, stopUnreadReason)
			})
		}
	}
}

// A managed stop whose caller leaves before the server stops anything is taken back, as before.
func TestAManagedStopWhoseCallerLeavesBeforeItIsTakenIsTakenBack(t *testing.T) {
	for _, be := range managedStopBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			f, _ := newScriptedStopFixture(t, be.config(t), 10*time.Second)
			op := f.operator("leaving@w2.test", auth.RoleEditor, true, 2*time.Minute)
			dto, lr := f.plainRun(t, "agent:w2-leaving")
			call := f.requestAsLauncher(op, dto, lr.launchID, "its-caller-leaves")
			key := liveKey(f.tenant, dto.RunRef)
			release := f.m.rt.lockRun(key)
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			answer := make(chan ManagedStopResult, 1)
			go func() {
				res, _ := f.m.StopManagedRun(ctx, f.tenant, call.Question, call.ManagedStopRequest)
				answer <- res
			}()
			waitOpRefs(t, f.m.rt, key, 2)
			leave()
			select {
			case res := <-answer:
				if res.Outcome != ManagedStopCanceled {
					t.Errorf("the stop answers %+v, want it canceled", res)
				}
			case <-time.After(testHangBound):
				t.Error("the stop waits although its caller has left")
			}
			release()
			if got := f.runState(dto.RunRef); got != stateRunning {
				t.Errorf("the session is %q, want it to go on", got)
			}
		})
	}
}
