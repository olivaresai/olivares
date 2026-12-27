// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// Signing out an account (B1 step 7) removes the vendor's login it holds on this node and
// keeps the account: its home is emptied and made again, private, so it is signed in again
// the way it was the first time. The owner of a person's own account signs it out; an
// administrator of profiles signs out any account (an administrator can retire or sign out a
// person's login, never use it); for anyone else the account does not exist. A session that
// may still run on the account holds the sign-out: its tool process is asked to stop, and
// nothing is removed under it. The ledger records who signed it out, never the login.

// errAccountSessionRunning is the answer while a session may still run on the account.
var errAccountSessionRunning = conflictErr("a session on this account is still running; it was asked to stop, so sign out again once it has ended")

// handleSignOutProviderAccount removes the vendor's login this account holds on this node and keeps the account, signed out, to be signed in again: the caller's own account, or any account for an administrator of profiles. While a session may still run on it the answer is 409 and that session is asked to stop. Anyone else gets the 404 of an unknown account.
func (m *Module) handleSignOutProviderAccount(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	if err := m.requireAccountAccess(r.Context(), mc, ref); err != nil {
		writeRunErr(w, r, err)
		return
	}
	account, err := m.GetProviderAccount(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// The owner signs out their own account; an administrator of profiles signs out any.
	if (account.OwnerRef == "" || ownerRefuses(account.ProviderProfile, mc.Principal) != nil) && !m.mayAdministerProfiles(r.Context(), mc) {
		writeRunErr(w, r, ErrAccountNotFound)
		return
	}
	// Decided above. The sign-out asks the legal holds and every session on the account, also
	// one of a department its owner has left, which the Scope of a person placed in another
	// does not hold: it runs with the engine's authority.
	out, err := m.SignOutProviderAccount(launchConfig(r.Context()), mc.Principal, mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m.accountDTOFor(r.Context(), mc, out))
}

// SignOutProviderAccount removes the vendor's login a managed account home holds on this
// node, for actor: every sign-in in progress for it stops, the account records one more home
// generation and the ledger names actor, then the home's two directories are emptied and
// made again (0700). A retired account, a home the operator adopted and a home on another
// node are refused (409). While a run on the account may still have a tool process, nothing
// is written or removed: each such run live on this node is asked to stop, and the answer
// is errAccountSessionRunning.
func (m *Module) SignOutProviderAccount(ctx context.Context, actor auth.Principal, tenant model.TenantID, ref string) (ProviderAccount, error) {
	if m.Data == nil {
		return ProviderAccount{}, errNoData
	}
	if !validProfileRef(ref) {
		return ProviderAccount{}, ErrAccountNotFound
	}
	env, _ := m.localEnvironment()
	m.stopAccountSignIns(tenant, ref)
	var (
		out     ProviderAccount
		running []string
	)
	// Emptying a managed account's home removes the provider-side state and conversation
	// records it holds. Ask the legal holds under the store's disposition barrier before
	// advancing the home generation or removing any directory.
	err := m.underLegalHolds(ctx, tenant, "provider-signout", func(ctx context.Context) error {
		// Validate the account's existence and sign-out preconditions before checking holds,
		// so unknown/retired/foreign accounts still answer 404/409.
		if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			rec, err := findProfileRec(ctx, sc, ref)
			if errors.Is(err, ErrProfileNotFound) {
				return ErrAccountNotFound
			}
			if err != nil {
				return err
			}
			a := accountFromRecord(rec)
			switch {
			case a.Name == "":
				return ErrAccountNotFound
			case a.State == ProfileRetired:
				return conflictErr("this account is retired; its login is gone with it")
			case a.HomeMode != AccountHomeManaged:
				return conflictErr("this account's home is the operator's own directory; sign it out with the tool there")
			case env == "" || a.EnvironmentRef != env:
				return conflictErr("this account's home is on another node; sign it out there")
			}
			return nil
		}); err != nil {
			return err
		}
		if err := m.guardProviderAccountHold(ctx, tenant, ref, "this provider account's home",
			"a legal hold covers this account or a session on it; its home cannot be emptied until the hold is released"); err != nil {
			return err
		}
		holdWindow("provider-signout", "destroy")
		err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			running = nil
			if err := lockOrchestrationProfile(ctx, sc, ref); err != nil {
				return err
			}
			rec, err := findProfileRec(ctx, sc, ref)
			if errors.Is(err, ErrProfileNotFound) {
				return ErrAccountNotFound
			}
			if err != nil {
				return err
			}
			a := accountFromRecord(rec)
			switch {
			case a.Name == "":
				return ErrAccountNotFound
			case a.State == ProfileRetired:
				return conflictErr("this account is retired; its login is gone with it")
			case a.HomeMode != AccountHomeManaged:
				return conflictErr("this account's home is the operator's own directory; sign it out with the tool there")
			case env == "" || a.EnvironmentRef != env:
				return conflictErr("this account's home is on another node; sign it out there")
			}
			runs, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			events, err := sc.Ext(runEventKind)
			if err != nil {
				return err
			}
			var removal personRemoval
			if err := eachRow(ctx, runs, []model.Filter{eq(colRunProfileID, ref)}, func(row model.Record) error {
				process, err := m.removalProcessOf(ctx, sc, events, tenant, row, &removal)
				if err == nil && process != runProcessSettled {
					running = append(running, row.String(colRunRef))
				}
				return err
			}); err != nil {
				return err
			}
			if len(running) > 0 {
				return errAccountSessionRunning
			}
			profiles, err := sc.Ext(providerProfileKind)
			if err != nil {
				return err
			}
			rec[colPPHomeGeneration] = rec.Int(colPPHomeGeneration) + 1
			if rec, err = profiles.Update(ctx, rec); err != nil {
				return err
			}
			out = accountFromRecord(rec)
			return appendAccountAudit(ctx, sc, actor, "signed_out", out)
		})
		if err != nil {
			return err
		}
		// After the record: a home that cannot be emptied fails the call, and the next sign-out
		// empties it again.
		m.stopAccountSignIns(tenant, ref)
		if err := m.emptyAccountHome(out); err != nil {
			m.warnf("sessions: a signed-out account's home could not be emptied", "account", ref, "err", redactErr(err))
			return &runErr{http.StatusServiceUnavailable, "the account's login could not be removed from this node; sign it out again, and an administrator finds the cause in the server log"}
		}
		return nil
	})
	if errors.Is(err, errAccountSessionRunning) {
		m.stopSessionsOnSignedOutAccount(ctx, tenant, running, actor)
		return ProviderAccount{}, err
	}
	if err != nil {
		return ProviderAccount{}, err
	}
	return out, nil
}

// stopSessionsOnSignedOutAccount asks each run on a signed-out account that is live on this
// node to stop, as actor; it does not wait. A stop that is refused is logged, and the next
// sign-out finds the run still holding the account.
func (m *Module) stopSessionsOnSignedOutAccount(ctx context.Context, tenant model.TenantID, runs []string, actor auth.Principal) {
	for _, ref := range runs {
		if _, live := m.rt.getLive(tenant, ref); !live {
			continue
		}
		if _, err := m.stopRun(withStopper(context.WithoutCancel(ctx), actor), tenant, ref, orSystem(actor.Actor()), orSystemKind(actor.ActorKind())); err != nil {
			m.warnf("sessions: a session on a signed-out account was not stopped", "run_ref", ref, "err", redactErr(err))
		}
	}
}

// emptyAccountHome removes everything in a managed account's two home directories and makes
// them again, empty and private, through one handle on the accounts root, so nothing
// outside the root is reached and no link is followed.
func (m *Module) emptyAccountHome(a ProviderAccount) error {
	custody := accounthome.Custody{Tenant: a.Tenant, Environment: a.EnvironmentRef, AccountRef: a.Ref}
	config, err := custody.ConfigRelative()
	if err != nil {
		return err
	}
	user, err := custody.UserRelative()
	if err != nil {
		return err
	}
	if m.accountsRoot == "" {
		return fmt.Errorf("sessions: this node has no accounts root to sign account %s out of", a.Ref)
	}
	root, err := os.OpenRoot(m.accountsRoot)
	if err != nil {
		return fmt.Errorf("sessions: open the accounts root: %w", err)
	}
	defer root.Close()
	for _, dir := range []string{config, user} {
		if err := root.RemoveAll(dir); err != nil {
			return fmt.Errorf("sessions: empty %s of account %s: %w", path.Base(dir), a.Ref, err)
		}
		if err := ensureAccountDir(root, dir, accounthome.HomeMode); err != nil {
			return fmt.Errorf("sessions: make %s of account %s again: %w", path.Base(dir), a.Ref, err)
		}
	}
	if a.Driver == providerDriverGemini || a.Driver == providerDriverAntigravity {
		if err := ensureAccountDir(root, path.Join(config, ".gemini"), accounthome.HomeMode); err != nil {
			return fmt.Errorf("sessions: make .gemini of account %s again: %w", a.Ref, err)
		}
	}
	return nil
}
