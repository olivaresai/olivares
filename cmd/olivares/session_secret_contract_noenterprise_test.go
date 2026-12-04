// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// The six routes of a secret that agents use, each with the permission it
// publishes. They are governance module routes, like the folder grant and the vault share:
// the stable contract pins core paths only (TestStableOpenAPIHasNoModuleRoutes), so this
// list is where they are pinned by name, beside the beta snapshot.

var sessionSecretRoutes = map[string]string{
	"GET /v1/m/governance/session-secrets":                "governance:session-secret:read",
	"PUT /v1/m/governance/session-secrets":                "governance:session-secret:admin",
	"GET /v1/m/governance/session-secrets/{id}":           "governance:session-secret:read",
	"DELETE /v1/m/governance/session-secrets/{id}":        "governance:session-secret:admin",
	"PUT /v1/m/governance/session-secrets/{id}/grants":    "governance:session-secret:admin",
	"DELETE /v1/m/governance/session-secrets/{id}/grants": "governance:session-secret:admin",
}

// communityRefusedSecretRoutes are the routes of sessionSecretRoutes that the Community
// build refuses (core/api edition_routes.go placedRoutes, "session-secrets" at Engineer):
// registering a secret for a grant and granting it, the grant path. The Community API
// documents and the clients generated from them leave them out; the engine's own document,
// which the licensed build publishes whole, keeps all six.
var communityRefusedSecretRoutes = map[string]bool{
	"PUT /v1/m/governance/session-secrets":             true,
	"PUT /v1/m/governance/session-secrets/{id}/grants": true,
}

// sessionSecretEngine boots the production engine at that edition.
func sessionSecretEngine(t *testing.T, edition string) (*harness, *engine) {
	t.Helper()
	secretGrantEdition(t, edition)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	dir := t.TempDir()
	eng, err := boot(ctx, bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "secrets.db"), DataDir: dir,
		Version: "secret-grants-test", Logger: discardLog(), NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	secretHostsWithoutTheNetwork(eng)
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
	return h, eng
}

// One contract on every door (GUARDRAILS check 17, ruling 31): the engine publishes the six
// operations with their permission, the SDKs and the CLI call those same operations, the
// Community build answers the same edition refusal on each write, and there is no gRPC door
// to a secret.
func TestSecretGrantRoutesAreOneContract(t *testing.T) {
	// REST: the engine's own document, and nothing else under the prefix.
	doc, err := moduleOpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(doc)
	var parsed struct {
		Paths map[string]map[string]struct {
			Permission string `json:"x-required-permission"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	published := map[string]string{}
	for path, ops := range parsed.Paths {
		if strings.HasPrefix(path, "/v1/m/governance/session-secrets") {
			for method, op := range ops {
				published[strings.ToUpper(method)+" "+path] = op.Permission
			}
		}
	}
	for route, permission := range sessionSecretRoutes {
		if published[route] != permission {
			t.Errorf("the engine publishes %s with permission %q, want %q", route, published[route], permission)
		}
	}
	for route := range published {
		if _, pinned := sessionSecretRoutes[route]; !pinned {
			t.Errorf("%s is served and not pinned here: add it to sessionSecretRoutes in the diff that adds it", route)
		}
	}

	// The SDKs are generated from the Community API documents, which describe only what the
	// Community build serves (api.CommunityPublishes). Registering and granting a secret is
	// the grant path, placed at Engineer, so the generated clients hold the four routes that
	// read and remove what is stored, and never the two writes the Community build refuses
	// below. The permission is the document's, pinned above; a generated client prints an
	// operation's description, and names the permission only where there is none.
	for route := range sessionSecretRoutes {
		method, path, _ := strings.Cut(route, " ")
		if want := !communityRefusedSecretRoutes[route]; api.CommunityPublishes(method, path) != want {
			t.Errorf("the Community documents publish %s = %v, want %v", route, !want, want)
		}
	}
	for _, sdk := range []string{"../../clients/go/operations.gen.go", "../../clients/typescript/src/operations.gen.ts"} {
		src, err := os.ReadFile(sdk)
		if err != nil {
			t.Fatal(err)
		}
		for route := range sessionSecretRoutes {
			method, path, _ := strings.Cut(route, " ")
			// "PUT /v1/m/governance/session-secrets" and not the start of a longer path.
			described := regexp.MustCompile(regexp.QuoteMeta(method+" "+path) + `([^/\w-]|$)`).MatchString(string(src))
			called := strings.Contains(string(src), `"`+method+`", "`+path+`"`)
			switch {
			case communityRefusedSecretRoutes[route] && (described || called):
				t.Errorf("%s has an operation for %s, which the Community build refuses (Engineer)", sdk, route)
			case !communityRefusedSecretRoutes[route] && (!described || !called):
				t.Errorf("%s has no operation for %s", sdk, route)
			}
		}
	}

	// The CLI: `olivares secrets grants` and its five commands, on the same path.
	if sessionSecretsPath != "/v1/m/governance/session-secrets" {
		t.Errorf("the CLI calls %s", sessionSecretsPath)
	}
	grants, _, err := newSecretsCmd().Find([]string{"grants"})
	if err != nil || grants.Name() != "grants" {
		t.Fatalf("olivares secrets has no grants command: %v", err)
	}
	have := map[string]bool{}
	for _, sub := range grants.Commands() {
		have[sub.Name()] = true
	}
	for _, name := range []string{"ls", "register", "add", "rm", "unregister"} {
		if !have[name] {
			t.Errorf("olivares secrets grants has no %s command", name)
		}
	}
	// The offline commands keep their names.
	for _, name := range []string{"ls", "put", "rotate", "rm"} {
		if sub, _, err := newSecretsCmd().Find([]string{name}); err != nil || sub.Name() != name {
			t.Errorf("olivares secrets lost its %s command", name)
		}
	}

	// gRPC: the ControlPlane service reaches no secret and no grant.
	for _, method := range apiv1.ControlPlane_ServiceDesc.Methods {
		if name := strings.ToLower(method.MethodName); strings.Contains(name, "secret") || strings.Contains(name, "grant") {
			t.Errorf("gRPC method %s reaches a secret or a grant: it needs the permission and the refusal of the REST route", method.MethodName)
		}
	}

	// Community: every write answers the edition refusal naming Engineer; what is stored
	// stays readable and removable.
	h, _ := sessionSecretEngine(t, "")
	missing := "/v1/m/governance/session-secrets/" + model.NewID().String()
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/v1/m/governance/session-secrets", map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": "https://facturas.example"}},
		{"PUT", missing + "/grants", map[string]any{"subject_kind": "user", "subject_ref": model.NewID().String()}},
		{"PUT", missing + "/grants", map[string]any{"subject_kind": "group", "subject_ref": model.NewID().String()}},
	} {
		code, raw := h.req(c.method, c.path, h.adminToken, h.tenantA, c.body)
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" ||
			refusal.Error.Capability != "session-secrets" || refusal.Error.Message != "Granting a secret that agents use is part of Olivares AI Engineer." {
			t.Errorf("%s %s in Community = %d %s; want 403 edition_required naming Engineer, capability session-secrets", c.method, c.path, code, raw)
		}
	}
	if code, raw := h.req("GET", "/v1/m/governance/session-secrets", h.adminToken, h.tenantA, nil); code != http.StatusOK {
		t.Errorf("the list in Community = %d %s, want 200", code, raw)
	}
	for _, path := range []string{missing, missing + "/grants"} {
		var body any
		if strings.HasSuffix(path, "/grants") {
			body = map[string]any{"subject_kind": "user", "subject_ref": model.NewID().String()}
		}
		if code, raw := h.req("DELETE", path, h.adminToken, h.tenantA, body); code != http.StatusNotFound {
			t.Errorf("removing what is not stored, in Community: DELETE %s = %d %s, want 404 and never the edition refusal", path, code, raw)
		}
	}
	// The placement the console reads names the capability once, at Engineer.
	if refusal := api.EditionRouteRefusal(license.EditionEngineer, "PUT", "/v1/m/governance/session-secrets/{id}/grants"); refusal != nil {
		t.Errorf("an Engineer server refuses the grant route: %v", refusal)
	}
}

// On the engine as the composition root wires it, at Engineer: an administrator enters the
// value, registers the secret with its address and grants it to a person; a launch of that
// person's is told of it and nobody else's is; a secret with no address is not registered;
// no answer carries the value; removing the grant ends it.
func TestGrantedSecretOnTheWiredEngine(t *testing.T) {
	h, eng := sessionSecretEngine(t, license.EditionEngineer)
	ctx := context.Background()
	tenant, err := model.ParseTenantID(h.tenantA)
	if err != nil {
		t.Fatal(err)
	}
	const value = "wired-engine-secret-value-0123456789"
	var answers []string
	call := func(method, path, token string, body any, want int) map[string]any {
		t.Helper()
		code, raw := h.req(method, path, token, h.tenantA, body)
		answers = append(answers, string(raw))
		if code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, code, raw, want)
		}
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out
	}

	call("PUT", "/v1/console/secrets?scope=tenant", h.adminToken, map[string]any{"name": "env/facturas", "value": value}, http.StatusOK)
	const host = "https://facturas.example"
	// A name with no value in the store is not a secret yet: it is not registered.
	call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": "env/absent", "env": "ABSENT_TOKEN", "host": host}, http.StatusConflict)
	// A reserved variable is refused where the administrator reads why.
	call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": "env/facturas", "env": "LD_PRELOAD", "host": host}, http.StatusBadRequest)
	// So is a secret with no address: there is nowhere the server could add it.
	call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN"}, http.StatusBadRequest)
	registered := call("PUT", "/v1/m/governance/session-secrets", h.adminToken, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": host}, http.StatusOK)
	id, _ := registered["id"].(string)
	if registered["host"] != host {
		t.Fatalf("the registration answers the address %v, want %s", registered["host"], host)
	}

	ivan := h.newUser("ivan@example.invalid", "secret-fixture-1234", h.tenantA, "editor")
	luis := h.newUser("luis@example.invalid", "secret-fixture-1234", h.tenantA, "viewer")
	principalOf := func(token string) (userID string, granted []string) {
		t.Helper()
		p, err := eng.authr.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		// The question a launch asks, on the dependencies boot wired into the sessions module.
		got, err := eng.sessionsMod.SecretGrants.GrantedTo(ctx, tenant, p)
		if err != nil {
			t.Fatalf("GrantedTo: %v", err)
		}
		for _, g := range got {
			granted = append(granted, g.Env+"<-"+g.Secret)
		}
		return p.UserID.String(), granted
	}
	ivanID, before := principalOf(ivan)
	if len(before) != 0 {
		t.Fatalf("before the grant Ivan's launch is told of %v", before)
	}
	subject := map[string]any{"subject_kind": "user", "subject_ref": ivanID}
	call("PUT", "/v1/m/governance/session-secrets/"+id+"/grants", h.adminToken, subject, http.StatusOK)
	// A group or a department is Olivares AI Business.
	code, raw := h.req("PUT", "/v1/m/governance/session-secrets/"+id+"/grants", h.adminToken, h.tenantA, map[string]any{"subject_kind": "group", "subject_ref": model.NewID().String()})
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Edition != "business" || refusal.Error.Capability != "session-secret-groups" ||
		refusal.Error.Message != "Granting a secret to a group or a department is part of Olivares AI Business." {
		t.Errorf("a grant to a group at Engineer = %d %s; want 403 edition_required naming Business", code, raw)
	}

	if _, got := principalOf(ivan); len(got) != 1 || got[0] != "FACTURAS_TOKEN<-env/facturas" {
		t.Fatalf("Ivan's launch is told of %v, want FACTURAS_TOKEN<-env/facturas", got)
	}
	if _, got := principalOf(luis); len(got) != 0 {
		t.Errorf("Luis's launch is told of %v, want nothing", got)
	}
	if _, got := principalOf(h.adminToken); len(got) != 0 {
		t.Errorf("the administrator's launch is told of %v, want nothing", got)
	}
	call("GET", "/v1/m/governance/session-secrets", ivan, nil, http.StatusOK)
	call("GET", "/v1/m/governance/session-secrets/"+id, luis, nil, http.StatusNotFound)
	call("GET", "/v1/m/governance/session-secrets/"+id, h.adminToken, nil, http.StatusOK)
	call("POST", "/v1/console/secrets/reveal?scope=tenant", h.adminToken, map[string]any{"name": "env/facturas"}, http.StatusForbidden)

	call("DELETE", "/v1/m/governance/session-secrets/"+id+"/grants", h.adminToken, subject, http.StatusNoContent)
	if _, got := principalOf(ivan); len(got) != 0 {
		t.Errorf("after the grant was removed Ivan's launch is told of %v", got)
	}
	for _, answer := range answers {
		if strings.Contains(answer, value) {
			t.Fatalf("an answer carries the value: %s", answer)
		}
	}
	// Each act is in the organization's record.
	actions := h.tenantLedgerActions(t, tenant)
	for _, action := range []string{"governance.session_secret.register", "governance.session_secret.grant", "governance.session_secret.revoke"} {
		if !actions[action] {
			t.Errorf("the record has no %s entry", action)
		}
	}
}
