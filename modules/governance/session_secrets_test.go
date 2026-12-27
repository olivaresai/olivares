// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// A secret that agents use is granted to a person in Engineer and to a person, a group or a
// department in Business: who may use and reach which secrets is set by permissions and
// groups, and so is whether their agents may use them. A secret is registered with the one
// HTTPS address where it is used, and one with no address cannot be granted.

const secretsPath = govPath + "/session-secrets"

// secretHost is the address the fixtures register a secret with.
const secretHost = "https://facturas.example"

// secretFixture boots the module at edition ("" is the Community build) with an
// organization, its administrator and two people, Ivan and Luis.
type secretFixture struct {
	h          *harness
	tenant     model.TenantID
	root       string
	admin      string
	ivan, luis string // user ids
	ivanToken  string
	luisToken  string
}

func newSecretFixture(t *testing.T, edition string) secretFixture {
	t.Helper()
	return newSecretFixtureWith(t, edition, harnessOpts{})
}

// newSecretFixtureWith is newSecretFixture on the store opts names.
func newSecretFixtureWith(t *testing.T, edition string, opts harnessOpts) secretFixture {
	t.Helper()
	if edition != "" {
		opts.grantEdition = func() string { return edition }
	}
	h := newHarnessWith(t, opts)
	root := h.adminLogin()
	tenant := h.createOrg(root, "secret-grants")
	_, admin := h.roleUser(root, tenant, "marta@secret-grants.test", auth.RoleAdmin)
	f := secretFixture{h: h, tenant: tenant, root: root, admin: admin}
	f.ivan, f.ivanToken = h.roleUser(root, tenant, "ivan@secret-grants.test", auth.RoleViewer)
	f.luis, f.luisToken = h.roleUser(root, tenant, "luis@secret-grants.test", auth.RoleViewer)
	return f
}

func (f secretFixture) do(method, path, token string, body any) resp {
	f.h.t.Helper()
	return f.h.do(method, path, token, body, tenantHdr(f.tenant))
}

// register registers env/<name> with the variable env, at secretHost, and returns its id.
func (f secretFixture) register(name, env string) string {
	f.h.t.Helper()
	r := f.do("PUT", secretsPath, f.admin, map[string]any{"secret": "env/" + name, "env": env, "host": secretHost})
	if r.code != http.StatusOK {
		f.h.t.Fatalf("register env/%s = %d %s, want 200", name, r.code, r.raw)
	}
	if r.body["host"] != secretHost {
		f.h.t.Fatalf("register env/%s answers the address %v, want %s", name, r.body["host"], secretHost)
	}
	id, _ := r.body["id"].(string)
	if id == "" {
		f.h.t.Fatalf("register env/%s returned no id: %s", name, r.raw)
	}
	return id
}

func (f secretFixture) grant(id, kind, ref string) resp {
	f.h.t.Helper()
	return f.do("PUT", secretsPath+"/"+id+"/grants", f.admin, map[string]any{"subject_kind": kind, "subject_ref": ref})
}

// grantedTo asks what a launch of token's person would be handed, through the door the
// composition root wires: the server's authorizer.
func (f secretFixture) grantedTo(token string) []governance.SessionSecretGrant {
	f.h.t.Helper()
	authz := auth.NewAuthorizer(f.h.gov.RequestEvaluator(), auth.WithScopedGrants(f.h.gov.ScopedGrants()))
	door := func(ctx context.Context, q auth.Request) (bool, auth.DecisionExplanation) {
		decision, why := authz.AuthorizeExplanation(ctx, q)
		return decision.Allow, why
	}
	granted, err := f.h.gov.SessionSecretsGrantedTo(context.Background(), f.tenant, f.h.principalOf(token), door)
	if err != nil {
		f.h.t.Fatalf("SessionSecretsGrantedTo: %v", err)
	}
	return granted
}

func wantSecretEditionRefusal(t *testing.T, what string, r resp, edition, name, capability string) {
	t.Helper()
	e, _ := r.body["error"].(map[string]any)
	msg, _ := e["message"].(string)
	if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != edition || e["capability"] != capability ||
		!strings.HasSuffix(msg, " is part of Olivares AI "+name+".") {
		t.Errorf("%s = %d %s, want 403 edition_required naming Olivares AI %s, capability %s", what, r.code, r.raw, name, capability)
	}
}

// Engineer accepts a person; Business accepts a person, a group and a department; a group
// or a department answers the edition refusal in Engineer; every shape answers it in
// Community.
func TestSessionSecretGrantShapes(t *testing.T) {
	group := model.NewID().String()

	f := newSecretFixture(t, "")
	wantSecretEditionRefusal(t, "Community: register", f.do("PUT", secretsPath, f.admin, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": secretHost}),
		license.EditionEngineer, "Engineer", "session-secrets")
	for name, subject := range map[string][2]string{"a person": {"user", f.ivan}, "a group or a department": {"group", group}} {
		wantSecretEditionRefusal(t, "Community: grant to "+name, f.grant(model.NewID().String(), subject[0], subject[1]),
			license.EditionEngineer, "Engineer", "session-secrets")
	}

	f = newSecretFixture(t, license.EditionEngineer)
	id := f.register("facturas", "FACTURAS_TOKEN")
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Fatalf("Engineer: grant to a person = %d %s, want 200", r.code, r.raw)
	}
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Errorf("Engineer: the same grant again = %d %s, want 200 and no change", r.code, r.raw)
	}
	wantSecretEditionRefusal(t, "Engineer: grant to a group or a department", f.grant(id, "group", group),
		license.EditionBusiness, "Business", "session-secret-groups")
	if r := f.grant(id, "role", auth.RoleViewer); r.code != http.StatusBadRequest {
		t.Errorf("Engineer: grant to a role = %d %s, want 400", r.code, r.raw)
	}

	f = newSecretFixture(t, license.EditionBusiness)
	id = f.register("facturas", "FACTURAS_TOKEN")
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Errorf("Business: grant to a person = %d %s, want 200", r.code, r.raw)
	}
	// A grant names a group of the organization (TestSecretGrantRefusesASubjectOutsideTheOrganization).
	group = f.h.createGroup(f.h.principalOf(f.root), f.tenant, "Contabilidad", "", f.ivan).String()
	if r := f.grant(id, "group", group); r.code != http.StatusOK {
		t.Errorf("Business: grant to a group or a department = %d %s, want 200", r.code, r.raw)
	}
	if r := f.grant(id, "role", auth.RoleViewer); r.code != http.StatusBadRequest {
		t.Errorf("Business: grant to a role = %d %s, want 400", r.code, r.raw)
	}
}

// The grantee is handed the secret; another person is handed nothing, finds it in no list
// and gets 404 for its id, the same as an id that does not exist. No role opens it: the
// administrator who granted it and the organization's owner are handed nothing either.
func TestGrantedSecretReachesOnlyItsGrantee(t *testing.T) {
	f := newSecretFixture(t, license.EditionEngineer)
	id := f.register("facturas", "FACTURAS_TOKEN")
	if got := f.grantedTo(f.ivanToken); len(got) != 0 {
		t.Fatalf("before any grant Ivan is handed %+v, want nothing", got)
	}
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Fatalf("grant = %d %s", r.code, r.raw)
	}

	got := f.grantedTo(f.ivanToken)
	if len(got) != 1 || got[0] != (governance.SessionSecretGrant{ID: id, Secret: "env/facturas", Env: "FACTURAS_TOKEN", Host: secretHost}) {
		t.Fatalf("Ivan is handed %+v, want env/facturas as FACTURAS_TOKEN at %s through %s", got, secretHost, id)
	}
	for who, token := range map[string]string{"Luis": f.luisToken, "the administrator": f.admin, "the superadmin": f.root} {
		if got := f.grantedTo(token); len(got) != 0 {
			t.Errorf("%s is handed %+v, want nothing", who, got)
		}
	}

	// Ivan reads that it reaches him, and never who else it reaches.
	list := items(f.do("GET", secretsPath, f.ivanToken, nil))
	if len(list) != 1 {
		t.Fatalf("Ivan's list = %+v, want his one secret", list)
	}
	if row := list[0].(map[string]any); row["id"] != id || row["secret"] != "env/facturas" || row["env"] != "FACTURAS_TOKEN" ||
		row["host"] != secretHost || row["grants"] != nil {
		t.Errorf("Ivan's row = %+v, want the secret, its variable, its address and no grants", row)
	}
	if r := f.do("GET", secretsPath+"/"+id, f.ivanToken, nil); r.code != http.StatusOK || r.body["grants"] != nil {
		t.Errorf("Ivan reads his secret = %d %s, want 200 without grants", r.code, r.raw)
	}

	// Luis: no list, and the id answers as one that does not exist.
	if list := items(f.do("GET", secretsPath, f.luisToken, nil)); len(list) != 0 {
		t.Errorf("Luis's list = %+v, want empty", list)
	}
	missing := f.do("GET", secretsPath+"/"+model.NewID().String(), f.luisToken, nil)
	hidden := f.do("GET", secretsPath+"/"+id, f.luisToken, nil)
	if hidden.code != http.StatusNotFound || missing.code != http.StatusNotFound || fmt.Sprint(hidden.body["error"]) != fmt.Sprint(missing.body["error"]) {
		t.Errorf("Luis reads the secret's id = %d %s; an id that does not exist = %d %s; want the same 404", hidden.code, hidden.raw, missing.code, missing.raw)
	}
	// Luis may not grant it to himself, nor register one.
	for what, r := range map[string]resp{
		"grant":    f.do("PUT", secretsPath+"/"+id+"/grants", f.luisToken, map[string]any{"subject_kind": "user", "subject_ref": f.luis}),
		"register": f.do("PUT", secretsPath, f.luisToken, map[string]any{"secret": "env/other", "env": "OTHER", "host": secretHost}),
		"revoke":   f.do("DELETE", secretsPath+"/"+id+"/grants", f.luisToken, map[string]any{"subject_kind": "user", "subject_ref": f.ivan}),
		"remove":   f.do("DELETE", secretsPath+"/"+id, f.luisToken, nil),
	} {
		if r.code != http.StatusForbidden {
			t.Errorf("Luis's %s = %d %s, want 403", what, r.code, r.raw)
		}
	}

	// The administrator reads every secret with its grants, and never a value.
	admin := f.do("GET", secretsPath+"/"+id, f.admin, nil)
	grants, _ := admin.body["grants"].([]any)
	if admin.code != http.StatusOK || len(grants) != 1 || grants[0].(map[string]any)["subject_ref"] != f.ivan {
		t.Errorf("the administrator reads the secret = %d %s, want its one grant to Ivan", admin.code, admin.raw)
	}
	if strings.Contains(admin.raw, `"value"`) {
		t.Errorf("a secret's row carries a value field: %s", admin.raw)
	}
}

// In Business a grant to a group reaches its members, and only them. The same stored grant
// gives nothing on an Engineer server: what a higher edition stored is inert below it.
func TestSecretGrantedToAGroupReachesItsMembers(t *testing.T) {
	edition := license.EditionBusiness
	opts := harnessOpts{grantEdition: func() string { return edition }}
	h := newHarnessWith(t, opts)
	root := h.adminLogin()
	tenant := h.createOrg(root, "secret-groups")
	_, admin := h.roleUser(root, tenant, "marta@secret-groups.test", auth.RoleAdmin)
	ana, _ := h.roleUser(root, tenant, "ana@secret-groups.test", auth.RoleViewer)
	_, luisToken := h.roleUser(root, tenant, "luis@secret-groups.test", auth.RoleViewer)
	f := secretFixture{h: h, tenant: tenant, root: root, admin: admin}
	group := h.createGroup(h.principalOf(root), tenant, "Contabilidad", "contabilidad", ana)
	// A sign-in after the group was made carries it.
	anaToken := relogin(t, h, "ana@secret-groups.test")

	id := f.register("facturas", "FACTURAS_TOKEN")
	if r := f.grant(id, "group", group.String()); r.code != http.StatusOK {
		t.Fatalf("grant to the department = %d %s", r.code, r.raw)
	}
	if got := f.grantedTo(anaToken); len(got) != 1 || got[0].Secret != "env/facturas" {
		t.Fatalf("Ana, of the department, is handed %+v, want env/facturas", got)
	}
	if got := f.grantedTo(luisToken); len(got) != 0 {
		t.Errorf("Luis, outside the department, is handed %+v, want nothing", got)
	}

	below := func(token string) string {
		t.Helper()
		got, err := h.gov.SessionSecretsBelowTheirEdition(context.Background(), tenant, h.principalOf(token))
		if err != nil {
			t.Fatal(err)
		}
		parts := make([]string, 0, len(got))
		for _, s := range got {
			parts = append(parts, s.Secret+" from "+s.Edition)
		}
		return strings.Join(parts, ",")
	}
	if got := below(anaToken); got != "" {
		t.Errorf("at Business Ana's session says %q is missing, and it is given", got)
	}

	edition = license.EditionEngineer
	if got := f.grantedTo(anaToken); len(got) != 0 {
		t.Errorf("on an Engineer server the department's grant hands Ana %+v, want nothing", got)
	}
	if got, want := below(anaToken), "env/facturas from "+license.EditionBusiness; got != want {
		t.Errorf("on an Engineer server Ana's session can say %q, want %q", got, want)
	}
	if got := below(luisToken); got != "" {
		t.Errorf("Luis, outside the department, is told %q", got)
	}
	if r := f.do("GET", secretsPath+"/"+id, f.admin, nil); r.code != http.StatusOK || len(r.body["grants"].([]any)) != 1 {
		t.Errorf("on an Engineer server the stored grant is not listed: %d %s", r.code, r.raw)
	}
	if r := f.do("DELETE", secretsPath+"/"+id+"/grants", f.admin, map[string]any{"subject_kind": "group", "subject_ref": group.String()}); r.code != http.StatusNoContent {
		t.Errorf("on an Engineer server the stored grant cannot be removed: %d %s", r.code, r.raw)
	}

	edition = ""
	if got := f.grantedTo(anaToken); len(got) != 0 {
		t.Errorf("below Engineer a grant hands Ana %+v, want nothing", got)
	}
}

// relogin signs the person in again and returns the new session's token, stepped up.
func relogin(t *testing.T, h *harness, email string) string {
	t.Helper()
	r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "memberpass1"}, nil)
	if r.code != http.StatusOK {
		t.Fatalf("login %s = %d %s", email, r.code, r.raw)
	}
	token := r.body["token"].(string)
	h.stepUp(token)
	return token
}

// Removing the grant ends it for the next launch and tells the sessions module which secret
// lost a grant, once, after the change is stored; so does removing it through the generic
// grant route, and removing the registration.
func TestRevokedSecretGrantIsGoneAndAnnounced(t *testing.T) {
	var announced []string
	h := newHarnessWith(t, harnessOpts{
		grantEdition:  func() string { return license.EditionEngineer },
		sessionSecret: func(_ context.Context, _ model.TenantID, secret string) { announced = append(announced, secret) },
	})
	root := h.adminLogin()
	tenant := h.createOrg(root, "secret-revoke")
	_, admin := h.roleUser(root, tenant, "marta@secret-revoke.test", auth.RoleAdmin)
	ivan, ivanToken := h.roleUser(root, tenant, "ivan@secret-revoke.test", auth.RoleViewer)
	f := secretFixture{h: h, tenant: tenant, root: root, admin: admin, ivan: ivan, ivanToken: ivanToken}

	id := f.register("facturas", "FACTURAS_TOKEN")
	subject := map[string]any{"subject_kind": "user", "subject_ref": ivan}
	if r := f.grant(id, "user", ivan); r.code != http.StatusOK {
		t.Fatalf("grant = %d %s", r.code, r.raw)
	}
	if r := f.do("DELETE", secretsPath+"/"+id+"/grants", admin, subject); r.code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s, want 204", r.code, r.raw)
	}
	if got := f.grantedTo(ivanToken); len(got) != 0 {
		t.Errorf("after the revoke Ivan is handed %+v, want nothing", got)
	}
	if len(announced) != 1 || announced[0] != "env/facturas" {
		t.Errorf("the revoke announced %v, want env/facturas once", announced)
	}
	if r := f.do("DELETE", secretsPath+"/"+id+"/grants", admin, subject); r.code != http.StatusNotFound {
		t.Errorf("revoking what is not granted = %d %s, want 404", r.code, r.raw)
	}

	// Through the generic grant route: the grant's own id.
	if r := f.grant(id, "user", ivan); r.code != http.StatusOK {
		t.Fatalf("grant again = %d %s", r.code, r.raw)
	}
	var grantID string
	for _, row := range items(f.do("GET", govPath+"/rbac/grants", admin, nil)) {
		if g := row.(map[string]any); g["scope_ref"] == id {
			grantID, _ = g["id"].(string)
		}
	}
	if r := f.do("DELETE", govPath+"/rbac/grants/"+grantID, admin, nil); r.code != http.StatusNoContent {
		t.Fatalf("revoke through /rbac/grants/%s = %d %s, want 204", grantID, r.code, r.raw)
	}
	if len(announced) != 2 || len(f.grantedTo(ivanToken)) != 0 {
		t.Errorf("the generic revoke announced %v and left Ivan %+v, want two announcements and nothing", announced, f.grantedTo(ivanToken))
	}

	// With the registration: the grant goes with it.
	if r := f.grant(id, "user", ivan); r.code != http.StatusOK {
		t.Fatalf("grant a third time = %d %s", r.code, r.raw)
	}
	if r := f.do("DELETE", secretsPath+"/"+id, admin, nil); r.code != http.StatusNoContent {
		t.Fatalf("remove the registration = %d %s, want 204", r.code, r.raw)
	}
	if len(announced) != 3 || len(f.grantedTo(ivanToken)) != 0 {
		t.Errorf("removing the registration announced %v and left Ivan %+v", announced, f.grantedTo(ivanToken))
	}
	if r := f.do("GET", secretsPath+"/"+id, admin, nil); r.code != http.StatusNotFound {
		t.Errorf("the removed secret's id = %d %s, want 404", r.code, r.raw)
	}
	for _, row := range items(f.do("GET", govPath+"/rbac/grants", admin, nil)) {
		if row.(map[string]any)["scope_ref"] == id {
			t.Errorf("a grant outlived its secret's registration: %+v", row)
		}
	}

	// Each act is on the ledger with its secret and subject, and no entry carries a value.
	want := map[string]int{
		"governance.session_secret.register": 1, "governance.session_secret.grant": 3,
		"governance.session_secret.revoke": 2, "governance.session_secret.unregister": 1,
	}
	got := map[string]int{}
	for _, action := range h.auditActions(tenant) {
		if strings.HasPrefix(action, "governance.session_secret.") {
			got[action]++
		}
	}
	for action, n := range want {
		if got[action] != n {
			t.Errorf("ledger has %d %s entries, want %d (all: %v)", got[action], action, n, got)
		}
	}
}

// What is registered is a name, a variable and an address, checked where an administrator
// reads why.
func TestSessionSecretRegistrationIsChecked(t *testing.T) {
	f := newSecretFixture(t, license.EditionEngineer)
	for what, body := range map[string]map[string]any{
		"a vault item":          {"secret": "vault/" + f.ivan + "/bank", "env": "BANK", "host": secretHost},
		"an MCP credential":     {"secret": "mcp/github", "env": "GITHUB_TOKEN", "host": secretHost},
		"a managed credential":  {"secret": "credential/prod-db", "env": "PGPASSWORD", "host": secretHost},
		"a bare prefix":         {"secret": "env/", "env": "X", "host": secretHost},
		"no variable":           {"secret": "env/facturas", "env": "", "host": secretHost},
		"a variable with a dot": {"secret": "env/facturas", "env": "FACTURAS.TOKEN", "host": secretHost},
		"a value":               {"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": secretHost, "value": "s3cret-value-0123456789"},
	} {
		if r := f.do("PUT", secretsPath, f.admin, body); r.code != http.StatusBadRequest {
			t.Errorf("register %s = %d %s, want 400", what, r.code, r.raw)
		}
	}
	// An address is one HTTPS host, with a port or without: nothing else is one, and a
	// registration with none is refused with the sentence that says what one is.
	for what, host := range map[string]any{
		"with no address":            nil,
		"with an empty address":      "",
		"with a bare host name":      "facturas.example",
		"over plain HTTP":            "http://facturas.example",
		"with a path":                "https://facturas.example/api",
		"with a query":               "https://facturas.example?token=1",
		"with a user":                "https://marta@facturas.example",
		"with a port that is no one": "https://facturas.example:0",
		"with no host":               "https://",
	} {
		body := map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN"}
		if host != nil {
			body["host"] = host
		}
		r := f.do("PUT", secretsPath, f.admin, body)
		if r.code != http.StatusBadRequest || !strings.Contains(r.raw, "host must be the HTTPS address where the secret is used") {
			t.Errorf("register %s = %d %s, want 400 with the sentence that says what an address is", what, r.code, r.raw)
		}
	}
	// Registering again changes the variable and keeps the id and the grants.
	id := f.register("facturas", "FACTURAS_TOKEN")
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Fatalf("grant = %d %s", r.code, r.raw)
	}
	if again := f.register("facturas", "FACTURAS_API_TOKEN"); again != id {
		t.Errorf("registering again made a second secret %s beside %s", again, id)
	}
	if got := f.grantedTo(f.ivanToken); len(got) != 1 || got[0].Env != "FACTURAS_API_TOKEN" {
		t.Errorf("after the change Ivan is handed %+v, want the new variable", got)
	}
	// It changes the address too, stored as one spelling: lower case, no default port, no
	// trailing slash. Another port is kept.
	for given, stored := range map[string]string{
		"https://Facturas.Example:443/": "https://facturas.example",
		"https://facturas.example:8443": "https://facturas.example:8443",
	} {
		r := f.do("PUT", secretsPath, f.admin, map[string]any{"secret": "env/facturas", "env": "FACTURAS_API_TOKEN", "host": given})
		if r.code != http.StatusOK || r.body["id"] != id || r.body["host"] != stored {
			t.Errorf("registering again at %s = %d %s, want the same secret at %s", given, r.code, r.raw, stored)
		}
	}
	// One person never holds two secrets under one variable through their own grants.
	other := f.register("facturas-old", "FACTURAS_API_TOKEN")
	if r := f.grant(other, "user", f.ivan); r.code != http.StatusConflict {
		t.Errorf("a second secret with the same variable for the same person = %d %s, want 409", r.code, r.raw)
	}
	// The anchor is a row of the organization's own store and nothing else.
	var anchors int
	if err := f.h.st.View(context.Background(), f.tenant, func(sc store.Scope) error {
		rows, _, err := sc.Resources().List(context.Background(), model.Query{Limit: 100})
		for _, r := range rows {
			if strings.HasPrefix(r.URI, governance.SessionSecretURIPrefix) {
				anchors++
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if anchors != 2 {
		t.Errorf("the store holds %d secret anchors, want 2", anchors)
	}
}

// A secret with no address cannot be granted, and gives nothing: the server adds a granted
// secret at its address and nowhere else. The registration route refuses one, so this
// anchor is written beside it, as a row from another writer would be.
func TestSecretWithNoAddressCannotBeGranted(t *testing.T) {
	f := newSecretFixture(t, license.EditionEngineer)
	ctx := context.Background()
	var anchor model.ID
	if err := f.h.st.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		res, err := sc.Resources().Create(ctx, model.Resource{
			Name: "env/facturas", Kind: "folder", URI: governance.SessionSecretURIPrefix + "env/facturas",
			Metadata: map[string]any{"env": "FACTURAS_TOKEN"},
		})
		anchor = res.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	id := anchor.String()

	// An administrator reads it, with no address.
	if r := f.do("GET", secretsPath+"/"+id, f.admin, nil); r.code != http.StatusOK || r.body["host"] != "" {
		t.Fatalf("the administrator reads the secret = %d %s, want 200 with an empty address", r.code, r.raw)
	}
	r := f.grant(id, "user", f.ivan)
	if r.code != http.StatusConflict || !strings.Contains(r.raw, "env/facturas has no address, so it cannot be granted") {
		t.Fatalf("granting a secret with no address = %d %s, want 409 with one sentence", r.code, r.raw)
	}
	if got := f.grantedTo(f.ivanToken); len(got) != 0 {
		t.Fatalf("a secret with no address gives Ivan %+v, want nothing", got)
	}

	// Registered with its address, the same secret can be granted.
	if again := f.register("facturas", "FACTURAS_TOKEN"); again != id {
		t.Fatalf("registering it with an address made a second secret %s beside %s", again, id)
	}
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Fatalf("grant after the address was registered = %d %s, want 200", r.code, r.raw)
	}
	if got := f.grantedTo(f.ivanToken); len(got) != 1 || got[0].Secret != "env/facturas" {
		t.Fatalf("Ivan is given %+v, want env/facturas", got)
	}
}

// A person whose membership is confined to one department is handed a secret granted to them,
// lists it and reads it, as anyone the organization grants it to: the organization's secrets
// are the confinement's second exception, read only and only through a live grant. A person
// confined to another department, with no grant, is handed nothing, lists nothing and reads
// 404, and so is the first person for a secret nobody granted them.
func TestSecretGrantedToAPersonConfinedToAWorkspaceReachesThem(t *testing.T) {
	f := newSecretFixture(t, license.EditionEngineer)
	id := f.register("facturas", "FACTURAS_TOKEN")
	other := f.register("nominas", "NOMINAS_TOKEN")
	legal := f.h.createWorkspace(f.tenant, "legal")
	sales := f.h.createWorkspace(f.tenant, "sales")
	nora, token := f.h.confinedUser(f.root, f.tenant, "nora@secret-grants.test", auth.RoleViewer, legal)
	_, samToken := f.h.confinedUser(f.root, f.tenant, "sam@secret-grants.test", auth.RoleViewer, sales)
	if r := f.grant(id, "user", nora); r.code != http.StatusOK {
		t.Fatalf("grant to a confined person = %d %s", r.code, r.raw)
	}
	if got := f.grantedTo(token); len(got) != 1 || got[0].Secret != "env/facturas" {
		t.Fatalf("a person confined to Legal is handed %+v, want env/facturas", got)
	}
	if r := f.do("GET", secretsPath, token, nil); r.code != http.StatusOK || len(r.body["items"].([]any)) != 1 {
		t.Errorf("her list = %d %s, want env/facturas alone", r.code, r.raw)
	}
	if r := f.do("GET", secretsPath+"/"+id, token, nil); r.code != http.StatusOK || r.body["grants"] != nil {
		t.Errorf("her read of env/facturas = %d %s, want 200 without its grants", r.code, r.raw)
	}
	if r := f.do("GET", secretsPath+"/"+other, token, nil); r.code != http.StatusNotFound {
		t.Errorf("her read of env/nominas, granted to nobody = %d %s, want 404", r.code, r.raw)
	}
	if got := f.grantedTo(samToken); len(got) != 0 {
		t.Errorf("a person confined to Sales is handed %+v, want nothing", got)
	}
	if r := f.do("GET", secretsPath, samToken, nil); r.code != http.StatusOK || len(r.body["items"].([]any)) != 0 {
		t.Errorf("his list = %d %s, want nothing", r.code, r.raw)
	}
	for _, secret := range []string{id, other} {
		if r := f.do("GET", secretsPath+"/"+secret, samToken, nil); r.code != http.StatusNotFound {
			t.Errorf("his read of %s = %d %s, want 404", secret, r.code, r.raw)
		}
	}
}

// An administrator confined to one workspace does not register or grant the organization's
// secrets.
func TestConfinedAdministratorDoesNotGrantSecrets(t *testing.T) {
	f := newSecretFixture(t, license.EditionEngineer)
	id := f.register("facturas", "FACTURAS_TOKEN")
	ws := f.h.createWorkspace(f.tenant, "legal")
	_, confined := f.h.confinedUser(f.root, f.tenant, "boss@secret-grants.test", auth.RoleAdmin, ws)
	for what, r := range map[string]resp{
		"register": f.do("PUT", secretsPath, confined, map[string]any{"secret": "env/other", "env": "OTHER", "host": secretHost}),
		"grant":    f.do("PUT", secretsPath+"/"+id+"/grants", confined, map[string]any{"subject_kind": "user", "subject_ref": f.luis}),
	} {
		if r.code != http.StatusForbidden {
			t.Errorf("a confined administrator's %s = %d %s, want 403", what, r.code, r.raw)
		}
	}
	if list := items(f.do("GET", secretsPath, confined, nil)); len(list) != 0 {
		t.Errorf("a confined administrator lists %+v, want nothing", list)
	}
}

// confinedSecretProbeModule mounts a single read route so a test can invoke
// SessionSecretsGrantedTo with the real workspace-confined HTTP request context that
// POST /v1/m/sessions/runs passes on Business department launches.
type confinedSecretProbeModule struct {
	gov *governance.Module
}

func (p *confinedSecretProbeModule) APINamespace() string { return "secretprobe" }

func (p *confinedSecretProbeModule) Permissions() []auth.Permission {
	return []auth.Permission{"secretprobe:grant:read"}
}

func (p *confinedSecretProbeModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle(http.MethodGet, "/probe", "secretprobe:grant:read", func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		authz := auth.NewAuthorizer(p.gov.RequestEvaluator(), auth.WithScopedGrants(p.gov.ScopedGrants()))
		door := func(ctx context.Context, q auth.Request) (bool, auth.DecisionExplanation) {
			decision, why := authz.AuthorizeExplanation(ctx, q)
			return decision.Allow, why
		}
		granted, err := p.gov.SessionSecretsGrantedTo(r.Context(), mc.Tenant, mc.Principal, door)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		names := make([]string, 0, len(granted))
		for _, g := range granted {
			names = append(names, g.Secret)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"secrets": names})
	})
}

// Regression test: a person placed in a Business department launches a session
// inside a workspace-confined HTTP request context. SessionSecretsGrantedTo MUST lift its
// read of organization-level secret anchors to EngineAuthority so department-granted secrets
// are handed to the launch, while secrets granted to another department or nobody stay absent.
func TestSessionSecretsGrantedToUnderConfinedRequestContext(t *testing.T) {
	probe := &confinedSecretProbeModule{}
	h := newHarnessWith(t, harnessOpts{
		grantEdition: func() string { return license.EditionBusiness },
		extraModules: []api.Module{probe},
	})
	probe.gov = h.gov
	root := h.adminLogin()
	tenant := h.createOrg(root, "confined-dept-secret")
	_, admin := h.roleUser(root, tenant, "marta@confined-dept.test", auth.RoleAdmin)
	f := secretFixture{h: h, tenant: tenant, root: root, admin: admin}

	billing := f.register("billing", "BILLING_TOKEN")
	_ = f.register("payroll", "PAYROLL_TOKEN")

	finance := h.createWorkspace(tenant, "finance")
	sales := h.createWorkspace(tenant, "sales")
	_, samToken := h.confinedUser(root, tenant, "sam@confined-dept.test", auth.RoleViewer, finance)
	_, luisToken := h.confinedUser(root, tenant, "luis@confined-dept.test", auth.RoleViewer, sales)

	if r := f.grant(billing, "department", finance.String()); r.code != http.StatusOK {
		t.Fatalf("grant env/billing to finance department = %d %s", r.code, r.raw)
	}

	probeSecrets := func(token string) []string {
		t.Helper()
		r := f.do(http.MethodGet, "/v1/m/secretprobe/probe", token, nil)
		if r.code != http.StatusOK {
			t.Fatalf("GET /v1/m/secretprobe/probe = %d %s", r.code, r.raw)
		}
		raw, _ := r.body["secrets"].([]any)
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}

	if got := probeSecrets(samToken); !slices.Equal(got, []string{"env/billing"}) {
		t.Fatalf("confined department member inside HTTP request context received %v, want [env/billing]", got)
	}
	if got := probeSecrets(luisToken); len(got) != 0 {
		t.Fatalf("member of another department inside HTTP request context received %v, want none", got)
	}
}
