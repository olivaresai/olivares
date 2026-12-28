// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// process_view_watch.go ends what sees the host's processes once the server has two people
// (the owner's decision on). A confined child decides its view of processes when it
// starts (withPrivateProcesses): on a server of one person it keeps the host's. A session,
// terminal, SFTP session, session Git command or worktree setup command started then would
// keep that view after a second person joins, and could read the arguments of that person's
// sessions and signal them. While such a child runs, the module reads the count of people every
// processViewWatchInterval; from two people on, or when the count cannot be read, it ends
// each of them and says why. A resumed session, a new terminal or a new SFTP session starts
// with a view of only its own processes.

// processViewWatchInterval is how often the count of people is read while a child sees the
// host's processes.
const processViewWatchInterval = 2 * time.Second

// secondPersonClose is the close reason a terminal's and an SFTP session's ledger entry
// carries when a second person ended it.
const secondPersonClose = "second_person"

const secondPersonJoined = "a second person joined this server and this "

// What each child says ended it.
const (
	sessionSecondPerson  = secondPersonJoined + "session saw every process on it, theirs included; resume it to continue with a view of only its own processes"
	terminalSecondPerson = secondPersonJoined + "shell saw every process on it, theirs included; open a terminal again to continue with a view of only its own processes"
	sftpSecondPerson     = secondPersonJoined + "SFTP session saw every process on it, theirs included; connect again to continue with a view of only its own processes"
	gitSecondPerson      = secondPersonJoined + "Git command saw every process on it, theirs included; it was stopped: try again to run it with a view of only its own processes"
	setupSecondPerson    = secondPersonJoined + "setup command saw every process on it, theirs included; it was stopped: start the session again to run it with a view of only its own processes"
)

// errGitSecondPerson ends a session Git command that sees the host's processes.
var errGitSecondPerson = &runErr{http.StatusConflict, gitSecondPerson}

// errSetupSecondPerson ends a worktree's setup command that sees the host's processes.
var errSetupSecondPerson = errors.New(setupSecondPerson)

// processViewWatch is the module's watch over its children that see the host's processes.
type processViewWatch struct {
	mu       sync.Mutex
	watching bool
	// asked counts the children that asked to be watched: a watch that found none left ends
	// only when no child asked since its pass began.
	asked uint64
	// ends holds how to end each session Git command and worktree setup command that sees the
	// host's processes, saying why (endWhenSecondPerson).
	ends sync.Map // *byte -> func()
}

// hostProcessView reports a child that sees the host's processes: withPrivateProcesses gave
// it none, because the server had a single person.
func hostProcessView(state confine.State) bool {
	return state.Mode == confine.ModeLandlock && strings.Contains(state.Reason, singlePersonProcessView)
}

// watchHostProcessViews starts the watch, unless it runs. A child that sees the host's
// processes calls it once it can be found (the live registry, the terminal hub, the open SFTP
// sessions, the Git commands).
func (m *Module) watchHostProcessViews() {
	w := &m.processView
	w.mu.Lock()
	w.asked++
	if w.watching {
		w.mu.Unlock()
		return
	}
	w.watching = true
	w.mu.Unlock()
	go m.runProcessViewWatch()
}

// endWhenSecondPerson has the watch call end once a second person joins, for a child that sees
// the host's processes and that no registry of the module holds (a session Git command, a
// worktree's setup command). The returned function forgets it, once the child is over.
func (m *Module) endWhenSecondPerson(end func()) (forget func()) {
	key := new(byte)
	m.processView.ends.Store(key, end)
	m.watchHostProcessViews()
	return func() { m.processView.ends.Delete(key) }
}

// runProcessViewWatch reads the count of people at each interval and ends what sees the
// host's processes from two people on. It returns when none of those children is left.
func (m *Module) runProcessViewWatch() {
	w := &m.processView
	tick := time.NewTicker(processViewWatchInterval)
	defer tick.Stop()
	for range tick.C {
		w.mu.Lock()
		asked := w.asked
		w.mu.Unlock()
		if m.endHostProcessViews() > 0 {
			continue
		}
		w.mu.Lock()
		if w.asked == asked {
			w.watching = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
	}
}

// endHostProcessViews ends every child that sees the host's processes unless the server has a
// single person. A count that cannot be read is two or more people. It returns how many such
// children it found running.
func (m *Module) endHostProcessViews() int {
	var runs []*liveRun
	if m.rt != nil {
		for _, lr := range m.rt.snapshotLive() {
			lr.mu.Lock()
			gone := lr.finalized
			lr.mu.Unlock()
			// A start that ran its setup in the background is supervised through the handle that
			// became its tool's process: the tool's view is that process's.
			if state, ok := confinementOf(liveProcess(lr)); ok && !gone && hostProcessView(state) {
				runs = append(runs, lr)
			}
		}
	}
	terminals := m.terminals.hostViewOpen()
	var sftps []*sftpSession
	if s := m.sftp.Load(); s != nil {
		sftps = s.hostViewOpen()
	}
	var ends []func()
	m.processView.ends.Range(func(_, v any) bool {
		ends = append(ends, v.(func()))
		return true
	})
	found := len(runs) + len(terminals) + len(sftps) + len(ends)
	if found == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	one := onePersonServer(ctx)
	cancel()
	if one {
		return found
	}
	for _, lr := range runs {
		go m.stopForSecondPerson(lr)
	}
	for _, t := range terminals {
		t.closeSaying(secondPersonClose, terminalSecondPerson)
	}
	for _, ss := range sftps {
		go ss.closeSaying(secondPersonClose, sftpSecondPerson)
	}
	for _, end := range ends {
		end()
	}
	return found
}

// stopForSecondPerson stops a session that sees the host's processes, as the emergency stop
// does: it records why, ends the process group and withdraws the session's credentials. The
// run is stopped with that reason, so it can be resumed.
func (m *Module) stopForSecondPerson(lr *liveRun) {
	release := m.rt.lockRun(liveKey(lr.tenant, lr.runRef))
	defer release()
	lr.mu.Lock()
	if lr.stopRequested || lr.finalized {
		lr.mu.Unlock()
		return
	}
	lr.stopRequested, lr.stopReason = true, sessionSecondPerson
	lr.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*m.rt.waitDelay+30*time.Second)
	defer cancel()
	if _, err := m.transition(ctx, lr.tenant, lr.runRef, transitionInput{
		event: "stopping", actor: model.ActorSystem, actorKind: model.ActorSystem,
		detail: sessionSecondPerson,
		guard:  guardRuntimeLaunch(lr.launchID),
	}); err != nil {
		m.warnf("sessions: could not record the stop for a second person (stopping anyway)", "run_ref", lr.runRef, "err", redactErr(err))
	}
	if err := secretSafeCredentialError("session process second-person stop", lr.stopProcess(ctx)); err != nil {
		m.warnf("sessions: a session that saw the host's processes did not stop gracefully; ending it", "run_ref", lr.runRef)
		lr.cancel()
	}
	if err := m.revokeLiveRuntimeCredentials(ctx, lr); err != nil {
		m.warnf("sessions: second-person stop runtime credential revocation incomplete", "run_ref", lr.runRef)
	}
	m.warnf("sessions: stopped a session that saw the host's processes: a second person joined this server", "run_ref", lr.runRef)
}

// hostViewOpen is the open terminals whose shells see the host's processes.
func (h *terminalHub) hostViewOpen() []*terminal {
	h.mu.Lock()
	defer h.mu.Unlock()
	var open []*terminal
	for _, t := range h.byID {
		if !t.restored && !t.over() && hostProcessView(t.confinement) {
			open = append(open, t)
		}
	}
	return open
}

// hostViewOpen is the open SFTP sessions whose sftp-server sees the host's processes.
func (s *sftpService) hostViewOpen() []*sftpSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	var open []*sftpSession
	for ss := range s.open {
		if hostProcessView(ss.child.confinement) {
			open = append(open, ss)
		}
	}
	return open
}
