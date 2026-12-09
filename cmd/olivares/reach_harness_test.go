// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

// The harness of the reach, folder-grant and session-secret journeys, compiled by every
// build: the Community build's own tests ask it, and so do the licensed build's, which author
// folder grants (the Community build withholds grant authoring, so a test that authors one
// runs under the enterprise tag).

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sort"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

const reachRoute = "/v1/console/reach"

// The answer as a client reads it. The tests decode the engine's JSON, not its Go types, so
// they hold the published shape.
type reachThroughJSON struct {
	Kind    string `json:"kind"`
	GrantID string `json:"grant_id"`
	Ref     string `json:"ref"`
	Name    string `json:"name"`
}

type reachRowJSON struct {
	ID       string             `json:"id"`
	Name     string             `json:"name"`
	Label    string             `json:"label"`
	Access   string             `json:"access"`
	Tool     string             `json:"tool"`
	InEffect bool               `json:"in_effect"`
	Through  []reachThroughJSON `json:"through"`
}

type reachAnswerJSON struct {
	Subject struct {
		Kind  string `json:"kind"`
		Ref   string `json:"ref"`
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"subject"`
	Departments []reachRowJSON `json:"departments"`
	Folders     []reachRowJSON `json:"folders"`
	Providers   []reachRowJSON `json:"providers"`
	Secrets     []reachRowJSON `json:"secrets"`
	MCPServers  []reachRowJSON `json:"mcp_servers"`
	Connections []reachRowJSON `json:"connections"`
	Vaults      []reachRowJSON `json:"vaults"`
	Closed      []struct {
		List    string `json:"list"`
		Edition string `json:"edition"`
	} `json:"closed"`
}

// reach asks the read as token and returns the status, the decoded answer and the raw body.
func (d departmentEngine) reach(token, kind, ref string) (int, reachAnswerJSON, string) {
	d.t.Helper()
	query := url.Values{"subject_kind": {kind}, "subject_ref": {ref}}
	code, _, raw := d.as(token, "GET", reachRoute+"?"+query.Encode(), nil)
	var answer reachAnswerJSON
	if code == http.StatusOK {
		if err := json.Unmarshal([]byte(raw), &answer); err != nil {
			d.t.Fatalf("the reach answer is not the published shape: %v\n%s", err, raw)
		}
	}
	return code, answer, raw
}

// reachOf is reach for a person, which must answer 200.
func (d departmentEngine) reachOf(token string, person model.ID) (reachAnswerJSON, string) {
	d.t.Helper()
	code, answer, raw := d.reach(token, "user", person.String())
	if code != http.StatusOK {
		d.t.Fatalf("the reach of %s = %d %s, want 200", person, code, raw)
	}
	return answer, raw
}

func reachRowNames(rows []reachRowJSON) []string {
	names := []string{}
	for _, row := range rows {
		names = append(names, row.Name)
	}
	sort.Strings(names)
	return names
}

// Even a person's own administrative inventory requires permission to read people.
func (d departmentEngine) requireSelfReachConcealed(token string, id model.ID) {
	d.t.Helper()
	code, _, raw := d.reach(token, "user", id.String())
	other, _, absent := d.reach(token, "user", model.NewID().String())
	if code != http.StatusNotFound || other != http.StatusNotFound || raw != absent {
		d.t.Fatalf("self reach = %d %s, missing subject = %d %s; want identical concealed refusals", code, raw, other, absent)
	}
}

// secretGrantEdition sets, until the test ends and before its engine boots, the edition's
// values a build sets for secrets that agents use: the route gate, the edition the grant
// authors at and, in a build that asks it, whether the organization's providers are granted
// (EDITIONS.md P11 and P12: at Business, not at Engineer). edition "" is the Community build
// as it ships.
func secretGrantEdition(t *testing.T, edition string) {
	t.Helper()
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	if edition != "" {
		thisEdition.routeGate = func(method, pattern string) error { return api.EditionRouteRefusal(edition, method, pattern) }
		thisEdition.grantEdition = func() string { return edition }
		if thisEdition.providersGranted != nil {
			granted := license.EditionCovers(edition, license.EditionBusiness)
			thisEdition.providersGranted = func() bool { return granted }
		}
	}
}

// secretHostsWithoutTheNetwork resolves the names the tests register a secret at without
// the network, as the server's resolver would: onthisserver.example is this server,
// mistyped.example does not exist, and every other name is another host.
func secretHostsWithoutTheNetwork(eng *engine) {
	eng.sessionsMod.UseSecretHostLookup(func(_ context.Context, host string) ([]net.IP, error) {
		switch host {
		case "onthisserver.example":
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		case "mistyped.example":
			return nil, errors.New("no such host")
		}
		return []net.IP{net.ParseIP("93.184.216.40")}, nil
	})
}

const (
	listedSecretValue = "listed-secret-fixture-value-0123456789"
	listedSecretHost  = "https://facturas.example"
)

// secretAdministrator signs the engine's first person in again and takes the administrative
// step-up: the session these tests enter, register and grant a secret with.
func secretAdministrator(t *testing.T, eng *engine, login func() string) string {
	t.Helper()
	token := login()
	elevateSession(t, eng, token)
	return token
}

func elevateSession(t *testing.T, eng *engine, token string) {
	t.Helper()
	p, err := eng.authr.Authenticate(t.Context(), token)
	if err != nil {
		t.Fatalf("authenticate for step-up: %v", err)
	}
	if _, err := eng.authr.ElevateSession(t.Context(), p, "webauthn", auth.AAL3); err != nil {
		t.Fatalf("elevate session: %v", err)
	}
}

// registeredSecret enters env/facturas in the organization's store and registers it with its
// variable and its address. It returns the secret's id.
func (d departmentEngine) registeredSecret(admin string) string {
	d.t.Helper()
	secretHostsWithoutTheNetwork(d.s.eng)
	if code, _, raw := d.as(admin, "PUT", "/v1/console/secrets?scope=tenant", map[string]any{"name": "env/facturas", "value": listedSecretValue}); code != http.StatusOK {
		d.t.Fatalf("entering the secret = %d %s", code, raw)
	}
	code, body, raw := d.as(admin, "PUT", "/v1/m/governance/session-secrets", map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": listedSecretHost})
	id, _ := body["id"].(string)
	if code != http.StatusOK || id == "" {
		d.t.Fatalf("registering the secret = %d %s", code, raw)
	}
	return id
}

func (d departmentEngine) grantSecret(admin, id string, person model.ID) {
	d.t.Helper()
	code, _, raw := d.as(admin, "PUT", "/v1/m/governance/session-secrets/"+id+"/grants", map[string]any{"subject_kind": "user", "subject_ref": person.String()})
	if code != http.StatusOK {
		d.t.Fatalf("granting the secret to %s = %d %s", person, code, raw)
	}
}

// personWithRole creates a person of the organization with that role and signs them in.
func (d departmentEngine) personWithRole(name, role string) (model.ID, string) {
	d.t.Helper()
	email := name + "@example.invalid"
	out := d.s.do("POST", "/v1/users", map[string]any{"email": email, "password": departmentPassword, "tenant": d.s.tenant, "role": role}, http.StatusCreated)
	return model.ID(out["id"].(string)), d.login(email)
}
