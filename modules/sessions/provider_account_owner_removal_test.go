// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestRemovingAPersonEndsTheirOwnAccountLogins: the retirement step of a removed
// person retires each of their own accounts (audited as the system, cause owner_removed),
// stops every sign-in in progress for them and removes their managed login homes. A home
// whose account still has a run holding its launch stays, and that run blocks the
// retirement, until the launch is released; the next pass removes it. A home whose account
// has a run that ended without an observed process exit stays too (the claim's own
// reading). Another person's own account is untouched, and a pass that finds nothing left to
// end changes nothing. TestRemovingAPersonStopsTheirRunningSessions covers a live session.
func TestRemovingAPersonEndsTheirOwnAccountLogins(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			m, st := openProfileModule(t, be, nil)
			defer st.Close()
			signIn := &recordingSignIn{}
			m.AccountSignIn = signIn
			tenant := ensureTenant(t, st, "owner-removal")
			root := acctHomeRoot(t, m)
			api := newAcctAPI(m, st, tenant)
			account := func(driver string) (string, string) {
				t.Helper()
				r := api.create(driver, "")
				if r.code != 201 {
					t.Fatalf("create %s = %d %s", driver, r.code, r.raw)
				}
				ref := r.body["account_ref"].(string)
				return ref, acctCustodyDir(root, tenant, ref)
			}
			req, foreign := accountRetirementRequest(t, st, tenant)
			idle, idleHome := account("claude")
			busy, busyHome := account("codex")
			unconfirmed, unconfirmedHome := account("claude")
			other, otherHome := account("claude")
			accountRetirementSet(t, st, tenant, providerProfileKind, "profile_ref", idle, "owner_ref", req.User.String())
			accountRetirementSet(t, st, tenant, providerProfileKind, "profile_ref", busy, "owner_ref", req.User.String())
			accountRetirementSet(t, st, tenant, providerProfileKind, "profile_ref", unconfirmed, "owner_ref", req.User.String())
			accountRetirementSet(t, st, tenant, providerProfileKind, "profile_ref", other, "owner_ref", foreign.String())
			// A session of the removed person still runs on one account: its launch is held.
			seedProfileRunRows(t, st, tenant, busy, "run-busy")
			setRunLaunch(t, st, tenant, "run-busy", model.NewID().String())
			// After a restart: a run on another own account ended, but its process exit was
			// never observed.
			seedProfileRunRows(t, st, tenant, unconfirmed, "run-unconfirmed")
			seedUnconfirmedExit(t, st, tenant, "run-unconfirmed")

			got, err := m.RetirementStep().RetireUser(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			for _, ref := range []string{idle, busy, unconfirmed} {
				if row := acctRow(t, m, tenant, ref); row.String(colPPState) != ProfileRetired {
					t.Errorf("the removed person's own account %s = %q, want retired", ref, row.String(colPPState))
				}
				if !slices.Contains(signIn.cancelledAccounts(), tenant.String()+"/"+ref) {
					t.Errorf("the sign-ins of %s were not stopped: %q", ref, signIn.cancelledAccounts())
				}
			}
			if _, err := os.Stat(idleHome); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the idle account's home is still on disk: %v", err)
			}
			if _, err := os.Stat(busyHome); err != nil {
				t.Errorf("the home of the account a process may still run on was removed: %v", err)
			}
			if _, err := os.Stat(unconfirmedHome); err != nil {
				t.Errorf("the home of an account whose run ended without an observed exit was removed: %v", err)
			}
			if got.Clean() || !slices.ContainsFunc(got.Blocking, func(ref string) bool { return strings.HasPrefix(ref, string(runKind)+":") }) {
				t.Errorf("the running session must hold the retirement: %+v", got)
			}
			if slices.ContainsFunc(got.Blocking, func(ref string) bool { return strings.HasPrefix(ref, string(providerProfileKind)+":") }) {
				t.Errorf("a retired own account still blocks: %+v", got)
			}
			if row := acctRow(t, m, tenant, other); row.String(colPPState) != ProfileActive {
				t.Errorf("another person's own account = %q, want active", row.String(colPPState))
			}
			if _, err := os.Stat(otherHome); err != nil {
				t.Errorf("another person's home went with this removal: %v", err)
			}
			if slices.Contains(signIn.cancelledAccounts(), tenant.String()+"/"+other) {
				t.Errorf("another person's sign-ins were stopped")
			}
			audits := acctAuditsOf(t, m, tenant, "sessions.provider_account.retire")
			if len(audits) != 3 {
				t.Errorf("retire audits = %d, want one per own account", len(audits))
			}
			for _, ev := range audits {
				if ev.actor != model.ActorSystem || ev.actorKind != model.ActorSystem || ev.meta["cause"] != "owner_removed" {
					t.Errorf("a retire audit is sealed as %q (%q), cause %v; want the system, cause owner_removed", ev.actor, ev.actorKind, ev.meta["cause"])
				}
				if ev.meta["owner_id"] != req.User.String() {
					t.Errorf("a retire audit names owner %v, want the removed person %s", ev.meta["owner_id"], req.User)
				}
			}
			homesRemoved := func(want int) {
				t.Helper()
				removed := acctAuditsOf(t, m, tenant, "sessions.provider_account.home_removed")
				if len(removed) != want {
					t.Errorf("home_removed audits = %d, want %d", len(removed), want)
				}
				for _, ev := range removed {
					if ev.actor != model.ActorSystem || ev.meta["cause"] != "owner_removed" || ev.meta["owner_id"] != req.User.String() {
						t.Errorf("a home_removed audit = %q, %v", ev.actor, ev.meta)
					}
				}
			}
			homesRemoved(1)

			// The session's process is collected: the next pass removes the last home.
			setRunLaunch(t, st, tenant, "run-busy", "")
			accountRetirementSet(t, st, tenant, runKind, colRunRef, "run-busy", colState, stateStopped)
			got, err = m.RetirementStep().RetireUser(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Blocking) != 1 || !strings.HasPrefix(got.Blocking[0], string(runKind)+":") {
				t.Errorf("once the launch is released only the unconfirmed exit holds the retirement: %+v", got)
			}
			if _, err := os.Stat(busyHome); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the account's home is still on disk after its process ended: %v", err)
			}
			if _, err := os.Stat(unconfirmedHome); err != nil {
				t.Errorf("a repeated pass removed the home of an unconfirmed exit: %v", err)
			}
			// Nothing more is ended: the pass is the same, and audits nothing again.
			if again, err := m.RetirementStep().RetireUser(ctx, req); err != nil || !slices.Equal(again.Blocking, got.Blocking) {
				t.Errorf("a repeated pass = %+v, %v; want %v", again, err, got.Blocking)
			}
			if n := len(acctAuditsOf(t, m, tenant, "sessions.provider_account.retire")); n != 3 {
				t.Errorf("retire audits after a repeated pass = %d, want 3", n)
			}
			homesRemoved(2)
		})
	}
}

// setRunLaunch sets (or, empty, clears) the launch a stored run holds.
func setRunLaunch(t *testing.T, st store.Store, tenant model.TenantID, runRef, launch string) {
	t.Helper()
	ctx := context.Background()
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colRunRef, runRef)}, Limit: 2})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return errors.New("no single run " + runRef)
		}
		var v any
		if launch != "" {
			v = launch
		}
		rows[0][colRuntimeLaunchID] = v
		_, err = repo.Update(ctx, rows[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// seedUnconfirmedExit makes a stored run stopped with a terminal event whose process exit
// was not observed, as a wait that returned an error leaves it.
func seedUnconfirmedExit(t *testing.T, st store.Store, tenant model.TenantID, runRef string) {
	t.Helper()
	ctx := context.Background()
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rows, _, err := runs.List(ctx, model.Query{Filters: []model.Filter{eq(colRunRef, runRef)}, Limit: 2})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return errors.New("no single run " + runRef)
		}
		rows[0][colState] = stateStopped
		if _, err := runs.Update(ctx, rows[0]); err != nil {
			return err
		}
		events, err := sc.Ext(runEventKind)
		if err != nil {
			return err
		}
		const at = "2026-11-13T00:00:00Z"
		sum := runEventPayloadHash(runRef, 1, "stopped", stateRunning, stateStopped, "", at)
		_, err = events.Create(ctx, model.Record{
			colEvRunRef: runRef, colEvSeq: int64(1), colEvAt: at, colEvEvent: "stopped",
			colEvFromState: stateRunning, colEvToState: stateStopped,
			colEvPayloadHash: hex.EncodeToString(sum[:]), colEvAuditSeq: int64(0),
			colEvTerminalObservation: obsProcessWaitUnverified,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// TestRemovingAPersonRetiresTheirHome (B1 step 7, row 47; ruling of 2026-11-12): removing a
// person retires their private home on this node, not only their accounts' homes: the HOME
// their terminals ran under (<accounts root>/.persons/<tenant>/<person>) and the homes of
// their terminals opened from their own sessions go with everything in them. Another
// person's home in the same tenant, and the person's home in another tenant, are untouched.
func TestRemovingAPersonRetiresTheirHome(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			m, st := openProfileModule(t, be, nil)
			defer st.Close()
			tenant := ensureTenant(t, st, "home-removal")
			elsewhere := ensureTenant(t, st, "home-removal-elsewhere")
			acctHomeRoot(t, m)
			req, foreign := accountRetirementRequest(t, st, tenant)
			who := func(id model.ID) terminalWho { return terminalWho{Actor: "user:" + id.String(), Kind: model.ActorUser} }
			home := func(tenant model.TenantID, id model.ID, run string) string {
				t.Helper()
				dir, err := m.terminalHome(tenant, who(id), run)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, ".bash_history"), []byte("ls\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				return dir
			}
			// A session the removed person launched, which has ended.
			seedProfileRunRows(t, st, tenant, "", "run-of-the-removed")
			accountRetirementSet(t, st, tenant, runKind, colRunRef, "run-of-the-removed", colRunLauncherUserID, req.User.String())
			accountRetirementSet(t, st, tenant, runKind, colRunRef, "run-of-the-removed", colState, stateStopped)
			own := home(tenant, req.User, "")
			ofSession := home(tenant, req.User, "run-of-the-removed")
			other := home(tenant, foreign, "")
			otherTenant := home(elsewhere, req.User, "")

			if _, err := m.RetirementStep().RetireUser(ctx, req); err != nil {
				t.Fatal(err)
			}
			for what, dir := range map[string]string{"own home": filepath.Dir(own), "session terminals' home": filepath.Dir(ofSession)} {
				if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the removed person's %s is still on disk: %v", what, err)
				}
			}
			for what, dir := range map[string]string{"another person's home": other, "their home in another tenant": otherTenant} {
				if _, err := os.Stat(filepath.Join(dir, ".bash_history")); err != nil {
					t.Errorf("%s went with this removal: %v", what, err)
				}
			}
			// A second pass finds nothing left and fails on nothing.
			if _, err := m.RetirementStep().RetireUser(ctx, req); err != nil {
				t.Fatalf("a repeated pass: %v", err)
			}
		})
	}
}

func TestRetirementClearsOnlyTheRemovedOwnersLaunchSettings(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			m, st := openProfileModule(t, be, nil)
			defer st.Close()
			tenant := ensureTenant(t, st, "launch-settings")
			tenantB := ensureTenant(t, st, "other-launch-settings")
			acctHomeRoot(t, m)
			req, other := accountRetirementRequest(t, st, tenant)
			env := map[string]string{"MAX_THINKING_TOKENS": "8000", "DISABLE_TELEMETRY": "1"}
			create := func(org model.TenantID, owner string) string {
				t.Helper()
				created := newAcctAPI(m, st, org).create("claude", "")
				if created.code != 201 {
					t.Fatalf("create = %d %s", created.code, created.raw)
				}
				ref := created.body["account_ref"].(string)
				if owner != "" {
					accountRetirementSet(t, st, org, providerProfileKind, colPPRef, ref, colPPOwnerRef, owner)
				}
				got, err := m.PatchProfile(ctx, org, ref, ProfilePatch{LaunchEnv: &env, WorkGrantActor: testActor()})
				if err != nil || !maps.Equal(got.LaunchEnv, env) {
					t.Fatalf("write launch settings on %s: %v, %v", ref, got.LaunchEnv, err)
				}
				return ref
			}
			active := create(tenant, req.User.String())
			retired := create(tenant, req.User.String())
			foreign := create(tenant, other.String())
			shared := create(tenant, "")
			otherOrg := create(tenantB, req.User.String())
			state := ProfileRetired
			if _, err := m.PatchProfile(ctx, tenant, retired, ProfilePatch{State: &state, WorkGrantActor: testActor()}); err != nil {
				t.Fatal(err)
			}
			// A previously retired account still has the settings that its owner chose.
			if acctRow(t, m, tenant, retired).IsNull(colPPLaunchEnv) {
				t.Fatal("fixture needs a previously retired account with stored launch settings")
			}
			for pass := 0; pass < 2; pass++ {
				out, err := m.RetirementStep().RetireUser(ctx, req)
				if err != nil || !out.Clean() {
					t.Fatalf("retirement pass %d: %+v, %v", pass, out, err)
				}
				for _, ref := range []string{active, retired} {
					row := acctRow(t, m, tenant, ref)
					if row.String(colPPState) != ProfileRetired || !row.IsNull(colPPLaunchEnv) {
						t.Errorf("owned profile %s after pass %d: state %s, launch_env %v", ref, pass, row.String(colPPState), row[colPPLaunchEnv])
					}
				}
				for _, keep := range []struct {
					org model.TenantID
					ref string
				}{{tenant, foreign}, {tenant, shared}, {tenantB, otherOrg}} {
					if got := acctRow(t, m, keep.org, keep.ref); got.String(colPPState) != ProfileActive || !maps.Equal(decodeLaunchEnv(got.String(colPPLaunchEnv)), env) {
						t.Errorf("retirement changed another profile %s: state %s, launch_env %v", keep.ref, got.String(colPPState), got[colPPLaunchEnv])
					}
				}
			}
		})
	}
}
