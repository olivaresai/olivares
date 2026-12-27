// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// handleClaimProviderAccount makes an unused ownerless tool login the signed-in person's own account, preserving its home and recording the change in the audit log.
func (m *Module) handleClaimProviderAccount(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	if mc.Principal.UserID.IsZero() {
		writeRunErr(w, r, forbiddenErr("only a signed-in person can claim a provider account"))
		return
	}
	ctx := r.Context()
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		// The organization's logins are not a department's to take: a person placed in one
		// reaches their own account, claimed already, and no other exists for them.
		account, err := m.GetProviderAccount(ctx, mc.Tenant, ref)
		if err == nil && account.OwnerRef != mc.Principal.UserID.String() {
			err = ErrAccountNotFound
		}
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, m.accountDTO(ctx, account))
		return
	}
	if err := m.requireProfileAccess(ctx, mc, ref); err != nil {
		writeRunErr(w, r, err)
		return
	}
	// A member can claim an ownerless login only if it has no assignment and nobody else
	// has used it. An assignment shares the login even when the stored shared flag is NULL.
	member := !m.mayAdministerProfiles(ctx, mc)
	if member && m.rt.ProfileAccess != nil {
		assigned, err := m.rt.ProfileAccess.Assigned(ctx, mc.Tenant, mc.Principal, ref)
		if err != nil {
			m.assignmentUnread(ctx, err)
			writeRunErr(w, r, &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"})
			return
		}
		if assigned {
			writeRunErr(w, r, conflictErr("this login is shared by its assignment; it cannot be claimed as a personal login"))
			return
		}
	}
	var out ProviderAccount
	claimed := false
	mutate := func(fn func(store.Scope) error) error { return m.Data.Mutate(ctx, mc.Tenant, fn) }
	err := auth.FencedWrite(ctx, m.standingFor(ctx), mc.Tenant, []model.ID{mc.Principal.UserID}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		profiles, ops, err := accountHomeAdmission(ctx, sc, mc.Tenant)
		if err != nil {
			return err
		}
		rec, err := findProfileRec(ctx, sc, ref)
		if err != nil {
			return err
		}
		if !accountNamed(rec) {
			return ErrAccountNotFound
		}
		if rec.Bool(colPPSharedProvider) {
			return conflictErr("a shared provider account cannot be claimed as a personal login")
		}
		if rec.String(colPPAuthSource) != AuthSourceAccountHome {
			return ErrAccountNotFound
		}
		out = accountFromRecord(rec)
		owner := mc.Principal.UserID.String()
		if out.OwnerRef == owner {
			return nil
		}
		if out.OwnerRef != "" {
			return ErrAccountNotFound
		}
		if out.State == ProfileRetired {
			return conflictErr("a retired provider account cannot be claimed")
		}
		exists, others, err := ownAccountsWithin(ctx, profiles, out.EnvironmentRef, out.Driver, owner)
		if err != nil {
			return err
		}
		if exists {
			return conflictErr("you already have an account of this tool")
		}
		_, reserved, err := accountOperationByKey(ctx, ops, out.EnvironmentRef, ownAccountKey(mc.Tenant, out.EnvironmentRef, out.Driver, mc.Principal.UserID, others))
		if err != nil {
			return err
		}
		if reserved {
			return conflictErr("your own account of this tool already has a creation reservation")
		}
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		events, err := sc.Ext(runEventKind)
		if err != nil {
			return err
		}
		q := model.Query{Filters: []model.Filter{eq(colRunProfileID, ref)}, Limit: accountNamePageSize}
		for {
			rows, page, err := runs.List(ctx, q)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if row.String(colRunLauncherUserID) == owner {
					continue
				}
				switch process, err := m.runProcessOf(ctx, events, mc.Tenant, row); {
				case err != nil:
					return err
				case process == runProcessRunning:
					return conflictErr("another person's provider session has not finished")
				case process == runProcessExitUnconfirmed:
					return conflictErr("another person's session has an unconfirmed process exit")
				}
				if runEnded(row) {
					if member {
						return conflictErr("another person has used this provider account; only an administrator can make it one person's own")
					}
					continue
				}
				return conflictErr("another person is using this provider account")
			}
			if !page.HasMore {
				break
			}
			if page.Cursor == "" {
				return conflictErr("provider account use could not be established")
			}
			q.Cursor = page.Cursor
		}
		// Every check has passed: before the write as well as after it, an operator's login
		// that started earlier is not left to take a code between the commit and the stop
		// below. A refused claim never gets here, so it stops nobody's login. The
		// stop takes only the sign-in registry's lock, never the store.
		m.stopAccountSignIns(mc.Tenant, ref)
		rec[colPPOwnerRef], rec[colPPIsolationLevel] = owner, AccountIsolationDedicated
		rec, err = profiles.Update(ctx, rec)
		if err != nil {
			return err
		}
		out, claimed = accountFromRecord(rec), true
		return appendAccountAuditMeta(ctx, sc, mc.Principal, "claim", out, map[string]any{"owner_id": owner})
	})
	if _, refused := auth.FenceRefusalCode(err); refused {
		err = conflictErr(err.Error())
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if claimed {
		// The home is a person's own now: an operator's login in progress on it ends, so no
		// operator's code lands in it.
		m.stopAccountSignIns(mc.Tenant, ref)
	}
	writeJSON(w, http.StatusOK, m.accountDTO(r.Context(), out))
}

// liveOwnAccount reports a live account on the tool's own login: the one a person has of each
// tool unless they ask for another. An account that runs on a provider key, or on a local
// model, signs in to no vendor and never takes its place.
func liveOwnAccount(state, authSource string) bool {
	return state != ProfileRetired && authSource != AuthSourceManagedInjection
}

// ownAccountsWithin reports whether owner has a live own account of driver on env, and,
// when not, how many of their accounts of it are none: the count the next own account's
// retry key carries. It reads the rows CreateOwnProviderAccount lists: a profile nobody has
// named is not an account.
func ownAccountsWithin(ctx context.Context, profiles store.GenericRepo, env, driver, owner string) (live bool, others int, err error) {
	q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env), eq(colPPDriver, driver), eq(colPPOwnerRef, owner),
		{Column: colPPAccountName, Op: model.OpNotNull}}, Limit: accountNamePageSize}
	for {
		rows, page, err := profiles.List(ctx, q)
		if err != nil {
			return false, 0, err
		}
		for _, row := range rows {
			if liveOwnAccount(row.String(colPPState), row.String(colPPAuthSource)) {
				return true, 0, nil
			}
			others++
		}
		if !page.HasMore {
			return false, others, nil
		}
		if page.Cursor == "" {
			return false, 0, conflictErr("own account could not be established")
		}
		q.Cursor = page.Cursor
	}
}

// Serialize the last ownership check with a claim and the durable launch reservation.
// A claim either observes the pending run or changes the owner before this check.
func (m *Module) accountOwnerUnchangedWithin(ctx context.Context, sc store.Scope, tenant model.TenantID, p CreateRunParams) error {
	if p.ProviderHome == nil || p.ProviderHome.AuthSource != AuthSourceAccountHome {
		return nil
	}
	// Under the account-home lock, the one profile the launch's assignment admitted is
	// re-read by its row id (for a person confined to a department, the only Get of its kind
	// their Scope answers in this transaction: api.WithAdmittedRow); the operations log is not
	// read here.
	if err := lockAccountHomes(ctx, sc, tenant); err != nil {
		return err
	}
	var rec model.Record
	if p.admittedProfile.IsZero() {
		var err error
		if rec, err = findProfileRec(ctx, sc, p.ProviderHome.ProfileID); err != nil {
			return err
		}
	} else {
		var err error
		if rec, err = profileRecByID(ctx, sc, p.admittedProfile); err != nil {
			return err
		}
		if rec.String(colPPRef) != p.ProviderHome.ProfileID {
			return ErrProfileNotAssigned
		}
	}
	if rec.String(colPPOwnerRef) != p.profileOwner {
		return ErrProfileNotAssigned
	}
	return nil
}

// runProcess is what a stored run says of its tool process.
type runProcess int

const (
	// runProcessSettled: no process of the run can still be running.
	runProcessSettled runProcess = iota
	// runProcessRunning: the run still holds its launch, or this node has not confirmed
	// the collection of its process.
	runProcessRunning
	// runProcessExitUnconfirmed: the run ended without an observed exit of its process,
	// which a restart cannot settle.
	runProcessExitUnconfirmed
)

// runEnded reports a run in a terminal state.
func runEnded(row model.Record) bool {
	switch row.String(colState) {
	case stateStopped, stateFailed, stateCleaned, stateDeclined, stateExpired:
		return true
	}
	return false
}

// runProcessOf is the one reading of whether a stored run's tool process may still be
// running: the claim asks it before an account changes hands, and a person's removal asks
// it before their login home is removed (provider_account_owner_removal.go). A terminal
// label alone does not prove the process was collected. Launch failures before spawn or
// after confirmed teardown may have no observation; unconfirmed children keep their launch
// id or live handle, or persist an explicit uncertain observation across a restart. The
// reading is of what is true of the run now: its latest observation, so a run that was
// resumed after a lost handle and then ended with an observed exit reads settled.
func (m *Module) runProcessOf(ctx context.Context, events store.GenericRepo, tenant model.TenantID, row model.Record) (runProcess, error) {
	process, _, err := m.runProcessAndLaunchOf(ctx, events, tenant, row)
	return process, err
}

// runProcessAndLaunchOf is runProcessOf with the launch an unconfirmed exit retired (zero
// for a legacy recovery that named none).
func (m *Module) runProcessAndLaunchOf(ctx context.Context, events store.GenericRepo, tenant model.TenantID, row model.Record) (runProcess, model.ID, error) {
	if row.String(colRuntimeLaunchID) != "" {
		return runProcessRunning, "", nil
	}
	if live, ok := m.rt.getLive(tenant, row.String(colRunRef)); ok && !live.collectionConfirmed() {
		return runProcessRunning, "", nil
	}
	if !runEnded(row) {
		return runProcessSettled, "", nil
	}
	latest, _, err := events.List(ctx, model.Query{Filters: []model.Filter{
		eq(colEvRunRef, row.String(colRunRef)),
		{Column: colEvTerminalObservation, Op: model.OpNotNull},
	}, Sort: []model.Sort{{Column: colEvSeq, Desc: true}}, Limit: 1})
	if err != nil {
		return runProcessSettled, "", err
	}
	if len(latest) == 0 {
		return runProcessSettled, "", nil
	}
	switch latest[0].String(colEvTerminalObservation) {
	case obsProcessExitObserved, obsProcessNotFound:
		return runProcessSettled, "", nil
	}
	return runProcessExitUnconfirmed, model.ID(latest[0].String(colEvRetiredLaunchID)), nil
}
