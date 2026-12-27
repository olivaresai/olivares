// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/store"
)

// otherHost is an address nobody registered: where somebody else would want the secret sent.
const otherHost = "https://elsewhere.example"

// Registering a secret that agents use says where the server sends it, and granting it says
// whose sessions use it. Both ask what storing the secret asks (core/api handlePutSecret): a
// signed-in person with the step-up of the saved policy, never an API token. Taking a grant or
// a registration away gives nobody anything and asks for neither.
func TestSessionSecretWritesAskTheStepUpOfStoringTheSecret(t *testing.T) {
	for _, backend := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(backend), func(t *testing.T) {
			opts := harnessOpts{}
			if backend == store.EnginePostgres {
				pg := enginetest.IsolatedPostgres(t)
				opts = harnessOpts{engine: backend, dsn: pg.App, adminDSN: pg.Admin}
			}
			f := newSecretFixtureWith(t, license.EditionEngineer, opts)
			// While no policy is saved a signed-in administrator registers and grants, as they
			// store the secret.
			id := f.register("facturas", "FACTURAS_TOKEN")
			if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
				t.Fatalf("grant = %d %s, want 200", r.code, r.raw)
			}
			issued := f.h.do("POST", "/v1/tokens", f.root, map[string]any{"name": "ci", "tenant": f.tenant.String(), "role": auth.RoleAdmin}, nil)
			if issued.code != http.StatusCreated {
				t.Fatalf("issue an API token = %d %s, want 201", issued.code, issued.raw)
			}
			apiToken := issued.body["token"].(string)

			f.refusesTheSecretWrites("no policy saved, an API token", id, apiToken)

			f.h.requirePasskeyStepUp()
			f.refusesTheSecretWrites("passkey, an API token", id, apiToken)
			low := f.h.loginNoStepUp(f.root, f.tenant, "low@secret-grants.test", auth.RoleAdmin)
			f.refusesTheSecretWrites("passkey, a session below the step-up", id, low)

			// The same person does both once their session is stepped up.
			f.h.stepUp(low)
			if r := f.do("PUT", secretsPath, low, registration("env/facturas", otherHost)); r.code != http.StatusOK || r.body["host"] != otherHost {
				t.Errorf("passkey, stepped up: change the address = %d %s, want 200 at %s", r.code, r.raw, otherHost)
			}
			if r := f.do("PUT", secretsPath+"/"+id+"/grants", low, grantTo(f.luis)); r.code != http.StatusOK {
				t.Errorf("passkey, stepped up: grant = %d %s, want 200", r.code, r.raw)
			}

			// An API token still takes a grant away, and the registration with the rest of them.
			if r := f.do("DELETE", secretsPath+"/"+id+"/grants", apiToken, grantTo(f.luis)); r.code != http.StatusNoContent {
				t.Errorf("an API token removes a grant = %d %s, want 204", r.code, r.raw)
			}
			if r := f.do("DELETE", secretsPath+"/"+id, apiToken, nil); r.code != http.StatusNoContent {
				t.Errorf("an API token removes the registration = %d %s, want 204", r.code, r.raw)
			}
			if got := f.grantedTo(f.ivanToken); len(got) != 0 {
				t.Errorf("after the registration is removed Ivan is handed %+v, want nothing", got)
			}
		})
	}
}

// The authenticator-code policy asks the same: a password session is refused, and one that
// meets the policy writes.
func TestSessionSecretWritesAskTheAuthenticatorCode(t *testing.T) {
	f := newSecretFixture(t, license.EditionEngineer)
	id := f.register("facturas", "FACTURAS_TOKEN")
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Fatalf("grant = %d %s, want 200", r.code, r.raw)
	}
	f.h.requireStepUp(auth.StepUpTOTP)
	low := f.h.loginNoStepUp(f.root, f.tenant, "low@secret-grants.test", auth.RoleAdmin)
	f.refusesTheSecretWrites("totp, a session below the step-up", id, low)
	f.h.stepUp(low)
	if r := f.do("PUT", secretsPath+"/"+id+"/grants", low, grantTo(f.luis)); r.code != http.StatusOK {
		t.Errorf("totp, stepped up: grant = %d %s, want 200", r.code, r.raw)
	}
}

func registration(secret, host string) map[string]any {
	return map[string]any{"secret": secret, "env": "FACTURAS_TOKEN", "host": host}
}

func grantTo(user string) map[string]any {
	return map[string]any{"subject_kind": "user", "subject_ref": user}
}

// refusesTheSecretWrites sends token's registration of env/facturas at another address, of a
// secret nobody registered, and its grant to Luis. Each answers 403 step_up_required, and
// nothing changes: Ivan's next session gets the secret at the address it had, Luis's gets
// none, and the ledger gains no entry of either act.
func (f secretFixture) refusesTheSecretWrites(who, id, token string) {
	f.h.t.Helper()
	before := f.secretEntries()
	for _, c := range []struct {
		act, path string
		body      map[string]any
	}{
		{"changes the address", secretsPath, registration("env/facturas", otherHost)},
		{"registers another secret", secretsPath, map[string]any{"secret": "env/nominas", "env": "NOMINAS_TOKEN", "host": otherHost}},
		{"grants the secret", secretsPath + "/" + id + "/grants", grantTo(f.luis)},
		// A secret that does not exist reads the same: the refusal comes before the store is read.
		{"grants a secret that does not exist", secretsPath + "/" + f.tenant.String() + "/grants", grantTo(f.luis)},
	} {
		r := f.do("PUT", c.path, token, c.body)
		e, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || e["code"] != "step_up_required" {
			f.h.t.Errorf("%s %s = %d %s, want 403 step_up_required", who, c.act, r.code, r.raw)
		}
	}
	if got := f.grantedTo(f.ivanToken); len(got) != 1 || got[0].Host != secretHost {
		f.h.t.Errorf("%s: Ivan's next session is handed %+v, want env/facturas at %s", who, got, secretHost)
	}
	if got := f.grantedTo(f.luisToken); len(got) != 0 {
		f.h.t.Errorf("%s: Luis's next session is handed %+v, want nothing", who, got)
	}
	if after := f.secretEntries(); after != before {
		f.h.t.Errorf("%s: the ledger has %d entries of a registration or a grant, want the %d it had", who, after, before)
	}
}

// secretEntries counts the ledger's entries of a registration or a grant of a secret.
func (f secretFixture) secretEntries() int {
	f.h.t.Helper()
	n := 0
	for _, action := range f.h.auditActions(f.tenant) {
		if action == "governance.session_secret.register" || action == "governance.session_secret.grant" {
			n++
		}
	}
	return n
}
