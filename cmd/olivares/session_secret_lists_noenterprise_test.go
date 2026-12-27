// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// CS-08, on the engine as boot wires it and through its real routes: who finds a
// secret that agents use, what removing a grant does to a session that runs, and what the
// command line refuses.

// A person without the grant finds the secret in no list (GUARDRAILS check 9, gate row
// E-R1). The secret's anchor is a Resource row named after the secret, and a role reads
// Resource rows, so every list that walks them leaves the anchor out. A viewer, an editor
// and a member with no grant read the folder list of source bindings, are looked up in the
// authorization search, list the secrets and read the secret's id: no answer names the
// secret or its anchor, and the id answers as one that does not exist. A folder that is not
// a secret is in the same lists, so an empty answer is not what hides it.
func TestPersonWithNoGrantFindsTheSecretInNoList(t *testing.T) {
	secretGrantEdition(t, license.EditionEngineer)
	// The member role is given by a Business build; the port is restored with the edition.
	thisEdition.memberRole = func() error { return nil }
	d := newDepartmentEngine(t)
	admin := secretAdministrator(t, d.s.eng, func() string { return d.login("dormant@olivares.ai") })
	id := d.registeredSecret(admin)

	// A folder of the organization that is no secret: the control of each list.
	var control model.ID
	if err := d.s.eng.store.Mutate(t.Context(), d.tenant, func(sc store.Scope) error {
		res, err := sc.Resources().Create(t.Context(), model.Resource{Name: "shared-drive", Kind: "folder"})
		control = res.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}

	ivanID, ivan := d.personWithRole("ivan", auth.RoleEditor)
	anaID, ana := d.personWithRole("ana", auth.RoleMember)
	d.grantSecret(admin, id, ivanID)
	d.grantSecret(admin, id, anaID)

	names := func(raw string) string {
		switch {
		case strings.Contains(raw, "env/facturas"):
			return "the secret's name"
		case strings.Contains(raw, id):
			return "the anchor's id"
		}
		return ""
	}
	unknown := "/v1/m/governance/session-secrets/" + model.NewID().String()
	for _, role := range []string{auth.RoleViewer, auth.RoleEditor, auth.RoleMember} {
		personID, token := d.personWithRole("luis-"+role, role)

		// The folder list of source bindings is Engineer's (withheld in Community); if
		// reached, it must never reveal the secret or its anchor.
		for _, path := range []string{"/v1/m/sourcescope/resources", "/v1/m/sourcescope/resources?kind=folder"} {
			_, _, raw := d.as(token, "GET", path, nil)
			if what := names(raw); what != "" {
				t.Errorf("a %s with no grant reads %s in GET %s: %s", role, what, path, raw)
			}
		}

		// The authorization search: which resources this person reaches, asked by the
		// administrator and by the person.
		search := map[string]any{
			"subject":  map[string]any{"type": "user", "id": personID.String()},
			"action":   map[string]any{"name": "resource:read"},
			"resource": map[string]any{"type": "resource"},
		}
		code, _, raw := d.as(admin, "POST", "/access/v1/search/resource", search)
		if what := names(raw); what != "" {
			t.Errorf("the authorization search lists %s among what a %s with no grant reaches: %s", what, role, raw)
		}
		if role == auth.RoleEditor && (code != http.StatusOK || !strings.Contains(raw, control.String())) {
			t.Errorf("the authorization search for an editor = %d %s, want 200 with the folder that is no secret (%s)", code, raw, control)
		}
		if _, _, raw := d.as(token, "POST", "/access/v1/search/resource", search); names(raw) != "" {
			t.Errorf("a %s with no grant reads %s in their own authorization search: %s", role, names(raw), raw)
		}

		// The secret's own routes: an empty list, and the id as one that does not exist.
		code, _, raw = d.as(token, "GET", "/v1/m/governance/session-secrets", nil)
		if code != http.StatusOK || names(raw) != "" {
			t.Errorf("a %s with no grant lists the secrets = %d %s, want 200 without the secret", role, code, raw)
		}
		hiddenCode, hidden, hiddenRaw := d.as(token, "GET", "/v1/m/governance/session-secrets/"+id, nil)
		missingCode, missing, missingRaw := d.as(token, "GET", unknown, nil)
		if hiddenCode != http.StatusNotFound || missingCode != http.StatusNotFound || fmt.Sprint(hidden["error"]) != fmt.Sprint(missing["error"]) {
			t.Errorf("a %s with no grant reads the secret's id = %d %s; an id that does not exist = %d %s; want the same 404",
				role, hiddenCode, hiddenRaw, missingCode, missingRaw)
		}
	}

	// The people it was granted to read it in their own list, an editor and a member alike.
	for who, token := range map[string]string{"an editor": ivan, "a member": ana} {
		code, _, raw := d.as(token, "GET", "/v1/m/governance/session-secrets", nil)
		if code != http.StatusOK || !strings.Contains(raw, "env/facturas") || strings.Contains(raw, listedSecretValue) {
			t.Errorf("%s the secret was granted to lists the secrets = %d %s, want 200 with env/facturas and no value", who, code, raw)
		}
		if code, _, raw := d.as(token, "GET", "/v1/m/governance/session-secrets/"+id, nil); code != http.StatusOK {
			t.Errorf("%s the secret was granted to reads it = %d %s, want 200", who, code, raw)
		}
	}
}

// Removing a grant stops the session that was started under it, on the engine as boot wires
// it: the route, the governance module's announcement, the composition root's wire and the
// sessions module's stop, with a real session of a stub tool. The session's process never
// held the value: its environment is read from the file the stub wrote.
func TestRemovingAGrantStopsTheSessionStartedUnderItOnTheWiredEngine(t *testing.T) {
	secretGrantEdition(t, license.EditionEngineer)
	d := newDepartmentEngine(t)
	// The stub keeps the environment it was started with, in the folder it runs in.
	stub := "#!/usr/bin/env python3\nimport json, os, sys\n" + claudeStandInTurns +
		"open('env.json', 'w').write(json.dumps(dict(os.environ)))\n" +
		"print(json.dumps({'type':'system','subtype':'init','session_id':'dormant-stub'}), flush=True)\n" +
		"for line in turns():\n" +
		"    print(json.dumps({'type':'result','subtype':'success','is_error':False,'result':'ok','session_id':'dormant-stub'}), flush=True)\n"
	if err := os.WriteFile(filepath.Join(d.s.folder, "agent.py"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	profile := d.sharedProfile(d.s.home, "tools")
	admin := secretAdministrator(t, d.s.eng, func() string { return d.login("dormant@olivares.ai") })
	id := d.registeredSecret(admin)
	ivanID, ivan := d.personWithRole("ivan", auth.RoleEditor)
	_, luis := d.personWithRole("luis", auth.RoleEditor)
	d.grantSecret(admin, id, ivanID)

	launch := func(token string) map[string]any {
		t.Helper()
		code, body, raw := d.as(token, "POST", "/v1/m/sessions/runs", map[string]any{
			"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": profile,
		})
		if code != http.StatusCreated {
			t.Fatalf("launch = %d %s", code, raw)
		}
		ref := body["run_ref"].(string)
		t.Cleanup(func() { d.as(token, "POST", "/v1/m/sessions/runs/"+ref+"/stop", map[string]any{}) })
		return body
	}
	state := func(token, ref string) string {
		t.Helper()
		code, body, raw := d.as(token, "GET", "/v1/m/sessions/runs/"+ref, nil)
		if code != http.StatusOK {
			t.Fatalf("reading the run = %d %s", code, raw)
		}
		s, _ := body["state"].(string)
		return s
	}

	held := launch(ivan)
	other := launch(luis)
	// The stub runs on its tool's own sign-in, and such a session's requests pass through
	// its session proxy, so the grant is delivered there: the binding names the address the
	// server adds it at and no reason it is withheld, and no sentence says it is missing.
	grants, _ := json.Marshal(held["secret_grants"])
	notice, _ := held["secret_grant_notice"].(string)
	if !strings.Contains(string(grants), `"secret":"env/facturas"`) || !strings.Contains(string(grants), `"host":"https://facturas.example"`) ||
		strings.Contains(string(grants), `"withheld"`) || notice != "" || held["secret_env"] != nil {
		t.Fatalf("the grantee's run answers secret_grants %s, notice %q, secret_env %v; want the grant's binding delivered at its address, no notice and no secret_env", grants, notice, held["secret_env"])
	}
	if other["secret_grants"] != nil || other["secret_grant_notice"] != nil {
		t.Fatalf("the run of a person with no grant answers secret_grants %v and notice %v, want neither", other["secret_grants"], other["secret_grant_notice"])
	}

	// The real child's environment: the variable holds a stand-in the proxy exchanges at the
	// secret's address, and the value is in no variable.
	envFile := filepath.Join(held["workspace_path"].(string), "env.json")
	var environment map[string]string
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if raw, err := os.ReadFile(envFile); err == nil && json.Unmarshal(raw, &environment) == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the stub did not write its environment to %s", envFile)
		}
	}
	if len(environment) == 0 {
		t.Fatal("the stub's environment reads as empty: nothing was searched")
	}
	if standIn := environment["FACTURAS_TOKEN"]; standIn == "" {
		t.Fatal("the session's process has no stand-in for the delivered grant in FACTURAS_TOKEN")
	}
	for name, value := range environment {
		if strings.Contains(name+"="+value, listedSecretValue) {
			t.Fatalf("the session's process holds the granted secret in its environment: %s", name)
		}
	}

	if got := state(ivan, held["run_ref"].(string)); got == "stopped" {
		t.Fatalf("the grantee's session is %s before the grant is removed", got)
	}
	start := time.Now()
	if code, _, raw := d.as(admin, "DELETE", "/v1/m/governance/session-secrets/"+id+"/grants", map[string]any{"subject_kind": "user", "subject_ref": ivanID.String()}); code != http.StatusNoContent {
		t.Fatalf("removing the grant = %d %s", code, raw)
	}
	for deadline := time.Now().Add(60 * time.Second); state(ivan, held["run_ref"].(string)) != "stopped"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the session started under the grant is %s a minute after the grant was removed, want stopped", state(ivan, held["run_ref"].(string)))
		}
	}
	t.Logf("measured: %s from the grant removed to the session stopped, on the wired engine with a stub tool (the time on a release build is measured separately)", time.Since(start).Round(time.Millisecond))
	if got := state(luis, other["run_ref"].(string)); got == "stopped" {
		t.Errorf("the session of a person with no grant is %s, want it left running", got)
	}
}

// The command line refuses a secret with no address where the administrator types it, with
// one sentence: register without --host before any request is sent, and add with the
// engine's own answer. With the address the same commands work, and ls shows it.
func TestSecretGrantsCLIRefusesASecretWithNoAddress(t *testing.T) {
	secretGrantEdition(t, license.EditionEngineer)
	eng, creds := mcpSecretEngine(t)
	secretHostsWithoutTheNetwork(eng)
	raw, err := os.ReadFile(creds[3])
	if err != nil {
		t.Fatal(err)
	}
	token, tenant := string(raw), creds[5]
	elevateSession(t, eng, token)
	code, who, answer := doDemoViewJSON(t, eng.api.Handler(), "GET", "/v1/auth/whoami", token, tenant, nil)
	userID, _ := who["user_id"].(string)
	if code != http.StatusOK || userID == "" {
		t.Fatalf("whoami = %d %s", code, answer)
	}
	if code, _, answer := doDemoViewJSON(t, eng.api.Handler(), "PUT", "/v1/console/secrets?scope=tenant", token, tenant,
		map[string]any{"name": "env/facturas", "value": listedSecretValue}); code != http.StatusOK {
		t.Fatalf("entering the secret = %d %s", code, answer)
	}
	run := func(args ...string) (string, string, error) {
		t.Helper()
		return execSessionCLI(t, nil, append(append([]string{"secrets", "grants"}, args...), creds...)...)
	}
	listed := func() []grantedSecretRow {
		t.Helper()
		out, errb, err := run("ls", "-o", "json")
		var rows []grantedSecretRow
		if err != nil || json.Unmarshal([]byte(out), &rows) != nil {
			t.Fatalf("secrets grants ls -o json: err=%v out=%q stderr=%q", err, out, errb)
		}
		return rows
	}

	// register with no --host: refused before any request, as wrong use.
	out, errb, err := run("register", "env/facturas", "--env", "FACTURAS_TOKEN")
	if exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "A secret with no address cannot be granted") {
		t.Fatalf("register with no --host: err=%v out=%q stderr=%q, want exit %d and the sentence", err, out, errb, exitcode.Usage)
	}
	if rows := listed(); len(rows) != 0 {
		t.Fatalf("after the refused register the engine lists %+v, want nothing", rows)
	}

	// A secret whose anchor carries no address, written beside the route as a row of another
	// writer would be: add relays the engine's sentence, as a conflict.
	tenantID, err := model.ParseTenantID(tenant)
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.store.Mutate(t.Context(), tenantID, func(sc store.Scope) error {
		_, err := sc.Resources().Create(t.Context(), model.Resource{
			Name: "env/facturas", Kind: "folder", URI: governance.SessionSecretURIPrefix + "env/facturas",
			Metadata: map[string]any{"env": "FACTURAS_TOKEN"},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	out, errb, err = run("add", "env/facturas", "--user", userID)
	if exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error()+errb, "env/facturas has no address, so it cannot be granted") {
		t.Fatalf("add for a secret with no address: err=%v out=%q stderr=%q, want exit %d and the engine's sentence", err, out, errb, exitcode.Conflict)
	}

	// With the address, register and add work, and ls shows the address and the grant.
	if out, errb, err := run("register", "env/facturas", "--env", "FACTURAS_TOKEN", "--host", listedSecretHost); err != nil || !strings.Contains(out, listedSecretHost) {
		t.Fatalf("register with --host: err=%v out=%q stderr=%q", err, out, errb)
	}
	if out, errb, err := run("add", "env/facturas", "--user", userID); err != nil {
		t.Fatalf("add after the address was registered: err=%v out=%q stderr=%q", err, out, errb)
	}
	rows := listed()
	if len(rows) != 1 || rows[0].Secret != "env/facturas" || rows[0].Host != listedSecretHost || len(rows[0].Grants) != 1 || rows[0].Grants[0].SubjectRef != userID {
		t.Fatalf("ls after register and add = %+v, want env/facturas at %s granted to %s", rows, listedSecretHost, userID)
	}
	for _, text := range []string{out, errb, fmt.Sprint(rows)} {
		if strings.Contains(text, listedSecretValue) {
			t.Fatal("a command printed the value")
		}
	}
}

// register with --value-file enters the secret in the organization's store and registers it,
// so a secret that agents use needs no console; registering again without the file keeps the
// value, and an empty file changes nothing.
func TestSecretGrantsRegisterEntersTheValue(t *testing.T) {
	secretGrantEdition(t, license.EditionEngineer)
	eng, creds := mcpSecretEngine(t)
	secretHostsWithoutTheNetwork(eng)
	raw, err := os.ReadFile(creds[3])
	if err != nil {
		t.Fatal(err)
	}
	elevateSession(t, eng, string(raw))
	tenant, err := model.ParseTenantID(creds[5])
	if err != nil {
		t.Fatal(err)
	}
	register := func(value string, args ...string) (string, error) {
		t.Helper()
		if value != "none" {
			file := filepath.Join(t.TempDir(), "value")
			if err := os.WriteFile(file, []byte(value), 0o600); err != nil {
				t.Fatal(err)
			}
			args = append(args, "--value-file", file)
		}
		out, errb, err := execSessionCLI(t, nil, append(append([]string{"secrets", "grants", "register", "env/facturas",
			"--env", "FACTURAS_TOKEN", "--host", listedSecretHost}, args...), creds...)...)
		if strings.Contains(out+errb+fmt.Sprint(err), listedSecretValue) {
			t.Fatal("the command printed the value")
		}
		return out + errb, err
	}
	stored := func() string {
		t.Helper()
		value, err := eng.secretStore.Resolve(t.Context(), tenant, "env/facturas")
		if err != nil {
			t.Fatalf("read the organization's secret: %v", err)
		}
		return string(value)
	}

	if out, err := register("\n"); exitcode.From(err) != exitcode.Usage {
		t.Fatalf("register with an empty file: err=%v out=%q, want exit %d", err, out, exitcode.Usage)
	}
	if out, err := register("none"); exitcode.From(err) != exitcode.Conflict {
		t.Fatalf("register before the value is entered: err=%v out=%q, want exit %d", err, out, exitcode.Conflict)
	}
	if out, err := register(listedSecretValue + "\n"); err != nil || !strings.Contains(out, "Registered env/facturas") {
		t.Fatalf("register with the value: err=%v out=%q", err, out)
	}
	if got := stored(); got != listedSecretValue {
		t.Fatal("the organization's store does not hold the value of the file")
	}
	if _, found, err := eng.secretStore.Get(t.Context(), auth.GlobalSecretScope, "env/facturas"); err != nil || found {
		t.Fatalf("the deployment's store holds env/facturas: found=%v err=%v", found, err)
	}
	if out, err := register("none"); err != nil || stored() != listedSecretValue {
		t.Fatalf("register again without the value: err=%v out=%q", err, out)
	}
}

// In the Community build the same commands answer the edition refusal, with its own exit code.
func TestSecretGrantsCLIAnswersTheEditionRefusalInCommunity(t *testing.T) {
	secretGrantEdition(t, "")
	eng, creds := mcpSecretEngine(t)
	secretHostsWithoutTheNetwork(eng)
	raw, err := os.ReadFile(creds[3])
	if err != nil {
		t.Fatal(err)
	}
	elevateSession(t, eng, string(raw))
	out, errb, err := execSessionCLI(t, nil, append([]string{"secrets", "grants", "register", "env/facturas", "--env", "FACTURAS_TOKEN", "--host", listedSecretHost}, creds...)...)
	if exitcode.From(err) != exitcode.Edition || !strings.Contains(err.Error()+errb, "Olivares AI Engineer") {
		t.Fatalf("register in Community: err=%v out=%q stderr=%q, want exit %d naming Olivares AI Engineer", err, out, errb, exitcode.Edition)
	}
}
