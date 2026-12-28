// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// SERVERS THAT SHARE A DATABASE LEAD IN TURN.
//
// One of them leads (store.LeaderElector) and runs the sessions; the others stand by. They may also
// share one data directory, which holds what a session needs and the database does not: files, the
// tools' sign-ins and conversations, keys. So a server touches what sessions left there when its
// turn comes, not because it started:
//
//   - When it leads, it takes the lock of the data directory (confine.TryHoldRoot), ends what the
//     server before it left open, and resumes the sessions that server ran (takeOver). Sign-in,
//     approvals, the ledger and the emergency stop do not wait for the lock; the start of a session
//     does (leaderGate). Only on a storage that keeps no locks does it go on without one.
//   - When it no longer leads, it starts no session. What runs goes on while nobody else leads,
//     because usually the same server leads again. Only the emergency stop ends it: a sweep that
//     finds a database that does not answer takes that for a stop (sweepKillSwitch).
//   - When another server leads, it ends its sessions and terminals at once and gives the data
//     directory back (giveUp). It tells the store nothing: the new leader reads them as sessions
//     that died with their server, as after a power loss. It learns that another server leads from
//     the database (store.LeadershipWatcher) or, when it is cut off from it, from the note that the
//     new leader leaves in the lock's file.
//
// Servers with a data directory each find its lock free, and all the rest holds. A server whose
// store elects nobody (SQLite) takes over once, when it starts.

// follower is this server's part in that.
type follower struct {
	m       *Module
	elector store.LeaderElector
	server  string // how this server names itself in its note
	root    string // the root whose lock is the data directory's (confine.ChildTempRoot), "" for none

	stopWatching func()
	ctx          context.Context
	cancel       context.CancelFunc
	wake         chan struct{}
	done         chan struct{}

	mu          sync.Mutex
	leads       bool
	elsewhere   bool               // another server has led since the last step
	endTakeOver context.CancelFunc // ends the takeover in course, nil without one
	waits       error              // why it leads without the data directory (WaitsForDataDirectory)
	holder      string             // the server that still uses it, "" when its note names none

	// Only step and what it calls use the rest.
	serving bool // it took over and has not given up since
	hold    *confine.RootHold
	left    <-chan struct{} // closed once the work of its last turn has ended
	asked   uint64          // the epoch in which it last asked for the data directory
	heldOff bool            // whether another server used it then
	warned  time.Time       // when it last said that it waits
}

const (
	// followLook is how often a server looks again at the data directory's lock or note while it
	// waits for a change there.
	followLook = time.Second
	// abandonStopWait bounds the stop of a process that is still being made; a running one's stop
	// has its own bound (procProcess.Stop).
	abandonStopWait = 15 * time.Second
	// abandonSettleWait is how long giveUp waits for what follows the end of a process or of a
	// worker, which may ask a database that does not answer.
	abandonSettleWait = 10 * time.Second
)

// follow makes this server lead in turn with the others of its database, and reports whether it
// does: its store must say who leads, and it must serve (the composition names its tenants only
// then; an offline command takes no turn). A server that leads already has taken over when it
// returns, unless another one still uses the data directory.
func (m *Module) follow(ctx context.Context) bool {
	elector := m.elector()
	watcher, ok := elector.(store.LeadershipWatcher)
	if !ok || m.rt.ApprovalRecoveryTenants == nil {
		return false
	}
	f := &follower{m: m, elector: elector, server: strings.TrimSpace(m.ScheduleNodeID), root: confine.ChildTempRoot(),
		wake: make(chan struct{}, 1), done: make(chan struct{})}
	if f.server == "" {
		f.server, _ = os.Hostname()
	}
	f.ctx, f.cancel = context.WithCancel(context.WithoutCancel(ctx))
	m.rt.leads.set(store.ErrNotLeader, false)
	f.stopWatching = watcher.WatchLeadership(f.told)
	f.mu.Lock()
	f.leads = elector.Active()
	leads := f.leads
	f.mu.Unlock()
	if !leads {
		// What an update kept from starting, the server that led then was starting: it is not this one's
		// to ask again, and least of all days later, when its turn comes (WithUpdateWindow).
		m.rt.updateFrom, m.rt.updateTo = time.Time{}, time.Time{}
		// The checks of the tools a server that stands by makes are confined too: the roots of
		// people's homes are covered from the first one, and nothing is moved.
		m.MakeHomesFolders()
		m.nameStoredPersonsRoots(ctx)
	}
	again := f.step()
	m.mu.Lock()
	m.follower = f
	m.mu.Unlock()
	go f.run(again)
	return true
}

// elector is the election of the store this server uses, nil when the composition names none.
func (m *Module) elector() store.LeaderElector {
	switch {
	case m.Dependencies == nil:
		return nil
	case m.ScheduleLeader != nil:
		return m.ScheduleLeader
	case m.ManagedStopAuthority != nil:
		return m.ManagedStopAuthority.elector
	}
	return nil
}

func (m *Module) following() *follower {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.follower
}

// TakesTurns reports whether this server leads in turn with others (follow): then what dead engines
// left in the data directory is removed when its turn comes, not when it starts.
func (m *Module) TakesTurns() bool { return m.following() != nil }

// WaitsForDataDirectory says why this server leads and starts no session yet: another server still
// uses the data directory (confine.ErrChildTempHeld), whose name it returns when it is known, or this
// one cannot lock it (any other error). It is nil when it does not wait.
func (m *Module) WaitsForDataDirectory() (server string, why error) {
	f := m.following()
	if f == nil {
		return "", nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.holder, f.waits
}

// told is the elector's word on who leads. It runs on the elector's own goroutine.
func (f *follower) told(now store.Leadership) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.leads = now == store.LeadershipHere
	if f.leads {
		f.m.rt.leads.set(takingOver("this server has just taken over; try again in a few seconds"), true)
	} else {
		f.elsewhere = f.elsewhere || now == store.LeadershipElsewhere
		f.waits = nil
		f.m.rt.leads.set(store.ErrNotLeader, false)
		if f.endTakeOver != nil {
			f.endTakeOver()
		}
	}
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *follower) run(again time.Duration) {
	defer close(f.done)
	for {
		var look <-chan time.Time
		if again > 0 {
			look = time.After(again)
		}
		select {
		case <-f.ctx.Done():
			return
		case <-f.wake:
		case <-look:
		}
		again = f.step()
	}
}

// step does what the leadership asks for now, and says when to look again: 0 is when it changes.
func (f *follower) step() time.Duration {
	f.mu.Lock()
	leads, elsewhere := f.leads, f.elsewhere
	f.elsewhere = false
	f.mu.Unlock()
	if f.serving && (elsewhere || !leads && f.askedToLeave()) && !f.leave() {
		return 0 // the engine is stopping, and Stop ends what is left
	}
	switch {
	case !leads && f.serving:
		return followLook // nobody else is known to lead: what runs goes on
	case !leads:
		return 0
	case f.serving:
		// It leads again, and nobody else did in between.
		if f.m.rt.leads.refusal() != nil && f.open() {
			f.m.RecoverWaitingLaunchesForAllTenants(f.ctx)
		}
		return 0
	case !f.takeDirectory():
		return followLook
	}
	f.serve()
	return 0
}

// takeDirectory holds the data directory for this server, and reports whether it may use it.
func (f *follower) takeDirectory() bool {
	if f.root == "" {
		return true
	}
	hold, err := confine.TryHoldRoot(f.root)
	switch {
	case errors.Is(err, confine.ErrRootLockUnsupported):
		f.m.warnf("sessions: the storage of the data directory keeps no file locks, so this server cannot tell whether another one still uses it; it goes on without the lock",
			"lock", f.root+".lock", "err", redactErr(err))
	case err != nil:
		f.wait(err)
		return false
	}
	f.hold = hold
	f.mu.Lock()
	f.waits = nil
	f.mu.Unlock()
	f.note()
	return true
}

// wait keeps the gate closed because this server leads and has no lock of the data directory, as why
// says: another server still uses it (confine.ErrChildTempHeld), which it asks to give it back, or the
// lock could not be taken, and then another server may use it too. It asks once for each time this one
// leads and says once a minute that it waits.
func (f *follower) wait(why error) {
	epoch, held := f.elector.Epoch(), errors.Is(why, confine.ErrChildTempHeld)
	if f.asked != epoch || f.heldOff != held {
		f.asked, f.heldOff, f.warned = epoch, held, time.Time{}
		holder, waits := "", "cannot lock the data directory yet; try again in a minute. If it goes on, the server's log says why"
		if held {
			named := "another server"
			if note, ok := confine.ReadLockNote(f.root); ok && (note.Epoch != epoch || note.Server != f.server) {
				holder, named = note.Server, "the server "+strconv.Quote(note.Server)
			}
			waits = "waits for the data directory, which " + named + " still uses; try again in a minute"
		}
		f.note()
		f.mu.Lock()
		if f.leads && !f.elsewhere {
			f.waits, f.holder = why, holder
			f.m.rt.leads.set(takingOver("this server has just taken over and "+waits), true)
		}
		f.mu.Unlock()
	}
	if time.Since(f.warned) < time.Minute {
		return
	}
	f.warned = time.Now()
	if !held {
		f.m.warnf("sessions: this server leads and cannot lock the data directory, so it cannot tell whether another server still uses it; no session starts here until it can",
			"lock", f.root+".lock", "err", redactErr(why),
			"remedy", "make sure that the storage of the data directory answers and that the lock file belongs to the user this server runs as")
		return
	}
	f.mu.Lock()
	holder := f.holder
	f.mu.Unlock()
	f.m.warnf("sessions: this server leads and waits for the data directory, which another server still uses; no session starts here until that server gives it back or its lock ends",
		"server", holder, "lock", f.root+".lock",
		"remedy", "make sure that server is off; if the storage still keeps its lock, delete the lock file")
}

// note writes in the lock's file that this server's turn has come. The server before it reads that
// there when it cannot ask the database (askedToLeave).
func (f *follower) note() {
	if err := confine.WriteLockNote(f.root, confine.LockNote{Server: f.server, Epoch: f.elector.Epoch()}); err != nil {
		f.m.warnf("sessions: this server could not write its name in the lock of the data directory; a server that is cut off from the database does not learn from it that this one leads",
			"lock", f.root+".lock", "err", redactErr(err))
	}
}

// askedToLeave reads whether another server's turn has come since this one's. After a failover of the
// database to a copy without this server's last turn, that turn has the same number.
func (f *follower) askedToLeave() bool {
	if f.root == "" {
		return false
	}
	note, ok := confine.ReadLockNote(f.root)
	mine := f.elector.Epoch()
	return ok && (note.Epoch > mine || note.Epoch == mine && note.Server != f.server)
}

// serve takes over. When its turn ends before it has, it gives the data directory back.
func (f *follower) serve() {
	defer func() {
		if !f.serving {
			f.release()
		}
	}()
	if f.left != nil {
		select {
		case <-f.left:
		case <-f.ctx.Done():
			return
		}
		f.left = nil
	}
	ctx, end := context.WithCancel(f.ctx)
	defer end()
	f.mu.Lock()
	leads := f.leads && !f.elsewhere
	if leads {
		f.endTakeOver = end
	}
	f.mu.Unlock()
	if !leads {
		return
	}
	f.serving = true
	opened := false
	f.m.takeOver(ctx, f.sweep, func() { opened = ctx.Err() == nil && f.open() })
	f.mu.Lock()
	f.endTakeOver = nil
	f.mu.Unlock()
	if !opened {
		f.leave()
	}
}

// open lets sessions start, unless this server's turn has ended.
func (f *follower) open() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.leads || f.elsewhere {
		return false
	}
	f.m.rt.leads.set(nil, false)
	return true
}

// sweep removes what the sessions of dead engines left in the data directory. This server holds it
// and runs no session yet.
func (f *follower) sweep() {
	f.m.clearRunRoots(f.m.runFileRoots())
	if f.root != "" {
		if err := confine.SweepRoot(f.root); err != nil {
			f.m.warnf("sessions: not every temporary directory that dead sessions left could be removed", "root", f.root, "err", redactErr(err))
		}
	}
	if err := egress.SweepRuntimeRoot(); err != nil {
		f.m.warnf("sessions: not every directory that dead sessions' proxies left could be removed", "err", redactErr(err))
	}
}

// leave ends this server's turn and gives the data directory back. false: the engine is stopping.
func (f *follower) leave() bool {
	left, ok := f.m.giveUp(f.ctx)
	f.left = left
	if !ok {
		return false
	}
	f.serving = false
	f.release()
	return true
}

func (f *follower) release() {
	f.hold.Release()
	f.hold = nil
}

// stop ends the turns: from here on no takeover and no giveUp runs beside the engine's stop.
func (f *follower) stop(ctx context.Context) {
	if f == nil {
		return
	}
	f.stopWatching()
	f.cancel()
	select {
	case <-f.done:
	case <-ctx.Done():
	}
}

// finish gives the data directory back at the end of the engine's stop. While a process of a session
// may still use it, its lock ends with this one's instead.
func (f *follower) finish() {
	if f == nil {
		return
	}
	select {
	case <-f.done:
	default:
		return
	}
	for _, lr := range f.m.rt.snapshotLive() {
		if !lr.collectionConfirmed() {
			return
		}
	}
	f.release()
}

// takeOver readies this server to run sessions and resumes the ones an engine that stopped or died
// ran: a server on its own when it starts, one that leads in turn each time its turn comes. sweep
// removes what that engine's sessions left on disk, and open lets sessions start.
func (m *Module) takeOver(ctx context.Context, sweep, open func()) {
	// Before anything below restores a session: what a killed engine's runs left on disk.
	sweep()
	// Before any run is stopped, resumed, retired or moved, and before any child starts: the
	// homes a restore moved, then every root of people's homes (startPersonsRoots).
	m.startPersonsRoots(ctx)

	startWork, endStartWork := context.WithCancel(context.WithoutCancel(ctx))
	m.rt.mu.Lock()
	m.rt.endStartWork = endStartWork
	m.rt.approvalWorkersStopped = false
	m.rt.followStopped = false
	m.rt.deferredSettlementStopped = false
	m.rt.mu.Unlock()
	m.rt.starts.reopen()
	m.terminals.reopen()
	m.restoreTerminals()
	m.startSFTP()
	m.startStopSweep()
	m.startLegalHoldSweep()
	if begins := m.rt.TurnBegins; begins != nil {
		m.startRunFollowUp(begins)
	}
	tenants := m.rt.ApprovalRecoveryTenants
	m.startRunFollowUp(func() { m.nameRefusedFolders(startWork, tenants) })
	// Before the engine's own recovery reads a run as one it died with and resumes it.
	m.stopRestoredRuns(ctx)
	m.stopOrphanedRuns(ctx)
	m.startDeferredSettlementWorker()
	// Before any run is resumed: what sessions left in a shared provider profile's one
	// home goes where no session is granted (shared_profile_home.go).
	m.retireSharedProfileHomes(ctx)
	// And, once and in the background, what sessions of an earlier version left of a variable the
	// records say was forwarded, in the homes other people's sessions run in (tool_files_forwarded.go).
	m.startForwardedValuesMask(startWork)
	// And a subscription seat assigned to several people stays with one person or nobody.
	m.retireSharedSeats(ctx)
	// And any pre-upgrade non-owner setup or project-config approval on a person's own
	// folder stops counting and surfaces a notice to the owner.
	m.reconcileOwnedFolderApprovals(ctx)
	// Providers are shared per key: an upgraded store keeps what its shared accounts had
	// (provider_assignment_fact.go).
	m.adoptPerKeySharingOnStart(ctx)
	// Prepare canonical profiles for assigned organization provider keys on installed tools.
	m.reconcileAssignedProviderProfiles(ctx)
	open()
	m.RecoverWaitingLaunchesForAllTenants(ctx)
}

// giveUp ends what this server runs because it led, and returns once no process of a session or a
// terminal uses the data directory. left closes when the turn's other work has ended too, which may
// ask a database that does not answer; it starts no process, because the gate is closed. ok is false
// when ctx ended first.
func (m *Module) giveUp(ctx context.Context) (left <-chan struct{}, ok bool) {
	m.rt.starts.shutdown()
	m.rt.leads.cancelStarts()
	m.endStartWork()
	work, shells := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(work)
		m.stopStopSweep()
		m.stopLegalHoldSweep()
		m.stopDeferredSettlementWorker()
		m.stopLimitResumeWorker()
		m.stopApprovalWorkers(context.Background())
		_ = m.awaitRunFollowUps(context.Background()) // it waits for as long as the work takes
		if ends := m.rt.TurnEnds; ends != nil {
			ends()
		}
	}()
	go func() {
		defer close(shells)
		m.terminals.closeAll("shutdown")
		m.stopSFTP()
	}()
	// A start that entered the gate is read before the registry: it leaves the first for the second.
	for {
		starting, runs := m.rt.leads.starting(), m.rt.snapshotLive()
		var ends sync.WaitGroup
		for _, lr := range runs {
			ends.Go(func() { m.abandon(ctx, lr) })
		}
		ends.Wait()
		if starting == 0 && len(runs) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return work, false
		case <-time.After(50 * time.Millisecond):
		}
	}
	select {
	case <-shells:
	case <-ctx.Done():
		return work, false
	}
	// A worker may be in a file of the data directory: most end at once.
	select {
	case <-work:
	case <-time.After(abandonSettleWait):
	case <-ctx.Done():
		return work, false
	}
	return work, true
}

// abandon ends a session's process because another server leads, and forgets the session here. Its
// row still says that it runs, which is how that server finds it (stopOrphanedRuns).
func (m *Module) abandon(ctx context.Context, lr *liveRun) {
	lr.mu.Lock()
	collected := lr.finalized && lr.processReaped
	if !lr.finalized {
		lr.abandoned, lr.stopRequested = true, true
	}
	lr.mu.Unlock()
	if !collected {
		lr.stopDeadline()
		m.stopRuntimeCredentialHeartbeat(lr)
		bounded, cancel := context.WithTimeout(ctx, abandonStopWait)
		err := lr.stopProcess(bounded)
		cancel()
		lr.cancel()
		// A session on a node of its own uses nothing of the data directory.
		if !childWasReaped(err) && lr.companion.RunOn == "" {
			m.warnf("sessions: another server leads, and the process of a session here has not ended; this server keeps the data directory until it does",
				"run_ref", lr.runRef, "err", redactErr(err))
			return
		}
	}
	// What follows its end may still be in the session's files (finalize).
	select {
	case <-lr.finalizedCh:
	case <-time.After(abandonSettleWait):
	case <-ctx.Done():
	}
	m.rt.dropLiveIf(lr)
}

// endAbandoned is finalize for a run that abandon ended, and false for any other. It asks the store
// nothing and masks nothing: the run's launch files stay, as after a crash, and the server that leads
// masks the tool's files with them before it resumes the run (clearRunRoots).
func (m *Module) endAbandoned(lr *liveRun, waitErr error) bool {
	lr.mu.Lock()
	if !lr.abandoned {
		lr.mu.Unlock()
		return false
	}
	again := lr.finalized
	if !again {
		lr.finalized, lr.processReaped = true, childWasReaped(waitErr)
	}
	lr.mu.Unlock()
	if again {
		return true
	}
	lr.stopDeadline()
	m.stopRuntimeCredentialHeartbeat(lr)
	lr.homeHold.release()
	lr.agentSpan.End()
	m.unlinkTrace(lr)
	if m.rt.OnRunEnded != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		m.rt.OnRunEnded(ctx, lr.tenant, lr.runRef)
		cancel()
	}
	lr.cancel()
	close(lr.finalizedCh)
	return true
}

// endStartWork ends the work a takeover left running beside it; awaitRunFollowUps joins it.
func (m *Module) endStartWork() {
	m.rt.mu.Lock()
	end := m.rt.endStartWork
	m.rt.endStartWork = nil
	m.rt.mu.Unlock()
	if end != nil {
		end()
	}
}
