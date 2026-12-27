// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// Part B, on the engine as the composition root wires it. What a use of a granted
// secret asks at every request is two questions of the server: whether the grant still
// covers the person (the governance module's grants and the server's authorizer), and the
// value the sealed store holds now. This file holds both on the wired engine, with the
// address rule the registration reads, and measures what the two cost.

// doorEngine is the production engine at Engineer with env/facturas entered, and the names
// of its fixtures resolved without the network: facturas.example is another host, and
// onthisserver.example resolves to this server.

func doorEngine(t *testing.T, edition string) (*harness, *engine, model.TenantID, doorCall) {
	t.Helper()
	h, eng := sessionSecretEngine(t, edition)
	return doorFixture(t, h, eng)
}

// doorCall is a request of the fixture's organization that must answer want.
type doorCall func(method, path, token string, body any, want int) map[string]any

// doorEnginePostgres is doorEngine on a PostgreSQL database of its own, with the
// application, owner and administration roles a served installation is given: the sealed
// store, the grants and the people are read and written there.
func doorEnginePostgres(t *testing.T, edition string) (*harness, *engine, model.TenantID, doorCall) {
	t.Helper()
	secretGrantEdition(t, edition)
	pg := enginetest.IsolatedPostgresSplitOwner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	eng, err := boot(ctx, bootConfig{
		Engine: "postgres", DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, DataDir: t.TempDir(),
		Version: "secret-door-test", Logger: discardLog(), NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("boot on PostgreSQL: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "marta@example.invalid", "secret-fixture-1234"); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(ctx, "marta@example.invalid", "secret-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, h: eng.api.Handler(), authr: eng.authr, st: eng.store, adminToken: token,
		tenantA: createOrganizationFixture(t, eng.store, "Secrets", "secrets").TenantID.String()}
	h.stepUp(token)
	return doorFixture(t, h, eng)
}

// onEachDoorBackend runs a test of the store and grant paths on SQLite and, where the run
// has a PostgreSQL server, on PostgreSQL.
func onEachDoorBackend(t *testing.T, edition string, run func(t *testing.T, h *harness, eng *engine, tenant model.TenantID, call doorCall)) {
	t.Run("sqlite", func(t *testing.T) {
		h, eng, tenant, call := doorEngine(t, edition)
		run(t, h, eng, tenant, call)
	})
	t.Run("postgres", func(t *testing.T) {
		if !enginetest.PostgresAvailable(t) {
			t.Skipf("%s unset: PostgreSQL not exercised in this run", enginetest.EnvSuperuserDSN)
		}
		h, eng, tenant, call := doorEnginePostgres(t, edition)
		run(t, h, eng, tenant, call)
	})
}
func doorFixture(t *testing.T, h *harness, eng *engine) (*harness, *engine, model.TenantID, doorCall) {
	t.Helper()
	tenant, err := model.ParseTenantID(h.tenantA)
	if err != nil {
		t.Fatal(err)
	}
	secretHostsWithoutTheNetwork(eng)
	call := func(method, path, token string, body any, want int) map[string]any {
		t.Helper()
		code, raw := h.req(method, path, token, h.tenantA, body)
		if code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, code, raw, want)
		}
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	return h, eng, tenant, call
}

const doorSecretValue = "wired-door-secret-value-0123456789"

// The registration reads the rule the server applies when a session starts: an address
// that resolves to this server is refused, and what a launch and each use are told carries
// the address as it is registered now.
func TestGrantedSecretCarriesItsAddressOnTheWiredEngine(t *testing.T) {
	onEachDoorBackend(t, license.EditionEngineer, grantedSecretCarriesItsAddress)
}
func grantedSecretCarriesItsAddress(t *testing.T, h *harness, eng *engine, tenant model.TenantID, call doorCall) {
	ctx := context.Background()
	call("PUT", "/v1/console/secrets?scope=tenant", h.adminToken, map[string]any{"name": "env/facturas", "value": doorSecretValue}, http.StatusOK)
	register := func(host string, want int) map[string]any {
		t.Helper()
		return call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": host}, want)
	}
	for _, host := range []string{"https://onthisserver.example", "https://127.0.0.1:8443", "https://localhost", "https://169.254.169.254"} {
		code, raw := h.req("PUT", "/v1/m/governance/session-secrets", h.adminToken, h.tenantA, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": host})
		if code != http.StatusBadRequest || !strings.Contains(string(raw), "runs on another host than this server") {
			t.Errorf("registering %s = %d %s, want 400 with the reason", host, code, raw)
		}
	}
	registered := register("https://facturas.example", http.StatusOK)
	id, _ := registered["id"].(string)

	ivan := h.newUser("ivan@example.invalid", "secret-fixture-1234", h.tenantA, "editor")
	person, err := eng.authr.Authenticate(ctx, ivan)
	if err != nil {
		t.Fatal(err)
	}
	call("PUT", "/v1/m/governance/session-secrets/"+id+"/grants", h.adminToken, map[string]any{"subject_kind": "user", "subject_ref": person.UserID.String()}, http.StatusOK)
	told := func() string {
		t.Helper()
		got, err := eng.sessionsMod.SecretGrants.GrantedTo(ctx, tenant, person)
		if err != nil {
			t.Fatalf("GrantedTo: %v", err)
		}
		parts := make([]string, 0, len(got))
		for _, g := range got {
			parts = append(parts, g.Env+"<-"+g.Secret+" at "+g.Host)
		}
		return strings.Join(parts, ",")
	}
	if got := told(); got != "FACTURAS_TOKEN<-env/facturas at https://facturas.example" {
		t.Fatalf("Ivan's launch is told %q, want the secret with its address", got)
	}
	register("https://facturas.example:8443", http.StatusOK)
	if got := told(); got != "FACTURAS_TOKEN<-env/facturas at https://facturas.example:8443" {
		t.Fatalf("after the address changed Ivan's launch is told %q, want the new address", got)
	}
	// The value a use opens is the one the store holds now: replaced in one place.
	value, err := eng.sessionsMod.ProviderVault.Open(ctx, tenant, "env/facturas")
	if err != nil || string(value) != doorSecretValue {
		t.Fatalf("the store opens %d bytes (%v), want the value as entered", len(value), err)
	}
	const replaced = "wired-door-secret-REPLACED-9876543210"
	call("PUT", "/v1/console/secrets?scope=tenant", h.adminToken, map[string]any{"name": "env/facturas", "value": replaced}, http.StatusOK)
	if value, err = eng.sessionsMod.ProviderVault.Open(ctx, tenant, "env/facturas"); err != nil || string(value) != replaced {
		t.Fatalf("after the secret was replaced the store opens %d bytes (%v), want the new value", len(value), err)
	}
}

// Below Olivares AI Engineer a grant gives nothing, so no session
// holds a stand-in, no use exists and no entry of one is written. A grant an Engineer
// server stored is told to nobody's launch on a Community build.
func TestGrantGivesNoUseBelowEngineer(t *testing.T) {
	// The edition the server runs at, set before the engine boots and read at each
	// question: Engineer first, then the build with no license.
	secretGrantEdition(t, license.EditionEngineer)
	edition := license.EditionEngineer
	thisEdition.grantEdition = func() string { return edition }
	h, eng, tenant, call := doorEngine(t, "")
	ctx := context.Background()
	call("PUT", "/v1/console/secrets?scope=tenant", h.adminToken, map[string]any{"name": "env/facturas", "value": doorSecretValue}, http.StatusOK)
	registered := call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": "https://facturas.example"}, http.StatusOK)
	id, _ := registered["id"].(string)
	ivan := h.newUser("ivan@example.invalid", "secret-fixture-1234", h.tenantA, "editor")
	person, err := eng.authr.Authenticate(ctx, ivan)
	if err != nil {
		t.Fatal(err)
	}
	call("PUT", "/v1/m/governance/session-secrets/"+id+"/grants", h.adminToken, map[string]any{"subject_kind": "user", "subject_ref": person.UserID.String()}, http.StatusOK)
	if got, err := eng.sessionsMod.SecretGrants.GrantedTo(ctx, tenant, person); err != nil || len(got) != 1 {
		t.Fatalf("at Engineer Ivan's launch is told %+v (%v), want the secret", got, err)
	}
	// The same stored grant, on the build with no license.
	edition = license.EditionCommunity
	if got, err := eng.sessionsMod.SecretGrants.GrantedTo(ctx, tenant, person); err != nil || len(got) != 0 {
		t.Fatalf("below Engineer Ivan's launch is told %+v (%v), want nothing: no stand-in, no use, no entry", got, err)
	}
	// The run can say so: the stored grant is named with the edition that gives it, to its
	// person alone, and to nobody once the edition is back.
	below, ok := eng.sessionsMod.SecretGrants.(sessions.SessionSecretGrantsBelowEdition)
	if !ok {
		t.Fatal("the wired grants do not answer what an edition leaves out")
	}
	named := func(user model.ID) string {
		t.Helper()
		got, err := below.GrantedBelowEdition(ctx, tenant, user)
		if err != nil {
			t.Fatal(err)
		}
		parts := make([]string, 0, len(got))
		for _, s := range got {
			parts = append(parts, s.Env+"<-"+s.Secret+" at "+s.Host+" from "+s.Edition)
		}
		return strings.Join(parts, ",")
	}
	if got, want := named(person.UserID), "FACTURAS_TOKEN<-env/facturas at https://facturas.example from "+license.EditionEngineer; got != want {
		t.Fatalf("below Engineer Ivan's session can say %q, want %q", got, want)
	}
	luis, err := eng.authr.Authenticate(ctx, h.newUser("luis@example.invalid", "secret-fixture-1234", h.tenantA, "editor"))
	if err != nil {
		t.Fatal(err)
	}
	if got := named(luis.UserID); got != "" {
		t.Fatalf("a person with no grant is told %q", got)
	}
	edition = license.EditionEngineer
	if got := named(person.UserID); got != "" {
		t.Fatalf("at Engineer Ivan's session says %q is missing, and it is given", got)
	}
}

// percentile is the value at p (0..1) of sorted.
func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[min(len(sorted)-1, int(float64(len(sorted))*p))]
}

// What asking at every request costs (the owner's condition on part B: no cache, and the
// measured cost in the pull request). One use asks the grants of the person and opens the
// value; this measures both together, on the wired engine with SQLite, with 20 secrets
// registered and granted to 40 people. It asserts only that each answer is right: the
// numbers are read from the log, and a cache is a separate proposal.
func TestMeasureGrantedSecretUseOnTheWiredEngine(t *testing.T) {
	if testing.Short() {
		t.Skip("a measurement")
	}
	onEachDoorBackend(t, license.EditionEngineer, measureGrantedSecretUse)
}
func measureGrantedSecretUse(t *testing.T, h *harness, eng *engine, tenant model.TenantID, call doorCall) {
	ctx := context.Background()
	const secrets, people, uses = 20, 40, 2000
	ids := make([]string, secrets)
	for i := range ids {
		name := fmt.Sprintf("env/service-%02d", i)
		call("PUT", "/v1/console/secrets?scope=tenant", h.adminToken, map[string]any{"name": name, "value": fmt.Sprintf("%s-%02d", doorSecretValue, i)}, http.StatusOK)
		out := call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": name, "env": fmt.Sprintf("SERVICE_%02d_TOKEN", i), "host": fmt.Sprintf("https://service-%02d.example", i)}, http.StatusOK)
		ids[i], _ = out["id"].(string)
	}
	var person auth.Principal
	for i := 0; i < people; i++ {
		token := h.newUser(fmt.Sprintf("person-%02d@example.invalid", i), "secret-fixture-1234", h.tenantA, "editor")
		p, err := eng.authr.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		// Each person is granted two of the secrets.
		for _, id := range []string{ids[i%secrets], ids[(i+7)%secrets]} {
			call("PUT", "/v1/m/governance/session-secrets/"+id+"/grants", h.adminToken, map[string]any{"subject_kind": "user", "subject_ref": p.UserID.String()}, http.StatusOK)
		}
		if i == 0 {
			person = p
		}
	}
	const secret = "env/service-00"
	asks, opens, both := make([]time.Duration, 0, uses), make([]time.Duration, 0, uses), make([]time.Duration, 0, uses)
	for i := 0; i < uses; i++ {
		start := time.Now()
		granted, err := eng.sessionsMod.SecretGrants.GrantedTo(ctx, tenant, person)
		asked := time.Now()
		if err != nil || len(granted) != 2 {
			t.Fatalf("use %d: the person is told %+v (%v), want their two secrets", i, granted, err)
		}
		value, err := eng.sessionsMod.ProviderVault.Open(ctx, tenant, secret)
		done := time.Now()
		if err != nil || string(value) != doorSecretValue+"-00" {
			t.Fatalf("use %d: the store opens %d bytes (%v)", i, len(value), err)
		}
		asks, opens, both = append(asks, asked.Sub(start)), append(opens, done.Sub(asked)), append(both, done.Sub(start))
	}
	for _, series := range [][]time.Duration{asks, opens, both} {
		slices.Sort(series)
	}
	t.Logf("measured over %d uses on the wired engine (%s, %d secrets, %d people, 2 grants each): the grant question, asked of the launch's principal and of the person as the server knows them now, median %s p99 %s; opening the value median %s p99 %s; both, as one use asks them, median %s p99 %s",
		uses, t.Name(), secrets, people, percentile(asks, 0.5), percentile(asks, 0.99), percentile(opens, 0.5), percentile(opens, 0.99), percentile(both, 0.5), percentile(both, 0.99))
}

// A person who mistypes the address learns it when they type it, not when someone else
// starts a session: the registration refuses a name that does not resolve from the server.
// It gives one answer for a name that does not exist and for one that exists and is not a
// place a secret may be used at (this server, loopback, a link-local address, a metadata
// service), so the answer says nothing about which names exist on the server's network.
// Nothing is stored for a refused address.
func TestAnAddressThatDoesNotResolveIsRefusedWhereItIsRegistered(t *testing.T) {
	onEachDoorBackend(t, license.EditionEngineer, func(t *testing.T, h *harness, _ *engine, _ model.TenantID, call doorCall) {
		anAddressThatDoesNotResolveIsRefused(t, h, call)
	})
}
func anAddressThatDoesNotResolveIsRefused(t *testing.T, h *harness, call doorCall) {
	call("PUT", "/v1/console/secrets?scope=tenant", h.adminToken, map[string]any{"name": "env/facturas", "value": doorSecretValue}, http.StatusOK)
	answer := func(address string) string {
		t.Helper()
		code, raw := h.req("PUT", "/v1/m/governance/session-secrets", h.adminToken, h.tenantA, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": address})
		if code != http.StatusBadRequest {
			t.Fatalf("registering %s = %d %s, want 400", address, code, raw)
		}
		return strings.ReplaceAll(string(raw), address, "<address>")
	}
	mistyped := answer("https://mistyped.example")
	for _, address := range []string{"https://onthisserver.example", "https://localhost", "https://127.0.0.1:8443", "https://169.254.169.254"} {
		if got := answer(address); got != mistyped {
			t.Errorf("registering %s answers\n%s\nand a name that does not exist answers\n%s\nwant one answer", address, got, mistyped)
		}
	}
	if !strings.Contains(mistyped, "does not resolve from this server to an address a secret may be used at") || !strings.Contains(mistyped, "Check the name") {
		t.Errorf("the answer is %s, want the sentence that says what to check", mistyped)
	}
	list := call("GET", "/v1/m/governance/session-secrets", h.adminToken, nil, http.StatusOK)
	if items, _ := list["items"].([]any); len(items) != 0 {
		t.Fatalf("a refused registration is stored: %v", list)
	}
	// Typed right, it is registered.
	call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": "https://facturas.example"}, http.StatusOK)
}

// removeFromGroup removes person from group in the store, as a directory sync that no longer
// lists them does.
func removeFromGroup(t *testing.T, eng *engine, group, person model.ID) {
	t.Helper()
	ctx := context.Background()
	if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, err := as.GroupMembers().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "group_id", Op: model.OpEq, Value: group.String()}, {Column: "user_id", Op: model.OpEq, Value: person.String()},
		}})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return fmt.Errorf("%d membership rows of the person in the group, want 1", len(rows))
		}
		return as.GroupMembers().Delete(ctx, rows[0].ID)
	}); err != nil {
		t.Fatal(err)
	}
}

// What ends a use, for a grant made to a group (Olivares AI Business): the person leaving
// the group, and the person's account being disabled. A session keeps the principal its
// launch carried, whose groups are those of that sign-in; each use asks the grant of the
// person as the server knows them now, so the next use after the removal is given nothing,
// with the session still open and nothing told to it.
func TestAPersonWhoLeavesAGroupIsRefusedAtTheNextUse(t *testing.T) {
	onEachDoorBackend(t, license.EditionBusiness, aPersonWhoLeavesAGroupIsRefused)
}
func aPersonWhoLeavesAGroupIsRefused(t *testing.T, h *harness, eng *engine, tenant model.TenantID, call doorCall) {
	ctx := context.Background()
	call("PUT", "/v1/console/secrets?scope=tenant", h.adminToken, map[string]any{"name": "env/facturas", "value": doorSecretValue}, http.StatusOK)
	registered := call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": "https://facturas.example"}, http.StatusOK)
	id, _ := registered["id"].(string)

	first := h.newUser("ana@example.invalid", "secret-fixture-1234", h.tenantA, "editor")
	before, err := eng.authr.Authenticate(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	group := authtest.Group(t, eng.store, tenant, "Contabilidad", "", before.UserID).Group.ID
	call("PUT", "/v1/m/governance/session-secrets/"+id+"/grants", h.adminToken, map[string]any{"subject_kind": "group", "subject_ref": group.String()}, http.StatusOK)
	// A sign-in after the group was made carries it: this is the principal a launch keeps.
	token, _, err := eng.authr.Login(ctx, "ana@example.invalid", "secret-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	launcher, err := eng.authr.Authenticate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	told := func() int {
		t.Helper()
		got, err := eng.sessionsMod.SecretGrants.GrantedTo(ctx, tenant, launcher)
		if err != nil {
			t.Fatalf("GrantedTo: %v", err)
		}
		// The question a resume by another person asks of this launcher's account, with no
		// sign-in of theirs: it gives the same answer at every step.
		byAccount, ok := eng.sessionsMod.SecretGrants.(sessions.SessionSecretGrantsOfAccount)
		if !ok {
			t.Fatal("the wired grants do not answer the question of a launcher's account")
		}
		ofAccount, err := byAccount.GrantedToAccount(ctx, tenant, launcher.UserID)
		if err != nil {
			t.Fatalf("GrantedToAccount: %v", err)
		}
		if len(ofAccount) != len(got) {
			t.Fatalf("the launcher's account is told %d secrets where the launch's principal is told %d", len(ofAccount), len(got))
		}
		return len(got)
	}
	if told() != 1 {
		t.Fatalf("a member of the group is told %d secrets, want the one granted to the group", told())
	}

	removeFromGroup(t, eng, group, launcher.UserID)
	if n := told(); n != 0 {
		t.Fatalf("after the person left the group, the next use is told %d secrets with the principal the launch kept, want none", n)
	}
	// Back in the group, the same session is served again with nothing changed in it.
	if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.GroupMembers().Create(ctx, model.UserGroupMember{GroupID: group, UserID: launcher.UserID})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := told(); n != 1 {
		t.Fatalf("back in the group, the next use is told %d secrets, want 1", n)
	}
	// The account disabled, as a directory leaves it: nothing.
	if err := authtest.WriteUser(ctx, eng.store, launcher.UserID, func(u *model.User) { u.Status = model.StatusInactive }); err != nil {
		t.Fatal(err)
	}
	if n := told(); n != 0 {
		t.Fatalf("after the account was disabled, the next use is told %d secrets, want none", n)
	}
}

// What a grant gives a session is never more than its launch's own principal reached
// (Olivares AI Business). Ana signed in while in no group; she then joins Contabilidad, and
// the secret is granted to it. The principal her launch kept is asked with today's groups
// too, and the person as the server knows her now is in the group, but the principal as it
// was made reached no such grant, so that session is given nothing. A sign-in after she
// joined carries the group, and a launch with it is given the secret.
func TestAGroupJoinedAfterTheLaunchGivesTheLaunchNothing(t *testing.T) {
	onEachDoorBackend(t, license.EditionBusiness, aGroupJoinedAfterTheLaunchGivesNothing)
}
func aGroupJoinedAfterTheLaunchGivesNothing(t *testing.T, h *harness, eng *engine, tenant model.TenantID, call doorCall) {
	ctx := context.Background()
	call("PUT", "/v1/console/secrets?scope=tenant", h.adminToken, map[string]any{"name": "env/facturas", "value": doorSecretValue}, http.StatusOK)
	registered := call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": "https://facturas.example"}, http.StatusOK)
	id, _ := registered["id"].(string)

	// The principal a launch keeps: Ana's sign-in, made while she was in no group.
	h.newUser("ana@example.invalid", "secret-fixture-1234", h.tenantA, "editor")
	signIn := func() auth.Principal {
		t.Helper()
		token, _, err := eng.authr.Login(ctx, "ana@example.invalid", "secret-fixture-1234", "fixture")
		if err != nil {
			t.Fatal(err)
		}
		p, err := eng.authr.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	launcher := signIn()
	group := authtest.Group(t, eng.store, tenant, "Contabilidad", "", launcher.UserID).Group.ID
	call("PUT", "/v1/m/governance/session-secrets/"+id+"/grants", h.adminToken, map[string]any{"subject_kind": "group", "subject_ref": group.String()}, http.StatusOK)

	got, err := eng.sessionsMod.SecretGrants.GrantedTo(ctx, tenant, launcher)
	if err != nil {
		t.Fatalf("GrantedTo: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("a launch made before Ana joined the group is given %d secrets through it, want none: its principal as made reached no such grant", len(got))
	}

	// A sign-in after she joined carries the group: a launch with it is given the secret.
	if got, err := eng.sessionsMod.SecretGrants.GrantedTo(ctx, tenant, signIn()); err != nil || len(got) != 1 {
		t.Fatalf("a launch made after Ana joined the group is given %d secrets (%v), want the one granted to the group", len(got), err)
	}
}

// Registered, then the grant removed: a start of that person that names the secret is
// refused with the sentence a secret that does not exist answers, and a start that names
// nothing holds none. The registration told the administrator about the address; the
// session's start judges again, because the grant can end between the two.
func TestAStartThatNamesASecretAfterItsGrantWasRemovedIsRefused(t *testing.T) {
	secretGrantEdition(t, license.EditionEngineer)
	d := newDepartmentEngine(t)
	stub := "#!/usr/bin/env python3\nimport json, sys\n" + claudeStandInTurns +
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
	d.grantSecret(admin, id, ivanID)
	start := func(names ...string) (int, map[string]any, string) {
		t.Helper()
		body := map[string]any{"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": profile}
		var named []map[string]any
		for _, name := range names {
			named = append(named, map[string]any{"env": "FACTURAS_TOKEN", "secret": name})
		}
		if named != nil {
			body["secret_env"] = named
		}
		code, out, raw := d.as(ivan, "POST", "/v1/m/sessions/runs", body)
		if ref, _ := out["run_ref"].(string); ref != "" {
			t.Cleanup(func() { d.as(ivan, "POST", "/v1/m/sessions/runs/"+ref+"/stop", map[string]any{}) })
		}
		return code, out, raw
	}
	// While the grant stands, a start that names the secret keeps the grant's binding.
	if code, out, raw := start("env/facturas"); code != http.StatusCreated || out["secret_grants"] == nil {
		t.Fatalf("a start that names a granted secret = %d %s, want 201 with the grant's binding", code, raw)
	}
	if code, _, raw := d.as(admin, "DELETE", "/v1/m/governance/session-secrets/"+id+"/grants", map[string]any{"subject_kind": "user", "subject_ref": ivanID.String()}); code != http.StatusNoContent {
		t.Fatalf("removing the grant = %d %s", code, raw)
	}
	code, out, refused := start("env/facturas")
	absentCode, absentOut, absent := start("env/does-not-exist")
	if code != http.StatusForbidden || absentCode != http.StatusForbidden || out["error"] == nil || fmt.Sprint(out["error"]) != fmt.Sprint(absentOut["error"]) {
		t.Fatalf("after the grant was removed, a start that names the secret = %d %s; one that names a secret that does not exist = %d %s; want the same 403 with its sentence", code, refused, absentCode, absent)
	}
	if !strings.Contains(refused, "needs tenant administration") {
		t.Fatalf("the refusal is %s, want its sentence", refused)
	}
	if code, out, raw := start(); code != http.StatusCreated || out["secret_grants"] != nil || out["secret_grant_notice"] != nil {
		t.Fatalf("after the grant was removed, a start that names nothing = %d %s, want 201 with no binding and no sentence", code, raw)
	}
}
