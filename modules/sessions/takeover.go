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

	"github.com/olivaresai/olivares/core/model"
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
	id      string // tells its note from one of another server with the same name
	root    string // the root whose lock is the data directory's (confine.ChildTempRoot), "" for none

	stopWatching func()
	ctx          context.Context
	cancel       context.CancelFunc
	wake         chan struct{}
	done         chan struct{}

	mu          sync.Mutex
	leads       bool
	turn        uint64             // counts the times it began to lead; the epoch of two may be the same
	elsewhere   bool               // another server has led since the last step
	endTakeOver context.CancelFunc // ends the takeover in course, nil without one
	waits       error              // why it leads without the data directory (WaitsForDataDirectory)
	holder      string             // the server that still uses it, "" when its note names none

	// Only step and what it calls use the rest.
	serving bool // it took over and has not given up since
	hold    *confine.RootHold
	left    <-chan struct{} // closed once the work of its last turn has ended
	asked   uint64          // the turn in which it last asked for the data directory
	heldOff bool            // whether another server used it then
	silent  bool            // whether its storage did not answer then
	warned  time.Time       // when it last said that it waits

	// The storage is asked for the lock beside step, because a network mount that is away may never
	// answer (lockDirectory). taking is nil while nothing is asked.
	taking      chan directoryLock
	takingSince time.Time
}

// directoryLock is the storage's answer to one request for the lock of the data directory.
type directoryLock struct {
	hold *confine.RootHold
	err  error
}

// ErrStorageSilent is the answer in place of a storage that gives none (lockDirectory).
var ErrStorageSilent = errors.New("the storage of the data directory does not answer")

// tryHoldRoot and storageAnswerWait, how long the storage has to answer it before the server says
// that it does not, are variables for tests.
var (
	tryHoldRoot       = confine.TryHoldRoot
	storageAnswerWait = 10 * time.Second
)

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
	id := model.NewID().String()
	f := &follower{m: m, elector: elector, server: strings.TrimSpace(m.ScheduleNodeID), id: id[len(id)-12:], root: confine.ChildTempRoot(),
		turn: 1, wake: make(chan struct{}, 1), done: make(chan struct{})}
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
// uses the data directory (confine.ErrChildTempHeld), whose name it returns when it is known, its
// storage does not answer (ErrStorageSilent), or this one cannot lock it (any other error). It is nil
// when it does not wait.
func (m *Module) WaitsForDataDirectory() (server string, why error) {
	f := m.following()
	if f == nil {
		return "", nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.holder, f.waits
}

// InTurn runs work in each turn of this server, one after the other, and returns once ctx or the module
// has ended. It is for what else runs programs in the data directory and is no session or terminal of
// this module: work begins once sessions may start here, under a context that ends when another server
// takes over, and that server gets the data directory only when work has returned. While nobody else
// leads, the turn goes on. A server on its own has one turn. Call it after Start, which is what says
// whether this server takes turns.
func (m *Module) InTurn(ctx context.Context, work func(context.Context)) {
	ctx, end := context.WithCancel(ctx)
	defer end()
	if f := m.following(); f != nil {
		defer context.AfterFunc(f.ctx, end)()
	}
	for m.rt.leads.opened(ctx) {
		turn, left, err := m.rt.leads.enter(ctx, "")
		if err != nil {
			continue
		}
		work(turn)
		<-turn.Done()
		left()
	}
}

// opened waits until the gate is open, and reports whether it is: false is that ctx ended first.
func (g *leaderGate) opened(ctx context.Context) bool {
	for ctx.Err() == nil {
		g.mu.Lock()
		if g.why == nil {
			g.mu.Unlock()
			return true
		}
		if g.changed == nil {
			g.changed = make(chan struct{})
		}
		changed := g.changed
		g.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
	}
	return false
}

// told is the elector's word on who leads. It runs on the elector's own goroutine.
func (f *follower) told(now store.Leadership) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.leads = now == store.LeadershipHere
	if f.leads {
		f.turn++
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
	defer f.dropLock()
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
		f.dropLock()
		return 0
	case f.serving:
		// It leads again, and nobody else did in between. One that led for a moment may have left
		// its note, which must not end this server's sessions the next time it loses the lead. This
		// one's comes first: written after the recovery, which can take long, it replaced the note of
		// a server that had begun to lead since, and that one waited until this one stopped.
		if f.m.rt.leads.refusal() != nil {
			if f.root != "" {
				f.note()
			}
			if f.open() {
				f.m.RecoverWaitingLaunchesForAllTenants(f.ctx)
			}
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
	hold, err := f.lockDirectory()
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

// lockDirectory asks for the lock of the data directory. The call does not return while a network
// mount that is away keeps it, so it runs beside: past storageAnswerWait the answer here is
// ErrStorageSilent, and the next look takes up the same request.
func (f *follower) lockDirectory() (*confine.RootHold, error) {
	if f.taking == nil {
		taking := make(chan directoryLock, 1)
		f.taking, f.takingSince = taking, time.Now()
		go func() {
			hold, err := tryHoldRoot(f.root)
			taking <- directoryLock{hold, err}
		}()
	}
	timer := time.NewTimer(time.Until(f.takingSince.Add(storageAnswerWait)))
	defer timer.Stop()
	select {
	case got := <-f.taking:
		f.taking = nil
		return got.hold, got.err
	case <-timer.C:
	case <-f.ctx.Done():
	}
	return nil, ErrStorageSilent
}

// dropLock gives up the request for the lock that the storage has not answered, and gives the lock
// back when it answers after all.
func (f *follower) dropLock() {
	if taking := f.taking; taking != nil {
		f.taking = nil
		go func() { (<-taking).hold.Release() }()
	}
}

// wait keeps the gate closed because this server leads and has no lock of the data directory, as why
// says: another server still uses it (confine.ErrChildTempHeld), which it asks to give it back once in
// each of its turns; the storage does not answer (ErrStorageSilent), and then it writes nothing there,
// which would not return either; or the lock could not be taken, and then another server may use it
// too. It says so once a minute in the log.
func (f *follower) wait(why error) {
	f.mu.Lock()
	turn, holder, over := f.turn, f.holder, !f.leads || f.elsewhere
	f.mu.Unlock()
	if over {
		return // while the storage answered; the step that follows sees what comes next
	}
	held, silent := errors.Is(why, confine.ErrChildTempHeld), errors.Is(why, ErrStorageSilent)
	if f.asked != turn || f.heldOff != held || f.silent != silent {
		f.asked, f.heldOff, f.silent, f.warned = turn, held, silent, time.Time{}
		waits := "cannot lock the data directory yet; try again in a minute. If it goes on, the server's log says why"
		switch {
		case silent:
			waits = "waits for the storage of the data directory, which does not answer; no session starts here until it does"
		case held:
			// A note of its own is of an earlier turn, and nobody has taken the directory since: the
			// server that uses it is the one it named then.
			if note, ok := confine.ReadLockNote(f.root); !ok {
				holder = ""
			} else if server, id := noteServer(note); id != f.id {
				holder = server
			}
			named := "another server"
			if holder != "" {
				named = "the server " + strconv.Quote(holder)
			}
			waits = "waits for the data directory, which " + named + " still uses; try again in a minute"
		}
		if !silent {
			f.note()
		}
		f.mu.Lock()
		if f.leads && !f.elsewhere {
			f.waits, f.holder = why, holder
			if !held {
				f.holder = ""
			}
			f.m.rt.leads.set(takingOver("this server has just taken over and "+waits), true)
		}
		f.mu.Unlock()
	}
	if time.Since(f.warned) < time.Minute {
		return
	}
	f.warned = time.Now()
	if silent {
		f.m.warnf("sessions: this server leads, and the storage of the data directory does not answer; no session starts here until it does",
			"lock", f.root+".lock", "since", f.takingSince.UTC().Format(time.RFC3339),
			"remedy", "make sure that the server of that storage is on and that this one reaches it")
		return
	}
	if !held {
		f.m.warnf("sessions: this server leads and cannot lock the data directory, so it cannot tell whether another server still uses it; no session starts here until it can",
			"lock", f.root+".lock", "err", redactErr(why),
			"remedy", "make sure that the storage of the data directory answers and that the lock file belongs to the user this server runs as")
		return
	}
	f.m.warnf("sessions: this server leads and waits for the data directory, which another server still uses; no session starts here until that server gives it back or its lock ends",
		"server", holder, "lock", f.root+".lock",
		"remedy", "make sure that server is off; if the storage still keeps its lock, delete the lock file")
}

// noteMark parts, in a note, the name of the server from what tells it from others of that name.
const noteMark = "#"

// note writes in the lock's file that this server's turn has come. The server before it reads that
// there when it cannot ask the database (askedToLeave). A server whose turn is over, which it can
// learn while the storage answers it, writes nothing: the note there may be of the one that leads.
func (f *follower) note() {
	f.mu.Lock()
	over := !f.leads || f.elsewhere
	f.mu.Unlock()
	if over {
		return
	}
	if err := confine.WriteLockNote(f.root, confine.LockNote{Server: f.server + noteMark + f.id, Epoch: f.elector.Epoch()}); err != nil {
		f.m.warnf("sessions: this server could not write its name in the lock of the data directory; a server that is cut off from the database does not learn from it that this one leads",
			"lock", f.root+".lock", "err", redactErr(err))
	}
}

// noteServer is the server a note names, and what tells it from others of that name: "" in a note of
// 1.0.6, which has only the name.
func noteServer(note confine.LockNote) (server, id string) {
	if i := strings.LastIndex(note.Server, noteMark); i >= 0 {
		return note.Server[:i], note.Server[i+len(noteMark):]
	}
	return note.Server, ""
}

// TryAgainLater says to who reads a model list that nothing failed: this server has not taken over yet.
func (e *takingOverErr) TryAgainLater() bool { return true }

// askedToLeave reports whether the note is of another server whose turn came after this one's. Two
// turns can have the same epoch, and then whose note it is says so. A lower one is of an earlier
// turn, whose server may write it late, when this one already leads again: it ends nothing here.
//
// ponytail: after a failover of the database to an older copy, a later turn can have a lower epoch.
// A server that is cut off then keeps the data directory, and the one that leads waits for its lock.
// Order the turns by something that outlives the database if that wait is met in practice.
func (f *follower) askedToLeave() bool {
	if f.root == "" {
		return false
	}
	note, ok := confine.ReadLockNote(f.root)
	if !ok {
		return false
	}
	own := f.elector.Epoch()
	if _, id := noteServer(note); id != "" {
		return id != f.id && (note.Epoch >= own || note.Epoch == 0)
	}
	return note.Epoch > own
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
	// What entered the gate and has not left it may have a process that is in no register yet.
	if f.m.rt.leads.starting() > 0 {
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
