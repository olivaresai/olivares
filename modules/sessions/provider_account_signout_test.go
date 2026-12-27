// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// accountPeople is a tenant with Ana and Luis (developers), Marta (an administrator) and
// Vera (a viewer), and Ana's own account of acctHomeDriver.
type accountPeople struct {
	h                        *harness
	m                        *Module
	tenant                   model.TenantID
	hdr                      map[string]string
	ana, luis, marta, vera   string
	ref, config, home, owner string
}

const accountsBase = "/v1/m/sessions/provider-accounts"

func newAccountPeople(t *testing.T, opts ...Option) accountPeople {
	t.Helper()
	m := New(opts...)
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	p := accountPeople{
		h: h, m: m, tenant: tenant, hdr: tenantHdr(tenant),
		ana:   h.userToken(root, tenant, "ana@arnela.test", auth.RoleEditor),
		luis:  h.userToken(root, tenant, "luis@arnela.test", auth.RoleEditor),
		marta: h.userToken(root, tenant, "marta@arnela.test", auth.RoleAdmin),
		vera:  h.viewerToken(root, tenant, "vera@arnela.test"),
	}
	if m.rt.ProfileAccess == nil {
		m.rt.ProfileAccess = toolForPeople(t, h, tenant, acctHomeDriver, p.ana, p.luis, p.marta, root)
	}
	r := h.doJSON("POST", accountsBase+"/mine", p.ana, map[string]any{"driver": acctHomeDriver}, p.hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("Ana's own account = %d %s", r.code, r.raw)
	}
	p.ref, _ = r.body["account_ref"].(string)
	p.owner, _ = r.body["owner_id"].(string)
	row := acctRow(t, m, tenant, p.ref)
	p.config, p.home = row.String(colPPConfigHome), row.String(colPPUserHome)
	return p
}

// signIn leaves in the account's home what the vendor's login leaves there.
func (p accountPeople) signIn(t *testing.T) {
	t.Helper()
	for _, f := range []string{filepath.Join(p.config, ".credentials.json"), filepath.Join(p.home, ".claude.json")} {
		if err := os.WriteFile(f, []byte(`{"secret":"vendor-login"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// signedOut reports whether the account's home holds no login and is still there, private.
func (p accountPeople) signedOut(t *testing.T) bool {
	t.Helper()
	for _, dir := range []string{p.config, p.home} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("the home %s after a sign-out: %v %v, want it kept, private", dir, info, err)
			return false
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			return false
		}
	}
	return true
}

// TestSignOutIsTheOwnersAndAnAdministrators (B1 step 7, row 7): the owner of a person's own
// account, or an administrator, signs it out: the vendor's login leaves the account's home,
// the account stays (active, its home empty and private, one more home generation) and is
// signed in again the same way, every login in progress for it stops, and the ledger names
// who did it. A session that may still run on the account holds the sign-out (409, the
// login kept). Anyone else gets the 404 of an account that does not exist, byte for byte.
func TestSignOutIsTheOwnersAndAnAdministrators(t *testing.T) {
	p := newAccountPeople(t)
	signIns := &recordingSignIn{}
	p.m.AccountSignIn = signIns
	out := func(token, ref string) resp {
		return p.h.doJSON("POST", accountsBase+"/"+ref+"/sign-out", token, nil, p.hdr)
	}
	p.signIn(t)

	unknown := out(p.luis, "ppf_"+model.NewID().String())
	if unknown.code != http.StatusNotFound {
		t.Fatalf("a sign-out of an unknown account = %d %s, want 404", unknown.code, unknown.raw)
	}
	if r := out(p.luis, p.ref); r.code != http.StatusNotFound || r.raw != unknown.raw {
		t.Fatalf("Luis signs out Ana's account = %d %s, want the unknown account's %s", r.code, r.raw, unknown.raw)
	}
	if r := out(p.vera, p.ref); r.code != http.StatusForbidden {
		t.Fatalf("a viewer signs out Ana's account = %d %s, want 403", r.code, r.raw)
	}
	if p.signedOut(t) {
		t.Fatal("a refused sign-out removed Ana's login")
	}

	// A session of Ana's still runs on it: nothing is removed.
	seedProfileRunRows(t, p.h.st, p.tenant, p.ref, "run-on-ana")
	setRunLaunch(t, p.h.st, p.tenant, "run-on-ana", model.NewID().String())
	if r := out(p.ana, p.ref); r.code != http.StatusConflict {
		t.Fatalf("a sign-out under a running session = %d %s, want 409", r.code, r.raw)
	}
	if p.signedOut(t) {
		t.Fatal("a sign-out removed the login under a running session")
	}
	setRunLaunch(t, p.h.st, p.tenant, "run-on-ana", "")
	accountRetirementSet(t, p.h.st, p.tenant, runKind, colRunRef, "run-on-ana", colState, stateStopped)

	r := out(p.ana, p.ref)
	if r.code != http.StatusOK || r.body["account_ref"] != p.ref || r.body["state"] != ProfileActive || r.body["home_generation"] != float64(1) {
		t.Fatalf("Ana signs out her account = %d %s, want 200, active, home generation 1", r.code, r.raw)
	}
	if !p.signedOut(t) {
		t.Fatal("Ana's sign-out left the vendor's login in her account's home")
	}
	if !slices.Contains(signIns.cancelledAccounts(), p.tenant.String()+"/"+p.ref) {
		t.Errorf("the logins in progress for Ana's account were not stopped: %v", signIns.cancelledAccounts())
	}

	// The administrator signs it out too, and the ledger says who did each.
	p.signIn(t)
	if r := out(p.marta, p.ref); r.code != http.StatusOK || r.body["home_generation"] != float64(2) || r.body["home_relative"] != "" {
		t.Fatalf("the administrator signs out Ana's account = %d %s, want 200 without its home", r.code, r.raw)
	}
	if !p.signedOut(t) {
		t.Fatal("the administrator's sign-out left Ana's login")
	}
	audits := acctAuditsOf(t, p.m, p.tenant, "sessions.provider_account.signed_out")
	if len(audits) != 2 || audits[0].actor == audits[1].actor {
		t.Fatalf("signed_out audits = %+v, want one by Ana and one by the administrator", audits)
	}
	for _, ev := range audits {
		if ev.meta["profile_ref"] != p.ref {
			t.Errorf("a signed_out audit names %v, want %s", ev.meta["profile_ref"], p.ref)
		}
	}
}

// TestOnlyTheOwnerAndAnAdministratorReadWhetherAnAccountIsSignedIn: the accounts list tells an
// administrator, as it tells Ana, whether her account holds a login. A colleague's list does not
// have her account, and a read of it by its name is the 404 of an unknown one.
func TestOnlyTheOwnerAndAnAdministratorReadWhetherAnAccountIsSignedIn(t *testing.T) {
	p := newAccountPeople(t)
	present := false
	p.m.AccountLogin = func(string, string, string) (bool, bool) { return present, true }
	listed := func(token string) (map[string]any, bool) {
		t.Helper()
		r := p.h.doJSON("GET", accountsBase, token, nil, p.hdr)
		if r.code != http.StatusOK {
			t.Fatalf("the accounts list = %d %s, want 200", r.code, r.raw)
		}
		items, _ := r.body["items"].([]any)
		for _, item := range items {
			if row, _ := item.(map[string]any); row["account_ref"] == p.ref {
				return row, true
			}
		}
		return nil, false
	}
	for _, present = range []bool{true, false} {
		for name, token := range map[string]string{"Ana": p.ana, "the administrator": p.marta} {
			if row, found := listed(token); !found || row["login_present"] != present {
				t.Errorf("%s reads login_present = %v (listed %v), want %v", name, row["login_present"], found, present)
			}
		}
	}
	if row, found := listed(p.luis); found {
		t.Errorf("Luis reads Ana's account in his list: %v", row)
	}
	if r := p.h.doJSON("GET", accountsBase+"/"+p.ref, p.luis, nil, p.hdr); r.code != http.StatusNotFound {
		t.Errorf("Luis reads Ana's account = %d %s, want 404", r.code, r.raw)
	}
}

// TestOnlyTheOwnerRenamesAPersonsOwnAccount (dev row 2, row 36): Ana renames and
// relabels her own account; an administrator, who sees it as metadata, may not (403) and a
// colleague gets the 404 of an unknown account. The account an administrator made for
// everyone stays theirs to rename.
func TestOnlyTheOwnerRenamesAPersonsOwnAccount(t *testing.T) {
	p := newAccountPeople(t)
	patch := func(token, ref string, body map[string]any) resp {
		return p.h.doJSON("PATCH", accountsBase+"/"+ref, token, body, p.hdr)
	}
	if r := patch(p.marta, p.ref, map[string]any{"name": "martas-name"}); r.code != http.StatusForbidden {
		t.Errorf("the administrator renames Ana's account = %d %s, want 403", r.code, r.raw)
	}
	if r := patch(p.marta, p.ref, map[string]any{"display_name": "Marta's label", "accent": "#ff0000"}); r.code != http.StatusForbidden {
		t.Errorf("the administrator relabels Ana's account = %d %s, want 403", r.code, r.raw)
	}
	unknown := patch(p.luis, "ppf_"+model.NewID().String(), map[string]any{"name": "luis-name"})
	if r := patch(p.luis, p.ref, map[string]any{"name": "luis-name"}); r.code != http.StatusNotFound || r.raw != unknown.raw {
		t.Errorf("Luis renames Ana's account = %d %s, want the unknown account's %d %s", r.code, r.raw, unknown.code, unknown.raw)
	}
	if got := acctRow(t, p.m, p.tenant, p.ref); got.String(colPPAccountName) == "martas-name" || got.String(colPPAccountName) == "luis-name" || got.String(colPPDisplayName) == "Marta's label" {
		t.Fatalf("Ana's account was renamed by someone else: %v", got)
	}
	if r := patch(p.ana, p.ref, map[string]any{"name": "ana-claude", "display_name": "Mine"}); r.code != http.StatusOK || r.body["name"] != "ana-claude" {
		t.Fatalf("Ana renames her own account = %d %s, want 200", r.code, r.raw)
	}
	shared := p.h.doJSON("POST", accountsBase, p.marta, map[string]any{"driver": acctHomeDriver, "name": "shared"}, p.hdr)
	if shared.code != http.StatusCreated {
		t.Fatalf("shared account = %d %s", shared.code, shared.raw)
	}
	if r := patch(p.marta, shared.body["account_ref"].(string), map[string]any{"name": "shared-two"}); r.code != http.StatusOK {
		t.Errorf("the administrator renames the shared account = %d %s, want 200", r.code, r.raw)
	}
}

// TestAPersonsOwnAccountKeepsItsHomesOutOfTheLedger (dev row 3, row 37): the ledger's
// record of an act on a person's own account names the account, never the absolute paths of
// its homes, which name the person's directory on the node. An account nobody owns keeps
// them, as before.
func TestAPersonsOwnAccountKeepsItsHomesOutOfTheLedger(t *testing.T) {
	p := newAccountPeople(t)
	if r := p.h.doJSON("PATCH", accountsBase+"/"+p.ref, p.ana, map[string]any{"display_name": "Mine"}, p.hdr); r.code != http.StatusOK {
		t.Fatalf("Ana relabels her account = %d %s", r.code, r.raw)
	}
	shared := p.h.doJSON("POST", accountsBase, p.marta, map[string]any{"driver": acctHomeDriver, "name": "shared"}, p.hdr)
	if shared.code != http.StatusCreated {
		t.Fatalf("shared account = %d %s", shared.code, shared.raw)
	}
	sharedRef := shared.body["account_ref"].(string)
	seen := 0
	for _, action := range []string{"sessions.provider_account.create", "sessions.provider_account.metadata_updated"} {
		for _, ev := range acctAuditsOf(t, p.m, p.tenant, action) {
			_, config := ev.meta["config_home"]
			_, user := ev.meta["user_home"]
			switch ev.meta["profile_ref"] {
			case p.ref:
				seen++
				if config || user {
					t.Errorf("%s of Ana's own account holds its homes: %v", action, ev.meta)
				}
			case sharedRef:
				if action == "sessions.provider_account.create" && (!config || !user) {
					t.Errorf("%s of the shared account lost its homes: %v", action, ev.meta)
				}
			}
		}
	}
	if seen < 2 {
		t.Fatalf("Ana's account has %d audited acts, want its create and its relabel", seen)
	}
}

// TestARetiredOwnAccountCanBeMadeAgain (row 48): after a person's own account of a tool is
// retired, Create my account makes a new one, with a new reference and a home of its own,
// and asking again answers that new one. The retired one stays retired.
func TestARetiredOwnAccountCanBeMadeAgain(t *testing.T) {
	p := newAccountPeople(t)
	retired := ProfileRetired
	if _, err := p.m.PatchProfile(context.Background(), p.tenant, p.ref, ProfilePatch{State: &retired}); err != nil {
		t.Fatal(err)
	}
	mine := map[string]any{"driver": acctHomeDriver}
	again := p.h.doJSON("POST", accountsBase+"/mine", p.ana, mine, p.hdr)
	if again.code != http.StatusCreated || again.body["account_ref"] == p.ref || again.body["owner_id"] != p.owner || again.body["state"] != ProfileActive {
		t.Fatalf("Ana makes her account again = %d %s, want 201 with a new active account of hers", again.code, again.raw)
	}
	fresh := again.body["account_ref"].(string)
	if r := p.h.doJSON("POST", accountsBase+"/mine", p.ana, mine, p.hdr); r.code != http.StatusOK || r.body["account_ref"] != fresh {
		t.Fatalf("Ana asks again = %d %s, want 200 with %s", r.code, r.raw, fresh)
	}
	if row := acctRow(t, p.m, p.tenant, p.ref); row.String(colPPState) != ProfileRetired {
		t.Fatalf("the retired account = %q, want retired", row.String(colPPState))
	}
	if acctRow(t, p.m, p.tenant, fresh).String(colPPConfigHome) == p.config {
		t.Fatal("the new account shares the retired one's home")
	}
	// Retired again, it is made a third time.
	if _, err := p.m.PatchProfile(context.Background(), p.tenant, fresh, ProfilePatch{State: &retired}); err != nil {
		t.Fatal(err)
	}
	if r := p.h.doJSON("POST", accountsBase+"/mine", p.ana, mine, p.hdr); r.code != http.StatusCreated || r.body["account_ref"] == fresh || r.body["account_ref"] == p.ref {
		t.Fatalf("Ana makes her account a third time = %d %s, want 201 with another new one", r.code, r.raw)
	}
	if _, err := os.Stat(p.config); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}
