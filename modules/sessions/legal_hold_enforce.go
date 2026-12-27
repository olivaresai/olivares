// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// legal_hold_enforce.go ends what could still change a folder (registered, attached via
// read_only_folders, a session's own folder, or the repository a folder is a linked worktree of)
// after a legal hold was placed on it. A program
// started in a held folder is read-only and bound read-only from its start (folderUnderHold,
// ownFolderHeld, holdConfinement); one started before the hold holds a grant
// or lacks the read-only mount that the kernel cannot tighten from outside, so it is ended:
//   - an open terminal closes with the reason code "legal_hold" (its history is kept, and the
//     console translates the code in the user's locale);
//   - a live agent process that lacks full legal-hold enforcement on its primary folder, any
//     attached read_only_folders path or its repository's Git directories is stopped, its session
//     kept, so its next turn starts confined under the hold;
//   - an open writable SFTP session is closed immediately and its unused writable credentials
//     are revoked.
//
// The compliance module calls EnforceAndDetachLegalHold after a hold commits: enforcement runs
// first with a bounded wait (legalHoldDrainTimeout), then hard-link detachment runs under the
// committed hold. A sweep repeats both every legalHoldSweepInterval on the server that runs the
// sessions (takeOver): it retries the stop of a writer that still lives, detaches again once the
// writers have exited, retries the files that could not be detached, and goes through the held
// folders once when the server's turn begins, for what happened while no server ran them.

// legalHoldSweepInterval is how long a program that could write a folder may outlive a hold on
// it that did not end the program when it was placed.
var legalHoldSweepInterval = 10 * time.Second

// legalHoldDrainTimeout bounds how long EnforceLegalHoldsReport waits for stopped writers on
// this node to finish before answering POST /holds honestly with any still ending.
var legalHoldDrainTimeout = 5 * time.Second

// legalHoldStopActor is who the ledger names for a session stopped by a hold's placement.
const legalHoldStopActor = "system:legal-hold"

// legalHoldTerminalCloseCode is the stable exit reason code emitted on a terminal closed by a
// legal hold; the console translates it in every supported language instead of displaying raw
// English prose from the engine.
const legalHoldTerminalCloseCode = "legal_hold"

// StillEndingWriter names a terminal, session or SFTP session on this node that had not
// finished ending when the bounded placement wait elapsed.
type StillEndingWriter struct {
	Kind   string
	Ref    string
	Reason string
}

// EnforceLegalHolds ends, in tenant, every terminal, agent process and writable SFTP session
// that lacks full legal-hold enforcement on any folder a legal hold now covers (registered
// folder, attached read_only_folders, bind-mount alias, session own folder, or the repository of
// a linked worktree).
func (m *Module) EnforceLegalHolds(ctx context.Context, tenant model.TenantID) error {
	_, err := m.EnforceLegalHoldsReport(ctx, tenant)
	return err
}

// EnforceLegalHoldsReport is EnforceLegalHolds returning the writers on this node that had not
// finished ending within legalHoldDrainTimeout, so POST /holds can answer honestly.
func (m *Module) EnforceLegalHoldsReport(ctx context.Context, tenant model.TenantID) ([]StillEndingWriter, error) {
	return m.enforceLegalHolds(ctx, tenant, true)
}

func (m *Module) enforceLegalHolds(ctx context.Context, tenant model.TenantID, waitAndDetach bool) ([]StillEndingWriter, error) {
	if m.holdGate == nil || m.Data == nil || m.rt == nil {
		return nil, nil
	}
	// The holds, the folders and the sessions are the organization's; who placed the hold may be
	// confined to one department of it.
	ctx = api.EngineAuthority(ctx)
	type writer struct {
		ref, root       string
		runRef          string
		readOnlyFolders []string
		gitDirs         []string
		heldFolders     []string
		primaryHeld     bool
		term            *terminal
		run             *liveRun
	}
	var writers []writer
	m.terminals.mu.Lock()
	for _, t := range m.terminals.byID {
		if t.tenant != tenant || t.restored {
			continue
		}
		if t.boundForHolds() {
			continue
		}
		w := writer{
			ref: t.folderRef, root: t.folder,
			readOnlyFolders: t.readOnlyFolders, gitDirs: t.gitDirs, heldFolders: t.heldFolders,
			primaryHeld: t.held, term: t,
		}
		if r, ok := runOfTerminalKey(t.folderRef); ok {
			w.runRef = r
		}
		writers = append(writers, w)
	}
	m.terminals.mu.Unlock()
	m.rt.mu.Lock()
	for _, lr := range m.rt.live {
		if lr.tenant != tenant {
			continue
		}
		if lr.boundForHolds() {
			continue
		}
		writers = append(writers, writer{
			ref: lr.workspaceRef, root: lr.workspaceDir, runRef: lr.runRef,
			readOnlyFolders: lr.readOnlyFolders, gitDirs: lr.gitDirs, heldFolders: lr.heldFolders,
			primaryHeld: lr.heldEnforced, run: lr,
		})
	}
	m.rt.mu.Unlock()

	sftpSvc := m.sftp.Load()
	hasSFTP := sftpSvc != nil && sftpSvc.hasWritable(tenant)
	pendingDetach := m.isHoldDetachPending(tenant)

	if len(writers) == 0 && !hasSFTP && !pendingDetach && waitAndDetach {
		return nil, nil // EnforceAndDetachLegalHold runs DetachLegalHoldFolders right after this
	}

	folders, err := m.recordsFolders(ctx, tenant)
	if err != nil {
		return nil, err
	}
	roots := make(map[string]string, len(folders))
	for _, f := range folders {
		roots[f.ref] = f.rootReal
	}
	// The held folders are opened once for the whole pass, when the first program is judged.
	var (
		held   *keptFolders
		unread error
	)
	defer func() {
		if held != nil {
			held.close()
		}
	}()
	judged := map[string]bool{}
	dirHeld := func(dir string) (bool, error) {
		if dir == "" {
			return false, nil
		}
		if is, ok := judged[dir]; ok {
			return is, nil
		}
		if held == nil && unread == nil {
			held, unread = m.foldersUnderHold(ctx, tenant, nil)
		}
		if unread != nil {
			return false, unread
		}
		f, err := held.touching(&resolvedWorkspace{rootReal: dir})
		if err != nil {
			return false, err
		}
		judged[dir] = f != nil
		return f != nil, nil
	}
	// heldFolder answers for a program that works in dir, in the registered folder ref ("" for
	// none), as a start there is answered now (folderUnderHold). A worktree lies outside the
	// folder it belongs to, so both are asked.
	heldFolder := func(ref, dir string) (bool, error) {
		root, registered := roots[ref]
		if ref != "" && !registered {
			// Its registration is gone, and a hold may name it still.
			if err := m.guardFolderHold(ctx, tenant, ref); isLegalHoldErr(err) {
				return true, nil
			} else if err != nil {
				return false, err
			}
		}
		if is, err := dirHeld(root); err != nil || is {
			return is, err
		}
		return dirHeld(dir)
	}
	// heldOwnRun answers for a session's own folder (workspace_ref == ""), as runFolderHeld does.
	heldOwnRun := func(runRef, dir string, lr *liveRun) (bool, error) {
		var own bool
		var err error
		if lr != nil {
			own, err = m.ownFolderHeld(ctx, tenant, lr.holdSubjects())
		} else {
			own, err = m.ownRunHeld(ctx, tenant, runRef)
		}
		if err != nil || own {
			return own, err
		}
		return dirHeld(dir)
	}
	// gitHeld answers for the Git directories a program is granted outside its folder (dirs), as
	// gitDirHeld does, but for those its start bound read-only (bound).
	gitHeld := func(dirs, bound []string) (bool, error) {
		for _, dir := range dirs {
			if pathCoveredBy(dir, bound) {
				continue
			}
			is, err := dirHeld(dir)
			if run := m.ownFolderRun(dir); err == nil && !is && run != "" {
				is, err = m.ownRunHeld(ctx, tenant, run)
			}
			if err != nil || is {
				return is, err
			}
		}
		return false, nil
	}

	type pending struct {
		kind string
		ref  string
		done <-chan struct{}
	}
	var waits []pending
	var stillEnding []StillEndingWriter
	var errs []error
	stoppedAny := false

	for _, w := range writers {
		var (
			isHeld bool
			herr   error
		)
		if !w.primaryHeld {
			if w.term != nil && w.runRef != "" {
				isHeld, herr = heldOwnRun(w.runRef, w.root, nil)
			} else if w.run != nil && w.ref == "" {
				isHeld, herr = heldOwnRun(w.runRef, w.root, w.run)
			} else {
				isHeld, herr = heldFolder(w.ref, w.root)
			}
		}
		if !isHeld && herr == nil {
			for _, ro := range w.readOnlyFolders {
				if pathCoveredBy(ro, w.heldFolders) {
					continue
				}
				roHeld, roErr := heldFolder("", ro)
				if roErr != nil {
					herr = roErr
					break
				}
				if roHeld {
					isHeld = true
					break
				}
			}
		}
		if !isHeld && herr == nil {
			isHeld, herr = gitHeld(w.gitDirs, w.heldFolders)
		}
		if herr != nil {
			errs = append(errs, herr)
			continue
		}
		if !isHeld {
			continue
		}
		if w.term != nil {
			if w.term.ended() {
				continue // an ended shell writes nothing; a kept one stays for its person to read
			}
			stoppedAny = true
			w.term.closeSaying(legalHoldTerminalCloseCode, legalHoldTerminalCloseCode)
			waits = append(waits, pending{kind: "terminal", ref: w.term.id, done: w.term.done()})
			continue
		}
		stoppedAny = true
		if err := m.stopForLegalHold(ctx, w.run); err != nil {
			m.warnf("sessions: a session in a folder a legal hold now covers could not be stopped; the next sweep tries again",
				"run_ref", w.run.runRef, "err", redactErr(err))
			errs = append(errs, err)
			stillEnding = append(stillEnding, StillEndingWriter{
				Kind:   "session",
				Ref:    w.run.runRef,
				Reason: "stop failed; the sweep retries every 10 seconds",
			})
			continue
		}
		if w.run.finalizedCh != nil {
			waits = append(waits, pending{kind: "session", ref: w.run.runRef, done: w.run.finalizedCh})
		}
	}

	if hasSFTP {
		userHeld := func(uid model.ID) (bool, error) {
			if uid.IsZero() {
				return false, nil
			}
			err := m.guardSubjectsHold(ctx, tenant, [][2]string{{holdSubjectUser, uid.String()}}, "the folder",
				"a legal hold covers this person; writable SFTP access is refused until the hold is released")
			switch {
			case err == nil:
				return false, nil
			case isLegalHoldErr(err):
				return true, nil
			default:
				return false, err
			}
		}
		closedSFTP, sftpErrs := sftpSvc.closeForLegalHold(tenant, heldFolder, userHeld, gitHeld)
		errs = append(errs, sftpErrs...)
		for _, ss := range closedSFTP {
			stoppedAny = true
			waits = append(waits, pending{kind: "sftp", ref: ss.cred.folderRef, done: ss.done})
		}
	}

	if waitAndDetach && len(waits) > 0 {
		timeout := legalHoldDrainTimeout
		if timeout <= 0 {
			timeout = 5 * time.Second
		}
		drain, endDrain := context.WithTimeout(ctx, timeout)
		defer endDrain()
		for _, p := range waits {
			select {
			case <-p.done:
				continue // also once the wait is over: one that has ended is not reported
			default:
			}
			select {
			case <-p.done:
			case <-drain.Done():
				reason := "still ending after placement wait; the sweep retries every 10 seconds"
				if ctx.Err() != nil {
					reason = "placement wait interrupted; the sweep retries every 10 seconds"
				}
				stillEnding = append(stillEnding, StillEndingWriter{Kind: p.kind, Ref: p.ref, Reason: reason})
			}
		}
	} else if !waitAndDetach && len(waits) > 0 {
		// Sweep pass: check non-blockingly whether any writer is still alive on finalizedCh/done.
		for _, p := range waits {
			select {
			case <-p.done:
			default:
				stillEnding = append(stillEnding, StillEndingWriter{
					Kind:   p.kind,
					Ref:    p.ref,
					Reason: "still ending; the sweep retries every 10 seconds",
				})
			}
		}
	}

	if stoppedAny || len(stillEnding) > 0 {
		m.markHoldDetachPending(tenant, true)
		pendingDetach = true
	}

	// The sweep detaches too when it has not gone through the folders held now: at its first pass
	// in this server's turn, and when another folder came under a hold.
	unswept := false
	var heldNow string
	if !waitAndDetach && !pendingDetach {
		is, err := m.heldFolders(ctx, tenant, folders)
		if err != nil {
			errs = append(errs, err)
		} else {
			var keys []string
			for i, f := range folders {
				if is[i] {
					keys = append(keys, f.ref+"="+f.rootReal)
				}
			}
			slices.Sort(keys)
			heldNow = strings.Join(keys, "\n")
			m.holdDetachMu.Lock()
			swept, ok := m.holdSweptFolders[tenant]
			m.holdDetachMu.Unlock()
			unswept = !ok || swept != heldNow
		}
	}

	// Run hard-link detachment after writers have ended (at placement when EnforceLegalHoldsReport
	// is called directly, or during the sweep once still_ending/sweep-stopped writers exit, when
	// retrying previously not-detached files, or for folders it has not gone through yet).
	if waitAndDetach || pendingDetach || unswept {
		notDetached, derr := m.detachActiveHeldFolders(ctx, tenant)
		if derr != nil {
			errs = append(errs, derr)
		}
		if len(stillEnding) == 0 && len(notDetached) == 0 && derr == nil && len(errs) == 0 {
			m.markHoldDetachPending(tenant, false)
			if unswept {
				m.holdDetachMu.Lock()
				if m.holdSweptFolders == nil {
					m.holdSweptFolders = map[model.TenantID]string{}
				}
				m.holdSweptFolders[tenant] = heldNow
				m.holdDetachMu.Unlock()
			}
		} else if len(notDetached) > 0 || derr != nil {
			m.markHoldDetachPending(tenant, true)
		}
	}

	return stillEnding, errors.Join(errs...)
}

// legalHoldStopDetail is what the ledger and the session say of a stop a hold's placement made.
const legalHoldStopDetail = "a legal hold was placed on its folder or its Git repository; its next turn starts with what is held read-only"

// stopForLegalHold stops lr's process as the runtime stops its own child under an emergency stop
// (terminateForKillSwitch): under the run's lock, with a system-attributed 'stopping' transition
// recorded once, then the process group. legalHoldStopConfirmed is ONLY set once the process is
// confirmed reaped/finalized (finalizedCh closed or childWasReaped), so a still_ending writer is
// retried on every 10-second sweep until it has actually exited.
func (m *Module) stopForLegalHold(ctx context.Context, lr *liveRun) error {
	lr.checkpoints.controlWaits() // a message's running snapshot does not hold the stop (lockRunControl)
	release := m.rt.lockRun(liveKey(lr.tenant, lr.runRef))
	lr.checkpoints.controlHolds()
	defer release()
	lr.mu.Lock()
	if lr.finalized || lr.processReaped || lr.legalHoldStopConfirmed {
		lr.mu.Unlock()
		return nil
	}
	if lr.finalizedCh != nil {
		select {
		case <-lr.finalizedCh:
			lr.legalHoldStopConfirmed = true
			lr.mu.Unlock()
			return nil
		default:
		}
	}
	alreadyStopping := lr.stopRequested
	lr.stopRequested = true // finalize records 'stopped' (intentional), not 'failed'
	if lr.stopReason == "" {
		lr.stopReason = legalHoldStopDetail
	}
	lr.mu.Unlock()
	if !alreadyStopping {
		if _, err := m.transition(ctx, lr.tenant, lr.runRef, transitionInput{
			event: "stopping", actor: legalHoldStopActor, actorKind: model.ActorSystem,
			detail: legalHoldStopDetail, guard: guardRuntimeLaunch(lr.launchID),
		}); err != nil {
			m.warnf("sessions: could not record the stop a legal hold made (stopping anyway)", "run_ref", lr.runRef, "err", redactErr(err))
		}
	}
	var stopErr error
	if lr.proc != nil {
		rawErr := lr.proc.Stop(ctx)
		stopErr = secretSafeCredentialError("session process stop under a legal hold", rawErr)
		// Only confirm once finalizedCh has actually closed (when present), so a writer that
		// outlives the drain wait is retried by every 10-second sweep until it truly exits.
		confirmed := false
		if lr.finalizedCh != nil {
			select {
			case <-lr.finalizedCh:
				confirmed = true
			default:
			}
		} else {
			confirmed = childWasReaped(rawErr)
		}
		if confirmed {
			lr.mu.Lock()
			lr.legalHoldStopConfirmed = true
			lr.mu.Unlock()
		}
	} else {
		lr.mu.Lock()
		lr.legalHoldStopConfirmed = true
		lr.mu.Unlock()
	}
	if err := m.revokeLiveRuntimeCredentials(ctx, lr); err != nil {
		m.warnf("sessions: runtime credential revocation incomplete after a legal hold stop", "run_ref", lr.runRef)
	}
	return stopErr
}

// startLegalHoldSweep runs enforceLegalHolds every legalHoldSweepInterval for each organization,
// while this server runs the sessions (takeOver, giveUp), until stopLegalHoldSweep. Its first
// pass goes through every held folder. Without a hold gate it does nothing.
func (m *Module) startLegalHoldSweep() {
	if m.holdGate == nil || m.rt == nil || legalHoldSweepInterval <= 0 {
		return
	}
	m.holdDetachMu.Lock()
	m.holdSweptFolders = nil
	m.holdDetachMu.Unlock()
	m.mu.Lock()
	if m.holdSweepCancel != nil {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.holdSweepCancel = func() { cancel(); <-done }
	m.mu.Unlock()
	go func() {
		defer close(done)
		t := time.NewTicker(legalHoldSweepInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			for _, tenant := range m.sweepTenants(ctx) {
				if _, err := m.enforceLegalHolds(ctx, tenant, false); err != nil && ctx.Err() == nil {
					m.warnf("sessions: legal holds could not be enforced on open terminals, sessions and SFTP sessions; the next sweep tries again",
						"tenant", tenant.String(), "err", redactErr(err))
				}
			}
		}
	}()
}

// stopLegalHoldSweep ends the sweep and waits for a pass under way (giveUp, Stop).
func (m *Module) stopLegalHoldSweep() {
	m.mu.Lock()
	stop := m.holdSweepCancel
	m.holdSweepCancel = nil
	m.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// sweepTenants returns every organization with an active writer lacking hold enforcement, a
// pending hard-link detachment, or registered folders hosted on this node.
func (m *Module) sweepTenants(ctx context.Context) []model.TenantID {
	seen := map[model.TenantID]bool{}
	var out []model.TenantID
	add := func(t model.TenantID) {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, t := range m.openTenants() {
		add(t)
	}
	m.holdDetachMu.Lock()
	for t := range m.holdDetachPending {
		add(t)
	}
	m.holdDetachMu.Unlock()
	if m.Data != nil {
		if tenants, err := m.allProfileTenants(ctx, ""); err == nil {
			for _, t := range tenants {
				add(t)
			}
		}
	}
	return out
}

// openTenants are the organizations with a terminal, a supervised process lacking legal-hold
// enforcement on any of its folders, or a writable SFTP session open on this node.
func (m *Module) openTenants() []model.TenantID {
	seen := map[model.TenantID]bool{}
	var out []model.TenantID
	add := func(t model.TenantID) {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	m.terminals.mu.Lock()
	for _, t := range m.terminals.byID {
		if !t.restored && !t.boundForHolds() {
			add(t.tenant)
		}
	}
	m.terminals.mu.Unlock()
	m.rt.mu.Lock()
	for _, lr := range m.rt.live {
		if !lr.boundForHolds() {
			add(lr.tenant)
		}
	}
	m.rt.mu.Unlock()
	if sftpSvc := m.sftp.Load(); sftpSvc != nil {
		for _, tenant := range sftpSvc.writableTenants() {
			add(tenant)
		}
	}
	return out
}
