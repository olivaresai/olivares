// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Who may use and reach which secrets is set by permissions and groups, and so is whether
// their agents may use them, so that no secret sits on disk or in a hidden folder and
// Olivares AI manages them. A value the server holds for a grant never enters a
// session. A launch of the person a secret was granted to keeps a binding for it, with the
// grant; no child's environment holds the value, in any form. Nobody else's launch keeps
// one. The sessions of this file run on Claude Code's own sign-in, with its inference carried by
// this engine's gateway: such a session is held to no host behind the session proxy, and
// with a granted secret to deliver it holds a stand-in (session_secret_door_own_login_test.go); a
// session the proxy cannot cover (a container held to no host, launchUnproxied) keeps the binding,
// nothing is opened or delivered, and the run says in one sentence what to use instead.
// session_secret_door_test.go holds the sessions on a provider the administrators added.

// grantedCanary is the value of the granted secret: wherever it shows up, in any form, a
// test fails. Only an administrator's own attach of the same secret hands it over.
const grantedCanary = "fct_LEAKCANARY_granted_secret_0123456789"

// valueForms are the spellings of value a search looks for: as it is, JSON-escaped,
// URL-encoded, and in standard and URL-safe base64 at the three positions its first byte
// can take inside longer base64 text (scripts/secret-search).
func valueForms(value string) []string {
	escaped, _ := json.Marshal(value)
	forms := []string{value, string(escaped[1 : len(escaped)-1]), url.QueryEscape(value), url.PathEscape(value)}
	for lead := 0; lead < 3; lead++ {
		raw := append(make([]byte, lead), value...)
		for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
			// The characters that hold bits of the value only: after the ones the bytes
			// before it reach into, before the one a byte after it would share.
			forms = append(forms, enc.EncodeToString(raw)[(lead*8+5)/6:len(raw)*8/6])
		}
	}
	slices.Sort(forms)
	return slices.Compact(forms)
}

// holdsValue reports the form of value that text carries, or "".
func holdsValue(text, value string) string {
	for _, form := range valueForms(value) {
		if strings.Contains(text, form) {
			return form
		}
	}
	return ""
}

// watchedVault is the sealed store with a record of every name it was asked to open.
type watchedVault struct {
	*fakeVault
	mu     sync.Mutex
	opened []string
}

func (v *watchedVault) Open(ctx context.Context, tenant model.TenantID, locator string) ([]byte, error) {
	v.mu.Lock()
	v.opened = append(v.opened, locator)
	v.mu.Unlock()
	return v.fakeVault.Open(ctx, tenant, locator)
}

func (v *watchedVault) openedNames() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.opened)
}

var facturas = GrantedSecret{ID: "0190aaaa-0000-7000-8000-00000000f001", Secret: "env/facturas", Env: "FACTURAS_TOKEN", Host: "https://facturas.lab.example"}

// facturasAddress is where the name in the secret's address resolves: a host that is not
// this server.
var facturasAddress = net.ParseIP("93.184.216.40")

// fakeSecretGrants is the grants port: what each person is granted now.
type fakeSecretGrants struct {
	mu  sync.Mutex
	by  map[model.ID][]GrantedSecret
	err error
	// below is what each person was granted and the running edition does not give.
	below map[model.ID][]SecretBelowEdition
}

func (g *fakeSecretGrants) GrantedBelowEdition(_ context.Context, _ model.TenantID, user model.ID) ([]SecretBelowEdition, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]SecretBelowEdition(nil), g.below[user]...), nil
}

// licenseEnds leaves p's grants stored and gives p nothing through them, as a server whose
// license ended does; licenseReturns undoes it.
func (g *fakeSecretGrants) licenseEnds(p auth.Principal) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.below = map[model.ID][]SecretBelowEdition{}
	for _, s := range g.by[p.UserID] {
		g.below[p.UserID] = append(g.below[p.UserID], SecretBelowEdition{GrantedSecret: s, Edition: license.EditionEngineer})
	}
	g.by[p.UserID] = nil
}

func (g *fakeSecretGrants) licenseReturns(p auth.Principal) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.below[p.UserID] {
		g.by[p.UserID] = append(g.by[p.UserID], s.GrantedSecret)
	}
	g.below = nil
}

func (g *fakeSecretGrants) GrantedTo(_ context.Context, _ model.TenantID, p auth.Principal) ([]GrantedSecret, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err != nil {
		return nil, g.err
	}
	return append([]GrantedSecret(nil), g.by[p.UserID]...), nil
}

// GrantedToAccount is the question of a launcher's account: what its user was granted.
func (g *fakeSecretGrants) GrantedToAccount(_ context.Context, _ model.TenantID, user model.ID) ([]GrantedSecret, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err != nil {
		return nil, g.err
	}
	return append([]GrantedSecret(nil), g.by[user]...), nil
}

func (g *fakeSecretGrants) set(p auth.Principal, secrets ...GrantedSecret) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.by[p.UserID] = secrets
}

type grantHarness struct {
	m          *Module
	st         store.Store
	tenant     model.TenantID
	fr         *fakeRunner
	vault      *fakeVault
	watched    *watchedVault
	grants     *fakeSecretGrants
	ivan, luis auth.Principal
}

// newGrantHarness is a server where env/facturas holds grantedCanary and is granted to
// Ivan. Luis was granted nothing. Neither is an administrator. A session there has no
// session proxy in its path: Claude Code on its own sign-in whose inference this
// engine's gateway carries keeps this server's network (a session on the tool's own
// sign-in alone is held to its vendor's hosts behind its proxy).
func newGrantHarness(t *testing.T, dsn string) grantHarness {
	t.Helper()
	return newGrantHarnessWith(t, dsn, WithInferenceBaseURL("http://127.0.0.1:9/"))
}

// newGrantHarnessWith is newGrantHarness with the engine's own options instead of the gateway.
func newGrantHarnessWith(t *testing.T, dsn string, opts ...Option) grantHarness {
	t.Helper()
	h := grantHarness{
		fr: &fakeRunner{}, vault: newFakeVault(), grants: &fakeSecretGrants{by: map[model.ID][]GrantedSecret{}},
		ivan: auth.Principal{Kind: auth.KindUser, UserID: model.NewID()},
		luis: auth.Principal{Kind: auth.KindUser, UserID: model.NewID()},
	}
	h.watched = &watchedVault{fakeVault: h.vault}
	h.m, h.st, h.tenant, _ = newRuntimeHarnessAt(t, dsn, append([]Option{WithRunner(h.fr), WithCredentialSource(staticCred()),
		WithProviderSecretVault(h.watched), WithSessionSecretGrants(h.grants)}, opts...)...)
	h.vault.values[h.tenant.String()+"|env/facturas"] = grantedCanary
	h.vault.values[h.tenant.String()+"|env/github"] = secretCanary
	h.grants.set(h.ivan, facturas)
	h.m.UseSecretHostLookup(func(context.Context, string) ([]net.IP, error) { return []net.IP{facturasAddress}, nil })
	return h
}

// launchAs is a launch by a person who is not an administrator and names what refs name.
func (h grantHarness) launchAs(p auth.Principal, refs ...SecretEnvRef) CreateRunParams {
	return CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
		Actor: p.Actor(), ActorKind: p.ActorKind(), SecretEnv: refs,
		asks: h.asksOf(p, false),
	}
}

// launchUnproxied is launchAs for a session the session proxy cannot cover: a container held
// to no host, which keeps its runtime's own network (childNetworkPolicy). Every native launch,
// Claude Code's Remote Control among them, is behind the session proxy. A granted
// secret is withheld there with a sentence, and nothing is opened.
func (h grantHarness) launchUnproxied(p auth.Principal, refs ...SecretEnvRef) CreateRunParams {
	launch := h.launchAs(p, refs...)
	launch.Isolation, launch.Name = IsolationContainer, "container"
	return launch
}

func (h grantHarness) asksOf(p auth.Principal, administrator bool) callerAsks {
	return callerAsks{
		secretEnv: func() bool { return administrator }, attachesSecrets: func() bool { return administrator },
		grantedSecrets: h.m.askGrantedSecrets(h.tenant, p), person: auth.PersonRefOf(p),
		belowEdition: h.m.askSecretsBelowEdition(h.tenant, p),
		secretStepUp: stepUpMet.secretStepUp,
	}
}

// childHolds reports where the last child's launch carries value, in any form: a variable
// of its environment, its program, its folder or an argument. "" when nowhere.
func (h grantHarness) childHolds(value string) string {
	spec := h.fr.lastSpec()
	for _, e := range spec.Env {
		if form := holdsValue(e.Name+"="+e.Value, value); form != "" {
			return "the variable " + e.Name + " (as " + form + ")"
		}
	}
	for _, where := range append([]string{spec.Program, spec.Dir}, spec.Args...) {
		if form := holdsValue(where, value); form != "" {
			return where
		}
	}
	return ""
}

// facturasBinding is the binding a run keeps for the grant on Ivan, under variable, in a
// session whose requests do not pass through the server: kept, and not delivered.
func facturasBinding(variable string) []SecretEnvRef {
	return []SecretEnvRef{{Env: variable, Secret: "env/facturas", Grant: facturas.ID, Host: facturas.Host, Withheld: secretWithheldNoProxy}}
}

func (h grantHarness) launched() int {
	h.fr.mu.Lock()
	defer h.fr.mu.Unlock()
	return len(h.fr.specs)
}

// keepForSecretSearch writes what the engine stored or answered for the run under the
// directory OLIVARES_SECRET_SEARCH_DIR names, when it is set: the verifier's search (CS-03,
// scripts/secret-search) then reads that directory and the database beside it.
func keepForSecretSearch(t *testing.T, name string, v any) {
	t.Helper()
	dir := os.Getenv("OLIVARES_SECRET_SEARCH_DIR")
	if dir == "" {
		return
	}
	raw, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A person who is not an administrator starts a session, and a secret they were granted is
// not in it: the child's environment holds the stored value in no form (as it is, in
// base64, URL-encoded), and neither do argv, the folder, the run row, the API answer or the
// ledger. In a session the session proxy cannot cover (launchUnproxied) no value is opened and
// no variable is set: the run keeps the binding with its grant and says in one sentence that
// granted secrets are not available in this kind of session, and what to use instead. A resume
// does the same.
func TestGrantedSecretValueNeverReachesTheSession(t *testing.T) {
	ctx := context.Background()
	dsn := ":memory:"
	if dir := os.Getenv("OLIVARES_SECRET_SEARCH_DIR"); dir != "" {
		dsn = filepath.Join(dir, "engine.db")
	}
	h := newGrantHarness(t, dsn)

	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchUnproxied(h.ivan))
	if err != nil {
		t.Fatalf("a launch by the person the secret was granted to: %v", err)
	}
	if where := h.childHolds(grantedCanary); where != "" {
		t.Fatalf("the granted secret's value reached the child: %s", where)
	}
	if _, has := specEnvValue(h.fr.lastSpec(), "FACTURAS_TOKEN"); has {
		t.Fatal("the child's environment holds the granted secret's variable in a session whose requests do not pass through the server")
	}
	if opened := h.watched.openedNames(); slices.Contains(opened, "env/facturas") {
		t.Fatalf("the launch opened the granted secret's value: %v", opened)
	}
	if len(dto.SecretEnv) != 0 || !reflect.DeepEqual(dto.SecretGrants, facturasBinding("FACTURAS_TOKEN")) {
		t.Fatalf("the run names secret_env %+v and secret_grants %+v, want no secret_env and the grant's binding", dto.SecretEnv, dto.SecretGrants)
	}
	if !strings.Contains(dto.SecretGrantNotice, "env/facturas") ||
		!strings.Contains(dto.SecretGrantNotice, "not available in this kind of session") ||
		!strings.Contains(dto.SecretGrantNotice, "start a session on a provider your administrators added") ||
		strings.Contains(dto.SecretGrantNotice, ". ") {
		t.Fatalf("the run says %q, want one sentence that names env/facturas, says it is not available in this kind of session and what to use instead", dto.SecretGrantNotice)
	}
	rec, err := h.m.loadRun(ctx, h.tenant, dto.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	events := runEventDetails(t, h.m, h.tenant, dto.RunRef)
	if !strings.Contains(strings.Join(events, "\n"), "secret_grants FACTURAS_TOKEN<-env/facturas via grant "+facturas.ID+" (not delivered: the session's requests do not pass through this server)") {
		t.Fatalf("the ledger does not record the grant the run was started under, and why nothing was delivered:\n%s", strings.Join(events, "\n"))
	}
	launched := h.fr.lastSpec()

	// A resume asks again and hands nothing over either.
	if _, err := h.m.stopRun(ctx, h.tenant, dto.RunRef, h.ivan.Actor(), h.ivan.ActorKind()); err != nil {
		t.Fatal(err)
	}
	resumed, err := h.m.resumeRunAsCaller(ctx, h.tenant, dto.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false))
	if err != nil {
		t.Fatalf("resuming the session: %v", err)
	}
	if where := h.childHolds(grantedCanary); where != "" {
		t.Fatalf("the granted secret's value reached the resumed child: %s", where)
	}
	if opened := h.watched.openedNames(); slices.Contains(opened, "env/facturas") {
		t.Fatalf("the resume opened the granted secret's value: %v", opened)
	}
	if len(resumed.SecretEnv) != 0 || !reflect.DeepEqual(resumed.SecretGrants, facturasBinding("FACTURAS_TOKEN")) {
		t.Fatalf("the resumed run names secret_env %+v and secret_grants %+v, want the grant's binding alone", resumed.SecretEnv, resumed.SecretGrants)
	}

	// Everything the engine stored, answered or gave either child, searched for every form.
	respawned := h.fr.lastSpec()
	stored := map[string]any{"run": dto, "resumed": resumed, "row": rec, "events": runEventDetails(t, h.m, h.tenant, dto.RunRef),
		"launched":  map[string]any{"program": launched.Program, "dir": launched.Dir, "args": launched.Args, "env": launched.Env},
		"respawned": map[string]any{"program": respawned.Program, "dir": respawned.Dir, "args": respawned.Args, "env": respawned.Env}}
	raw, _ := json.Marshal(stored)
	if form := holdsValue(string(raw), grantedCanary); form != "" {
		t.Fatalf("what the engine stored, answered or gave the child carries the value (as %s):\n%s", form, raw)
	}
	keepForSecretSearch(t, "granted-secret-run", stored)
}

// The search of this file finds a value in each form it names, so that finding none means
// none (GUARDRAILS check 7).
func TestGrantedSecretSearchFindsEachForm(t *testing.T) {
	plain := "token=" + grantedCanary
	for name, text := range map[string]string{
		"as it is":              plain,
		"standard base64":       base64.StdEncoding.EncodeToString([]byte(grantedCanary)),
		"base64 after one byte": base64.StdEncoding.EncodeToString([]byte("x" + grantedCanary + "yz")),
		"base64 after two":      base64.URLEncoding.EncodeToString([]byte("xy" + grantedCanary + "z")),
		"URL-encoded":           url.QueryEscape("a b=" + grantedCanary + "&c"),
	} {
		if holdsValue(text, grantedCanary) == "" {
			t.Errorf("the search misses the value %s: %s", name, text)
		}
	}
	if form := holdsValue("FACTURAS_TOKEN<-env/facturas via grant "+facturas.ID, grantedCanary); form != "" {
		t.Errorf("the search finds the value where only names are (as %s)", form)
	}
}

// What a launch names itself stays as the launch set it. An administrator's own attach of a
// secret stays an attach, as in 0.9, also when the secret is granted to them. A person who
// is not one and names a secret they were granted gets the grant's binding and no value.
// Two granted secrets under one variable refuse the launch by name.
func TestGrantedSecretBindingRules(t *testing.T) {
	ctx := context.Background()
	h := newGrantHarness(t, ":memory:")

	// An administrator who was also granted the secret names another under its variable. Each
	// session an administrator attaches a secret to here runs on a profile of its own: the
	// sessions of this test run side by side and are handed different values.
	p := h.launchAs(h.ivan, SecretEnvRef{Env: "FACTURAS_TOKEN", Secret: "env/github"})
	p.asks, p.ProviderProfileRef = h.asksOf(h.ivan, true), ownRuntimeTestProfileRef(t, h.m, h.tenant)
	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, p)
	if err != nil {
		t.Fatalf("a launch that names the variable itself: %v", err)
	}
	if got, _ := specEnvValue(h.fr.lastSpec(), "FACTURAS_TOKEN"); got != secretCanary {
		t.Fatalf("FACTURAS_TOKEN = %q, want the secret the launch named", got)
	}
	if len(dto.SecretGrants) != 0 {
		t.Fatalf("the launch named the variable itself, and the run keeps %+v for the grant", dto.SecretGrants)
	}

	// The same administrator attaches the granted secret by name: it is their own attach,
	// with the value in the session by their own act, and not the grant's binding.
	attach := []SecretEnvRef{{Env: "FACTURAS_TOKEN", Secret: "env/facturas"}}
	p = h.launchAs(h.ivan, attach...)
	p.asks, p.ProviderProfileRef = h.asksOf(h.ivan, true), ownRuntimeTestProfileRef(t, h.m, h.tenant)
	dto, err = createProfiledTestRun(t, h.m, ctx, h.tenant, p)
	if err != nil {
		t.Fatalf("an administrator attaches a secret that is also granted to them: %v", err)
	}
	if got, _ := specEnvValue(h.fr.lastSpec(), "FACTURAS_TOKEN"); got != grantedCanary {
		t.Fatalf("FACTURAS_TOKEN = %q, want the value an administrator attached, as in 0.9", got)
	}
	if !reflect.DeepEqual(dto.SecretEnv, attach) || len(dto.SecretGrants) != 0 || dto.SecretGrantNotice != "" {
		t.Fatalf("the administrator's attach reads secret_env %+v, secret_grants %+v, notice %q; want the attach alone", dto.SecretEnv, dto.SecretGrants, dto.SecretGrantNotice)
	}

	// A person who is not an administrator names the secret they were granted.
	dto, err = createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan, SecretEnvRef{Env: "INVOICES_TOKEN", Secret: "env/facturas"}))
	if err != nil {
		t.Fatalf("a person names a secret they were granted: %v", err)
	}
	if where := h.childHolds(grantedCanary); where != "" {
		t.Fatalf("naming a granted secret handed its value to the child: %s", where)
	}
	if len(dto.SecretEnv) != 0 || !reflect.DeepEqual(dto.SecretGrants, facturasDoorBinding("INVOICES_TOKEN")) {
		t.Fatalf("the run names secret_env %+v and secret_grants %+v, want the grant's binding under the named variable", dto.SecretEnv, dto.SecretGrants)
	}

	other := GrantedSecret{ID: "0190aaaa-0000-7000-8000-00000000f002", Secret: "env/github", Env: "FACTURAS_TOKEN", Host: "https://github.lab.example"}
	h.grants.set(h.ivan, facturas, other)
	before := h.launched()
	_, err = createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if statusOf(err) != http.StatusConflict || !strings.Contains(err.Error(), "env/facturas") || !strings.Contains(err.Error(), "env/github") ||
		!strings.Contains(err.Error(), "FACTURAS_TOKEN") {
		t.Fatalf("two granted secrets under one variable = %v, want 409 naming both and the variable", err)
	}
	if h.launched() != before {
		t.Fatal("a refused launch reached the runner")
	}
}

// A launch that delivers nothing (a session the session proxy cannot cover) asks the store
// nothing about a granted secret: one with no value in the store starts the session all the
// same, with the binding and nothing handed over. (A session the server adds the secret for is
// refused there: TestStoreThatCannotOpenAGrantedSecretRefusesTheLaunch.) A server that cannot
// read the grants refuses the launch with one sentence, and nothing starts.
func TestGrantedSecretOpensNoStoredValue(t *testing.T) {
	ctx := context.Background()
	h := newGrantHarness(t, ":memory:")

	h.vault.mu.Lock()
	delete(h.vault.values, h.tenant.String()+"|env/facturas")
	h.vault.mu.Unlock()
	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchUnproxied(h.ivan))
	if err != nil {
		t.Fatalf("a launch whose granted secret has no value in the store: %v", err)
	}
	if !reflect.DeepEqual(dto.SecretGrants, facturasBinding("FACTURAS_TOKEN")) {
		t.Fatalf("the run names secret_grants %+v, want the grant's binding", dto.SecretGrants)
	}
	if opened := h.watched.openedNames(); slices.Contains(opened, "env/facturas") {
		t.Fatalf("the launch asked the store for the granted secret: %v", opened)
	}

	h.grants.mu.Lock()
	h.grants.err = errors.New("store offline")
	h.grants.mu.Unlock()
	_, err = createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if statusOf(err) != http.StatusServiceUnavailable || !strings.Contains(err.Error(), "granted") {
		t.Fatalf("grants that cannot be read = %v, want 503 with a sentence", err)
	}
	if h.launched() != 1 {
		t.Fatalf("%d launches reached the runner, want the first alone", h.launched())
	}
}

// A binding kept for a grant is not a secret the session was given: its activity and its
// messages stay readable and it can be moved. A session an administrator gave the same
// secret to answers, as in 0.9, that its transcript may hold it.
func TestGrantedSecretKeepsActivityAndMessages(t *testing.T) {
	ctx := context.Background()
	h := newGrantHarness(t, ":memory:")

	granted, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatal(err)
	}
	p := h.launchAs(h.luis, SecretEnvRef{Env: "FACTURAS_TOKEN", Secret: "env/facturas"})
	// It runs beside sessions handed nothing of their own, so on a profile of its own.
	p.asks, p.ProviderProfileRef = h.asksOf(h.luis, true), ownRuntimeTestProfileRef(t, h.m, h.tenant)
	attached, err := createProfiledTestRun(t, h.m, ctx, h.tenant, p)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		ref   string
		given bool
	}{
		"a session whose launcher was granted the secret": {granted.RunRef, false},
		"a session an administrator gave the secret to":   {attached.RunRef, true},
	} {
		rec, err := h.m.loadRun(ctx, h.tenant, c.ref)
		if err != nil {
			t.Fatal(err)
		}
		if got := givenSecrets(rec); got != c.given {
			t.Errorf("%s: given secrets = %v, want %v (row %s)", name, got, c.given, rec.String(colRunSecretEnv))
		}
		if got := refuseGivenSecrets(rec, "moved") != nil; got != c.given {
			t.Errorf("%s: a move is refused = %v, want %v", name, got, c.given)
		}
		_, errActivity := h.m.runActivity(ctx, h.tenant, c.ref)
		if got := errors.Is(errActivity, errActivitySecretBearing); got != c.given {
			t.Errorf("%s: its activity answers the secret-bearing refusal = %v (%v), want %v", name, got, errActivity, c.given)
		}
		_, errMessages := h.m.runMessages(ctx, h.tenant, c.ref, messageQuery{})
		if got := errors.Is(errMessages, errActivitySecretBearing); got != c.given {
			t.Errorf("%s: its messages answer the secret-bearing refusal = %v (%v), want %v", name, got, errMessages, c.given)
		}
	}
}

// Removing the grant stops the session that was started under it, with a sentence that says
// why, and no other session. The resumed session keeps no binding for it. Granted again, the
// next resume keeps one again. At no point is a value handed over: the session held is one the
// session proxy cannot cover (launchUnproxied), so the grant's value is never opened.
func TestRemovedGrantStopsTheSessionThatHoldsIt(t *testing.T) {
	ctx := context.Background()
	h := newGrantHarness(t, ":memory:")

	held, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchUnproxied(h.ivan))
	if err != nil {
		t.Fatal(err)
	}
	other, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.luis))
	if err != nil {
		t.Fatal(err)
	}
	// An administrator's own attach of the same secret is not a grant: it stays.
	p := h.launchAs(h.luis, SecretEnvRef{Env: "FACTURAS_TOKEN", Secret: "env/facturas"})
	// It runs beside sessions handed nothing of their own, so on a profile of its own.
	p.asks, p.ProviderProfileRef = h.asksOf(h.luis, true), ownRuntimeTestProfileRef(t, h.m, h.tenant)
	attached, err := createProfiledTestRun(t, h.m, ctx, h.tenant, p)
	if err != nil {
		t.Fatal(err)
	}
	state := func(ref string) string {
		rec, err := h.m.loadRun(ctx, h.tenant, ref)
		if err != nil {
			t.Fatal(err)
		}
		return rec.String(colState)
	}

	// While the grant stands, asking changes nothing.
	if n := h.m.StopForRevokedSecret(ctx, h.tenant, "env/facturas"); n != 0 {
		t.Fatalf("with the grant in place %d sessions were stopped, want none", n)
	}

	h.grants.set(h.ivan)
	start := time.Now()
	if n := h.m.StopForRevokedSecret(ctx, h.tenant, "env/facturas"); n != 1 {
		t.Fatalf("removing the grant stopped %d sessions, want the one started under it", n)
	}
	waitFor(t, "the session started under the grant to stop", func() bool { return state(held.RunRef) == stateStopped })
	t.Logf("measured: %s from the grant removed to the session stopped (a test process that exits when asked; the time on a release build is measured separately)", time.Since(start).Round(time.Millisecond))
	if got := state(other.RunRef); got != stateRunning {
		t.Errorf("a session that never had the grant is %s, want running", got)
	}
	if got := state(attached.RunRef); got != stateRunning {
		t.Errorf("a session an administrator gave the secret to is %s, want running", got)
	}
	why := strings.Join(runEventDetails(t, h.m, h.tenant, held.RunRef), "\n")
	if !strings.Contains(why, "env/facturas is no longer granted to the person who started this session") {
		t.Fatalf("the stopped session does not say why:\n%s", why)
	}

	// The next launch, and the resume of the stopped one, keep no binding for it.
	next, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatal(err)
	}
	if len(next.SecretGrants) != 0 || next.SecretGrantNotice != "" {
		t.Fatalf("the next launch after the grant was removed keeps %+v and says %q", next.SecretGrants, next.SecretGrantNotice)
	}
	resumed, err := h.m.resumeRunAsCaller(ctx, h.tenant, held.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false))
	if err != nil {
		t.Fatalf("resuming the stopped session after the grant was removed: %v", err)
	}
	if len(resumed.SecretGrants) != 0 || resumed.SecretGrantNotice != "" {
		t.Fatalf("the resumed session keeps %+v after the grant was removed and says %q", resumed.SecretGrants, resumed.SecretGrantNotice)
	}

	// Granted again: the next resume keeps the binding again, under the variable it had.
	if _, err := h.m.stopRun(ctx, h.tenant, held.RunRef, h.ivan.Actor(), h.ivan.ActorKind()); err != nil {
		t.Fatal(err)
	}
	h.grants.set(h.ivan, facturas)
	resumed, err = h.m.resumeRunAsCaller(ctx, h.tenant, held.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false))
	if err != nil {
		t.Fatalf("resuming after the secret was granted again: %v", err)
	}
	if !reflect.DeepEqual(resumed.SecretGrants, facturasBinding("FACTURAS_TOKEN")) {
		t.Fatalf("after the grant returned the run names secret_grants %+v, want the grant's binding", resumed.SecretGrants)
	}
	if where := h.childHolds(grantedCanary); where != "" {
		t.Fatalf("the granted secret's value reached the child: %s", where)
	}
	// The value was opened once, for the administrator's attach, and never for the grant.
	opens := 0
	for _, name := range h.watched.openedNames() {
		if name == "env/facturas" {
			opens++
		}
	}
	if opens != 1 {
		t.Fatalf("the store was asked for env/facturas %d times, want once, for the administrator's attach", opens)
	}
}

// A license that ends gives nobody a granted secret, and a session said nothing of it: the
// start answered as if all were well and the work failed later on a variable that was not
// there. The run now names the secret, says which edition gives it and what to do, for a
// new session and for a resume of one that had it. Nothing is opened, no other session
// hears of it, removing the grant stops nothing that never held it, and with the license
// back the next resume keeps the binding as before.
func TestAGrantedSecretTheEditionNoLongerGivesIsSaid(t *testing.T) {
	ctx := context.Background()
	h := newGrantHarness(t, ":memory:")
	had, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchUnproxied(h.ivan))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.stopRun(ctx, h.tenant, had.RunRef, h.ivan.Actor(), h.ivan.ActorKind()); err != nil {
		t.Fatal(err)
	}

	h.grants.licenseEnds(h.ivan)
	want := facturasBinding("FACTURAS_TOKEN")
	want[0].Withheld = secretWithheldEngineer
	says := func(what string, dto runDTO) {
		t.Helper()
		if !reflect.DeepEqual(dto.SecretGrants, want) {
			t.Fatalf("%s names secret_grants %+v, want %+v", what, dto.SecretGrants, want)
		}
		for _, part := range []string{"env/facturas", "Olivares AI Engineer", "no active license", "ask an administrator"} {
			if !strings.Contains(dto.SecretGrantNotice, part) {
				t.Fatalf("%s says %q, want it to name %q", what, dto.SecretGrantNotice, part)
			}
		}
		if _, has := specEnvValue(h.fr.lastSpec(), "FACTURAS_TOKEN"); has {
			t.Fatalf("%s: the child holds the secret's variable", what)
		}
	}
	fresh, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatalf("a launch after the license ended: %v", err)
	}
	says("the new session", fresh)
	resumed, err := h.m.resumeRunAsCaller(ctx, h.tenant, had.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false))
	if err != nil {
		t.Fatalf("a resume after the license ended: %v", err)
	}
	says("the resumed session", resumed)
	other, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.luis))
	if err != nil {
		t.Fatal(err)
	}
	if len(other.SecretGrants) != 0 || other.SecretGrantNotice != "" {
		t.Fatalf("a person with no grant hears %+v, %q", other.SecretGrants, other.SecretGrantNotice)
	}
	if opened := h.watched.openedNames(); slices.Contains(opened, "env/facturas") {
		t.Fatalf("a secret nobody is given was opened: %v", opened)
	}
	if n := h.m.StopForRevokedSecret(ctx, h.tenant, "env/facturas"); n != 0 {
		t.Fatalf("removing the grant stopped %d sessions that never held the secret, want none", n)
	}

	h.grants.licenseReturns(h.ivan)
	if _, err := h.m.stopRun(ctx, h.tenant, had.RunRef, h.ivan.Actor(), h.ivan.ActorKind()); err != nil {
		t.Fatal(err)
	}
	resumed, err = h.m.resumeRunAsCaller(ctx, h.tenant, had.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false))
	if err != nil {
		t.Fatalf("a resume with the license back: %v", err)
	}
	if !reflect.DeepEqual(resumed.SecretGrants, facturasBinding("FACTURAS_TOKEN")) {
		t.Fatalf("with the license back the run names secret_grants %+v, want the grant's binding", resumed.SecretGrants)
	}
}

// A resumed session keeps the binding of a secret the edition no longer gives, to say that it is
// missing. It does not hold the variable: a secret the person is given now, under the same one,
// is bound beside it.
func TestAGrantTheEditionNoLongerGivesLeavesItsVariableFree(t *testing.T) {
	given := GrantedSecret{ID: "0190aaaa-0000-7000-8000-00000000f002", Secret: "env/facturas-new", Env: facturas.Env, Host: facturas.Host}
	launch := CreateRunParams{resuming: true, grantedSecretEnv: facturasBinding(facturas.Env), asks: callerAsks{
		grantedSecrets: func(context.Context) ([]GrantedSecret, error) { return []GrantedSecret{given}, nil },
		belowEdition: func(context.Context) []SecretBelowEdition {
			return []SecretBelowEdition{{GrantedSecret: facturas, Edition: license.EditionBusiness}}
		},
	}}
	if err := launch.bindGrantedSecrets(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := facturasBinding(facturas.Env)
	want[0].Withheld = secretWithheldBusiness
	want = append(want, SecretEnvRef{Env: given.Env, Secret: given.Secret, Grant: given.ID, Host: given.Host})
	if !reflect.DeepEqual(launch.grantedSecretEnv, want) {
		t.Fatalf("the resumed session keeps %+v, want %+v", launch.grantedSecretEnv, want)
	}
	if len(launch.endedSecretGrants) != 0 {
		t.Fatalf("the resume says that grants ended: %+v", launch.endedSecretGrants)
	}
}

// A run row written before grants existed has no grant on its names: it reads as given by
// an administrator, resumes for one and is refused to anyone else, as it was.
func TestSessionSecretRunRowFromBeforeGrants(t *testing.T) {
	ctx := context.Background()
	refs, err := decodeSecretEnv(`[{"env":"GITHUB_TOKEN","secret":"env/github"}]`)
	if err != nil || !reflect.DeepEqual(refs, githubSecretEnv) || refs[0].Grant != "" {
		t.Fatalf("a 0.9 run row's names decode as %+v (%v), want %+v with no grant", refs, err, githubSecretEnv)
	}
	if got := encodeSecretEnv(githubSecretEnv); got != `[{"env":"GITHUB_TOKEN","secret":"env/github"}]` {
		t.Fatalf("names with no grant are stored as %s, want the 0.9 bytes", got)
	}

	h := newGrantHarness(t, ":memory:")
	p := h.launchAs(h.luis, githubSecretEnv...)
	p.asks = h.asksOf(h.luis, true)
	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.stopRun(ctx, h.tenant, dto.RunRef, h.luis.Actor(), h.luis.ActorKind()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.resumeRunAsCaller(ctx, h.tenant, dto.RunRef, h.luis.Actor(), h.luis.ActorKind(), "", h.asksOf(h.luis, false)); statusOf(err) != http.StatusForbidden {
		t.Fatalf("resuming an administrator's secret without administration = %v, want 403", err)
	}
	// The same person is then granted that secret. The row's name is still an
	// administrator's attach: the value was in the session, so the tool's own file may hold
	// it. A resume does not turn it into the grant's binding, which would let the session
	// resume without administration and open its activity, its messages and a move.
	h.grants.set(h.luis, GrantedSecret{ID: "0190aaaa-0000-7000-8000-00000000f003", Secret: "env/github", Env: "GITHUB_TOKEN"})
	if _, err := h.m.resumeRunAsCaller(ctx, h.tenant, dto.RunRef, h.luis.Actor(), h.luis.ActorKind(), "", h.asksOf(h.luis, false)); statusOf(err) != http.StatusForbidden {
		t.Fatalf("resuming an administrator's attach as a person who was granted the same secret = %v, want 403", err)
	}
	attached, err := h.m.loadRun(ctx, h.tenant, dto.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	if got := attached.String(colRunSecretEnv); got != `[{"env":"GITHUB_TOKEN","secret":"env/github"}]` || !givenSecrets(attached) {
		t.Fatalf("after that refused resume the row's names = %s and given secrets = %v, want the attach unchanged and still given", got, givenSecrets(attached))
	}
	if _, err := h.m.resumeRunAsCaller(ctx, h.tenant, dto.RunRef, h.luis.Actor(), h.luis.ActorKind(), "", h.asksOf(h.luis, true)); err != nil {
		t.Fatalf("resuming it as an administrator: %v", err)
	}
	if got, _ := specEnvValue(h.fr.lastSpec(), "GITHUB_TOKEN"); got != secretCanary {
		t.Fatalf("GITHUB_TOKEN = %q, want the value", got)
	}
	rec, err := h.m.loadRun(ctx, h.tenant, dto.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.String(colRunSecretEnv); got != `[{"env":"GITHUB_TOKEN","secret":"env/github"}]` || !givenSecrets(rec) {
		t.Fatalf("the resumed row's names = %s and given secrets = %v, want them unchanged and given", got, givenSecrets(rec))
	}
}
