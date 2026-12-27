// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A SESSION KEEPS ITS FOLDER ONLY WHILE ITS PERSON DOES.
//
// A launch asks whether its person may do in the folder what the session will do there
// (askWorkspaceRights). The process it starts then works in that folder on its own, so the
// same question is asked for as long as it runs, of who the person is now:
//
//   - when an act changes who reaches a folder: a grant, a policy or an inheritance filter
//     (StopForLostFolders), a role, a membership, a group or a department (DirectoryChanged),
//     and the removal of the folder (stopInRemovedFolder). These stop the session at once;
//   - in each pass of the lifecycle sweep (sweepLostFolder), for what changes with no act on
//     this node: a grant that reached its end date, a change made on another node;
//   - before each instruction goes in (refuseLostFolder), and of the caller before each act
//     on the session that reaches its folder (refuseActInLostFolder). What a session's routes
//     list or read of the folder asks the caller's right to do that (listsRunFolder,
//     readsRunFolder).
//
// The answer is one of three. Held goes on. Lost stops the session. An answer that could not
// be had is never taken as held: no instruction goes in. It is not a refusal either, so in
// the sweep it stops the session only when it lasts ownerAccessReadGrace, as an owner's
// standing that cannot be read does; after an act that changed the rights it stops it at once.

// LauncherStanding reads who a session's person is now: the groups they are in, and their
// account's roles and standing. The engine's authenticator implements it.
type LauncherStanding interface {
	LauncherNow(ctx context.Context, tenant model.TenantID, p auth.Principal) (auth.Principal, error)
	PrincipalForUser(ctx context.Context, ref string, assurance int) (auth.Principal, bool, error)
}

// folderHold is what a live run keeps of the registered folder it works in: which one,
// whether it only reads it, and the question that says whether its person still may.
type folderHold struct {
	ref      string // "" is a session in no registered folder
	readOnly bool
	// held is nil for a session started with nobody to ask (callerAsks): the folder's own
	// registration is asked, and nothing more.
	held func(ctx context.Context, ref string, readOnly bool) error
	// asOf is folderRights.changes as the launch found it: a change since then may have been
	// asked of the live sessions before this one was among them.
	asOf uint64
}

func (p CreateRunParams) folderHold() folderHold {
	return folderHold{ref: p.WorkspaceRef, readOnly: launchPreset(p) == PresetReadOnly, held: p.asks.folderHeld, asOf: p.asks.folderAsOf}
}

// folderRights is what this node knows of changes to who reaches a folder.
type folderRights struct {
	changes atomic.Uint64
	mu      sync.Mutex
	// passes holds each organization with a DirectoryChanged pass under way, and whether
	// another change came since it began.
	passes map[model.TenantID]bool
}

// errSessionFolderLost refuses an act in a session's folder to a person who may no longer
// use the folder. It is one answer for a right that went and a folder that did.
var errSessionFolderLost error = forbiddenErr("this session's folder is no longer open to you, or was removed: the session takes no more instructions")

// folderLost reports whether err proves that a person may not use a folder as a session
// would: the folder or a right in it refused, or the folder unknown to them.
func folderLost(err error) bool {
	return accessLost(err) || errors.Is(err, errFolderRefUnknown)
}

// folderRefusal is what a person is answered when folderLost is true of err: that they may
// only read the folder, which they can act on, or errSessionFolderLost.
func folderRefusal(err error) error {
	if errors.Is(err, errFolderReadOnly) {
		return errFolderReadOnly
	}
	return errSessionFolderLost
}

// Why a session was stopped, as its person reads it.
const (
	folderStopReadOnly = "stopped because the person this session works for may now only read its folder; start it again as Read only to continue"
	folderStopLost     = "stopped because the person this session works for may no longer use its folder"
	folderStopRemoved  = "stopped because its folder was removed or disabled on this server"
	folderStopUnread   = "stopped because the server could not check that the person this session works for may still use its folder; resume it to continue"
)

// folderStop is the reason of a session stopped for err, what asking its folder answered.
func folderStop(err error) string {
	switch {
	case !folderLost(err):
		return folderStopUnread
	case errors.Is(err, errFolderReadOnly):
		return folderStopReadOnly
	case errors.Is(err, errFolderRemoved):
		return folderStopRemoved
	}
	return folderStopLost
}

// errFolderRemoved is the answer about a folder taken out of this server, or disabled on it. A
// start there is refused as one that names it now is.
var errFolderRemoved = fmt.Errorf("the folder was removed or disabled: %w", errFolderRefUnknown)

// stopInFolder ends lr for err, what asking its folder answered, and returns: the process ends
// off this path. A session whose worktree setup still runs has no tool to stop: its setup
// ends and its start is refused, so the run fails with the refusal, as when the folder is
// judged after the setup (judgeBackgroundFolder).
//
// A person who leaves the organization loses their folders by the same commit, and the
// question about the folder may be the first to find it. So a right that went asks about the
// person too, and their session ends as one whose person's access ended, a cause its audit
// keeps. Asked after the loss was read, the answer is never older than the act that took both.
func (m *Module) stopInFolder(ctx context.Context, lr *liveRun, err error) {
	if start, ok := lr.proc.(*preparingProcess); ok && start.refuse(err) {
		return
	}
	if folderLost(err) && !errors.Is(err, errFolderRemoved) && m.stopForEndedOwner(ctx, lr) {
		return
	}
	var revoked SessionRevocationCause
	if folderLost(err) { // a right nobody could read is not one the person lost
		revoked = RevokedAccessChanged
	}
	m.stopForReason(lr, folderStop(err), revoked)
}

// stopForEndedOwner stops lr as a session whose person's access ended when the owner check
// proves it did, and reports whether it did. Any other answer, or none in time, is false: the
// caller stops the session for its own reason. The stop runs apart, because an instruction
// asks its folder under the run's lock, which the stop takes.
func (m *Module) stopForEndedOwner(ctx context.Context, lr *liveRun) bool {
	check := m.sessionAccessCheck()
	if check == nil {
		return false
	}
	ctx = api.EngineAuthority(context.WithoutCancel(ctx))
	asked, cancel := context.WithTimeout(store.WithReadBudget(ctx, ownerAccessReadBudget), folderAskCeiling)
	defer cancel()
	scope, user, err := check(asked, lr.tenant, lr.runRef)
	if !errors.Is(err, auth.ErrSessionAccessEnded) {
		return false
	}
	go m.stopForEndedAccess(ctx, lr, scope, user)
	return true
}

// askFolderHeld is the question a session of p keeps (folderHold.held). It is asked of the
// principal the launch carried with the groups the person is in now, and of their account as
// the server knows it now: the first keeps the session within the credential it was started
// with, the second within what the person may do today. Without LauncherStanding it is asked
// of the principal as it was. admission is the request's own admission, for a module with no
// WorkAuthorizer.
func (m *Module) askFolderHeld(tenant model.TenantID, p auth.Principal, admission func(context.Context, auth.Request) bool) func(context.Context, string, bool) error {
	return func(ctx context.Context, ref string, readOnly bool) error {
		if m.LauncherStanding == nil {
			return m.folderHeldBy(ctx, tenant, p, ref, readOnly, admission)
		}
		now, err := m.LauncherStanding.LauncherNow(ctx, tenant, p)
		if err != nil {
			return err
		}
		if err := m.folderHeldBy(ctx, tenant, now, ref, readOnly, admission); err != nil || p.UserID.IsZero() {
			return err
		}
		return m.folderHeldByAccount(ctx, tenant, p.UserID, ref, readOnly, admission)
	}
}

// folderHeldByAccount asks folderHeldBy of a person's account as the server knows it now. An
// account that is absent, disabled or suspended holds no folder.
func (m *Module) folderHeldByAccount(ctx context.Context, tenant model.TenantID, user model.ID, ref string, readOnly bool, admission func(context.Context, auth.Request) bool) error {
	account, found, err := m.LauncherStanding.PrincipalForUser(ctx, user.String(), auth.AAL3)
	if err != nil {
		return err
	}
	if !found {
		return errSessionFolderLost
	}
	return m.folderHeldBy(ctx, tenant, account, ref, readOnly, admission)
}

// folderHeldBy asks whether p, as given, may do in the folder ref what a session there does:
// the launch's own question (askWorkspaceRights), answered from the rows a request of p
// sees. A folder disabled on this server is nobody's to work in. A refusal the authorizer
// gave because it could not decide is errFolderUndecided.
func (m *Module) folderHeldBy(ctx context.Context, tenant model.TenantID, p auth.Principal, ref string, readOnly bool, admission func(context.Context, auth.Request) bool) error {
	ctx = api.CallerAuthority(ctx, tenant, p)
	undecided := false
	rec, err := m.seenFolder(ctx, tenant, p, ref)
	if err == nil {
		if rec.String(colWsState) == wsDisabled {
			return errFolderRemoved
		}
		node := auth.ResourceAttrs{Kind: "resource", ID: rec.String(model.ColID)}
		err = m.folderLaunchRefusal(ctx, tenant, p, node, rec.String(colWsMountMode), readOnly, func(q auth.Request) bool {
			if m.WorkAuthorizer == nil {
				return admission != nil && admission(ctx, q)
			}
			decision := m.WorkAuthorizer.Authorize(api.EngineAuthority(ctx), q.WithinConfinement())
			undecided = undecided || decision.Undecided()
			return decision.Allow
		})
	}
	if err != nil && (undecided || ctx.Err() != nil) {
		return errFolderUndecided
	}
	return err
}

// askFolderHold asks whether lr may go on in its folder: nil when it may, an error of
// folderLost when it may not, any other when nobody can say. It opens its own reads, so no
// transaction may be open on the caller's side. It records no authorization decision.
func (m *Module) askFolderHold(ctx context.Context, lr *liveRun) error {
	hold := lr.folderHold
	if hold.ref == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(store.WithReadBudget(ctx, ownerAccessReadBudget), ownerAccessWaitCeiling)
	defer cancel()
	ctx = auth.WithAuthorizationRecording(ctx, nil)
	rec, err := m.loadWorkspaceRec(api.EngineAuthority(ctx), lr.tenant, hold.ref)
	switch {
	case errors.Is(err, errWorkspaceNotFound), err == nil && rec.String(colWsState) == wsDisabled:
		return errFolderRemoved
	case err != nil || hold.held == nil:
		return err
	}
	return hold.held(ctx, hold.ref, hold.readOnly)
}

// launcherFolder makes the folder question of a session another person resumes both
// people's: whoever resumed it, whose right the resume asked, and its launcher, whose session
// it stays. A launcher who does not hold the folder at the resume is not asked again: the
// person who resumed it answers for it alone, or an administrator could never continue it.
func (m *Module) launcherFolder(ctx context.Context, tenant model.TenantID, rec model.Record, p CreateRunParams) callerAsks {
	asks, launcher := p.asks, runLauncher(rec)
	if asks.folderHeld == nil || p.WorkspaceRef == "" || m.LauncherStanding == nil || !launcher.Stable() || launcher.Compare(asks.person) == auth.PersonSame {
		return asks
	}
	resumer := asks.folderHeld
	owner := func(ctx context.Context, ref string, readOnly bool) error {
		return m.folderHeldByAccount(ctx, tenant, model.ID(launcher.User), ref, readOnly, nil)
	}
	if folderLost(owner(auth.WithAuthorizationRecording(ctx, nil), p.WorkspaceRef, launchPreset(p) == PresetReadOnly)) {
		return asks
	}
	asks.folderHeld = func(ctx context.Context, ref string, readOnly bool) error {
		if err := resumer(ctx, ref, readOnly); err != nil {
			return err
		}
		return owner(ctx, ref, readOnly)
	}
	return asks
}

// StopForLostFolders stops the live sessions of tenant whose person no longer holds their
// folder, and answers how many. The composition root calls it after a grant, a policy or an
// inheritance filter changed and the engine reads it. It returns once each of them was told to
// stop: the processes end off this path. Every other session goes on. A question that cannot
// be answered is asked again a few times and then stops its session: the rights changed, and
// nobody can say this one stands. The organization's open terminals and SFTP sessions ask
// their own question again at once too.
func (m *Module) StopForLostFolders(ctx context.Context, tenant model.TenantID) int {
	return m.askFoldersAgain(ctx, tenant, true)
}

// DirectoryChanged asks the same of each of tenants after a commit that changed a role, a
// membership, a group or a department there. The store calls it on the writer's own path, so it
// answers at once and the pass runs apart, one at a time for each organization. A directory changes for
// many reasons, so a question that cannot be answered is left to the sweep.
func (m *Module) DirectoryChanged(tenants []model.TenantID) {
	f := &m.rt.folderRights
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, tenant := range tenants {
		_, running := f.passes[tenant]
		if f.passes == nil {
			f.passes = map[model.TenantID]bool{}
		}
		f.passes[tenant] = running
		if running {
			continue
		}
		go func() {
			for again := true; again; {
				m.askFoldersAgain(context.Background(), tenant, false)
				f.mu.Lock()
				if again = f.passes[tenant]; again {
					f.passes[tenant] = false
				} else {
					delete(f.passes, tenant)
				}
				f.mu.Unlock()
			}
		}()
	}
}

func (m *Module) askFoldersAgain(ctx context.Context, tenant model.TenantID, strict bool) int {
	m.rt.folderRights.changes.Add(1) // before the live sessions are read: askFolderAfterStart
	m.terminals.recheck(tenant)
	m.sftp.Load().recheck(tenant)
	return m.stopLostFolders(ctx, m.liveInFolders(tenant), strict)
}

// liveInFolders are the runs of tenant that work in a registered folder. The registry keeps a
// session that ended for a while (closedRetention): nothing is asked of one.
func (m *Module) liveInFolders(tenant model.TenantID) []*liveRun {
	return slices.DeleteFunc(m.rt.snapshotLive(), func(lr *liveRun) bool {
		if lr.tenant != tenant || lr.folderHold.ref == "" {
			return true
		}
		lr.mu.Lock()
		defer lr.mu.Unlock()
		return lr.stopRequested || lr.finalized
	})
}

const (
	folderAskTries   = 3
	folderAskPause   = 100 * time.Millisecond
	folderAskCeiling = 10 * time.Second // of a whole pass
)

// stopLostFolders asks runs and stops those that lost their folder. With strict, one whose
// question is still unanswered after folderAskTries, or when the pass is out of time, is
// stopped too.
func (m *Module) stopLostFolders(ctx context.Context, runs []*liveRun, strict bool) int {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), folderAskCeiling)
	defer cancel()
	stopped := 0
	for try := 1; len(runs) > 0; try++ {
		runs = slices.DeleteFunc(runs, func(lr *liveRun) bool {
			err := m.askFolderHold(ctx, lr)
			if folderLost(err) {
				m.stopInFolder(ctx, lr, err)
				stopped++
				return true
			}
			return err == nil
		})
		if !strict || try == folderAskTries || ctx.Err() != nil {
			break
		}
		if len(runs) > 0 {
			time.Sleep(folderAskPause)
		}
	}
	if !strict {
		return stopped
	}
	for _, lr := range runs {
		m.warnf("sessions: a session's folder right could not be read after the rights changed; stopping it", "run_ref", lr.runRef)
		m.stopInFolder(ctx, lr, errFolderUndecided)
		stopped++
	}
	return stopped
}

// askFolderAfterStart asks a session that just became live when the rights changed while it
// was starting: that change was asked of the sessions live then.
func (m *Module) askFolderAfterStart(lr *liveRun) {
	if lr.folderHold.ref == "" || lr.folderHold.asOf == m.rt.folderRights.changes.Load() {
		return
	}
	go m.stopLostFolders(context.Background(), []*liveRun{lr}, true)
}

// stopInRemovedFolder stops every live session in the folder ref, taken out of this server.
func (m *Module) stopInRemovedFolder(ctx context.Context, tenant model.TenantID, ref string) {
	m.rt.folderRights.changes.Add(1)
	for _, lr := range m.liveInFolders(tenant) {
		if lr.folderHold.ref == ref {
			m.stopInFolder(ctx, lr, errFolderRemoved)
		}
	}
}

// sweepLostFolder is the pass of the lifecycle sweep over one session's folder. A question
// that cannot be answered is asked again at the next pass, and stops the session once it has
// gone unanswered for ownerAccessReadGrace; until then no instruction goes in.
func (m *Module) sweepLostFolder(ctx context.Context, lr *liveRun) {
	err := m.askFolderHold(ctx, lr)
	if ctx.Err() != nil {
		return // the sweep is ending: nothing was asked
	}
	now, unread := m.now(), err != nil && !folderLost(err)
	lr.mu.Lock()
	switch {
	case !unread:
		lr.folderUnreadSince = time.Time{}
	case lr.folderUnreadSince.IsZero():
		lr.folderUnreadSince = now
	}
	expired := unread && now.Sub(lr.folderUnreadSince) >= ownerAccessReadGrace
	lr.mu.Unlock()
	switch {
	case err == nil:
	case !unread:
		m.stopInFolder(ctx, lr, err)
	default:
		m.warnf("sessions: a session's right on its folder could not be read", "run_ref", lr.runRef, "cause", errorCause(err, "read_failed"))
		if expired {
			m.stopInFolder(ctx, lr, errFolderUndecided)
		}
	}
}

// refuseLostFolder refuses an instruction to a session that may not go on in its folder, and
// stops the session; one whose right cannot be read takes no instruction and is left to run.
// It is asked where every instruction goes in, whoever sends it.
func (m *Module) refuseLostFolder(ctx context.Context, lr *liveRun) error {
	err := m.askFolderHold(ctx, lr)
	if err == nil {
		return nil
	}
	if !folderLost(err) {
		m.warnf("sessions: an instruction was refused: the session's right on its folder could not be read", "run_ref", lr.runRef, "cause", errorCause(err, "read_failed"))
		return errFolderUndecided
	}
	m.stopInFolder(ctx, lr, err)
	return folderRefusal(err)
}

// refuseInputInLostFolder is refuseLostFolder of the run rec, before anything of the
// instruction is done: a refused one cancels no scheduled resume and compacts no
// conversation. A run that is not running takes no instruction, and says so itself.
func (m *Module) refuseInputInLostFolder(ctx context.Context, tenant model.TenantID, runRef string, rec model.Record) error {
	lr, live := m.rt.getLive(tenant, runRef)
	if !live || rec.String(colState) != stateRunning {
		return nil
	}
	return m.refuseLostFolder(ctx, lr)
}

// folderActs are the run routes that reach the session's folder, or its tool that works in
// it: what the caller may do in the folder now is asked before the handler. true is an act
// that changes the folder itself, whatever the session may do there; false asks what the
// session does. The routes that end or tidy a session are not here, so they stay the
// person's, nor are those that ask the folder themselves (resume, handoff, the lists and the
// reads of its files, its terminals).
var folderActs = map[string]bool{
	http.MethodPost + " /runs/{ref}/input":                    false,
	http.MethodPost + " /runs/{ref}/queue":                    false,
	http.MethodPut + " /runs/{ref}/queue":                     false,
	http.MethodPatch + " /runs/{ref}/queue/{id}":              false,
	http.MethodPost + " /runs/{ref}/queue/{id}/steer":         false,
	http.MethodPost + " /runs/{ref}/attachments":              false,
	http.MethodGet + " /runs/{ref}/commands":                  false,
	http.MethodPut + " /runs/{ref}/peers":                     false,
	http.MethodPost + " /runs/{ref}/preview":                  false,
	http.MethodPost + " /runs/{ref}/checkpoints/{seq}/rewind": true,
	http.MethodPost + " /runs/{ref}/git/stage":                true,
	http.MethodPost + " /runs/{ref}/git/unstage":              true,
	http.MethodPost + " /runs/{ref}/git/commit":               true,
	http.MethodPost + " /runs/{ref}/git/merge":                true,
	http.MethodPost + " /runs/{ref}/git/branch":               true,
	http.MethodPost + " /runs/{ref}/git/init":                 true,
	http.MethodPost + " /runs/{ref}/git/resolve":              true,
	http.MethodPost + " /runs/{ref}/git/continue":             true,
	http.MethodPost + " /runs/{ref}/git/abort":                true,
	http.MethodPost + " /runs/{ref}/git/resolve-with-agent":   true,
}

// refuseActInLostFolder refuses an act of folderActs to a caller who may not do it in the
// session's folder now. When the session itself lost the folder it is stopped: an act of
// someone else who may not use the folder says nothing about the person it works for.
func (m *Module) refuseActInLostFolder(ctx context.Context, mc api.ModuleContext, rec model.Record, changes bool) error {
	ref := rec.String(colWorkspaceRef)
	if ref == "" {
		return nil
	}
	readOnly := !changes && storedPreset(rec) == PresetReadOnly
	err := m.folderHeldBy(auth.RecordRefusalsOnly(ctx), mc.Tenant, mc.Principal, ref, readOnly, mc.Admission)
	if err == nil {
		return nil
	}
	if !folderLost(err) {
		m.warnf("sessions: an act on a session was refused: the caller's right on its folder could not be read", "run_ref", rec.String(colRunRef), "cause", errorCause(err, "read_failed"))
		return errFolderUndecided
	}
	if foreignSteering(runLauncher(rec), mc.Principal) {
		// A personal folder is its owner's alone, by a rule no grant changes: whoever may
		// steer another person's session there does it by that permission, as before.
		folder, owner, oerr := m.loadWorkspaceRecWithOwner(api.EngineAuthority(ctx), mc.Tenant, ref)
		if oerr == nil && folder.String(colWsState) != wsDisabled && strings.HasPrefix(owner, personalOwnerPrefix) {
			return nil
		}
	}
	if lr, live := m.rt.getLive(mc.Tenant, rec.String(colRunRef)); live {
		m.stopLostFolders(ctx, []*liveRun{lr}, false)
	}
	return folderRefusal(err)
}

// storedPreset is the permission preset the run's row says it runs under.
func storedPreset(rec model.Record) string {
	return (LaunchIntent{PermissionMode: rec.String(colPermissionMode)}).Preset()
}
