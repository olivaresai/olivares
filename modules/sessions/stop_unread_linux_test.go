// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// stopSwitch is the emergency stop of a server whose database may be away: it answers for the
// database's own state, and pressed says whether a stop is in force. When data is set, the answer
// also needs that database.
type stopSwitch struct {
	unread  atomic.Bool
	pressed atomic.Bool
	data    atomic.Pointer[api.ModuleData]
}

func (s *stopSwitch) Check(ctx context.Context, tenant model.TenantID, _ StopDims) (StopDecision, error) {
	if s.unread.Load() {
		return StopDecision{}, store.ErrStoreUnavailable
	}
	if data := s.data.Load(); data != nil {
		if err := (*data).View(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			_, _, err = repo.List(ctx, model.Query{Limit: 1})
			return err
		}); err != nil {
			return StopDecision{}, err
		}
	}
	return StopDecision{Stopped: s.pressed.Load(), StopRef: "stop-1"}, nil
}

// outageServer is a server that leads, with a database and an emergency stop that go away together
// and a session that has answered its first message.
type outageServer struct {
	*haServer
	data   *awayData
	writes *heldWrites
	stop   *stopSwitch
	run    string
}

// heldWrites asks before, when it is set, about every write to the database, and reading about every
// read.
type heldWrites struct {
	api.ModuleData
	before, reading atomic.Pointer[func(context.Context) error]
}

func (d *heldWrites) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if reading := d.reading.Load(); reading != nil {
		if err := (*reading)(ctx); err != nil {
			return err
		}
	}
	return d.ModuleData.View(ctx, tenant, fn)
}

func (d *heldWrites) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if before := d.before.Load(); before != nil {
		if err := (*before)(ctx); err != nil {
			return err
		}
	}
	return d.ModuleData.Mutate(ctx, tenant, fn)
}

func newOutageServer(t *testing.T, opts ...Option) *outageServer {
	t.Helper()
	return newOutageServerOn(t, storeConfigFor(t), opts...)
}

// newOutageServerOn is newOutageServer over the store cfg names.
func newOutageServerOn(t *testing.T, cfg store.Config, opts ...Option) *outageServer {
	t.Helper()
	stop := &stopSwitch{}
	a := firstHAServerOn(t, cfg, append([]Option{WithStopGate(stop), WithKillSwitchSweep(20 * time.Millisecond)}, opts...)...)
	b := a.nextHAServer("server-b")
	if err := a.m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := &outageServer{haServer: b, writes: &heldWrites{ModuleData: b.m.Data}, stop: stop}
	s.data = &awayData{ModuleData: s.writes}
	b.m.Data = s.data
	b.m.rt.deferredSettlementInterval = 20 * time.Millisecond
	b.election.lead(2)
	b.start()
	s.run = b.session()
	awaitRunFollowUps(b.m)
	return s
}

// personsStop marks what a person's stop writes, for heldWrites.
type personsStop struct{}

// heldEnd holds what the server writes about the end of lr, once from reports true, until release:
// written is closed when the first such write waits. asking, when it is set, is called by every write of a
// person's stop.
type heldEnd struct {
	written chan struct{}
	release func()
	asking  func()
}

func holdTheEnd(t *testing.T, writes *heldWrites, lr *liveRun, from func() bool) *heldEnd {
	t.Helper()
	open := make(chan struct{})
	h := &heldEnd{written: make(chan struct{}), release: sync.OnceFunc(func() { close(open) })}
	t.Cleanup(h.release) // a wait that fails leaves nothing blocked
	var once sync.Once
	before := func(ctx context.Context) error {
		if ctx.Value(personsStop{}) != nil {
			if h.asking != nil {
				h.asking()
			}
			return nil
		}
		lr.mu.Lock()
		ended := lr.finalized
		lr.mu.Unlock()
		if ended && ctx.Done() == nil && from() { // finalize's: nobody can cancel them
			once.Do(func() { close(h.written) })
			<-open
		}
		return nil
	}
	writes.before.Store(&before)
	return h
}

func (h *heldEnd) await(t *testing.T) {
	t.Helper()
	select {
	case <-h.written:
	case <-time.After(testHangBound):
		t.Fatal("the server does not write that the session ended")
	}
}

// claimGivenBack reports whether the launch of lr holds its session's claim no more.
func claimGivenBack(m *Module, lr *liveRun) bool {
	held := true
	err := m.Data.View(context.Background(), lr.tenant, func(sc store.Scope) error {
		rec, found, err := findClaim(context.Background(), sc, lr.claim.SID)
		held = !found || rec.String(colClaimState) != claimReleased
		return err
	})
	return err == nil && !held
}

// takenOrAnswered waits until lr has the stop of actor, or that stop has its answer.
func takenOrAnswered[T any](t *testing.T, lr *liveRun, actor string, answer chan T) {
	t.Helper()
	waitFor(t, "the server to have the person's stop", func() bool {
		lr.mu.Lock()
		defer lr.mu.Unlock()
		return lr.stopActor == actor || len(answer) == 1
	})
}

// afterThePersonsStop does something once the first write of a person's stop is made.
type afterThePersonsStop struct {
	api.ModuleData
	do func()
}

func (d *afterThePersonsStop) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	err := d.ModuleData.Mutate(ctx, tenant, fn)
	if err == nil && ctx.Value(personsStop{}) != nil {
		d.do()
	}
	return err
}

// handle is the session's process.
func (s *outageServer) handle() *liveRun {
	s.t.Helper()
	lr, ok := s.m.rt.getLive(s.tenant, s.run)
	if !ok {
		s.t.Fatal("the session has no process")
	}
	return lr
}

// outage takes the database away until the session has ended, and leaves it away.
func (s *outageServer) outage() {
	s.t.Helper()
	lr := s.handle()
	s.data.away.Store(true)
	s.stop.unread.Store(true)
	select {
	case <-lr.finalizedCh:
	case <-time.After(testHangBound):
		s.t.Fatal("the session went on while the emergency stop could not be read")
	}
}

func (s *outageServer) reason() string { return s.row(s.run).String(colReason) }

// child is a session that the agent of the server's session started.
func (s *outageServer) child() string {
	s.t.Helper()
	ctx := context.Background()
	child := s.session()
	parentSID := s.row(s.run).String(colRunClaimSID) // read first: SQLite has one connection
	if err := s.m.Data.Mutate(ctx, s.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runDelegationKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			colDelegationRun: child, colDelegationParent: s.run, colDelegationParentSID: parentSID,
			colDelegationRoot: s.run, colDelegationDepth: int64(1), colDelegationRelation: AgentRelationChild,
		})
		return err
	}); err != nil {
		s.t.Fatal(err)
	}
	return child
}

// The emergency stop cannot be read while the database is away, so every session ends. Nobody pressed
// it: once it can be read again and none is in force, the server continues them by itself, once each.
func TestTheServerContinuesTheSessionsItStoppedBecauseTheEmergencyStopCouldNotBeRead(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		s := newOutageServer(t)
		conversation := s.conversation(s.run)
		s.outage()

		// The rows can be written again before the emergency stop can be read: nothing starts yet.
		s.data.away.Store(false)
		waitFor(t, "the row to say that the session ended", func() bool { return s.row(s.run).String(colState) == stateStopped })
		if got := s.reason(); got != stopUnreadReason {
			t.Errorf("the reason is %q, want %q", got, stopUnreadReason)
		}
		time.Sleep(100 * time.Millisecond) // the sweep asks, and cannot read
		if n := launchCount(s.runner.fakeRunner); n != 1 {
			t.Fatalf("%d launches while the emergency stop cannot be read, want the one the person asked for", n)
		}

		s.stop.unread.Store(false)
		waitFor(t, "the session to go on by itself", func() bool { return s.runsHere(s.run) })
		if got := s.conversation(s.run); got != conversation {
			t.Errorf("it went on with the conversation %q, want its own, %q", got, conversation)
		}
		time.Sleep(100 * time.Millisecond) // the sweep has nothing more to continue
		if n := launchCount(s.runner.fakeRunner); n != 2 || !s.runsHere(s.run) {
			t.Fatalf("%d launches, want the person's and one that continues it; it runs: %v", n, s.runsHere(s.run))
		}
	})
}

// The database may answer the write of the session's end and not the read of the emergency stop.
func TestASessionWhoseEndWasWrittenWhileTheEmergencyStopCouldNotBeReadGoesOnToo(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		s := newOutageServer(t)
		s.stop.unread.Store(true)
		waitFor(t, "the session to stop", func() bool { return s.row(s.run).String(colState) == stateStopped })
		if got := s.reason(); got != stopUnreadReason {
			t.Errorf("the reason is %q, want %q", got, stopUnreadReason)
		}
		s.stop.unread.Store(false)
		waitFor(t, "the session to go on by itself", func() bool { return s.runsHere(s.run) })
	})
}

// A session that has just reached a limit has its reason before its stop is asked for (stopPipelineRun). The
// emergency check that cannot read at that moment keeps the reason, and the server does not continue the session.
func TestASessionAtItsLimitStaysStoppedWhenTheEmergencyStopCannotBeRead(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		const limit = "run cost cap reached"
		s := newOutageServer(t)
		other := s.session()
		awaitRunFollowUps(s.m)
		lr := s.handle()
		lr.mu.Lock()
		lr.stopReason = limit
		lr.mu.Unlock()
		s.stop.unread.Store(true)
		waitFor(t, "both sessions to stop", func() bool {
			return s.row(s.run).String(colState) == stateStopped && s.row(other).String(colState) == stateStopped
		})
		if got := s.reason(); got != limit {
			t.Errorf("the reason is %q, want %q", got, limit)
		}

		s.stop.unread.Store(false)
		waitFor(t, "the other session to go on by itself", func() bool { return s.runsHere(other) })
		time.Sleep(100 * time.Millisecond)
		if n := launchCount(s.runner.fakeRunner); n != 3 || s.row(s.run).String(colState) != stateStopped {
			t.Errorf("%d launches, want the two a person asked for and one that continues the other; the session at its limit is %q", n, s.row(s.run).String(colState))
		}
	})
}

// A person deletes one of the sessions while they wait to go on. The server forgets it, and the others go on.
func TestASessionDeletedWhileItWaitsKeepsNoOtherFromGoingOn(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		s := newOutageServer(t)
		deleted := s.session()
		awaitRunFollowUps(s.m)
		s.stop.unread.Store(true)
		waitFor(t, "both sessions to stop", func() bool {
			return s.row(s.run).String(colState) == stateStopped && s.row(deleted).String(colState) == stateStopped
		})

		// The server does not see the session between its cleanup and its end.
		onlyThePerson := func(ctx context.Context) error {
			if ctx.Value(personsStop{}) == nil {
				return store.ErrStoreUnavailable
			}
			return nil
		}
		s.writes.reading.Store(&onlyThePerson)
		person := context.WithValue(context.Background(), personsStop{}, true)
		if _, err := s.m.cleanupRun(person, s.tenant, deleted, actorU, actorKindU); err != nil {
			t.Fatal(err)
		}
		if err := s.m.deleteRun(person, s.tenant, deleted, actorU, actorKindU); err != nil {
			t.Fatal(err)
		}
		s.writes.reading.Store(nil)

		s.stop.unread.Store(false)
		waitFor(t, "the other session to go on by itself", func() bool { return s.runsHere(s.run) })
		waitFor(t, "the server to forget the session that is gone", func() bool {
			s.m.rt.mu.Lock()
			defer s.m.rt.mu.Unlock()
			return len(s.m.rt.unreadStops) == 0
		})
	})
}

// A stop that is in force when it can be read again holds: the session it covers stays stopped, also
// after the stop is lifted and after a restart of the server, until its person continues it.
func TestAnEmergencyStopPressedDuringTheOutageKeepsTheSessionStopped(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		ctx := context.Background()
		s := newOutageServer(t)
		s.outage()
		s.stop.pressed.Store(true)
		s.stop.unread.Store(false)
		s.data.away.Store(false)

		waitFor(t, "the row to say that an emergency stop covers it", func() bool { return s.reason() == stopCoversReason })
		s.stop.pressed.Store(false)
		time.Sleep(100 * time.Millisecond)
		s.m.resumeTenantsEngineStoppedRuns(ctx, []model.TenantID{s.tenant}) // what the server's next start does
		if n := launchCount(s.runner.fakeRunner); n != 1 {
			t.Fatalf("%d launches, want the one the person asked for", n)
		}
		if _, err := s.m.resumeRun(ctx, s.tenant, s.run, actorU, actorKindU, ""); err != nil {
			t.Fatalf("a person cannot continue it: %v", err)
		}
		waitFor(t, "the session to go on", func() bool { return s.runsHere(s.run) })
	})
}

// A person who stops the session before the server continues it is obeyed.
func TestASessionAPersonStoppedAfterTheOutageStaysStopped(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		ctx := context.Background()
		s := newOutageServer(t)
		s.outage()
		s.data.away.Store(false)
		waitFor(t, "the row to say that the session ended", func() bool { return s.row(s.run).String(colState) == stateStopped })
		if _, err := s.m.stopRun(ctx, s.tenant, s.run, actorU, actorKindU); err != nil {
			t.Fatal(err)
		}
		s.stop.unread.Store(false)
		time.Sleep(100 * time.Millisecond)
		if n := launchCount(s.runner.fakeRunner); n != 1 || s.row(s.run).String(colState) != stateStopped {
			t.Fatalf("%d launches, and the session is %q: a person had stopped it", n, s.row(s.run).String(colState))
		}
	})
}

// A person may press Stop while the server is still ending the session by itself, or after that while
// its row still says that it runs. That stop holds in every case: the server does not continue the
// session once the emergency stop can be read again, and neither does its next start.
func TestAStopPressedBeforeTheRowSaysThatTheSessionEndedHolds(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		// asking presses Stop, and leave closes the page that waits for its answer.
		asking := func(s *outageServer) (answer chan error, leave func()) {
			answer = make(chan error, 1)
			ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), personsStop{}, true), testHangBound)
			go func() {
				defer cancel()
				_, err := s.m.stopRun(ctx, s.tenant, s.run, actorU, actorKindU)
				answer <- err
			}()
			return answer, cancel
		}
		// stopping presses Stop and gives its answer once the server has it.
		stopping := func(t *testing.T, s *outageServer) chan error {
			answer, _ := asking(s)
			takenOrAnswered(t, s.handle(), actorU, answer)
			return answer
		}
		unreadStopOf := func(t *testing.T, s *outageServer) {
			lr := s.handle()
			s.stop.unread.Store(true)
			waitFor(t, "the server to stop the session by itself", func() bool {
				lr.mu.Lock()
				defer lr.mu.Unlock()
				return lr.stopReason == stopUnreadReason
			})
		}
		for _, tc := range []struct {
			name    string
			press   func(*testing.T, *outageServer) error
			refused bool
		}{
			{"before the process has ended", func(t *testing.T, s *outageServer) error {
				tool := s.runner.lastProc()
				tool.stopLeavesLive = true
				defer tool.finish(sigtermExit)
				unreadStopOf(t, s)
				answer := stopping(t, s)
				tool.finish(sigtermExit)
				return <-answer
			}, false},
			{"while the server writes that it ended", func(t *testing.T, s *outageServer) error {
				end := holdTheEnd(t, s.writes, s.handle(), func() bool { return true })
				unreadStopOf(t, s)
				end.await(t)
				answer := stopping(t, s)
				end.release()
				return <-answer
			}, false},
			{"after the server gave back the session's claim and before its row says that it ended", func(t *testing.T, s *outageServer) error {
				lr := s.handle()
				end := holdTheEnd(t, s.writes, lr, func() bool { return claimGivenBack(s.m, lr) })
				unreadStopOf(t, s)
				end.await(t)
				answer := stopping(t, s)
				end.release()
				return <-answer
			}, false},
			{"while the process ends, from a page that closes before the answer", func(t *testing.T, s *outageServer) error {
				tool := s.runner.lastProc()
				tool.stopLeavesLive = true
				defer tool.finish(sigtermExit)
				end := holdTheEnd(t, s.writes, s.handle(), func() bool { return true })
				pressed := make(chan struct{})
				press := sync.OnceFunc(func() { close(pressed) })
				end.asking = func() { press(); <-end.written } // the stop is let on once the server has its own reason of the end
				unreadStopOf(t, s)
				answer, leave := asking(s)
				select {
				case <-pressed:
				case <-time.After(testHangBound):
					t.Fatal("the server does not take the stop")
				}
				tool.finish(sigtermExit)
				end.await(t)
				takenOrAnswered(t, s.handle(), actorU, answer)
				leave()
				time.Sleep(100 * time.Millisecond) // a stop that ends with its page has ended
				end.release()
				<-answer // nobody reads it
				return nil
			}, false},
			{"after it ended and before its row says so", func(t *testing.T, s *outageServer) error {
				s.outage()
				s.data.away.Store(false)
				if got := s.row(s.run).String(colState); got != stateRunning {
					t.Fatalf("the row says %q, want it to say still that the session runs", got)
				}
				return <-stopping(t, s)
			}, false},
			{"after it ended, and the database refuses the write", func(t *testing.T, s *outageServer) error {
				s.outage()
				s.data.away.Store(false)
				refuse := func(context.Context) error { return store.ErrStoreUnavailable }
				s.writes.before.Store(&refuse)
				err := <-stopping(t, s)
				s.writes.before.Store(nil)
				return err
			}, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := context.Background()
				s := newOutageServer(t)
				s.m.stopDeferredSettlementWorker() // the settlement comes when this test asks for it
				err := tc.press(t, s)
				if (err != nil) != tc.refused {
					t.Fatalf("the stop answers %v, want an error: %v", err, tc.refused)
				}
				want := stopReasonOf(s.row(s.run).String(colRunLauncherUserID), actorU)
				if got := s.reason(); !tc.refused && (s.row(s.run).String(colState) != stateStopped || got != want) {
					t.Errorf("after the stop the session is %q, %q; want it stopped, %q", s.row(s.run).String(colState), got, want)
				}

				s.m.sweepDeferredSettlements(ctx)
				s.stop.unread.Store(false)
				time.Sleep(100 * time.Millisecond)                                  // the sweep reads the emergency stop again
				s.m.resumeTenantsEngineStoppedRuns(ctx, []model.TenantID{s.tenant}) // what the server's next start does
				if n, state := launchCount(s.runner.fakeRunner), s.row(s.run).String(colState); n != 1 || state != stateStopped || s.reason() != want {
					t.Fatalf("%d launches, and the session is %q, %q; want one, stopped, %q", n, state, s.reason(), want)
				}
			})
		}
	})
}

// So does a managed stop, which names the launch it stops. It signals nothing, because the process has
// ended. A session that ended by itself is not continued, and its managed stop is refused as before.
func TestAManagedStopPressedBeforeTheRowSaysThatTheSessionEndedHolds(t *testing.T) {
	for _, be := range managedStopBackends(t) {
		for _, tc := range []struct {
			name  string
			end   func(*managedStopFixture, *scriptedRunner, *liveRun)
			holds bool
		}{
			{"the server ended it", func(f *managedStopFixture, _ *scriptedRunner, lr *liveRun) {
				f.m.terminateForKillSwitch(context.Background(), lr, stopStateUnreadable)
			}, true},
			{"it ended by itself", func(_ *managedStopFixture, r *scriptedRunner, _ *liveRun) {
				r.procs[0].finish(0)
			}, false},
		} {
			t.Run(be.name+"/"+tc.name, func(t *testing.T) {
				f, runner := newScriptedStopFixture(t, be.config(t), 10*time.Second)
				data := &awayData{ModuleData: f.m.Data}
				f.m.Data = data
				f.m.stopDeferredSettlementWorker() // the settlement comes when this test asks for it
				op := f.operator("outage@w2.test", auth.RoleEditor, true, 2*time.Minute)
				dto, lr := f.plainRun(t, "agent:w2-outage")
				call := f.requestAsLauncher(op, dto, lr.launchID, "after-an-outage")

				data.away.Store(true)
				tc.end(f, runner, lr)
				awaitFinalized(t, lr)
				data.away.Store(false)
				if got := f.runState(dto.RunRef); got != stateRunning {
					t.Fatalf("the row says %q, want it to say still that the session runs", got)
				}
				var signaled atomic.Bool
				runner.mu.Lock()
				runner.onStop = func() { signaled.Store(true) }
				runner.mu.Unlock()

				res, err := f.call(call)
				if err != nil || res.Attempted != tc.holds || (res.Outcome == ManagedStopNotLocallySupervised) == tc.holds {
					t.Fatalf("the stop answers %+v, %v", res, err)
				}
				if signaled.Load() {
					t.Error("the stop signaled a process that had ended")
				}
				want := endUnrecordedDetail
				if tc.holds {
					want = call.Reason
				}
				f.stoppedFor(t, dto.RunRef, want)
			})
		}
	}
}

// stoppedFor settles what the database did not take and asks why the session says it stopped.
func (f *managedStopFixture) stoppedFor(t *testing.T, runRef, want string) {
	t.Helper()
	f.m.sweepDeferredSettlements(context.Background())
	row, err := f.m.loadRun(context.Background(), f.tenant, runRef)
	if err != nil {
		t.Fatal(err)
	}
	if state, reason := row.String(colState), row.String(colReason); state != stateStopped || reason != want {
		t.Fatalf("the session is %q, %q; want it stopped, %q", state, reason, want)
	}
}

// A managed stop is refused once the server has given back the claim of the launch it names. The session
// had ended before it, and the server does not continue it.
func TestAManagedStopRefusedWhileTheServerWritesThatTheSessionEndedHolds(t *testing.T) {
	for _, be := range managedStopBackends(t) {
		for _, tc := range []struct {
			name     string
			admitted bool
		}{
			{"before it was admitted", false},
			{"between its admission and its effect", true},
		} {
			t.Run(be.name+"/"+tc.name, func(t *testing.T) {
				f, runner := newScriptedStopFixture(t, be.config(t), 10*time.Second)
				writes := &heldWrites{ModuleData: f.m.Data}
				f.m.Data = writes
				op := f.operator("ending@w2.test", auth.RoleEditor, true, 2*time.Minute)
				runner.script(nil, true) // the process ends some time after its stop
				dto, lr := f.plainRun(t, "agent:w2-ending")
				call := f.requestAsLauncher(op, dto, lr.launchID, "while-it-ends")
				end := holdTheEnd(t, writes, lr, func() bool { return claimGivenBack(f.m, lr) })
				f.m.terminateForKillSwitch(context.Background(), lr, stopStateUnreadable)
				ends := sync.OnceFunc(func() {
					runner.procs[0].finish(sigtermExit)
					select {
					case <-end.written:
					case <-time.After(testHangBound):
						t.Error("the server does not write that the session ended")
					}
				})
				if tc.admitted {
					f.m.Data = &afterThePersonsStop{ModuleData: writes, do: ends}
				} else {
					ends()
				}

				answer := make(chan ManagedStopResult, 1)
				go func() {
					ctx := context.WithValue(context.Background(), personsStop{}, true)
					res, err := f.m.StopManagedRun(ctx, f.tenant, call.Question, call.ManagedStopRequest)
					if err != nil {
						t.Errorf("the stop fails: %v", err)
					}
					answer <- res
				}()
				takenOrAnswered(t, lr, op.Actor(), answer)
				end.release()
				res := <-answer
				if res.Attempted || (res.Outcome != ManagedStopClaimLost && res.Outcome != ManagedStopClaimRetired) || (res.OperationRef != "") != tc.admitted {
					t.Errorf("the stop answers %+v, want it refused because the claim is gone", res)
				}
				awaitFinalized(t, lr)
				f.stoppedFor(t, dto.RunRef, call.Reason)
			})
		}
	}
}

// The server reads its own reason also when something follows it, as the console does.
func TestASessionWhoseLastOutputWasCutIsStillOneTheServerStopped(t *testing.T) {
	for reason, want := range map[string]bool{
		stopUnreadReason: true,
		joinDetail(stopUnreadReason, "output incomplete"):                    true,
		joinDetail(stopUnreadReason, approvalCutDetail, "output incomplete"): true,
		stopCoversReason:    false,
		endUnrecordedDetail: false,
	} {
		if got := endedByTheEngine(reason); got != want {
			t.Errorf("%q: the server continues it: %v, want %v", reason, got, want)
		}
	}
}

// Leader recovery finds the row of such a session still running when the database answers. It says why
// the session ended, so the server continues it, and not that its process may still run.
func TestLeaderRecoveryKeepsWhyTheServerStoppedTheSession(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		ctx := context.Background()
		s := newOutageServer(t)
		s.m.stopDeferredSettlementWorker() // recovery comes first
		s.outage()
		s.data.away.Store(false)
		s.m.rt.CommunicationCredentialsEnabled = true
		if err := s.m.RecoverRuntimeCredentials(ctx, s.tenant); err != nil {
			t.Fatal(err)
		}
		s.m.rt.CommunicationCredentialsEnabled = false
		if got := s.reason(); !strings.HasPrefix(got, stopUnreadReason) {
			t.Fatalf("the reason is %q, want %q", got, stopUnreadReason)
		}
		s.stop.unread.Store(false)
		waitFor(t, "the session to go on by itself", func() bool { return s.runsHere(s.run) })
	})
}

// The sessions that the agent of a stopped session started stay stopped with it, although the server had
// ended them all by itself.
func TestAStopOfASessionTheServerEndedHoldsTheOnesItsAgentStarted(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		ctx := context.Background()
		s := newOutageServer(t)
		child := s.child()
		s.stop.unread.Store(true)
		waitFor(t, "both sessions to stop", func() bool {
			return s.row(s.run).String(colState) == stateStopped && s.row(child).String(colState) == stateStopped
		})
		if _, err := s.m.stopRun(ctx, s.tenant, s.run, actorU, actorKindU); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the stop to reach the session its agent started", func() bool { return !endedByTheEngine(s.row(child).String(colReason)) })
		s.stop.unread.Store(false)
		time.Sleep(100 * time.Millisecond)
		if n := launchCount(s.runner.fakeRunner); n != 2 {
			t.Fatalf("%d launches, want the two that were asked for", n)
		}
	})
}

// A session that waits for the server to continue it, and meets an emergency stop then, stays stopped
// also after that stop is lifted and the server has started again.
func TestAnEmergencyStopThatTheServersResumeMeetsHolds(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		ctx := context.Background()
		s := newOutageServer(t)
		s.stop.unread.Store(true)
		waitFor(t, "the session to stop", func() bool { return s.row(s.run).String(colState) == stateStopped })
		s.m.rt.mu.Lock()
		clear(s.m.rt.unreadStops) // a server that has just started knows only what the row says
		s.m.rt.mu.Unlock()
		s.stop.pressed.Store(true)
		s.stop.unread.Store(false)
		s.m.resumeTenantsEngineStoppedRuns(ctx, []model.TenantID{s.tenant})
		if got := s.reason(); got != stopCoversReason {
			t.Errorf("the reason is %q, want %q", got, stopCoversReason)
		}
		s.stop.pressed.Store(false)
		s.m.resumeTenantsEngineStoppedRuns(ctx, []model.TenantID{s.tenant})
		if n := launchCount(s.runner.fakeRunner); n != 1 || s.row(s.run).String(colState) != stateStopped {
			t.Fatalf("%d launches, and the session is %q; want one, stopped", n, s.row(s.run).String(colState))
		}
	})
}

// A stop finds a session that ended here for as long as its row does not say so.
func TestASessionWhoseEndIsNotWrittenIsKeptUntilItIs(t *testing.T) {
	s := newOutageServer(t)
	s.m.stopDeferredSettlementWorker()
	s.outage()
	lr := s.handle()
	waitFor(t, "the end to wait for the database", func() bool { return s.m.deferredSettlementCount() == 1 })
	kept := func() bool { _, ok := s.m.rt.getLive(s.tenant, s.run); return ok }
	synctest.Test(t, func(t *testing.T) { // virtual time for the retention only
		go s.m.reapClosed(lr)
		time.Sleep(closedRetention + time.Second)
		synctest.Wait()
		if !kept() {
			t.Error("the server forgot a session whose row still says that it runs")
		}
		s.m.clearDeferredSettlement(s.tenant, s.run)
		time.Sleep(closedRetention)
		synctest.Wait()
		if kept() {
			t.Error("the server keeps a session whose end is written")
		}
	})
}
