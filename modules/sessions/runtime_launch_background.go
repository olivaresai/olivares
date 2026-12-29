// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// runtime_launch_background.go lets a long worktree setup outlive the request that
// created the session.
//
// A start that has a setup command to run still answers like any other start when the
// setup is quick: the request waits for it, up to worktreeSetupInlineWait, and gets the
// running session or the setup's refusal. A setup that is still running when that wait
// ends is the session's: the request answers with the pending session, and the setup,
// the session's own start and its first turn follow in order. Nothing about the
// published create contract changes for a setup that finishes in time.
//
// The session is supervised from the moment its row exists. Its process is a
// preparingProcess: Stop, the kill switch, shutdown, the claim and credential
// heartbeat, the bridge and the final settlement all reach the setup through the
// same handle that later reaches the tool, so there is one custody path and no second
// lifecycle. The first input of a session waits for that start to settle
// (awaitLaunch), outside the run's operation lock, so a stop is never blocked by it.

// worktreeSetupInlineWait is how long a start waits for its setup before it answers with
// the pending session. ponytail: it is the former setup limit, which kept the create
// request inside the API's 60 s write timeout (30 s of other launch preparation + 20 s +
// 10 s of response headroom); upgrade trigger: a measured response budget that differs.
var worktreeSetupInlineWait = 20 * time.Second

// syncSetupLimit bounds a setup that a request waits for to its end (a resume, or an
// approved queued start): the session does not own it, so it never outlives the request's
// response budget. ponytail: only a create hands a long setup to its session; upgrade
// trigger: retrying a long installer by resume, which then needs a resuming run to answer
// pending (a state no resume answers today).
func syncSetupLimit() time.Duration {
	return min(worktreeSetupTimeout, worktreeSetupInlineWait)
}

// preparingProcess is the Process of a session whose start is still running its
// setup. Output, Wait and Stop answer for whatever the start resolves to: the tool's
// process, a leftover process of a failed setup that stays in custody, or nothing.
type preparingProcess struct {
	// cancelSetup ends the setup and the start's own checks; it never ends the tool.
	cancelSetup context.CancelFunc
	out         chan OutputFrame
	// ready closes once the start resolved to a process or to none; settled closes once
	// the whole start ended: the launch transition committed, or the start failed.
	ready   chan struct{}
	settled chan struct{}

	mu       sync.Mutex
	inner    Process
	resolved bool
	refused  error // why the start may not go on (refuse)
}

func newPreparingProcess(cancelSetup context.CancelFunc) *preparingProcess {
	return &preparingProcess{
		cancelSetup: cancelSetup,
		out:         make(chan OutputFrame),
		ready:       make(chan struct{}),
		settled:     make(chan struct{}),
	}
}

// resolve binds the start's outcome once. A nil process means there is none: the
// bridge sees the output end and the wait return, and settles the row.
func (p *preparingProcess) resolve(proc Process) {
	p.mu.Lock()
	if p.resolved {
		p.mu.Unlock()
		return
	}
	p.resolved, p.inner = true, proc
	p.mu.Unlock()
	close(p.ready)
	if proc == nil {
		close(p.out)
		return
	}
	go func() {
		for frame := range proc.Output() {
			p.out <- frame
		}
		close(p.out)
	}()
}

// refuse ends the setup and makes err the start's failure. It reports false for a start that
// resolved already: what it resolved to is stopped as any session's process is.
func (p *preparingProcess) refuse(err error) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.resolved {
		return false
	}
	if p.refused == nil {
		p.refused = err
	}
	p.cancelSetup()
	return true
}

func (p *preparingProcess) refusal() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refused
}

func (p *preparingProcess) current() Process {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner
}

func (p *preparingProcess) Send(ctx context.Context, line []byte) error {
	if inner := p.current(); inner != nil {
		return inner.Send(ctx, line)
	}
	return errors.New("sessions: stdin write not attempted: the session is still preparing its worktree")
}

func (p *preparingProcess) Output() <-chan OutputFrame { return p.out }

func (p *preparingProcess) Wait() (int, error) {
	<-p.ready
	if inner := p.current(); inner != nil {
		return inner.Wait()
	}
	return -1, nil
}

// Stop ends the setup and then the process the start resolved to. A start that has
// not resolved when the caller gives up is reported as not reaped, so the caller keeps
// the session's custody and retries the same handle.
func (p *preparingProcess) Stop(ctx context.Context) error {
	p.cancelSetup()
	select {
	case <-p.ready:
	case <-ctx.Done():
		return fmt.Errorf("sessions: the worktree setup did not end before the stop gave up: %w", ErrChildNotReaped)
	}
	if inner := p.current(); inner != nil {
		return inner.Stop(ctx)
	}
	return nil
}

func (p *preparingProcess) PID() int {
	if inner := p.current(); inner != nil {
		return inner.PID()
	}
	return 0
}

// OutputIncomplete and WorktreeSetupCleanup forward the optional evidence the
// settlement reads from a process. Without a process there is nothing incomplete and
// no setup tree left.
func (p *preparingProcess) OutputIncomplete() bool {
	reporter, ok := p.current().(outputCompletionReporter)
	return ok && reporter.OutputIncomplete()
}

func (p *preparingProcess) WorktreeSetupCleanup() (failed, known bool) {
	outcome, ok := p.current().(interface{ WorktreeSetupCleanup() (failed, known bool) })
	if !ok {
		return false, true
	}
	return outcome.WorktreeSetupCleanup()
}

// liveProcess is the process a live run is running now: the tool's, once its start
// resolved to it. Callers that need the concrete process (the preview dialer, the
// command catalog's response routing) ask here instead of the run's handle.
func liveProcess(lr *liveRun) Process {
	if pp, ok := lr.proc.(*preparingProcess); ok {
		if inner := pp.current(); inner != nil {
			return inner
		}
	}
	return lr.proc
}

// launchInputWait is how long an input waits for its session's start. It stays inside the
// API's 60 s write timeout, so a caller gets an answer instead of a dropped connection;
// the console holds its first message and sends it when the session is ready.
var launchInputWait = 30 * time.Second

// awaitLaunch holds a first input until the session's start settled, or launchInputWait
// has passed: an input that waited in vain meets the ordinary refusal of a session that
// is not running yet (409, state=pending), so it never reaches a half-prepared folder.
// A session whose start already settled, or that was never prepared in the background,
// is not held. It runs before the run's operation lock is taken: a stop must reach the
// setup while an input waits for it.
func (m *Module) awaitLaunch(ctx context.Context, tenant model.TenantID, runRef string) error {
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return nil
	}
	pp, ok := lr.proc.(*preparingProcess)
	if !ok {
		return nil
	}
	timer := time.NewTimer(launchInputWait)
	defer timer.Stop()
	select {
	case <-pp.settled:
		return nil
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// backgroundLaunch is a start whose setup may outlive its request: everything the
// start needs once the session's spec is final, and finish, the part of the launch
// that follows the tool's process (handshake, launch transition, settlement).
type backgroundLaunch struct {
	lr          *liveRun
	pp          *preparingProcess
	setupCtx    context.Context
	cancelSetup context.CancelFunc
	ctx         context.Context // the request's: its values, and its cancellation inside the wait
	wctx        context.Context
	runCtx      context.Context
	tenant      model.TenantID
	runRef      string
	p           CreateRunParams
	decision    childDecision
	spec        LaunchSpec
	// judgedID and judgedRoot are the folder the request judged, taken before the request
	// closes it: each later judgement of the start must find that same folder.
	judgedID   model.ID
	judgedRoot os.FileInfo
	finish     func(proc Process) (runDTO, error)
	detached   atomic.Bool // the request's wait is over: its cancellation no longer reaches the start
}

type launchResult struct {
	dto runDTO
	err error
}

// newBackgroundLaunch makes the start's own setup context. It is canceled by the
// session's stop (through the preparingProcess) and by the session's teardown (runCtx).
func newBackgroundLaunch(ctx, runCtx context.Context) *backgroundLaunch {
	setupCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	context.AfterFunc(runCtx, cancel)
	return &backgroundLaunch{
		pp: newPreparingProcess(cancel), setupCtx: setupCtx, cancelSetup: cancel, ctx: ctx, runCtx: runCtx,
	}
}

// abandon ends a start that is refused before its setup begins: there is no process, and
// nobody waits for one any more.
func (b *backgroundLaunch) abandon() {
	b.cancelSetup()
	b.pp.resolve(nil)
	close(b.pp.settled)
}

// canceled is the check before the tool starts: the setup's own context, and the
// request's while the request is still being waited for.
func (b *backgroundLaunch) canceled() error {
	if err := b.setupCtx.Err(); err != nil {
		return err
	}
	if !b.detached.Load() {
		return b.ctx.Err()
	}
	return nil
}

// runLaunchInBackground runs the start and answers like a synchronous one when it
// settles within worktreeSetupInlineWait; otherwise it answers with the pending
// session and the start continues on its own.
func (m *Module) runLaunchInBackground(b *backgroundLaunch) (runDTO, error) {
	// The request's judgement is still held here; the start keeps only who it judged.
	b.judgedID = b.decision.ws.id
	if b.decision.ws.root != nil {
		b.judgedRoot, _ = b.decision.ws.root.Stat(".")
	}
	result := make(chan launchResult, 1)
	go func() {
		defer close(b.pp.settled)
		defer b.lr.cierraVentanaYVuelca()
		defer b.pp.resolve(nil) // a start that ends without an outcome must not strand the bridge
		result <- m.runBackgroundLaunch(b)
	}()
	defer b.detached.Store(true)
	timer := time.NewTimer(worktreeSetupInlineWait)
	defer timer.Stop()
	select {
	case r := <-result:
		return r.dto, r.err
	case <-timer.C:
		return m.getRun(b.wctx, b.tenant, b.runRef)
	case <-b.ctx.Done():
		// The request left inside its wait: the start fails, as a start that waits does.
		b.cancelSetup()
		r := <-result
		return r.dto, r.err
	}
}

func (m *Module) runBackgroundLaunch(b *backgroundLaunch) launchResult {
	// A stop that canceled this start while it waited reads the run once it has ended here.
	defer m.rt.starts.ended(liveKey(b.tenant, b.runRef))
	// The request closes the folder it judged once it answers, which may be before the
	// setup ends: the setup and the tool's start each judge the folder again and hold it
	// until their process exists.
	ws, spec, stage, err := m.judgeBackgroundFolder(b)
	if err != nil {
		return m.failBackgroundLaunch(b, nil, stage, err)
	}
	proc, err := m.runWorktreeSetup(b.setupCtx, b.tenant, b.runRef, b.p, spec, ws, worktreeSetupTimeout)
	ws.close()
	if err != nil {
		return m.failBackgroundLaunch(b, proc, worktreeSetupStage, err)
	}
	if ws, spec, stage, err = m.judgeBackgroundFolder(b); err != nil {
		return m.failBackgroundLaunch(b, nil, stage, err)
	}
	defer ws.close()
	// The tool store may be replaced while a setup runs; the lock covers only the tool's
	// own start, as it covers the whole start of a request that waits.
	m.rt.toolMu.RLock()
	defer m.rt.toolMu.RUnlock()
	proc, stage, err = m.startChildProcess(b.setupCtx, b.runCtx, b.tenant, b.runRef, &b.p, ws, spec, b.canceled)
	if err != nil || proc == nil {
		return m.failBackgroundLaunch(b, proc, stage, err)
	}
	b.lr.startTicket = b.p.startTicket
	// The lease as the queue renewed it while the start waited.
	m.leaseRenewed(b.lr, b.p.launchLease)
	b.pp.resolve(proc)
	// A refusal that came while the tool was starting found no process to stop: this one.
	if err := b.pp.refusal(); err != nil {
		return m.failBackgroundLaunch(b, proc, backgroundFolderStage, err)
	}
	dto, err := b.finish(proc)
	return launchResult{dto, err}
}

// backgroundFolderStage names the folder check of a start the session owns.
const backgroundFolderStage = "folder check"

// judgeBackgroundFolder judges the session's folder now, as the request did
// (resolveLaunchWorkspace), and returns it held, with the session's spec granting the
// folder as this judgement holds it. A folder that is no longer the one the request judged
// (another registration, or another directory at its root) is refused as a replaced root;
// one that can no longer serve a worktree is refused as the start refuses it. A store read
// of the folder that a cancellation of the start cut short is that cancellation, named as the
// launch stage names it (startChildProcess): it says nothing about the folder. The stage
// names which of the two refused. The caller closes the result.
func (m *Module) judgeBackgroundFolder(b *backgroundLaunch) (*resolvedWorkspace, LaunchSpec, string, error) {
	ws, err := m.resolveLaunchWorkspace(b.setupCtx, b.tenant, b.p.WorkspaceRef)
	if err != nil {
		// A refusal of the folder itself (a *runErr: a replaced root, a folder no longer
		// registered or available) stays that refusal, canceled or not. errFolderIndexUnread
		// refuses no folder: the cancellation ended the check.
		var own *runErr
		if c := b.canceled(); c != nil && (!errors.As(err, &own) || own == errFolderIndexUnread) {
			return nil, LaunchSpec{}, createCancelStage, createCancelled(c)
		}
		return nil, LaunchSpec{}, backgroundFolderStage, err
	}
	refuse := func(err error) (*resolvedWorkspace, LaunchSpec, string, error) {
		ws.close()
		return nil, LaunchSpec{}, backgroundFolderStage, err
	}
	if ws == nil || ws.id != b.judgedID || ws.root == nil || b.judgedRoot == nil {
		return refuse(folderRootChanged)
	}
	if now, err := ws.root.Stat("."); err != nil || !os.SameFile(now, b.judgedRoot) {
		return refuse(folderRootChanged)
	}
	if problem := worktreeWorkspaceProblem(ws, b.p.Isolation); problem != "" {
		return refuse(worktreeRefusal("%s", problem))
	}
	spec := b.spec
	if spec.ConfinementFolder != nil {
		spec.ConfinementFolder = ws.folder
	}
	if spec.ConfinementFiles != nil {
		// The read-only sub-paths as this judgement holds them: the request's handles are
		// closed once it answers.
		spec.ConfinementFiles = ws.readOnlyHandles
	}
	if spec.ConfinementJudgedDirs != nil {
		spec.ConfinementJudgedDirs = judgedDirs(ws, spec.Confinement)
	}
	return ws, spec, "", nil
}

// failBackgroundLaunch ends a start that did not reach a running session. The final
// settlement is the bridge's: it releases the claim, revokes the credentials and writes
// the failed (or, for a stop that asked for it, stopped) row, as for any other process.
// A process the failed setup left behind is the session's process until it is gone.
func (m *Module) failBackgroundLaunch(b *backgroundLaunch, proc Process, stage string, lerr error) launchResult {
	// What a setup left behind is read from its own end, also when a refusal ended it.
	launchErr, setupProcess := lerr, stage == worktreeSetupStage
	if err := b.pp.refusal(); err != nil {
		stage, lerr = backgroundFolderStage, err
	}
	failure := launchFailedErr(stage, lerr)
	m.warnf("session launch failed", "run_ref", b.runRef, "reason", launchLogReason(stage, lerr))
	lr := b.lr
	lr.mu.Lock()
	lr.launchErr, lr.setupProcess = launchErr, setupProcess
	var canceled *startCanceledErr
	switch {
	case lr.stopRequested:
	case errors.As(lerr, &canceled):
		// A person's stop canceled the start while it waited for its turn: the run ends
		// stopped, as that stop asked.
		lr.stopRequested = true
	case errors.As(lerr, new(*engineStopErr)):
		// The engine's own stop ended the wait: the run ends as that stop ends every run, and
		// is resumed when the engine starts again.
		lr.stopRequested, lr.stopReason = true, engineStoppedReason
	default:
		lr.stopRequested, lr.stopReason = true, "launch_error"
		lr.launchFailed, lr.failureDetail = true, failure.msg
	}
	lr.mu.Unlock()
	b.pp.resolve(proc)
	if proc == nil {
		m.awaitFinalize(lr)
		return launchResult{err: failure}
	}
	stopped, stopErr := m.teardownLiveWithContext(b.wctx, lr)
	if stopped {
		b.p.startTicket.release()
		m.awaitFinalize(lr)
	}
	return launchResult{err: errors.Join(failure, stopErr)}
}
