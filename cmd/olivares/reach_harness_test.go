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
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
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

func reachRowNamed(rows []reachRowJSON, name string) (reachRowJSON, bool) {
	for _, row := range rows {
		if row.Name == name {
			return row, true
		}
	}
	return reachRowJSON{}, false
}

func reachRowNames(rows []reachRowJSON) []string {
	names := []string{}
	for _, row := range rows {
		names = append(names, row.Name)
	}
	sort.Strings(names)
	return names
}

type reachFolder struct{ ref, resource, path string } //nolint:unused // used by cmd/olivares/folder_grant_department_enterprise_test.go, cmd/olivares/reach_licensed_grants_enterprise_test.go (//go:build enterprise)

// reachFolder registers a folder of the organization.
func (d departmentEngine) reachFolder(admin, name, path string) reachFolder { //nolint:unused // used by cmd/olivares/folder_grant_department_enterprise_test.go, cmd/olivares/reach_licensed_grants_enterprise_test.go (//go:build enterprise)
	d.t.Helper()
	code, body, raw := d.as(admin, "POST", "/v1/m/sessions/workspaces", map[string]any{"root_path": path, "name": name})
	if code != http.StatusCreated {
		d.t.Fatalf("registering the folder %s = %d %s", name, code, raw)
	}
	return reachFolder{ref: body["workspace_ref"].(string), resource: body["resource_id"].(string), path: path}
}

// grantFolder grants a folder to a person or a group and returns the grant's id.
func (d departmentEngine) grantFolder(admin string, folder reachFolder, subjectKind string, subject model.ID, role string) string { //nolint:unused // used by cmd/olivares/folder_grant_department_enterprise_test.go, cmd/olivares/reach_licensed_grants_enterprise_test.go (//go:build enterprise)
	d.t.Helper()
	code, body, raw := d.as(admin, "POST", "/v1/m/governance/rbac/grants", map[string]any{
		"subject_kind": subjectKind, "subject_ref": subject.String(), "role": role, "scope_tree": "folder", "scope_ref": folder.resource,
	})
	id, _ := body["id"].(string)
	if code != http.StatusCreated || id == "" {
		d.t.Fatalf("granting the folder to the %s %s = %d %s", subjectKind, subject, code, raw)
	}
	return id
}

// reachMCP adds three enabled MCP servers through the command line, as an administrator
// does, and returns the command that runs `olivares mcp` against this engine: docs-search
// reaches every session (--reach everyone); ledger-tools and issue-tracker reach no session
// until a test gives them a target.
func (d departmentEngine) reachMCP(admin string) func(args ...string) string { //nolint:unused // used by cmd/olivares/reach_licensed_grants_enterprise_test.go (//go:build enterprise)
	d.t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		d.t.Skip("python3 is not installed")
	}
	script := filepath.Join(d.t.TempDir(), "hu_echo_mcp.py")
	if err := os.WriteFile(script, []byte(productMCPEchoServer), 0o600); err != nil {
		d.t.Fatal(err)
	}
	srv := httptest.NewServer(d.s.eng.api.Handler())
	d.t.Cleanup(srv.Close)
	cli := func(args ...string) string {
		d.t.Helper()
		full := append([]string{"mcp", args[0], "--server", srv.URL, "--token", admin, "--tenant", d.s.tenant}, args[1:]...)
		out, errb, err := execSessionCLI(d.t, nil, full...)
		if err != nil {
			d.t.Fatalf("olivares mcp %s: %v\n%s%s", strings.Join(args, " "), err, out, errb)
		}
		return out
	}
	cli("add", "docs-search", "--reach", auth.MCPReachEveryone, "--", python, "-u", script)
	for _, name := range []string{"ledger-tools", "issue-tracker"} {
		cli("add", name, "--", python, "-u", script)
	}
	for _, name := range []string{"docs-search", "ledger-tools", "issue-tracker"} {
		cli("enable", name, "--allow", "hu_echo")
	}
	return cli
}

func (d departmentEngine) fileReachGroup(t *testing.T, group model.ID) model.Workspace {
	t.Helper()
	var department model.Workspace
	if err := d.s.eng.store.View(t.Context(), d.tenant, func(sc store.Scope) (err error) {
		department, err = sc.DefaultWorkspace(t.Context())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.s.eng.store.AuthMutate(t.Context(), func(as store.AuthScope) error {
		g, err := as.Groups().Get(t.Context(), group)
		if err != nil {
			return err
		}
		g.WorkspaceID = department.ID
		_, err = as.Groups().Update(t.Context(), g)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return department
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

type reachFixture struct {
	d        departmentEngine
	p        mcpReachPeople
	admin    string
	secret   string
	resource string
	folder   string
}

func newReachFixture(t *testing.T, edition string) reachFixture {
	t.Helper()
	secretGrantEdition(t, edition)
	d := newDepartmentEngine(t)
	entitled(t) // folders, secrets and MCP servers are licensed in the Business build; after boot
	f := reachFixture{d: d, p: mcpReachPeople{d: d, profile: d.sharedProfile(d.s.home, "tools")}}
	f.admin = secretAdministrator(t, d.s.eng, func() string { return d.login(mcpReachAdmin) })
	f.secret = d.registeredSecret(f.admin)
	ws := d.s.do("POST", "/v1/m/sessions/workspaces", map[string]any{"root_path": t.TempDir(), "name": "facturas"}, http.StatusCreated)
	f.resource, _ = ws["resource_id"].(string)
	f.folder, _ = ws["workspace_ref"].(string)
	if f.resource == "" || f.folder == "" {
		t.Fatalf("the registered folder names no resource or workspace: %v", ws)
	}
	return f
}

// sessionOf signs the person in and starts a session of theirs that stays open until the test
// ends (mcpReachPeople.sessionOf).
func (f reachFixture) sessionOf(email string) string { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	return f.p.sessionOf(email)
}

// exchangeSignIn is how a member gets an API token of their own: their sign-in exchanged for a
// token that is theirs and no wider than their role (RFC 8693). Issuing an organization token
// takes token:write, which is an administrator's. The fixture asks the engine's authenticator
// for the exchange, not POST /v1/auth/token-exchange (which serves a person's own token for this
// server in every edition, EDITIONS.md I2): what these tests measure is what the token reaches
// before and after a removal, not how it was asked for.
func (f reachFixture) exchangeSignIn(signIn string) string { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	ctx := f.d.t.Context()
	member, err := f.d.s.eng.authr.Authenticate(ctx, signIn)
	if err != nil {
		f.d.t.Fatalf("the sign-in to exchange does not authenticate: %v", err)
	}
	result, err := f.d.s.eng.authr.ExchangeToken(ctx, member, auth.ExchangeRequest{
		SubjectToken: signIn, SubjectTokenType: auth.TokenTypeAccessToken, Scope: []string{auth.VerbWrite},
	})
	if err != nil || result.AccessToken == "" {
		f.d.t.Fatalf("exchanging the sign-in for a token: token=%t err=%v", result.AccessToken != "", err)
	}
	return result.AccessToken
}

// grant gives subject (a person or a group) the folder with role, and the secret.
func (f reachFixture) grant(kind string, subject model.ID, role string) { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	if code, _, raw := f.d.as(f.admin, "POST", "/v1/m/governance/rbac/grants", map[string]any{
		"subject_kind": kind, "subject_ref": subject.String(), "role": role, "scope_tree": "folder", "scope_ref": f.resource,
	}); code != http.StatusCreated {
		f.d.t.Fatalf("granting the folder to %s %s = %d %s", kind, subject, code, raw)
	}
	if code, _, raw := f.d.as(f.admin, "PUT", "/v1/m/governance/session-secrets/"+f.secret+"/grants", map[string]any{
		"subject_kind": kind, "subject_ref": subject.String(),
	}); code != http.StatusOK {
		f.d.t.Fatalf("granting the secret to %s %s = %d %s", kind, subject, code, raw)
	}
}

// readsFolder is the code a person's read of the folder's files answers. An editor reads the
// files of every folder through the role, so it tells only whether the person is let in at all.
func (f reachFixture) readsFolder(token string) int { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	code, _, _ := f.d.as(token, "GET", "/v1/m/sessions/workspaces/"+f.folder+"/files", nil)
	return code
}

// administersFolder is the code a person's read of the folder's project configuration answers:
// a use only the folder's administrators have, which an editor's role does not give, so only a
// grant of the admin role at the folder lets an editor in.
func (f reachFixture) administersFolder(token string) int { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	code, _, _ := f.d.as(token, "GET", "/v1/m/sessions/workspaces/"+f.folder+"/project-config", nil)
	return code
}

// runRow reads a session's stored row: a server administrator outside Business does not read
// another person's session through the API, and a removed person cannot.
func (f reachFixture) runRow(ref string) model.Record { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	var row model.Record
	if err := f.d.s.eng.store.View(f.d.t.Context(), f.d.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.run")
		if err != nil {
			return err
		}
		rows, _, err := repo.List(f.d.t.Context(), model.Query{Filters: []model.Filter{{Column: "run_ref", Op: model.OpEq, Value: ref}}, Limit: 1})
		if err != nil || len(rows) != 1 {
			return fmt.Errorf("the session %s is stored %d times: %v", ref, len(rows), err)
		}
		row = rows[0]
		return nil
	}); err != nil {
		f.d.t.Fatal(err)
	}
	return row
}

// run reads a session's state and the sentence it ended with.
func (f reachFixture) run(ref string) (state, reason string) { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	row := f.runRow(ref)
	return row.String("state"), row.String("reason")
}

// holdsTheSecret reports whether the session keeps the grant's binding for env/facturas.
func (f reachFixture) holdsTheSecret(ref string) bool { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	var refs []struct {
		Secret string `json:"secret"`
		Grant  string `json:"grant"`
	}
	if raw := f.runRow(ref).String("secret_env_names"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &refs); err != nil {
			f.d.t.Fatalf("the session's stored secret names do not read: %v", err)
		}
	}
	for _, r := range refs {
		if r.Secret == "env/facturas" && r.Grant != "" {
			return true
		}
	}
	return false
}

// refusals is the clock of one act (a removal, a person leaving a department): each refusal the
// test asserts after it is measured from the act, and the times are written together, one line
// each, when the test ends («the time from the act to each refusal is measured and
// written»). A refusal is either waited for (until) or asked once, at the next use (next).
type refusals struct { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	t     *testing.T
	act   string
	start time.Time
	times []string
}

// refusalsFrom starts the clock; call it right before the act.
func refusalsFrom(t *testing.T, act string) *refusals { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	t.Helper()
	r := &refusals{t: t, act: act, start: time.Now()}
	t.Cleanup(func() {
		t.Logf("act-to-refusal times after %s (%d measured):\n%s", r.act, len(r.times), strings.Join(r.times, "\n"))
	})
	return r
}

func (r *refusals) record(what string) { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	r.times = append(r.times, fmt.Sprintf("  %8s  %s", time.Since(r.start).Round(time.Millisecond), what))
}

// until waits up to a minute for done and records the time from the act.
func (r *refusals) until(what string, done func() bool) { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	r.t.Helper()
	for deadline := time.Now().Add(time.Minute); !done(); time.Sleep(25 * time.Millisecond) {
		if time.Now().After(deadline) {
			r.t.Fatalf("%s: not after a minute", what)
		}
	}
	r.record(what)
}

// next asks once: the refusal holds at the next use, and its time from the act is recorded.
// got says what answered instead when it does not.
func (r *refusals) next(what string, refused bool, got string) { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	r.t.Helper()
	if !refused {
		r.t.Errorf("%s: not at the next use, got %s", what, got)
		return
	}
	r.record(what)
}

// runRetirementPass runs the engine's retirement pass until nothing advances, past its backoff.
func (f reachFixture) runRetirementPass() { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	p := f.d.s.eng.retirementPump
	if p == nil {
		f.d.t.Fatal("the composition has no retirement pump")
	}
	for i := 0; i < 8; i++ {
		advancePumpClock(p)
		n, err := p.runOnce(context.Background())
		if err != nil {
			f.d.t.Fatalf("retirement pass: %v", err)
		}
		if n == 0 {
			return
		}
	}
}

// grantsNaming lists where a stored grant still names the person: the scoped grants, the
// secret's grants and the MCP servers' targets.
func (f reachFixture) grantsNaming(person model.ID) []string { //nolint:unused // used by cmd/olivares/offboarding_reach_enterprise_test.go (//go:build enterprise)
	f.d.t.Helper()
	var out []string
	code, _, raw := f.d.as(f.admin, "GET", "/v1/m/governance/rbac/grants", nil)
	if code != http.StatusOK {
		f.d.t.Fatalf("listing the grants = %d %s", code, raw)
	}
	if strings.Contains(raw, person.String()) {
		out = append(out, "a scoped grant")
	}
	if code, _, raw := f.d.as(f.admin, "GET", "/v1/m/governance/session-secrets/"+f.secret, nil); code != http.StatusOK {
		f.d.t.Fatalf("reading the secret = %d %s", code, raw)
	} else if strings.Contains(raw, person.String()) {
		out = append(out, "the secret's grants")
	}
	snapshot, err := auth.NewMCPGatewayStore(f.d.s.eng.store).Get(f.d.t.Context(), f.d.tenant)
	if err != nil {
		f.d.t.Fatal(err)
	}
	for _, server := range snapshot.Servers {
		if slices.Contains(server.Targets, auth.MCPGatewayTarget{Kind: auth.MCPTargetUser, ID: person.String()}) {
			out = append(out, "the targets of the MCP server "+server.Name)
		}
	}
	return out
}
