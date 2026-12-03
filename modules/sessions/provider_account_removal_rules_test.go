// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// TestRemovingAPersonHoldsOnARunThatHasNotEnded: the removal reads a run as
// strictly as the claim does. A run of the person that is starting (its row exists, its
// launch is not stamped yet) holds the removal and keeps their login home, since its process
// may be on its way; once it ends, the next pass removes the home. A launch that waits for
// an approval holds nothing: it has no process, and none starts on a retired account.
func TestRemovingAPersonHoldsOnARunThatHasNotEnded(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			m, st, tenant, req, ref, home := unobservedExitRemoval(t, be, "removal-unstarted-run")
			defer st.Close()
			seedProfileRunRows(t, st, tenant, ref, "run-starting", "run-waiting")
			accountRetirementSet(t, st, tenant, runKind, colRunRef, "run-starting", colState, statePending)
			accountRetirementSet(t, st, tenant, runKind, colRunRef, "run-waiting", colState, stateWaitingApproval)
			for _, ref := range []string{"run-starting", "run-waiting"} {
				accountRetirementSet(t, st, tenant, runKind, colRunRef, ref, colRunLauncherUserID, req.User.String())
			}
			starting := string(runKind) + ":" + runRecord(t, st, tenant, "run-starting").String(model.ColID)

			got, err := m.RetirementStep().RetireUser(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Blocking, []string{starting}) {
				t.Errorf("blocking = %v, want only the starting run %s", got.Blocking, starting)
			}
			if _, err := os.Stat(home); err != nil {
				t.Errorf("the home was removed while a run on it was starting: %v", err)
			}

			accountRetirementSet(t, st, tenant, runKind, colRunRef, "run-starting", colState, stateStopped)
			if got, err = m.RetirementStep().RetireUser(ctx, req); err != nil {
				t.Fatal(err)
			}
			if len(got.Blocking) != 0 {
				t.Errorf("an ended run still holds the removal: %v", got.Blocking)
			}
			if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the home is still on disk after the run ended: %v", err)
			}
		})
	}
}

// homeAtCancel records, for each account whose sign-ins the removal stops, whether its home
// was still on disk at that moment.
type homeAtCancel struct {
	*recordingSignIn
	homes map[string]string // tenant/ref -> home
	mu    sync.Mutex
	seen  map[string]bool
}

func (h *homeAtCancel) CancelAccountSignIns(tenant model.TenantID, ref string) {
	key := tenant.String() + "/" + ref
	_, err := os.Stat(h.homes[key])
	h.mu.Lock()
	h.seen[key] = err == nil
	h.mu.Unlock()
	h.recordingSignIn.CancelAccountSignIns(tenant, ref)
}

// TestRemovingAPersonCancelsSignInsBeforeAHomeIsRemoved: the removal stops a sign-in
// in progress for each of the person's own accounts while its home is still on disk, so a
// login process is told to end before the directory it writes into goes.
func TestRemovingAPersonCancelsSignInsBeforeAHomeIsRemoved(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			m, st, tenant, req, ref, home := unobservedExitRemoval(t, be, "removal-signin-order")
			defer st.Close()
			key := tenant.String() + "/" + ref
			signIn := &homeAtCancel{recordingSignIn: &recordingSignIn{}, homes: map[string]string{key: home}, seen: map[string]bool{}}
			m.AccountSignIn = signIn
			if _, err := m.RetirementStep().RetireUser(ctx, req); err != nil {
				t.Fatal(err)
			}
			signIn.mu.Lock()
			present, canceled := signIn.seen[key]
			signIn.mu.Unlock()
			if !canceled || !present {
				t.Errorf("the sign-ins were stopped = %t, with the home on disk = %t; want both", canceled, present)
			}
			if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the home is still on disk: %v", err)
			}
		})
	}
}

// TestRemovingAPersonFromOneOrganizationKeepsTheirAccountInAnother: the same person
// owns an account in two organizations and is removed from one. The other organization's
// account stays active with its home on disk and its sign-ins untouched, and the person's
// session and terminal there keep running; only the first organization's are ended.
func TestRemovingAPersonFromOneOrganizationKeepsTheirAccountInAnother(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			m, st, tenant, req, ref, home := unobservedExitRemoval(t, be, "removal-org-one")
			defer st.Close()
			signIn := m.AccountSignIn.(*recordingSignIn)
			other := ensureTenant(t, st, "removal-org-two")
			r := newAcctAPI(m, st, other).create("claude", "")
			if r.code != 201 {
				t.Fatalf("create = %d %s", r.code, r.raw)
			}
			otherRef := r.body["account_ref"].(string)
			otherHome := acctCustodyDir(acctRootOf(t, home, tenant, ref), other, otherRef)
			accountRetirementSet(t, st, other, providerProfileKind, "profile_ref", otherRef, "owner_ref", req.User.String())
			seedProfileRunRows(t, st, other, otherRef, "run-elsewhere")
			accountRetirementSet(t, st, other, runKind, colRunRef, "run-elsewhere", colRunLauncherUserID, req.User.String())
			launch := model.NewID().String()
			setRunLaunch(t, st, other, "run-elsewhere", launch)
			who := auth.Principal{Kind: auth.KindUser, UserID: req.User}.Actor()
			here, elsewhere := fakeTerminal(m, "term-here", tenant, who), fakeTerminal(m, "term-elsewhere", other, who)

			got, err := m.RetirementStep().RetireUser(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Blocking) != 0 {
				t.Errorf("the other organization's session holds this removal: %v", got.Blocking)
			}
			if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the removed organization's home is still on disk: %v", err)
			}
			if row := acctRow(t, m, other, otherRef); row.String(colPPState) != ProfileActive {
				t.Errorf("the account in the other organization = %q, want active", row.String(colPPState))
			}
			if _, err := os.Stat(otherHome); err != nil {
				t.Errorf("the home in the other organization went with this removal: %v", err)
			}
			if slices.Contains(signIn.cancelledAccounts(), other.String()+"/"+otherRef) {
				t.Error("the sign-ins of the account in the other organization were stopped")
			}
			if rec := runRecord(t, st, other, "run-elsewhere"); rec.String(colState) != stateRunning || rec.String(colRuntimeLaunchID) != launch {
				t.Errorf("the session in the other organization = %q (launch %q), want running", rec.String(colState), rec.String(colRuntimeLaunchID))
			}
			if got := here.closeReason(); got != "access_revoked" {
				t.Errorf("the terminal in the removed organization ended as %q, want access_revoked", got)
			}
			if got := elsewhere.closeReason(); got != "" {
				t.Errorf("the terminal in the other organization was ended (%q)", got)
			}
		})
	}
}

// acctRootOf is the accounts root a home made by acctCustodyDir lives under.
func acctRootOf(t *testing.T, home string, tenant model.TenantID, ref string) string {
	t.Helper()
	root := filepath.Dir(filepath.Dir(filepath.Dir(home)))
	if acctCustodyDir(root, tenant, ref) != home {
		t.Fatalf("home %s is not under an accounts root", home)
	}
	return root
}

// fakeTerminal registers a terminal of who in tenant with no shell behind it: closing it
// records why and is done at once.
func fakeTerminal(m *Module, id string, tenant model.TenantID, who string) *terminal {
	t := &terminal{m: m, id: id, tenant: tenant, who: terminalWho{Actor: who, Kind: "user"}, doneCh: make(chan struct{})}
	var once sync.Once
	t.cancel = func() { once.Do(func() { close(t.doneCh) }) }
	m.terminals.restore(t)
	return t
}
