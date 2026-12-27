// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/core/sensitivity"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// terminal.go is the shell a person opens in a registered folder from the console.
//
// It is a session's launch with the person at the keyboard instead of a tool: the same
// folder policy (sessionConfinement), the same confinement helper and session guard and the
// same private TMPDIR, so the shell reaches what a session in the folder reaches and nothing
// more, plus one HOME, which it writes, kept across terminals (terminalHome):
//
//   - A terminal opened from the folder alone is held to no host (terminalNetwork): the
//     organization's network, never this server's own loopback, addresses, metadata services
//     or unix sockets. It has the person's own HOME (personHome), which is theirs alone.
//   - A terminal opened from a session has that session's network, the same as its agent
//     (terminalNetwork), and a HOME of the person's terminals of that session, never the
//     person's own: what the agent's text run there writes in HOME (a ~/.bashrc) is never
//     read by a shell with a wider network. If that home cannot be made, it does not start.
//
// The output is a byte stream that keeps its history, up to terminalReplayBytes or
// terminalReplayLines, whichever is smaller, so a browser that comes back, after a dropped
// connection or after the person went elsewhere in the console, finds the same shell and
// reads from where it stopped. A shell is the person's until they close it, it
// exits, its folder is removed, their access is revoked or the server stops: no time limit
// ends it, because a build or a server left running must still be running when they return.
// The most one person keeps open (terminalMaxPerPerson) bounds what that can hold, and all
// histories together stay within terminalHistoryBudget: past it, the terminals that printed
// nothing for the longest are cut back to terminalIdleTailBytes first.
//
// Access is re-checked on every request, by every open output stream each terminalStreamRecheck, and by a watcher per terminal
// every sftpRecheckInterval (terminalWatch), so a shell nobody reads from ends within that time of
// its person losing the right, signing out, or the folder being removed or disabled. A person
// removed from the tenant is not a proven loss: the core answers "evidence unavailable", so the
// shell ends terminalUnverifiedGrace (5 minutes) after the first check that could not be answered,
// plus up to one more interval for the next check to find it.
// Only a proven loss ends it at once (accessLost): a check that could not be answered, one that ran
// into its own deadline, or a step-up that went stale, leaves the shell running.
//
// Every start, every command line and every close is sealed in the audit ledger. A line is
// sealed BEFORE the shell receives its newline (deny-closed: no evidence, no command), and
// a line typed at a hidden prompt (a password) is withheld and said to be withheld.
//
// A shell that ends by itself before it took any input did not start as a terminal: its close
// is sealed with the signal or status that ended it, the engine's log says the same, and the
// terminal stays, ended, for terminalEndedFor, so the person who opened it reads what it
// printed and why it ended on the stream where they would have read its prompt (keepEnded).
const (
	// terminalMaxPerPerson bounds the shells one person keeps open at once.
	terminalMaxPerPerson = 4
	// terminalReplayBytes and terminalReplayLines bound the output history kept per terminal
	// for a reconnect, whichever is smaller; a newline is one line.
	terminalReplayBytes, terminalReplayLines = 8 << 20, 5000
	// terminalReplaySlackBytes and terminalReplaySlackLines are how far history may pass those
	// limits before it is compacted, so trimming is amortized and not a move per chunk read.
	terminalReplaySlackBytes, terminalReplaySlackLines = 1 << 20, 500
	// terminalHistoryBudget bounds the output history of every terminal on the host together:
	// about 28 terminals at their full history, or one tail each for 4,000.
	terminalHistoryBudget = 256 << 20
	// terminalIdleTailBytes is what a terminal keeps when the budget cuts it.
	terminalIdleTailBytes = 64 << 10
	// terminalChunkBytes is the most one read returns.
	terminalChunkBytes = 16 << 10
	// terminalMaxInputBytes bounds one input request, not a paste: the console sends a
	// paste of any length in requests below it (terminal-store.ts), and a client
	// of the API is told the size to split at.
	terminalMaxInputBytes = 64 << 10
	// terminalMaxLineBytes bounds the excerpt; the payload hash seals the full line.
	terminalMaxLineBytes = 4 << 10
	// terminalDrainWait is how long the output pump may outlive the shell.
	terminalDrainWait = 2 * time.Second
	// terminalMaxRows and terminalMaxCols bound the window a client may ask for.
	terminalMaxRows, terminalMaxCols = 500, 1000
)

// terminalEndedFor is how long a terminal whose shell ended before any input stays to be read.
// It is a variable, and terminalEndedTimer arms it, so a test can shorten the time, see the
// terminal kept and end its time without waiting ten minutes.
var (
	terminalEndedFor   = 10 * time.Minute
	terminalEndedTimer = time.AfterFunc
)

// terminalWho is the signed-in person a terminal belongs to.
type terminalWho struct{ Actor, Kind string }

// terminalHub holds the open terminals of the module.
type terminalHub struct {
	mu      sync.Mutex
	byID    map[string]*terminal
	stopped bool
	// root is where histories are kept across a restart (terminal_history.go); "" keeps none.
	root string
	// pruning lets one pass over the histories at rest run at a time. past is what the last one left
	// past the disk budget, with when the legal holds were asked about each, and pastSaid is when
	// the log last said so (pruneTerminalHistoryDisk).
	pruning  sync.Mutex
	past     map[string]time.Time
	pastSaid time.Time

	// used is the output history every terminal holds, in bytes; budget overrides
	// terminalHistoryBudget when set.
	used   atomic.Int64
	budget int64
	// trimming lets one reader of output cut histories at a time; the others carry on.
	trimming sync.Mutex
}

// terminal is one shell on one pty.
type terminal struct {
	m         *Module
	id        string
	tenant    model.TenantID
	folderID  model.ID
	folderRef string
	who       terminalWho
	// session is the session the terminal was opened from, whose network it has; "" for none.
	session string
	// folder is the folder's root as it was judged, where the terminal's activity is kept.
	folder string
	// held is a shell started read-only because a legal hold covers its primary folder
	// (resolveLaunchWorkspace); heldFolders records every folder (primary, read_only_folders or a
	// repository's Git directories) bound read-only for a legal hold at launch; readOnlyFolders
	// records all read_only_folders attached to the terminal, and gitDirs the Git directories it is
	// granted outside its folder (LaunchSpec.gitDirs), so EnforceLegalHolds closes it if any of
	// them becomes held later.
	held            bool
	readOnlyFolders []string
	gitDirs         []string
	heldFolders     []string

	started time.Time
	shell   string // the shell's name, such as bash

	confinement confine.State
	master      *os.File
	cmd         *exec.Cmd
	cancel      context.CancelFunc
	release     func()
	doneCh      chan struct{}
	askNow      chan struct{} // wakes terminalWatch: who reaches a folder changed
	sealed      bool          // the start is in the ledger, so the close is too

	// restored is a terminal that ended with a restart: its history only (terminal_history.go).
	restored bool
	expiry   *time.Timer // ends a restored terminal when its seven days are up; under mu

	sendMu sync.Mutex // one input at a time, in order
	// streams is the last input applied from each of a client's input streams (a console
	// tab names its own), under sendMu: a request sent again after its answer was lost is
	// applied once. It lives as long as the terminal; an engine restart ends both.
	streams map[string]uint64
	line    lineAssembler
	typed   atomic.Bool // input reached the shell

	mu       sync.Mutex
	hub      *terminalHub // counts buf in the host-wide budget while the terminal is open
	buf      []byte       // the output tail
	base     uint64       // the offset of buf[0] in the whole output
	lines    int          // the newlines in buf
	lastOut  time.Time    // when output last arrived
	dirty    bool         // output arrived since the history was last written at rest
	changed  chan struct{}
	exited   bool
	exitCode int
	reason   string
	// endedWhy says why the shell ended before it took any input, and endSignal the signal
	// that ended it, if one did; both are empty for any other end. Such a terminal is kept
	// (keepEnded) until its person closes it, the module stops or terminalEndedFor passes;
	// closing is a close that was asked, which a terminal not yet kept must not outlive.
	endedWhy  string
	endSignal string
	kept      bool
	closing   bool
	dropOnce  sync.Once
}

// terminalChunk is output from Offset on. Offset can be later than asked: the tail
// kept for a reconnect is bounded.
type terminalChunk struct {
	Offset   uint64
	Data     []byte
	Exited   bool
	ExitCode int
}

func (h *terminalHub) get(id string) *terminal {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.byID[id]
}

func (h *terminalHub) remove(t *terminal) {
	h.mu.Lock()
	delete(h.byID, t.id)
	h.mu.Unlock()
	t.mu.Lock()
	if t.hub == h {
		h.used.Add(-int64(len(t.buf)))
		t.hub = nil
	}
	t.mu.Unlock()
}

// budgetBytes is the host-wide bound on the histories held.
func (h *terminalHub) budgetBytes() int64 { return cmp.Or(h.budget, terminalHistoryBudget) }

// trim cuts the histories of the terminals idle the longest back to a tail until all of them
// fit the budget again with a quarter to spare, so it is not a pass per chunk read.
//
// ponytail: past about 4,000 open terminals the tails alone fill the budget and every chunk
// read sorts them all again; upgrade trigger: a host that keeps that many open.
func (h *terminalHub) trim() {
	budget := h.budgetBytes()
	if h.used.Load() <= budget || !h.trimming.TryLock() {
		return
	}
	defer h.trimming.Unlock()
	type idle struct {
		t    *terminal
		last time.Time
	}
	h.mu.Lock()
	all := make([]idle, 0, len(h.byID))
	for _, t := range h.byID {
		all = append(all, idle{t: t})
	}
	h.mu.Unlock()
	for i := range all {
		all[i].t.mu.Lock()
		all[i].last = all[i].t.lastOut
		all[i].t.mu.Unlock()
	}
	slices.SortFunc(all, func(a, b idle) int { return cmp.Or(a.last.Compare(b.last), a.t.started.Compare(b.t.started)) })
	for _, o := range all {
		if h.used.Load() <= budget-budget/4 {
			return
		}
		o.t.mu.Lock()
		o.t.compactTo(terminalIdleTailBytes, terminalReplayLines)
		o.t.mu.Unlock()
	}
}

// listOf is one person's open terminals in one folder, oldest first: what terminalOf lets them reach.
func (h *terminalHub) listOf(tenant model.TenantID, ref string, who terminalWho) []*terminal {
	h.mu.Lock()
	var own []*terminal
	for _, t := range h.byID {
		if t.tenant == tenant && t.folderRef == ref && t.who == who {
			own = append(own, t)
		}
	}
	h.mu.Unlock()
	own = slices.DeleteFunc(own, func(t *terminal) bool {
		select {
		case <-t.doneCh:
			return true
		default:
			// A shell that ended before any input is read by the id its start answered; it is
			// not listed, so no other browser of the person takes it for a terminal to use.
			return !t.restored && t.over()
		}
	})
	slices.SortFunc(own, func(a, b *terminal) int { return a.started.Compare(b.started) })
	return own
}

// add registers t, or refuses it when the module is stopping or the person has too many.
func (h *terminalHub) add(t *terminal) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return &runErr{http.StatusServiceUnavailable, "the server is stopping; the terminal was not started"}
	}
	var folders []string
	for _, o := range h.byID {
		if o.tenant == t.tenant && o.who == t.who && !o.restored && !o.over() {
			folders = append(folders, o.folderRef)
		}
	}
	if len(folders) >= terminalMaxPerPerson {
		// The count is across folders and the list per folder: say where they are.
		slices.Sort(folders)
		return &runErr{http.StatusTooManyRequests, "you have " + strconv.Itoa(terminalMaxPerPerson) + " terminals open in " + strings.Join(slices.Compact(folders), ", ") + "; close one first"}
	}
	if h.byID == nil {
		h.byID = map[string]*terminal{}
	}
	h.byID[t.id] = t
	t.mu.Lock()
	t.hub = h
	h.used.Add(int64(len(t.buf)))
	t.mu.Unlock()
	return nil
}

// restore registers a terminal that ended with a restart, unless its id is already here.
func (h *terminalHub) restore(t *terminal) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.byID[t.id]; ok {
		return false
	}
	if h.byID == nil {
		h.byID = map[string]*terminal{}
	}
	h.byID[t.id] = t
	t.mu.Lock()
	t.hub = h
	h.used.Add(int64(len(t.buf)))
	t.mu.Unlock()
	return true
}

// closeAll ends every terminal and refuses new ones (module Stop).
func (h *terminalHub) closeAll(reason string) {
	h.mu.Lock()
	h.stopped = true
	all := make([]*terminal, 0, len(h.byID))
	for _, t := range h.byID {
		all = append(all, t)
	}
	h.mu.Unlock()
	for _, t := range all {
		t.close(reason)
	}
	for _, t := range all {
		<-t.doneCh
	}
}

// closeFolder ends the terminals open in one folder (the folder was deregistered): a
// shell must not outlive the registration that governs what it may reach.
func (h *terminalHub) closeFolder(tenant model.TenantID, ref, reason string) {
	h.mu.Lock()
	var open []*terminal
	for _, t := range h.byID {
		if t.tenant == tenant && t.folderRef == ref {
			open = append(open, t)
		}
	}
	h.mu.Unlock()
	for _, t := range open {
		t.close(reason)
	}
}

// recheck has every terminal open in tenant ask its person's rights now, not at its next tick.
func (h *terminalHub) recheck(tenant model.TenantID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, t := range h.byID {
		if t.tenant == tenant {
			askNow(t.askNow)
		}
	}
}

// askNow wakes a watch that reads wake; one that was already woken asks once.
func askNow(wake chan<- struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

// dropOlderEnded removes the oldest of the terminals of t's person whose shells ended before
// any input, past terminalMaxPerPerson: a shell that ends at every start leaves its latest
// ends to read, not one more for each try.
func (h *terminalHub) dropOlderEnded(t *terminal) {
	h.mu.Lock()
	var ended []*terminal
	for _, o := range h.byID {
		if o.tenant == t.tenant && o.who == t.who && !o.restored && o.over() {
			ended = append(ended, o)
		}
	}
	h.mu.Unlock()
	if len(ended) <= terminalMaxPerPerson {
		return
	}
	slices.SortFunc(ended, func(a, b *terminal) int { return a.started.Compare(b.started) })
	for _, o := range ended[:len(ended)-terminalMaxPerPerson] {
		o.close("superseded")
	}
}

// reopen lets a module that was stopped start terminals again.
func (h *terminalHub) reopen() {
	h.mu.Lock()
	h.stopped = false
	h.mu.Unlock()
}

// startTerminal opens a shell in the folder ref, opened from no session: it is held to no host
// (terminalNetwork), never on this server's own loopback.
func (m *Module) startTerminal(ctx context.Context, tenant model.TenantID, ref string, who terminalWho, rows, cols uint16, tools ...string) (*terminal, error) {
	return m.startSessionTerminal(ctx, tenant, ref, "", "", who, rows, cols, tools...)
}

// startSessionTerminal opens a shell in the folder ref, opened by the person opener from their
// session runRef ("" for none), whose network (terminalNetwork) and HOME (terminalHome) it
// has. The caller has already checked the person's rights on the folder and the deployment's
// step-up policy.
// tools are the managed tools the person may run in it (terminalTools); with none the shell
// runs no managed tool.
func (m *Module) startSessionTerminal(ctx context.Context, tenant model.TenantID, ref, runRef string, opener model.ID, who terminalWho, rows, cols uint16, tools ...string) (*terminal, error) {
	ws, err := m.resolveLaunchWorkspace(ctx, tenant, ref)
	if err != nil {
		return nil, err
	}
	if ws == nil {
		return nil, badRequest("a terminal needs a folder")
	}
	return m.startTerminalIn(ctx, tenant, ws, ref, runRef, opener, who, rows, cols, tools...)
}

// startTerminalIn opens the shell in ws, a folder judged and held, under key, the terminal
// table's name for that place: a registered folder's ref, or a session's own folder
// (terminal_run.go). It takes ws: every way out closes it.
func (m *Module) startTerminalIn(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace, ref, runRef string, opener model.ID, who terminalWho, rows, cols uint16, tools ...string) (*terminal, error) {
	ctx, entered, err := m.rt.leads.enter(ctx, "")
	defer entered()
	if err != nil {
		ws.close()
		return nil, err
	}
	network, err := m.terminalNetwork(ctx, tenant, ws, runRef, opener)
	if err != nil {
		ws.close()
		return nil, err
	}
	home, err := m.terminalHome(tenant, who, runRef)
	if err != nil {
		ws.close()
		return nil, err
	}
	spec := m.terminalSpec(ws, home)
	withTerminalTools(&spec, tools)
	if runRef == "" {
		m.withOwnLogins(ctx, &spec, tenant, who, tools)
	}
	spec.Person = terminalPerson(tenant, who)
	if err := terminalHomeLaunchRefusal(spec, home); err != nil {
		ws.close()
		return nil, err
	}
	// Every git the shell runs is the guard (git_guard.go).
	if err := m.withGitGuard(ctx, &spec, ws, tenant, auth.PersonRefFromActor(who.Actor).User); err != nil {
		ws.close()
		return nil, err
	}
	// The boundary it is wrapped in below; its socket filter lets the shell make no unix socket
	// (procRunner.command).
	spec.NetworkPolicy = network
	pr := &procRunner{lineCap: maxOutputLine}
	runCtx, cancel := context.WithCancel(context.Background())
	cmd, env, state, release, err := m.confinedCommand(runCtx, pr, &spec)
	if err == nil {
		if state, env, err = withPrivateProcesses(ctx, cmd, spec, env, state); err != nil {
			release()
		}
	}
	if err != nil {
		cancel()
		ws.close()
		return nil, childStartRefusal(spec.HeldFolders, "terminal start", err)
	}
	cmd.Dir = spec.Dir
	cmd.Env = sanitizedEnv(spec.EnvAllow, env)
	// The network boundary wraps the confined shell before the session guard does, as a
	// session's own launch is wrapped (procRunner.Start).
	var networkReady func() error
	if network != nil {
		ready, releaseNetwork, _, err := egress.Wrap(runCtx, cmd, *network)
		if err != nil {
			cancel()
			release()
			ws.close()
			return nil, terminalNetworkErr(err)
		}
		releaseFiles := release
		release = func() { releaseNetwork(); releaseFiles() }
		networkReady = ready
	}
	id, err := newTerminalID()
	if err != nil {
		cancel()
		release()
		ws.close()
		return nil, err
	}
	master, err := startTerminalShell(cmd)
	if err != nil {
		cancel()
		release()
		ws.close()
		if networkReady != nil {
			return nil, terminalNetworkErr(boundaryStartErr(err))
		}
		return nil, &runErr{http.StatusBadGateway, "the terminal could not start: " + redactErr(err)}
	}
	t := &terminal{
		m: m, id: id, tenant: tenant, folderID: ws.id, folderRef: ref, folder: ws.rootReal, held: ws.underHold,
		readOnlyFolders: slices.Clone(ws.readOnlyFolders), gitDirs: spec.gitDirs, heldFolders: ws.heldFolders(),
		who: who, session: runRef,
		confinement: state, master: master, cmd: cmd, cancel: cancel,
		release: func() { release(); ws.close() },
		doneCh:  make(chan struct{}), changed: make(chan struct{}), askNow: make(chan struct{}, 1), started: time.Now(),
		shell: filepath.Base(spec.Program),
	}
	if networkReady != nil {
		if err := networkReady(); err != nil {
			t.discard()
			return nil, terminalNetworkErr(err)
		}
	}
	if err := m.registerTerminal(ctx, tenant, ws, ref, t); err != nil {
		t.discard()
		return nil, err
	}
	rows, cols = clampTerminalSize(rows, cols)
	_ = setTerminalSize(master, rows, cols)
	// The terminal is the folder's activity from its start (folder_activity.go): what it
	// writes is not seen, so a ship leaves what changed meanwhile out.
	if err := m.recordFolderActivity(ctx, tenant, folderActivity{Folder: t.folder, Actor: who.Actor, User: opener, Source: "terminal:" + t.id, Started: m.now()}); err != nil {
		m.terminals.remove(t)
		t.discard()
		return nil, &runErr{http.StatusServiceUnavailable, "the terminal was not started because its activity in the folder could not be recorded"}
	}
	if err := m.sealTerminal(ctx, t, "start", terminalLineInput{}, map[string]any{"rows": rows, "cols": cols, "confinement": string(state.Mode), "confinement_reason": state.Reason, "session": runRef, "network": terminalNetworkName(network)}); err != nil {
		_ = m.endFolderActivity(context.WithoutCancel(ctx), tenant, "terminal:"+t.id)
		m.terminals.remove(t)
		t.discard()
		return nil, &runErr{http.StatusServiceUnavailable, "the terminal was not started because the audit ledger could not record it"}
	}
	t.sealed = true
	go t.run()
	if hostProcessView(state) {
		m.watchHostProcessViews()
	}
	return t, nil
}

// boundForHolds reports whether the shell was started read-only for a legal hold on every folder
// it reaches: a hold placed since asks nothing more of it.
func (t *terminal) boundForHolds() bool {
	return t.held && allPathsCovered(slices.Concat(t.readOnlyFolders, t.gitDirs), t.heldFolders)
}

// registerTerminal adds t to the open terminals. Unless its shell is bound read-only for every
// folder it reaches, the legal holds are asked again in the same act of the disposition barrier:
// a hold placed since the start judged its folder refuses it here, or finds it open and closes it.
func (m *Module) registerTerminal(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace, ref string, t *terminal) error {
	if m.holdGate == nil || t.boundForHolds() {
		return m.terminals.add(t)
	}
	return m.underLegalHolds(ctx, tenant, "terminal-register", func(ctx context.Context) error {
		if !t.held {
			var held bool
			var err error
			if run, ok := runOfTerminalKey(ref); ok {
				var rec model.Record
				if rec, err = m.loadRun(ctx, tenant, run); err == nil {
					held, err = m.runFolderHeld(ctx, tenant, rec, run)
				}
			} else {
				held, err = m.folderUnderHold(ctx, tenant, ws)
			}
			if err != nil {
				return err
			}
			if held {
				return &codedRunErr{&runErr{http.StatusLocked, "this folder is under a legal hold; reopen the terminal to read its files"}, "legal_hold"}
			}
		}
		for _, ro := range t.readOnlyFolders {
			if pathCoveredBy(ro, t.heldFolders) {
				continue
			}
			roHeld, herr := m.PathUnderLegalHold(ctx, tenant, ro)
			if herr != nil {
				return herr
			}
			if roHeld {
				return &codedRunErr{&runErr{http.StatusLocked, "a read-only folder of this terminal is under a legal hold; reopen the terminal to read its files"}, "legal_hold"}
			}
		}
		if err := m.refuseHeldGit(ctx, tenant, t.gitDirs, t.heldFolders, "reopen the terminal to work with the repository read-only"); err != nil {
			return err
		}
		holdWindow("terminal-register", "destroy")
		return m.terminals.add(t)
	})
}

// terminalSpec is the launch of the shell: the folder's confinement as a session in it
// gets it, with the person's shell where a tool would be, and home (terminalHome) as its
// HOME and its one other writable directory.
func (m *Module) terminalSpec(ws *resolvedWorkspace, home string) LaunchSpec {
	spec := m.folderChildSpec(ws, false)
	spec.Program = terminalProgram()
	// A login shell, as a console or an SSH sign-in gives: it reads the system's profile
	// (/etc/profile and /etc/profile.d) on every distribution. An interactive shell that is not
	// a login reads only ~/.bashrc on AlmaLinux, and a person's new home has none, so the
	// server's shell profile would be missing from the terminal there.
	spec.Args = []string{"-l"}
	// On the Olivares Server the shell runs in the terminal's own SELinux domain, which alone
	// writes a person's home; the policy refuses a shell the engine runs without naming it.
	spec.ConfinementExecDomain = confine.TerminalDomain
	spec.Env = []EnvVar{
		{Name: "TERM", Value: "xterm-256color"},
		{Name: "COLORTERM", Value: "truecolor"},
		{Name: envUserHome, Value: home},
	}
	if ws.shared() {
		spec.Env = append(spec.Env, sharedFolderGitEnv...)
	}
	if spec.Confinement != nil {
		spec.Confinement.ReadWrite = append(spec.Confinement.ReadWrite, home)
		spec.ConfinementJudgedHomes = append(spec.ConfinementJudgedHomes, judgedHomeDir(home))
	}
	return spec
}

// sharedFolderGitEnv is the person's git in a folder other people may write (shared): it
// runs no hook and no fsmonitor command, as the engine's own git runs none (run_git.go), and it
// uses a bare repository only when one is named (--git-dir or GIT_DIR), never one it finds by
// walking up from where the shell stands: someone could put together a bare repository there,
// its configuration included, one file at a time. What another person put in a repository's
// hooks or configuration would otherwise run in this person's next git command, with their own
// vendor logins (withOwnLogins). Git reads these before the repository's own configuration can
// name others; a Git older than 2.38 ignores safe.bareRepository. A person who wants hooks of
// their own runs git with -c core.hooksPath=<a directory of their home>, or unsets
// GIT_CONFIG_COUNT in their shell.
var sharedFolderGitEnv = []EnvVar{
	{Name: "GIT_CONFIG_COUNT", Value: "3"},
	{Name: "GIT_CONFIG_KEY_0", Value: "core.hooksPath"},
	{Name: "GIT_CONFIG_VALUE_0", Value: "/dev/null"},
	{Name: "GIT_CONFIG_KEY_1", Value: "core.fsmonitor"},
	{Name: "GIT_CONFIG_VALUE_1", Value: "false"},
	{Name: "GIT_CONFIG_KEY_2", Value: "safe.bareRepository"},
	{Name: "GIT_CONFIG_VALUE_2", Value: "explicit"},
}

// folderChildSpec is the launch of a program a person runs in a folder, confined to it as a
// session in that folder is: a terminal and an SFTP session share it. A folder mounted
// read-only, or a child asked to be read-only, is read-only to the program too.
func (m *Module) folderChildSpec(ws *resolvedWorkspace, readOnly bool) LaunchSpec {
	preset := PresetNone
	if readOnly || ws.mountMode == mountRO {
		preset = PresetReadOnly
	}
	layout, _ := ws.gitLayout(ws.rootReal)
	policy, judged := m.folderConfinement(ws, ws.rootReal, layout, nil, preset)
	var noDelete []string
	if policy != nil && ws.mountMode == mountNoDelete && preset != PresetReadOnly {
		noDelete = withoutDelete(policy, ws.rootReal)
	}
	// In a folder other people may write (shared), the folder's Git hooks and configuration
	// are read-only to the program, as they are to a session in the folder (gitMounts): what
	// a person planted there would run in another person's next git command, in that person's
	// terminal, with that person's own vendor logins (withOwnLogins). A person's own folder, a
	// session's own and a read-only child keep them as they are.
	var mounts confine.Mounts
	var mountsNote string
	if policy != nil && preset != PresetReadOnly && ws.shared() {
		mounts, mountsNote = m.gitMounts(ws, ws.rootReal, layout)
	}
	if policy != nil {
		mounts.Isolate = append(mounts.Isolate, m.personalFilesIsolation(ws.rootReal)...)
	}
	return LaunchSpec{
		Dir:       ws.rootReal,
		WaitDelay: m.rt.waitDelay, KillTreeOnExit: true,
		// The folder is granted, and the program started, through the handle held since
		// the folder was judged (resolveLaunchWorkspace), never by its name again.
		Confinement: policy, ConfinementFolder: ws.folder, ConfinementFiles: ws.readOnlyHandles, ConfinementNoDelete: noDelete,
		// A linked worktree's Git directories, outside the folder, as they were judged.
		ConfinementJudgedDirs: judged,
		ConfinementMounts:     mounts, ConfinementMountsNote: mountsNote,
		// A shell that cannot be confined does not start, whatever the node's own setting.
		ConfinementRequired: true,
		// A folder a legal hold covers is not truncated either (Landlock before ABI 3 lets
		// a read-only grant truncate): where that cannot be stopped, the shell does not start.
		ConfinementRequireTruncateProtection: len(ws.heldFolders()) > 0,
		// And it stays read-only whatever else the launch grants (holdConfinement).
		HeldFolders: ws.heldFolders(),
		gitDirs:     m.gitDirsOutside(ws, ws.rootReal, layout),
	}
}

func terminalProgram() string {
	for _, shell := range []string{"/bin/bash", "/usr/bin/bash", "/bin/sh"} {
		if info, err := os.Stat(shell); err == nil && !info.IsDir() {
			return shell
		}
	}
	return "/bin/sh"
}

func newTerminalID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.New("sessions: terminal id: " + err.Error())
	}
	return hex.EncodeToString(b[:]), nil
}

func clampTerminalSize(rows, cols uint16) (uint16, uint16) {
	clamp := func(v, def, limit uint16) uint16 {
		if v == 0 {
			return def
		}
		return min(v, limit)
	}
	return clamp(rows, 24, terminalMaxRows), clamp(cols, 80, terminalMaxCols)
}

// terminalOf is the terminal id of this person in this folder, or not found: another
// person's terminal, another folder's and an ended one answer the same.
func (m *Module) terminalOf(tenant model.TenantID, ref, id string, who terminalWho) (*terminal, error) {
	t := m.terminals.get(id)
	if t == nil || t.tenant != tenant || t.folderRef != ref || t.who != who {
		return nil, &runErr{http.StatusNotFound, "not found"}
	}
	select {
	case <-t.doneCh:
		return nil, &runErr{http.StatusNotFound, "not found"}
	default:
	}
	return t, nil
}

// run pumps the shell's output until it ends, then settles the close.
func (t *terminal) run() {
	stopFlush := t.flushEvery(terminalFlushInterval)
	pumped := make(chan struct{})
	go func() {
		defer close(pumped)
		buf := make([]byte, terminalChunkBytes)
		for {
			n, err := t.master.Read(buf)
			if n > 0 {
				t.append(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	waitErr := t.cmd.Wait()
	code, signal := 0, ""
	if waitErr != nil {
		code = -1
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			code = ee.ExitCode()
			signal = terminalEndSignal(ee.ProcessState)
		}
	}
	select {
	case <-pumped:
	case <-time.After(terminalDrainWait):
	}
	stopFlush()
	_ = t.master.Close()
	t.release()
	t.mu.Lock()
	t.exited, t.exitCode = true, code
	if t.reason == "" {
		t.reason = "exit"
	}
	reason := t.reason
	// Nobody ended it and nothing was typed into it: the shell did not start as a terminal.
	early := reason == "exit" && !t.typed.Load()
	if early {
		t.endedWhy, t.endSignal = "the shell ended before it took any input: "+terminalEndCause(code, signal), signal
	}
	t.wake()
	t.mu.Unlock()
	t.cancel()
	if !early {
		t.m.terminals.remove(t)
	}
	closed := map[string]any{"reason": reason, "exit_code": code}
	if signal != "" {
		closed["signal"] = signal
	}
	if early {
		closed["before_input"] = true
		t.m.warnf("sessions: a terminal's shell ended before it took any input", "terminal", t.id, "workspace_ref", t.folderRef,
			"actor", t.who.Actor, "after", time.Since(t.started).Round(time.Millisecond).String(), "exit_code", code, "signal", signal,
			"cause", terminalEndCause(code, signal))
	}
	if t.sealed {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := t.m.endFolderActivity(ctx, t.tenant, "terminal:"+t.id); err != nil {
			t.m.warnf("sessions: the end of a terminal's activity in its folder was not recorded", "terminal", t.id, "err", redactErr(err))
		}
		if err := t.m.sealTerminal(ctx, t, "close", terminalLineInput{}, closed); err != nil {
			t.m.warnf("sessions: a terminal close could not be recorded", "terminal", t.id, "err", redactErr(err))
		}
	}
	// A clean stop keeps the history for the next start; any other end removes it.
	if reason == "shutdown" {
		t.persist(true)
	} else {
		t.m.terminals.forget(t)
	}
	if early && t.keepEnded() {
		t.m.terminals.dropOlderEnded(t)
		return
	}
	close(t.doneCh)
}

// terminalEndCause says what ended a shell, from its wait status: the signal, or the exit status.
func terminalEndCause(code int, signal string) string {
	switch {
	case signal == "SIGSYS":
		return "it was ended by signal SIGSYS: the system refused a system call it made"
	case signal != "":
		return "it was ended by signal " + signal
	case code < 0:
		return "its exit status could not be read"
	}
	return "it exited with status " + strconv.Itoa(code)
}

// keepEnded leaves a terminal whose shell ended before any input where it is, ended: under
// the id its start answered, its output and its exit frame (with what ended it) stay
// readable and it takes no input. It is not listed, holds none of its person's terminals, and
// only the person's latest terminalMaxPerPerson such ends are kept (dropOlderEnded). It returns
// false, having removed the terminal, when a close was asked while its end was recorded.
func (t *terminal) keepEnded() bool {
	t.mu.Lock()
	if t.closing {
		t.mu.Unlock()
		t.m.terminals.remove(t)
		return false
	}
	t.kept = true
	t.expiry = terminalEndedTimer(terminalEndedFor, func() { t.close("expired") })
	t.mu.Unlock()
	return true
}

// dropEnded removes a kept terminal: its person closed it, the module stops or its time is up.
func (t *terminal) dropEnded() {
	t.m.terminals.remove(t)
	t.mu.Lock()
	if t.expiry != nil {
		t.expiry.Stop()
	}
	t.mu.Unlock()
	close(t.doneCh)
}

// over reports whether the shell of t has ended (a kept terminal holds none).
func (t *terminal) over() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exited
}

// endedBeforeInput is what the exit frame says ended a shell that took no input, and the
// signal if one did. Both are empty for any other terminal.
func (t *terminal) endedBeforeInput() (why, signal string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.endedWhy, t.endSignal
}

// discard ends a shell that never became a terminal (start refused after the spawn). It
// closes done too: a module that is stopping may already be waiting for this terminal.
func (t *terminal) discard() {
	t.cancel()
	_ = t.cmd.Wait()
	_ = t.master.Close()
	t.release()
	close(t.doneCh)
}

func (t *terminal) append(p []byte) {
	t.mu.Lock()
	t.buf = append(t.buf, p...)
	t.lines += bytes.Count(p, []byte{'\n'})
	t.lastOut, t.dirty = time.Now(), true
	if t.hub != nil {
		t.hub.used.Add(int64(len(p)))
	}
	if len(t.buf) > terminalReplayBytes+terminalReplaySlackBytes || t.lines > terminalReplayLines+terminalReplaySlackLines {
		t.compactTo(terminalReplayBytes, terminalReplayLines)
	}
	t.wake()
	hub := t.hub
	t.mu.Unlock()
	if hub != nil {
		hub.trim()
	}
}

// compactTo drops the oldest output down to maxBytes and maxLines, cutting just after a
// newline so a replay does not start inside a UTF-8 or escape sequence. t.mu is held.
func (t *terminal) compactTo(maxBytes, maxLines int) {
	cut := 0
	for range t.lines - maxLines {
		cut += bytes.IndexByte(t.buf[cut:], '\n') + 1
	}
	if over := len(t.buf) - maxBytes; over > cut {
		cut = over
		// ponytail: output with no newline within a chunk of the cut can still start mid-sequence, as every cut could before; upgrade when a console shows it.
		if nl := bytes.IndexByte(t.buf[cut:min(cut+terminalChunkBytes, len(t.buf))], '\n'); nl >= 0 {
			cut += nl + 1
		}
	}
	t.lines -= bytes.Count(t.buf[:cut], []byte{'\n'})
	if rest := t.buf[cut:]; len(rest) < cap(t.buf)/4 {
		t.buf = bytes.Clone(rest) // a cut to a tail gives the memory back
	} else {
		t.buf = append(t.buf[:0], rest...)
	}
	t.base += uint64(cut)
	if t.hub != nil {
		t.hub.used.Add(-int64(cut))
	}
}

// end is the offset just past the output so far.
func (t *terminal) end() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.base + uint64(len(t.buf))
}

// wake releases every reader waiting for output. t.mu is held.
func (t *terminal) wake() {
	close(t.changed)
	t.changed = make(chan struct{})
}

// read returns the output from offset from on, waiting for some. An offset before the
// kept tail starts at the tail; the chunk's Offset says where. After the shell has
// ended and everything was read, the chunk is empty with Exited set.
func (t *terminal) read(ctx context.Context, from uint64) (terminalChunk, error) {
	for {
		t.mu.Lock()
		end := t.base + uint64(len(t.buf))
		if from < t.base {
			from = t.base
		}
		if from < end {
			n := min(int(end-from), terminalChunkBytes)
			start := int(from - t.base)
			chunk := terminalChunk{Offset: from, Data: bytes.Clone(t.buf[start : start+n])}
			t.mu.Unlock()
			return chunk, nil
		}
		if t.exited {
			chunk := terminalChunk{Offset: end, Exited: true, ExitCode: t.exitCode}
			t.mu.Unlock()
			return chunk, nil
		}
		wait := t.changed
		t.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return terminalChunk{}, ctx.Err()
		}
	}
}

// closeSaying closes the terminal for reason, and its exit frame and its input say why; the
// first reason wins, and with it its words.
func (t *terminal) closeSaying(reason, why string) {
	t.mu.Lock()
	if t.reason == "" {
		t.reason, t.endedWhy = reason, why
	}
	t.mu.Unlock()
	t.close(reason)
}

// close ends the shell and everything it started. The first reason wins; the close is
// complete when done() is closed.
func (t *terminal) close(reason string) {
	t.mu.Lock()
	if t.reason == "" {
		t.reason = reason
	}
	t.closing = true
	kept := t.kept
	t.mu.Unlock()
	t.cancel()
	if kept {
		t.dropOnce.Do(t.dropEnded)
	}
}

func (t *terminal) done() <-chan struct{} { return t.doneCh }

// ended reports a shell that has exited or is being closed.
func (t *terminal) ended() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exited || t.closing
}

func (t *terminal) closeReason() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.reason
}

func (t *terminal) inputHidden() bool { return terminalInputHidden(t.master) }

// resize sets the window size the shell sees.
func (t *terminal) resize(rows, cols uint16) error {
	if t.restored || t.over() {
		return errors.New("sessions: the terminal has ended")
	}
	rows, cols = clampTerminalSize(rows, cols)
	return setTerminalSize(t.master, rows, cols)
}

// send types data into the shell. Each line is sealed in the ledger before its newline
// reaches the shell; when the ledger cannot record it the shell is closed before
// receiving the accept key, so unsealed text cannot run later.
func (t *terminal) send(ctx context.Context, data string) error {
	if len(data) > terminalMaxInputBytes {
		return &runErr{http.StatusRequestEntityTooLarge, "send at most 64 KiB of input in one request; split a longer paste"}
	}
	t.sendMu.Lock()
	defer t.sendMu.Unlock()
	return t.sendLocked(ctx, data)
}

// terminalInputStreams bounds the input streams a terminal remembers. A stream it forgot
// starts again at 1, so a later input of it is refused as out of order, never applied twice.
const terminalInputStreams = 32

// sendInStream applies input seq of the client's input stream exactly once and in order:
// an input already applied answers applied=false with no error and is not typed again, and
// one that skips a number is refused, so the client sends what came before it first.
func (t *terminal) sendInStream(ctx context.Context, stream string, seq uint64, data string) (applied bool, err error) {
	if len(data) > terminalMaxInputBytes {
		return false, &runErr{http.StatusRequestEntityTooLarge, "send at most 64 KiB of input in one request; split a longer paste"}
	}
	t.sendMu.Lock()
	defer t.sendMu.Unlock()
	last := t.streams[stream]
	if seq <= last {
		return false, nil
	}
	if seq != last+1 {
		return false, &runErr{http.StatusConflict, fmt.Sprintf("this input is out of order: send input %d of this stream first", last+1)}
	}
	if err := t.sendLocked(ctx, data); err != nil {
		return false, err
	}
	if t.streams == nil {
		t.streams = make(map[string]uint64)
	}
	if _, known := t.streams[stream]; !known && len(t.streams) >= terminalInputStreams {
		for forgotten := range t.streams {
			delete(t.streams, forgotten)
			break
		}
	}
	t.streams[stream] = seq
	return true, nil
}

// sendLocked types data into the shell; the caller holds sendMu.
func (t *terminal) sendLocked(ctx context.Context, data string) error {
	t.mu.Lock()
	gone, why := t.exited || t.reason != "", t.endedWhy
	t.mu.Unlock()
	if gone {
		if why != "" {
			return &runErr{http.StatusGone, "the terminal has ended: " + why}
		}
		return &runErr{http.StatusGone, "the terminal has ended"}
	}
	start := 0
	flush := func(end int) error {
		if end > start {
			if _, err := io.WriteString(t.master, data[start:end]); err != nil {
				return &runErr{http.StatusGone, "the terminal has ended"}
			}
			t.typed.Store(true)
		}
		start = end
		return nil
	}
	for i, r := range data {
		if !t.line.feed(r) {
			continue
		}
		if err := flush(i); err != nil {
			return err
		}
		in, ok := t.line.commit(t.inputHidden())
		if ok {
			if err := t.m.sealTerminal(ctx, t, "command", in, nil); err != nil {
				// Editor bindings are controlled by the shell. End its lifetime rather
				// than trust an erase sequence to discard all unsealed input.
				t.close("audit_unavailable")
				return &runErr{http.StatusServiceUnavailable, "the terminal was closed because the audit ledger could not record the command"}
			}
		}
	}
	return flush(len(data))
}

// lineAssembler follows what is typed to know what the shell will be asked to run: it
// applies the editing keys a person uses on one line and notes the ones that change the
// line behind its back (history, completion), which it cannot follow.
//
// ponytail: this records the line as typed, not the process the shell then starts; a
// history recall or a tab completion is marked edited, not expanded. Upgrade trigger: a
// customer who needs the executed command, which takes the shell's own hook
// (PROMPT_COMMAND) or the kernel's exec audit.
type lineAssembler struct {
	line   []rune
	edited bool
	esc    int // 0 none, 1 after ESC, 2 inside a control sequence
}

// feed applies one typed character. It reports true for a line-accept key, the
// moment to commit the line.
func (a *lineAssembler) feed(r rune) bool {
	// Accept keys still accept a line in vi mode or canonical input even
	// after ESC. Never let an incomplete escape sequence swallow one.
	if r == '\r' || r == '\n' || r == 0x0f || (r == 0x04 && (len(a.line) > 0 || a.edited)) {
		a.esc = 0
		return true
	}
	switch a.esc {
	case 1:
		if r == '[' || r == 'O' {
			a.esc = 2
		} else {
			a.esc = 0
		}
		return false
	case 2:
		if r >= 0x40 && r <= 0x7e {
			a.esc = 0
		}
		return false
	}
	switch r {
	case 0x1b:
		a.esc, a.edited = 1, true
	case 0x7f, 0x08:
		if n := len(a.line); n > 0 {
			a.line = a.line[:n-1]
		}
	case 0x15, 0x03: // ^U, ^C
		a.reset()
	case 0x17: // ^W
		for len(a.line) > 0 && a.line[len(a.line)-1] == ' ' {
			a.line = a.line[:len(a.line)-1]
		}
		for len(a.line) > 0 && a.line[len(a.line)-1] != ' ' {
			a.line = a.line[:len(a.line)-1]
		}
	case '\t':
		a.edited = true
	default:
		if r >= 0x20 || r == utf8.RuneError {
			a.line = append(a.line, r)
		} else {
			a.edited = true // another control key: ^R, ^P, ^A ...
		}
	}
	return false
}

func (a *lineAssembler) reset() { *a = lineAssembler{} }

// commit settles the line at a newline and starts the next one. ok is false for an
// empty line nobody edited: pressing Enter alone runs nothing.
func (a *lineAssembler) commit(hidden bool) (in terminalLineInput, ok bool) {
	in = terminalLineInput{hidden: hidden, edited: a.edited}
	if !hidden {
		in.line = string(a.line)
	}
	ok = hidden || len(a.line) > 0 || a.edited
	a.reset()
	return in, ok
}

// terminalLineInput is one ledger entry of a terminal: a typed line, or the fact that a
// hidden entry was typed.
type terminalLineInput struct {
	ref, terminal string
	line          string
	hidden        bool
	edited        bool
}

// terminalPayloadHash commits an entry to its terminal, its folder and its line.
func terminalPayloadHash(in terminalLineInput) [32]byte {
	h := sha256.New()
	flags := ""
	if in.hidden {
		flags += "h"
	}
	if in.edited {
		flags += "e"
	}
	for _, part := range []string{in.ref, in.terminal, in.line, flags} {
		_, _ = h.Write([]byte(strconv.Itoa(len(part))))
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write([]byte(part))
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

const (
	terminalRedactedCLI   = "[REDACTED:cli-secret]"
	terminalRedactedURL   = "[REDACTED:url-userinfo]"
	terminalRedactedQuery = "[REDACTED:url-query-secret]"
	terminalRedactedAuth  = "[REDACTED:authorization]"
	terminalRedactedBear  = "[REDACTED:bearer-token]"
)

var (
	// terminalCleanMarkerRe matches an already-emitted sensitivity redaction marker so
	// repeated passes never relabel or corrupt a scrubbed command line.
	terminalCleanMarkerRe = regexp.MustCompile(`^\[REDACTED:[a-z0-9-]+\]$`)

	// terminalAuthHeaderRe matches HTTP Authorization headers (including Basic, Bearer,
	// Token, Digest, ApiKey, or raw values) while keeping the header/scheme label visible.
	terminalAuthHeaderRe = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*(?:(?:basic|token|digest|apikey|api-key)\s+)?)([^\s"'&;,]+)`)

	// terminalBearerRe matches Bearer tokens in free text or headers (4+ chars, catching
	// shorter tokens than the 12-char threshold in core/sensitivity).
	terminalBearerRe = regexp.MustCompile(`(?i)\b(bearer\s+)([^\s"'&;,]{4,})`)

	// terminalHTTPUserinfoRe matches any userinfo in an http:// or https:// URL authority
	// (including single-token PATs like https://token@github.com/org/repo.git), while
	// leaving non-HTTP passwordless authorities like ssh://git@host untouched.
	terminalHTTPUserinfoRe = regexp.MustCompile(`(?i)(https?://)([^\s/?#@"']+)@`)

	// terminalSchemeUserPassRe matches scheme://user:pass@host across all URL schemes.
	terminalSchemeUserPassRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://)([^\s/?#@"']*:[^\s/?#@"']*)@`)
)

// shellToken is one raw slice of a terminal command line preserving exact offsets so
// whitespace, operators and quoting outside redacted secrets survive intact.
type shellToken struct {
	start, end int
	operator   bool
}

// scanShellTokens splits a shell command line into tokens and operators while keeping
// quoted segments intact (so --password "my secret" or API_KEY="a b" stays one token).
func scanShellTokens(line string) []shellToken {
	var tokens []shellToken
	n := len(line)
	i := 0
	for i < n {
		for i < n && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		// Shell control / redirection operators terminate the current simple-command argument.
		switch line[i] {
		case '|', '&', ';', '(', ')', '<', '>':
			start := i
			i++
			if i < n && ((line[start] == '|' && line[i] == '|') ||
				(line[start] == '&' && line[i] == '&') ||
				(line[start] == '>' && line[i] == '>') ||
				(line[start] == '<' && line[i] == '<')) {
				i++
			}
			tokens = append(tokens, shellToken{start: start, end: i, operator: true})
			continue
		}
		start := i
		var quote byte
		for i < n {
			c := line[i]
			if quote != 0 {
				if quote == '"' && c == '\\' && i+1 < n {
					i += 2
					continue
				}
				if c == quote {
					quote = 0
				}
				i++
				continue
			}
			if c == ' ' || c == '\t' || c == '|' || c == '&' || c == ';' || c == '(' || c == ')' || c == '<' || c == '>' {
				break
			}
			if c == '\\' && i+1 < n {
				i += 2
				continue
			}
			if c == '\'' || c == '"' {
				quote = c
			}
			i++
		}
		tokens = append(tokens, shellToken{start: start, end: i})
	}
	return tokens
}

func stripOuterShellQuotes(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func isValidShellAssignName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		ok := b == '_' || b == '-' || b == '.' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		if !ok {
			return false
		}
	}
	return true
}

func isTerminalCredentialFlag(tok string) bool {
	if !strings.HasPrefix(tok, "-") || strings.Contains(tok, "=") {
		return false
	}
	trimmed := strings.TrimLeft(tok, "-")
	// A one-letter flag means what its program says: terminalCommand reads those.
	return len(trimmed) >= 3 && secret.IsCredentialName(tok)
}

func isUserFlag(tok string) bool {
	return tok == "-u" || tok == "--user"
}

// scrubTokenURLAndHeaders redacts URL userinfo, credential-named query parameters, and
// Authorization/Bearer headers inside a single token while keeping non-secret structure.
func scrubTokenURLAndHeaders(tok string) string {
	out := tok
	out = terminalSchemeUserPassRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := terminalSchemeUserPassRe.FindStringSubmatch(m)
		if len(sub) != 3 || terminalCleanMarkerRe.MatchString(sub[2]) {
			return m
		}
		return sub[1] + terminalRedactedURL + "@"
	})
	out = terminalHTTPUserinfoRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := terminalHTTPUserinfoRe.FindStringSubmatch(m)
		if len(sub) != 3 || terminalCleanMarkerRe.MatchString(sub[2]) {
			return m
		}
		return sub[1] + terminalRedactedURL + "@"
	})
	// Redact credential-named URL query parameters (e.g., ?api_key=xyz&page=2) while
	// keeping non-credential query parameters observable.
	for searchFrom := 0; searchFrom < len(out); {
		relScheme := strings.Index(out[searchFrom:], "://")
		if relScheme < 0 {
			break
		}
		schemeIdx := searchFrom + relScheme
		urlEnd := len(out)
		for j := schemeIdx + 3; j < len(out); j++ {
			if out[j] == '"' || out[j] == '\'' || out[j] == ' ' || out[j] == '\t' {
				urlEnd = j
				break
			}
		}
		if qRel := strings.IndexByte(out[schemeIdx:urlEnd], '?'); qRel >= 0 {
			qStart := schemeIdx + qRel + 1
			qEnd := urlEnd
			if fragRel := strings.IndexByte(out[qStart:urlEnd], '#'); fragRel >= 0 {
				qEnd = qStart + fragRel
			}
			query := out[qStart:qEnd]
			parts := strings.Split(query, "&")
			changed := false
			for idx, part := range parts {
				k, v, hasEq := strings.Cut(part, "=")
				if !hasEq || v == "" || terminalCleanMarkerRe.MatchString(v) {
					continue
				}
				if secret.IsCredentialName(k) {
					parts[idx] = k + "=" + terminalRedactedQuery
					changed = true
				}
			}
			if changed {
				joined := strings.Join(parts, "&")
				out = out[:qStart] + joined + out[qEnd:]
				urlEnd += len(joined) - len(query)
			}
		}
		searchFrom = urlEnd
	}
	out = terminalBearerRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := terminalBearerRe.FindStringSubmatch(m)
		if len(sub) != 3 || terminalCleanMarkerRe.MatchString(strings.TrimRight(sub[2], `\`)) {
			return m
		}
		return sub[1] + terminalRedactedBear + terminalTrailingEscape(sub[2])
	})
	out = terminalAuthHeaderRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := terminalAuthHeaderRe.FindStringSubmatch(m)
		if len(sub) != 3 || terminalCleanMarkerRe.MatchString(strings.TrimRight(sub[2], `\`)) || strings.EqualFold(sub[2], "bearer") {
			return m
		}
		return sub[1] + terminalRedactedAuth + terminalTrailingEscape(sub[2])
	})
	return out
}

// terminalTrailingEscape returns the backslashes that end a header's value: in a quoted
// command they belong to the quote after it, which the scrubber still has to read.
func terminalTrailingEscape(value string) string {
	return value[len(strings.TrimRight(value, `\`)):]
}

// isTerminalRedirection reports whether the operator tokens[i] redirects input or output, as
// > and the & of 2>&1 and &>file do: the words after its target still belong to the command.
func isTerminalRedirection(line string, tokens []shellToken, i int) bool {
	switch tok := tokens[i]; line[tok.start] {
	case '<', '>':
		return true
	case '&':
		after := i > 0 && tokens[i-1].operator && tokens[i-1].end == tok.start && strings.IndexByte("<>", line[tok.start-1]) >= 0
		before := tok.end < len(line) && line[tok.end] == '>' && tok.end-tok.start == 1
		return after || before
	}
	return false
}

// scrubTerminalCommandLine removes secrets from a terminal command line before it is
// hashed and sealed in the immutable audit ledger, while preserving command structure
// and non-secret observability (binary, subcommands, paths, non-secret flags, hosts).
func scrubTerminalCommandLine(line string) string {
	if line == "" {
		return ""
	}
	tokens := scanShellTokens(line)
	if len(tokens) == 0 {
		scrubbed, _ := sensitivity.RedactCredentials(line)
		return scrubbed
	}
	var out strings.Builder
	out.Grow(len(line))
	last := 0
	var prev string
	var cmd terminalCommand
	for i, tok := range tokens {
		out.WriteString(line[last:tok.start])
		raw := line[tok.start:tok.end]
		if tok.operator {
			out.WriteString(raw)
			prev = ""
			if !isTerminalRedirection(line, tokens, i) {
				cmd = terminalCommand{}
			}
			last = tok.end
			continue
		}
		replaced := raw
		hidden, handled := cmd.hide(raw)
		switch {
		case prev != "" && isTerminalCredentialFlag(prev) && !strings.HasPrefix(raw, "-"):
			if !terminalCleanMarkerRe.MatchString(stripOuterShellQuotes(raw)) {
				replaced = terminalRedactedCLI
			}
			prev = ""
		case handled:
			replaced = hidden
			prev = ""
		case prev != "" && isUserFlag(prev) && !strings.HasPrefix(raw, "-"):
			unquoted := stripOuterShellQuotes(raw)
			if strings.Contains(unquoted, ":") && !terminalCleanMarkerRe.MatchString(unquoted) {
				replaced = terminalRedactedCLI
			} else {
				replaced = scrubTokenURLAndHeaders(raw)
			}
			prev = ""
		case strings.HasPrefix(raw, "-u") && len(raw) > 2 && !strings.Contains(raw, "=") && !strings.Contains(raw, "://") && strings.Contains(stripOuterShellQuotes(raw[2:]), ":"):
			if !terminalCleanMarkerRe.MatchString(stripOuterShellQuotes(raw[2:])) {
				replaced = "-u" + terminalRedactedCLI
			}
			prev = ""
		case strings.HasPrefix(raw, "--user="):
			val := raw[len("--user="):]
			unquoted := stripOuterShellQuotes(val)
			if strings.Contains(unquoted, ":") && !terminalCleanMarkerRe.MatchString(unquoted) {
				replaced = "--user=" + terminalRedactedCLI
			} else {
				replaced = scrubTokenURLAndHeaders(raw)
			}
			prev = ""
		default:
			if eq := strings.IndexByte(raw, '='); eq > 0 {
				name, val := raw[:eq], raw[eq+1:]
				unquotedVal := stripOuterShellQuotes(val)
				if isValidShellAssignName(name) && secret.IsCredentialName(name) && unquotedVal != "" && !terminalCleanMarkerRe.MatchString(unquotedVal) {
					replaced = name + "=" + terminalRedactedCLI
				} else {
					replaced = scrubTokenURLAndHeaders(raw)
				}
			} else {
				replaced = scrubTokenURLAndHeaders(raw)
			}
			prev = raw
		}
		out.WriteString(replaced)
		last = tok.end
	}
	out.WriteString(line[last:])
	scrubbed, _ := sensitivity.RedactCredentials(out.String())
	return scrubbed
}

// sealTerminal appends one terminal event to the audit ledger in its own transaction.
//
// Command lines are scrubbed for secrets (API keys, Bearer/Authorization tokens, inline
// ENV=secret assignments, URL credentials, and credential CLI flags) before hashing and
// sealing so raw credentials never enter the immutable audit ledger. A prompt that hides
// what is typed is withheld completely instead.
func (m *Module) sealTerminal(ctx context.Context, t *terminal, op string, in terminalLineInput, extra map[string]any) error {
	if m.Data == nil {
		return errors.New("sessions: no data handle for the audit ledger")
	}
	in.ref, in.terminal = t.folderRef, t.id
	redacted := false
	if op == "command" && !in.hidden && in.line != "" {
		if scrubbed := scrubTerminalCommandLine(in.line); scrubbed != in.line {
			in.line = scrubbed
			redacted = true
		}
	}
	hash := terminalPayloadHash(in)
	meta := map[string]any{"workspace_ref": t.folderRef, "terminal": t.id, "op": op}
	if op == "command" {
		meta["hidden"] = in.hidden
		meta["edited"] = in.edited
		if redacted {
			meta["redacted"] = true
		}
		if !in.hidden {
			// Bound the displayed excerpt, never the payload commitment above.
			meta["line"] = in.line
			if len(in.line) > terminalMaxLineBytes {
				meta["line"] = string([]rune(in.line[:terminalMaxLineBytes]))
				meta["truncated"] = true
			}
		}
	}
	for k, v := range extra {
		meta[k] = v
	}
	return m.Data.Mutate(ctx, t.tenant, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor:       orSystem(t.who.Actor),
			ActorKind:   orSystemKind(t.who.Kind),
			Action:      "sessions.terminal." + op,
			TargetKind:  workspaceKind,
			TargetID:    t.folderID,
			PayloadHash: hash[:],
			Meta:        meta,
		})
		return err
	})
}
