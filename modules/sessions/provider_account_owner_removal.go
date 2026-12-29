// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// Removing a person ends what they reached through Olivares (journey 2: one
// act of the administrator ends their sessions and everything they reached through it;
// their work is kept). Every path that removes a person from a tenant (a member removed, an
// invitation revoked, the directory deprovisioning them) writes the same retirement record,
// and the retirement pass runs this module's step once per record. Inside the step's
// transaction, removedPersonWithin retires each of the person's own accounts (the same
// write the retire route makes) and collects their runs. After it commits,
// endRemovedPerson, in this order:
//   - stops every sign-in in progress for their own accounts (the call retire and claim
//     make);
//   - ends every terminal they hold in the tenant, attached or detached, and waits until
//     each shell is gone, without waiting for the terminal rights watch;
//   - stops each of their runs that is live on this node, gracefully and recorded in the
//     ledger (stopForEndedAccess, the owner sweep's own stop), and does not wait for it;
//     their worktrees and files stay for an administrator to hand off;
//   - removes the private home their terminals ran under in the tenant, and the homes of
//     their terminals opened from their own sessions (removePersonHomes);
//   - removes each own account's managed login home the transaction found free, and
//     records the removal in the ledger (home_removed, naming the person).
// A run of the person on any account, or of anyone on their own account, whose tool process
// may still be running (runProcessOf, the claim's reading) blocks the retirement and keeps
// the account's home, so the record never reads retired while a session of theirs runs and
// nothing is removed under a live process; the next pass, once the process is collected,
// removes the home. A run that ended without an observed exit (the engine lost its handle,
// or the wait failed) is settled by the step itself where this node can establish it from
// the identity the run recorded of its process (process_identity.go): no such process is
// recorded as process_not_found and holds nothing; a process that still runs is ended after
// the transaction and holds this pass only. A run whose process this node cannot establish
// (no identity, another node) keeps holding. The run's record is kept either way.

// ownAccountEnd is one of the removed person's own accounts, after the step's
// transaction: its sign-ins are stopped, and its home is removed when removeHome.
type ownAccountEnd struct {
	account    ProviderAccount
	removeHome bool
	// revoked are the records of the person's own the step revoked with the account (an
	// adopted engine key); their sealed values are destroyed once it commits.
	revoked []revokedRecord
}

// revokedRecord is a record revoked inside a transaction, and the locator of the sealed
// value to destroy once it commits.
type revokedRecord struct {
	ref, secret string
}

// ownerRemovalOperator is who the step's record revokes are by: the engine, on the removal
// of a person, attributable as such (the secret store refuses an unattributable write).
func ownerRemovalOperator() (auth.Principal, error) {
	return auth.NewSystemOperator("sessions/owner-removal", "revoke the keys a removed person adopted into their own accounts")
}

// revokeRecordsOwnedBy revokes, inside the caller's transaction, every live record that
// belongs to the own account accountRef, and answers what to destroy after it commits.
func (m *Module) revokeRecordsOwnedBy(ctx context.Context, sc store.Scope, actor auth.Principal, accountRef string) ([]revokedRecord, error) {
	repo, err := sc.Ext(providerRecordKind)
	if err != nil {
		return nil, err
	}
	rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colPROwnerAccount, accountRef)}, Limit: 50})
	if err != nil {
		return nil, err
	}
	var out []revokedRecord
	for _, row := range rows {
		if row.String(colPRState) == ProviderRecordRevoked {
			continue
		}
		ref := row.String(colPRRef)
		_, secret, err := m.revokeProviderRecordWithin(ctx, sc, actor, ref)
		if err != nil {
			return nil, err
		}
		out = append(out, revokedRecord{ref: ref, secret: secret})
	}
	return out, nil
}

// personRemoval is what the step's transaction found to end once it commits.
type personRemoval struct {
	accounts []ownAccountEnd
	// runs are the person's runs (their launcher_user_id); the live ones are stopped.
	runs []string
	// lost are the still-running processes of runs whose exit was never observed.
	lost []processIdentity
	// keys are the keys the person added as their own (provider_record_owner.go), revoked
	// in the step's transaction; their sealed values are destroyed once it commits.
	keys []revokedRecord
}

// removedPersonWithin retires, inside the retirement step's transaction, every own account
// of user that is not retired yet, and collects what the step ends after it commits: every
// own account (one an earlier pass retired too, so a home a failed or blocked pass left is
// removed by the next one) and every run the person launched. blocking names what still
// holds the retirement: a run of the person, or a run on one of their accounts, whose tool
// process may still be running, and a home on another node.
func (m *Module) removedPersonWithin(ctx context.Context, sc store.Scope, tenant model.TenantID, user model.ID) (personRemoval, []string, error) {
	var out personRemoval
	runs, err := sc.Ext(runKind)
	if err != nil {
		return out, nil, err
	}
	events, err := sc.Ext(runEventKind)
	if err != nil {
		return out, nil, err
	}
	if err := endResumeWaitsOf(ctx, sc, runs, user, m.now()); err != nil {
		return out, nil, err
	}
	held := map[string]bool{}
	var blocking []string
	hold := func(ref string) {
		if !held[ref] {
			held[ref] = true
			blocking = append(blocking, ref)
		}
	}
	// The person's own runs, on any account.
	if err := eachRow(ctx, runs, []model.Filter{eq(colRunLauncherUserID, user.String())}, func(row model.Record) error {
		out.runs = append(out.runs, row.String(colRunRef))
		process, err := m.removalProcessOf(ctx, sc, events, tenant, row, &out)
		if err == nil && process != runProcessSettled {
			hold(string(runKind) + ":" + row.String(model.ColID))
		}
		return err
	}); err != nil {
		return out, nil, err
	}
	accounts, accountBlocking, err := m.retireOwnAccountsOf(ctx, sc, runs, events, tenant, user, &out)
	if err != nil {
		return out, nil, err
	}
	out.accounts = accounts
	for _, ref := range accountBlocking {
		hold(ref)
	}
	// The keys the person added as their own are nobody else's to use: they go with them.
	if out.keys, err = m.revokeKeysOfPerson(ctx, sc, user); err != nil {
		return out, nil, err
	}
	return out, blocking, nil
}

// revokeKeysOfPerson revokes, inside the caller's transaction, every live key user added as
// their own (provider_record.go owner_ref), and answers what to destroy after it commits.
func (m *Module) revokeKeysOfPerson(ctx context.Context, sc store.Scope, user model.ID) ([]revokedRecord, error) {
	repo, err := sc.Ext(providerRecordKind)
	if err != nil {
		return nil, err
	}
	var live []string
	if err := eachRow(ctx, repo, []model.Filter{eq(colPROwnerPerson, user.String())}, func(row model.Record) error {
		if row.String(colPRState) != ProviderRecordRevoked {
			live = append(live, row.String(colPRRef))
		}
		return nil
	}); err != nil || len(live) == 0 {
		return nil, err
	}
	operator, err := ownerRemovalOperator()
	if err != nil {
		return nil, err
	}
	out := make([]revokedRecord, 0, len(live))
	for _, ref := range live {
		_, secret, err := m.revokeProviderRecordWithin(ctx, sc, operator, ref)
		if err != nil {
			return nil, err
		}
		out = append(out, revokedRecord{ref: ref, secret: secret})
	}
	return out, nil
}

// eachRow calls fn for every row of repo that matches filters, page by page.
func eachRow[T any](ctx context.Context, repo store.ReadRepository[T], filters []model.Filter, fn func(T) error) error {
	q := model.Query{Filters: filters, Limit: accountNamePageSize}
	for {
		rows, page, err := repo.List(ctx, q)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := fn(row); err != nil {
				return err
			}
		}
		if !page.HasMore {
			return nil
		}
		if page.Cursor == "" {
			return errors.New("sessions: the asked rows could not be listed to their end")
		}
		q.Cursor = page.Cursor
	}
}

// eachRowIn is eachRow for the rows whose column holds one of values, asked in parts: one
// statement takes only so many bound values (store.DistinctProjectionMaxBoundValues).
func eachRowIn[T any](ctx context.Context, repo store.ReadRepository[T], column string, values []string, fn func(T) error) error {
	for part := range slices.Chunk(values, factsBatch) {
		if err := eachRow(ctx, repo, []model.Filter{{Column: column, Op: model.OpIn, Value: part}}, fn); err != nil {
			return err
		}
	}
	return nil
}

// retireOwnAccountsOf retires every own account of user that is not retired yet and reports
// each own account the step must end. A managed home is kept, and blocks, while a run on its
// account may still have a process, or when it lives on another node.
func (m *Module) retireOwnAccountsOf(ctx context.Context, sc store.Scope, runs, events store.GenericRepo, tenant model.TenantID, user model.ID, removal *personRemoval) ([]ownAccountEnd, []string, error) {
	profiles, err := sc.Ext(providerProfileKind)
	if err != nil {
		return nil, nil, err
	}
	env, _ := m.localEnvironment()
	operator, err := ownerRemovalOperator()
	if err != nil {
		return nil, nil, err
	}
	var (
		ends     []ownAccountEnd
		blocking []string
	)
	q := model.Query{Filters: []model.Filter{eq(colPPOwnerRef, user.String())}, Limit: accountNamePageSize}
	for {
		rows, page, err := profiles.List(ctx, q)
		if err != nil {
			return nil, nil, err
		}
		for _, rec := range rows {
			ref := rec.String(colPPRef)
			retiring := rec.String(colPPState) != ProfileRetired
			if retiring || !rec.IsNull(colPPLaunchEnv) {
				if err := lockOrchestrationProfile(ctx, sc, ref); err != nil {
					return nil, nil, err
				}
				// An earlier pass or an explicit retirement may have kept the settings.
				// Their owner is the subject selected above even on an already retired row.
				rec[colPPLaunchEnv] = nil
				if retiring {
					retireProfileRecord(rec, ref, m.now())
				}
				if rec, err = profiles.Update(ctx, rec); err != nil {
					return nil, nil, err
				}
			}
			if retiring {
				if err := appendAccountAuditBy(ctx, sc, model.ActorSystem, model.ActorSystem, "retire", accountFromRecord(rec), map[string]any{"cause": "owner_removed", "owner_id": user.String()}); err != nil {
					return nil, nil, err
				}
			}
			end := ownAccountEnd{account: accountFromRecord(rec)}
			// A key the person adopted into this account is theirs alone: it goes with them.
			if end.revoked, err = m.revokeRecordsOwnedBy(ctx, sc, operator, ref); err != nil {
				return nil, nil, err
			}
			if end.account.HomeMode == AccountHomeManaged {
				switch running, err := m.accountProcessRunning(ctx, sc, runs, events, tenant, ref, removal); {
				case err != nil:
					return nil, nil, err
				case running != "":
					blocking = append(blocking, string(runKind)+":"+running)
				case env == "" || end.account.EnvironmentRef != env:
					// The home is on another node: this one cannot remove it.
					blocking = append(blocking, string(providerProfileKind)+":"+rec.String(model.ColID))
				default:
					end.removeHome = true
				}
			}
			ends = append(ends, end)
		}
		if !page.HasMore {
			return ends, blocking, nil
		}
		if page.Cursor == "" {
			return nil, nil, errors.New("sessions: the removed person's own accounts could not be listed to their end")
		}
		q.Cursor = page.Cursor
	}
}

// accountProcessRunning names a run of the account whose tool process may still be running
// or ended without an observed exit that this node could not settle (removalProcessOf).
func (m *Module) accountProcessRunning(ctx context.Context, sc store.Scope, runs, events store.GenericRepo, tenant model.TenantID, ref string, removal *personRemoval) (string, error) {
	var running string
	err := eachRow(ctx, runs, []model.Filter{eq(colRunProfileID, ref)}, func(row model.Record) error {
		if running != "" {
			return nil
		}
		process, err := m.removalProcessOf(ctx, sc, events, tenant, row, removal)
		if err == nil && process != runProcessSettled {
			running = row.String(model.ColID)
		}
		return err
	})
	return running, err
}

// processNotFoundDetail is what the run's ledger says when the step settles a run whose
// exit was never observed.
const processNotFoundDetail = "exit not observed; no process found"

// removalProcessOf is runProcessOf for the removal step. A run whose exit was never observed
// is settled here when the process it recorded is gone from this node: the step records
// process_not_found on the run's ledger, inside its transaction, and the run holds nothing.
// When that very process still runs, the run holds and the process is added to
// removal.lost, which endRemovedPerson ends once the transaction committed; the next pass
// finds it gone. Anything else (no recorded identity, an identity of another launch or
// node, a process this node cannot read) keeps the run's hold. A run that is starting or
// running holds even before its launch is stamped, as the claim refuses it: its process may
// be on its way. A launch that waits for an approval holds nothing: it has no process, and
// none starts for a removed person or on a retired account.
func (m *Module) removalProcessOf(ctx context.Context, sc store.Scope, events store.GenericRepo, tenant model.TenantID, row model.Record, removal *personRemoval) (runProcess, error) {
	process, launch, err := m.runProcessAndLaunchOf(ctx, events, tenant, row)
	if err != nil {
		return process, err
	}
	if process == runProcessSettled {
		switch row.String(colState) {
		case statePending, stateRunning:
			return runProcessRunning, nil
		}
		return process, nil
	}
	if process != runProcessExitUnconfirmed {
		return process, nil
	}
	id, ok := parseProcessIdentity(row.String(colRunProcessIdentity))
	if !ok || !id.names(launch) {
		return process, nil
	}
	switch m.presenceOf(id) {
	case processGone:
		if err := m.recordProcessNotFound(ctx, sc, row, launch); err != nil {
			return process, err
		}
		return runProcessSettled, nil
	case processPresent:
		if !slices.Contains(removal.lost, id) {
			removal.lost = append(removal.lost, id)
		}
	}
	return process, nil
}

// recordProcessNotFound seals process_not_found on an ended run's ledger, naming the launch
// whose exit was never observed, and changes nothing else of the run.
func (m *Module) recordProcessNotFound(ctx context.Context, sc store.Scope, row model.Record, launch model.ID) error {
	runID, err := model.ParseID(row.String(model.ColID))
	if err != nil {
		return err
	}
	state := row.String(colState)
	seq, err := appendRunEvent(ctx, sc, runEventInput{
		runID: runID, runRef: row.String(colRunRef), event: runEventProcessNotFound,
		fromState: state, toState: state, detail: processNotFoundDetail,
		actor: model.ActorSystem, actorKind: model.ActorSystem, at: m.now(),
		terminalEvidence: &runtimeTerminalEvidence{observation: obsProcessNotFound, launchID: launch},
	})
	if err != nil {
		return err
	}
	runs, err := sc.Ext(runKind)
	if err != nil {
		return err
	}
	row[colLastEventSeq] = seq
	_, err = runs.Update(ctx, row)
	return err
}

// endRemovedPerson runs after the step's transaction committed (see the top of this file
// for the order). The sign-ins are canceled first: the cancel kills each login process and
// returns without waiting for it, so the terminal wait and the run stops pass before any home
// is removed. The window that remains is a canceled login process that outlives all of that
// (agenttools gives its pipes a 5 second WaitDelay) and writes into its home after the
// removal. A home that cannot be removed fails the step, so the pass is retried and the
// record never reads as retired while the login is still on disk.
func (m *Module) endRemovedPerson(ctx context.Context, req auth.RetirementRequest, removal personRemoval) ([]auth.RetirementStoreState, error) {
	var (
		errs   []error
		stores []auth.RetirementStoreState
	)
	for _, end := range removal.accounts {
		m.stopAccountSignIns(req.Tenant, end.account.Ref)
	}
	if operator, err := ownerRemovalOperator(); err != nil {
		errs = append(errs, err)
	} else {
		for _, end := range removal.accounts {
			for _, r := range end.revoked {
				m.destroyProviderSecret(ctx, operator, req.Tenant, r.ref, r.secret)
			}
		}
		for _, r := range removal.keys {
			m.destroyProviderSecret(ctx, operator, req.Tenant, r.ref, r.secret)
		}
	}
	who := auth.Principal{Kind: auth.KindUser, UserID: req.User}.Actor()
	m.sftp.Load().closePerson(req.Tenant, who, "access_revoked")
	for _, t := range m.terminals.closePerson(req.Tenant, who, "access_revoked") {
		select {
		case <-t.done():
		case <-ctx.Done():
			errs = append(errs, fmt.Errorf("sessions: a terminal of the removed person had not ended: %w", ctx.Err()))
		}
	}
	m.stopRemovedPersonRuns(ctx, req, removal.runs)
	// A run's process that outlived its engine: its run held this pass, and the next one
	// finds it gone.
	for _, id := range removal.lost {
		if err := endProcessTree(id); err != nil {
			errs = append(errs, err)
		}
	}
	// Their terminals have ended: removing the person's homes and their own managed account
	// homes destroys stored material, so it runs under the store's disposition barrier. A
	// legal hold covering the person, their sessions, their accounts or the tenant keeps the
	// homes intact and reports legal_hold on the retirement outcome.
	hasAccountHome := false
	for _, end := range removal.accounts {
		if end.removeHome {
			hasAccountHome = true
			break
		}
	}
	if m.accountsRoot != "" || hasAccountHome {
		herr := m.underLegalHolds(ctx, req.Tenant, "retire-homes", func(ctx context.Context) error {
			if err := m.guardPersonHomesHold(ctx, req.Tenant, req.User, removal.runs, removal.accounts); err != nil {
				return err
			}
			holdWindow("retire-homes", "destroy")
			var homeErrs []error
			if err := m.removePersonHomes(req.Tenant, req.User, removal.runs); err != nil {
				homeErrs = append(homeErrs, err)
			}
			for _, end := range removal.accounts {
				if !end.removeHome {
					continue
				}
				removed, err := m.removeAccountHome(end.account)
				if err != nil {
					homeErrs = append(homeErrs, err)
				}
				if removed {
					// The ledger says the login is gone, and whose it was, by the account's
					// reference: no path and no secret is in this one.
					if err := m.Data.Mutate(ctx, req.Tenant, func(sc store.Scope) error {
						return appendAccountAuditBy(ctx, sc, model.ActorSystem, model.ActorSystem, "home_removed", end.account, map[string]any{"cause": "owner_removed", "owner_id": req.User.String()})
					}); err != nil {
						homeErrs = append(homeErrs, fmt.Errorf("sessions: record the removal of the home of account %s: %w", end.account.Ref, err))
					}
				}
			}
			return errors.Join(homeErrs...)
		})
		switch {
		case isLegalHoldErr(herr):
			stores = append(stores, auth.RetirementStoreState{
				Store:     "sessions.homes",
				State:     "legal_hold",
				Retention: "a legal hold covers this person or one of their sessions; their homes are kept until the hold is released",
			})
		case isLegalHoldUnavailableErr(herr):
			stores = append(stores, auth.RetirementStoreState{
				Store:     "sessions.homes",
				State:     "unreadable",
				Retention: "legal-hold check unavailable; homes are kept",
			})
			errs = append(errs, herr)
		case herr != nil:
			errs = append(errs, herr)
		}
	}
	return stores, errors.Join(errs...)
}

// stopRemovedPersonRuns stops each of the person's runs that is live on this node, through the
// owner sweep's own stop (stopForEndedAccess): the scope comes from the owner check when one is
// bound; without it, or when the check does not give it, the fallback keeps the access-ended
// cause on the captured process. It does not wait: a run whose process is not collected yet
// held the retirement in the transaction, and the next pass finds it settled.
func (m *Module) stopRemovedPersonRuns(ctx context.Context, req auth.RetirementRequest, runs []string) {
	check := m.sessionAccessCheck()
	for _, ref := range runs {
		lr, ok := m.rt.getLive(req.Tenant, ref)
		if !ok {
			continue
		}
		lr.mu.Lock()
		skip := lr.stopRequested || lr.finalized
		lr.mu.Unlock()
		if skip {
			continue
		}
		var scope auth.SessionScope
		user := req.Email
		if check != nil {
			checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			s, u, err := check(checkCtx, req.Tenant, ref)
			cancel()
			if errors.Is(err, auth.ErrSessionAccessEnded) {
				scope, user = s, u
			}
		}
		m.stopForEndedAccess(ctx, lr, scope, user)
	}
}

// removeAccountHome removes a managed account's home (its configuration home, its user
// home and its custody marker) from under this node's accounts root, through one root
// handle, so nothing outside the root is reached. A home that is already gone is removed;
// removed reports whether this call found it on disk and removed it, even when the
// directory above could not be synced afterwards.
func (m *Module) removeAccountHome(a ProviderAccount) (removed bool, err error) {
	rel, err := accounthome.RelativeFor(accounthome.ModeManaged, accounthome.Custody{Tenant: a.Tenant, Environment: a.EnvironmentRef, AccountRef: a.Ref})
	if err != nil {
		return false, fmt.Errorf("sessions: the home of account %s has no path under the accounts root: %w", a.Ref, err)
	}
	if m.accountsRoot == "" {
		return false, fmt.Errorf("sessions: this node has no accounts root to remove the home of account %s from", a.Ref)
	}
	root, err := os.OpenRoot(m.accountsRoot)
	if err != nil {
		return false, fmt.Errorf("sessions: open the accounts root: %w", err)
	}
	defer root.Close()
	switch _, err := root.Lstat(rel); {
	case err == nil:
		removed = true
	case !errors.Is(err, os.ErrNotExist):
		return false, fmt.Errorf("sessions: read the home of account %s: %w", a.Ref, err)
	}
	if err := root.RemoveAll(rel); err != nil {
		return false, fmt.Errorf("sessions: remove the home of account %s: %w", a.Ref, err)
	}
	if err := syncAccountDir(root, path.Dir(rel)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return removed, fmt.Errorf("sessions: record the removal of the home of account %s: %w", a.Ref, err)
	}
	return removed, nil
}

// removePersonHomes removes, from under this node's accounts root and through one handle
// on it, the private home a removed person's terminals ran under in tenant
// (accounthome.Person: .persons/<tenant>/<person>), their accepted Git repositories
// (.git-trust/<tenant>/<person>), and the home of their terminals opened from each of their
// sessions, with everything in them. A home that is not there is removed already; a node
// with no accounts root keeps no person's home.
func (m *Module) removePersonHomes(tenant model.TenantID, user model.ID, runs []string) error {
	if m.accountsRoot == "" {
		return nil
	}
	person := accounthome.Person{Tenant: tenant.String(), User: user.String()}
	own, err := person.HomeRelative()
	if err != nil {
		return fmt.Errorf("sessions: the removed person's home has no path under the accounts root: %w", err)
	}
	dirs := []string{path.Dir(own)}
	if gt, err := person.GitTrustRelative(); err == nil {
		dirs = append(dirs, path.Dir(gt))
	}
	for _, run := range runs {
		if rel, err := person.SessionHomeRelative(run); err == nil {
			dirs = append(dirs, path.Dir(rel))
		}
	}
	return retirePersonHomesInDomain(m.accountsRoot, dirs)
}

// closePerson ends every terminal one person holds in one tenant (the person was removed from
// it), open or kept from before a restart, attached or not, and returns them so the caller
// can wait for each to be done. It does not wait for the terminal rights watch.
func (h *terminalHub) closePerson(tenant model.TenantID, actor, reason string) []*terminal {
	h.mu.Lock()
	var held []*terminal
	for _, t := range h.byID {
		if t.tenant == tenant && t.who.Actor == actor {
			held = append(held, t)
		}
	}
	h.mu.Unlock()
	for _, t := range held {
		t.close(reason)
	}
	return held
}
