// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

type harness struct {
	t      *testing.T
	srv    *api.Server
	st     store.Store
	authr  *auth.Authenticator
	signer *audit.Signer
	// setupTok is the plaintext one-time setup token; setupTokFile is the token
	// manager behind it, so a test can re-mint the token after setup consumed it
	// (the only way to drive the post-bootstrap failure path of /v1/setup).
	setupTok     string
	setupTokFile *secure.SetupToken
	// keepTypedMark leaves the "choose your own password" mark that POST
	// /v1/users sets on a person created with a password; the other fixtures
	// act as a person who already chose theirs.
	keepTypedMark bool
}

// requirePasskeyStepUp turns on the strictest administrative step-up policy
// (passkey) for this harness, the behavior every deployment had before the
// policy existed. Tests that assert step_up_required at AAL1 run under it; the
// default (none) is covered by stepup_policy_http_test.go.
func (h *harness) requirePasskeyStepUp() {
	h.t.Helper()
	h.requireStepUp(auth.StepUpPasskey)
}

// requireStepUp sets the administrative step-up policy for this harness.
func (h *harness) requireStepUp(policy string) {
	h.t.Helper()
	ctx := context.Background()
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, err := as.AuthPolicy().List(ctx, model.Query{})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			_, err = as.AuthPolicy().Create(ctx, model.AuthPolicy{AdminStepUp: policy})
			return err
		}
		rows[0].AdminStepUp = policy
		_, err = as.AuthPolicy().Update(ctx, rows[0])
		return err
	}); err != nil {
		h.t.Fatalf("require %s step-up: %v", policy, err)
	}
	h.authr.ReloadStepUp()
}

func newHarness(t *testing.T, modules ...api.Module) *harness {
	return newHarnessOpts(t, nil, modules...)
}

type harnessStoreOpener func(*testing.T) store.Store

type harnessStoreSource struct {
	// A borrowed store remains owned by its caller; only open may register cleanup.
	borrowed store.Store
	open     harnessStoreOpener
}

func (s harnessStoreSource) resolve(t *testing.T) store.Store {
	t.Helper()
	if s.borrowed != nil {
		return s.borrowed
	}
	if s.open == nil {
		t.Fatal("harness store source is empty")
	}
	return s.open(t)
}

// harnessStoreInitializations counts the first initializations (migrations, guard rollout,
// boot conformance, system tenant) the default harness store has run in this test binary.
var harnessStoreInitializations atomic.Int64

// harnessStoreTemplate is the closed database file of one initialized store, built once per
// test binary. A first initialization is most of a harness's cost
// under -race (5.2 s against 1.0 s to reopen an initialized copy), and nearly every test in
// this package builds at least one harness, so repeating it per harness took the package past
// its race binary's timeout. Only these immutable bytes are shared: every harness writes its
// own copy into its own TempDir and opens it through the same sqlstore.Open, so boot,
// readiness and guard verification still run per harness. A test whose subject is the first
// initialization itself opens its own store rather than this one.
var harnessStoreTemplate = sync.OnceValues(func() ([]byte, error) {
	harnessStoreInitializations.Add(1)
	dir, err := os.MkdirTemp("", "api-harness-store-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "store.db")
	ctx := context.Background()
	st, err := sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: path, Debug: true}, nil)
	if err != nil {
		return nil, err
	}
	if err := st.System(ctx, func(sys store.SystemScope) error {
		_, err := sys.EnsureSystemTenant(ctx)
		return err
	}); err != nil {
		return nil, errors.Join(err, st.Close())
	}
	if err := st.Close(); err != nil {
		return nil, err
	}
	// A surviving WAL holds pages the main file does not; copying the main file alone would
	// hand every harness a store missing them.
	for _, side := range []string{path + "-wal", path + "-shm"} {
		switch _, err := os.Stat(side); {
		case err == nil:
			return nil, fmt.Errorf("%s survived Close", side)
		case !errors.Is(err, fs.ErrNotExist):
			return nil, fmt.Errorf("inspect %s: %w", side, err)
		}
	}
	return os.ReadFile(path)
})

func defaultHarnessStore(t *testing.T) store.Store {
	t.Helper()
	tpl, err := harnessStoreTemplate()
	if err != nil {
		t.Fatalf("initialize the harness store template: %v", err)
	}
	path := filepath.Join(t.TempDir(), "store.db")
	if err := os.WriteFile(path, tpl, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := sqlstore.Open(context.Background(), store.Config{
		Engine: store.EngineSQLite, DSN: path, Debug: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// newHarnessOpts builds a harness, letting a caller customize the api.Options
// before the server is built (e.g. wire a FederationService for the console
// tests). configure runs after the required fields are set, so it can read
// o.Store. A nil configure is the default harness.
// newHarnessOptions builds the Options a harness would use, WITHOUT calling api.New.
//
// ⛔ IT IS SPLIT OUT SO A TEST CAN MEASURE api.New's REFUSALS. newHarnessOpts calls t.Fatal on a
// construction error, which is right for the ninety-nine tests that need a server and useless for
// the one that asserts a server must NOT be built. Duplicating the construction in that test would
// leave two copies of the composition to drift apart, and the one that drifts is the one fewer
// people read.
func newHarnessOptions(t *testing.T, modules ...api.Module) (api.Options, store.Store, string, *secure.SetupToken, *auth.Authenticator, *audit.Signer) {
	t.Helper()
	return newHarnessOptionsFromStoreSource(t, harnessStoreSource{open: defaultHarnessStore}, modules...)
}

func newHarnessOptionsFromStoreSource(
	t *testing.T,
	source harnessStoreSource,
	modules ...api.Module,
) (api.Options, store.Store, string, *secure.SetupToken, *auth.Authenticator, *audit.Signer) {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	st := source.resolve(t)
	_, priv, _ := ed25519.GenerateKey(nil)
	signer, _ := audit.NewSigner(priv)
	tok := secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token"))
	plaintext, _, err := tok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	authr := auth.NewAuthenticator(st, nil)
	return api.Options{
		Store: st, Authenticator: authr, Authorizer: auth.NewAuthorizer(nil),
		Signer: signer, SetupToken: tok, Version: "test", Modules: modules,
	}, st, plaintext, tok, authr, signer
}

func newHarnessOpts(t *testing.T, configure func(*api.Options), modules ...api.Module) *harness {
	t.Helper()
	return newHarnessOptsFromStoreSource(
		t, harnessStoreSource{open: defaultHarnessStore}, configure, modules...,
	)
}

func newHarnessOptsFromStoreSource(
	t *testing.T,
	source harnessStoreSource,
	configure func(*api.Options),
	modules ...api.Module,
) *harness {
	t.Helper()
	o, st, plaintext, tok, authr, signer := newHarnessOptionsFromStoreSource(t, source, modules...)
	if configure != nil {
		configure(&o)
	}
	srv, err := api.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, srv: srv, st: st, authr: authr, signer: signer, setupTok: plaintext, setupTokFile: tok}
}

// elevate raises the session behind token to AAL3 (the step-up the console runs
// via WebAuthn/PIV), so a test can exercise an AAL3-gated configure action without
// the full hardware ceremony. It re-reads the principal from the token and calls
// the same ElevateSession primitive the ceremonies terminate in.
func (h *harness) elevate(token string) {
	h.t.Helper()
	p, err := h.authr.Authenticate(context.Background(), token)
	if err != nil {
		h.t.Fatalf("authenticate for elevate: %v", err)
	}
	if _, err := h.authr.ElevateSession(context.Background(), p, "webauthn", auth.AAL3); err != nil {
		h.t.Fatalf("elevate: %v", err)
	}
}

// trustProxies declares the networks whose forwarded address headers the server
// honors (--login-trusted-proxies), as an operator behind a reverse proxy does.
// The harness's own requests come from 10.0.0.1, httptest's from 192.0.2.1.
func (h *harness) trustProxies(cidrs string) {
	h.t.Helper()
	trust, err := auth.ParseTrustedLoginProxies(cidrs)
	if err != nil {
		h.t.Fatal(err)
	}
	h.authr.SetTrustedLoginProxies(trust)
}

type resp struct {
	code int
	body map[string]any
	raw  string
	// hdr carries the response headers, because some contracts live there and not in the body:
	// Retry-After is what tells a client the third state is retryable, and a case that compares
	// two responses "byte for byte" without it is comparing most of them.
	hdr http.Header
}

func (h *harness) do(method, path, token string, body any, hdr map[string]string) resp {
	h.t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = "10.0.0.1:1234"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		if http.CanonicalHeaderKey(k) == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	out := resp{code: rec.Code, raw: rec.Body.String(), hdr: rec.Header()}
	_ = json.Unmarshal(rec.Body.Bytes(), &out.body)
	if method == "POST" && path == "/v1/users" && out.code == http.StatusCreated && !h.keepTypedMark {
		// Fixtures act as a person who already chose their own password; the
		// tests of the forced change set keepTypedMark.
		if id, _ := out.body["id"].(string); id != "" {
			h.mutateUser(model.ID(id), func(u *model.User) { u.PasswordChangeRequired = false })
		}
	}
	return out
}

func tenantHdr(t model.TenantID) map[string]string {
	return map[string]string{"X-Olivares-Tenant": t.String()}
}

// adminLogin runs setup and returns a superadmin session token.
func (h *harness) adminLogin() string {
	h.t.Helper()
	r := h.do("POST", "/v1/setup", "", map[string]any{"token": h.setupTok, "email": "root@x.io", "password": "supersecret1"}, nil)
	if r.code != http.StatusCreated {
		h.t.Fatalf("setup = %d %s", r.code, r.raw)
	}
	r = h.do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, nil)
	if r.code != http.StatusOK {
		h.t.Fatalf("login = %d %s", r.code, r.raw)
	}
	return r.body["token"].(string)
}

func (h *harness) createOrg(_ string, slug string) model.TenantID {
	h.t.Helper()
	// Seed the isolation fixture through the store; organization management is edition-specific.
	ctx := context.Background()
	var org model.Org
	err := h.st.System(ctx, func(sys store.SystemScope) error {
		var err error
		org, err = sys.CreateOrg(ctx, model.Org{Name: slug, Slug: slug, Status: model.StatusActive})
		return err
	})
	if err != nil {
		h.t.Fatalf("seed organization %s: %v", slug, err)
	}
	return org.TenantID
}

// TestSystemAuditReadSuperadminOnly covers the case where the superadmin reads the
// system-tenant ledger (where cross-tenant ops are recorded) via /v1/audit/system,
// the tenant-scoped /v1/audit still refuses the system tenant, and a tenant-bound
// principal is denied 403.
func TestSystemAuditReadSuperadminOnly(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme") // tenant the member created below joins

	// Superadmin reads the system chain and sees the real auth-partition events that
	// land there via AuthMutate — setup creates the superadmin and login mints a
	// session, both recorded as auth.login in the system chain (org.create, by
	// contrast, goes to the new org's OWN chain, not here).
	r := h.do("GET", "/v1/audit/system", admin, nil, nil)
	if r.code != http.StatusOK {
		t.Fatalf("system audit (superadmin) = %d %s", r.code, r.raw)
	}
	items, _ := r.body["items"].([]any)
	actions := map[string]bool{}
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			a, _ := m["action"].(string)
			actions[a] = true
		}
	}
	if !actions["auth.login"] {
		t.Errorf("system audit chain must contain the superadmin's auth.login; got actions %v", actions)
	}

	// The tenant-scoped path still refuses the reserved system tenant (unchanged).
	if r := h.do("GET", "/v1/audit", admin, nil, map[string]string{"X-Olivares-Tenant": model.SystemTenantID.String()}); r.code != http.StatusBadRequest {
		t.Errorf("/v1/audit forcing the system tenant = %d, want 400 (system stays unreachable on the tenant path)", r.code)
	}

	// A tenant-bound principal — even one holding audit:read in its own tenant — is
	// denied the system ledger (deny-closed; superadmin-only).
	cr := h.do("POST", "/v1/users", admin, map[string]any{"email": "ed@acme.io", "password": "memberpass1", "tenant": tenant.String(), "role": auth.RoleEditor}, nil)
	if cr.code != http.StatusCreated {
		t.Fatalf("create user = %d %s", cr.code, cr.raw)
	}
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "ed@acme.io", "password": "memberpass1"}, nil)
	bound := lr.body["token"].(string)
	if r := h.do("GET", "/v1/audit/system", bound, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Errorf("tenant-bound principal reading system audit = %d, want 403", r.code)
	}
}

// TestAuthRefresh covers credential renewal: a session can renew its credential (rotating the
// token and invalidating the old one), while an API token cannot be refreshed and an
// anonymous call is rejected.
func TestAuthRefresh(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()

	// Happy path: refresh returns a NEW token; the new one works, the old one stops.
	r := h.do("POST", "/v1/auth/refresh", admin, nil, nil)
	if r.code != http.StatusOK {
		t.Fatalf("refresh = %d %s", r.code, r.raw)
	}
	fresh, _ := r.body["token"].(string)
	if fresh == "" || fresh == admin {
		t.Fatalf("refresh must return a new non-empty token; got %q (old %q)", fresh, admin)
	}
	if w := h.do("GET", "/v1/auth/whoami", fresh, nil, nil); w.code != http.StatusOK {
		t.Errorf("whoami with the refreshed token = %d, want 200", w.code)
	}
	if w := h.do("GET", "/v1/auth/whoami", admin, nil, nil); w.code != http.StatusUnauthorized {
		t.Errorf("whoami with the OLD token = %d, want 401 (credential rotated)", w.code)
	}

	// Anonymous refresh is rejected.
	if r := h.do("POST", "/v1/auth/refresh", "", nil, nil); r.code != http.StatusUnauthorized {
		t.Errorf("anonymous refresh = %d, want 401", r.code)
	}

	// An API token is not a renewable session: refresh is a 400 (reissue via /v1/tokens).
	it := h.do("POST", "/v1/tokens", fresh, map[string]any{"name": "ci", "superadmin": true}, nil)
	if it.code != http.StatusCreated {
		t.Fatalf("issue token = %d %s", it.code, it.raw)
	}
	apiTok := it.body["token"].(string)
	if r := h.do("POST", "/v1/auth/refresh", apiTok, nil, nil); r.code != http.StatusBadRequest {
		t.Errorf("refresh of an API token = %d, want 400 (tokens are reissued, not refreshed)", r.code)
	}

	// Deny-closed: a REVOKED session is not renewable — refresh must not resurrect it.
	// Log in a second session, log it out (revoke), then try to refresh that token.
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, nil)
	revokable := lr.body["token"].(string)
	if lo := h.do("POST", "/v1/auth/logout", revokable, nil, nil); lo.code != http.StatusNoContent {
		t.Fatalf("logout = %d %s", lo.code, lo.raw)
	}
	if r := h.do("POST", "/v1/auth/refresh", revokable, nil, nil); r.code != http.StatusUnauthorized {
		t.Errorf("refresh of a revoked session = %d, want 401 (deny-closed; re-login required)", r.code)
	}
}

// TestAuthLoginEnforcementUnavailable (R5): a permitted credential on a build without the
// recorded login enforcement component, over a configured global/default posture, is
// refused as a deployment state through the central mapping (503
// login_enforcement_unavailable, no new session, no posture detail). Invalid credentials
// keep their 401.
func TestAuthLoginEnforcementUnavailable(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	admin := h.adminLogin()
	actor, err := h.authr.Authenticate(ctx, admin)
	if err != nil {
		t.Fatalf("authenticate admin: %v", err)
	}
	fed := auth.NewFederationService(h.st, fakeSealer{}, fakeBuilder, auth.NoFederation{}, nil)
	if _, err := fed.PutConfig(ctx, actor, auth.GlobalFederationScope, auth.FederationConfigInput{
		Protocol: auth.ProtocolOIDC, Enabled: true, OIDCIssuer: "https://idp.example",
		OIDCClientID: "client", OIDCClientSecret: "secret", RequireSSO: true,
	}); err != nil {
		t.Fatalf("configure the global posture: %v", err)
	}
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if _, err := as.LoginCapability().Lock(ctx); err != nil {
			return err
		}
		_, err := as.LoginCapability().Observe(ctx, "r5-test-artifact")
		return err
	}); err != nil {
		t.Fatalf("record the login capability: %v", err)
	}
	if err := auth.InstallLoginComponentState(auth.ClassifyLoginComponent(false, false), h.authr, fed); err != nil {
		t.Fatalf("install the absent component state: %v", err)
	}
	sessions := func() int {
		t.Helper()
		var n int
		if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
			rows, _, err := as.Sessions().List(ctx, model.Query{Limit: 1000})
			n = len(rows)
			return err
		}); err != nil {
			t.Fatalf("count sessions: %v", err)
		}
		return n
	}
	errorCode := func(r resp) string {
		e, _ := r.body["error"].(map[string]any)
		code, _ := e["code"].(string)
		return code
	}
	if _, err := h.authr.CreateUser(ctx, actor, auth.NewUser{Email: "member@x.io", Password: "membersecret1"}); err != nil {
		t.Fatalf("create the member: %v", err)
	}
	before := sessions()

	r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "member@x.io", "password": "membersecret1"}, nil)
	if r.code != http.StatusServiceUnavailable || errorCode(r) != "login_enforcement_unavailable" {
		t.Fatalf("permitted login = %d %s, want 503 login_enforcement_unavailable", r.code, r.raw)
	}
	if msg, _ := r.body["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "open only to administrators") || !strings.Contains(msg, "Olivares AI Business") || !strings.Contains(msg, "lift") {
		t.Errorf("the refusal message = %q, want who signs in and the two ways out", msg)
	}
	if got := r.hdr.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	for _, leak := range []string{"idp.example", "require", "cidr", "r5-test-artifact"} {
		if bytes.Contains(bytes.ToLower([]byte(r.raw)), []byte(leak)) {
			t.Errorf("the refusal body reveals %q: %s", leak, r.raw)
		}
	}

	bad := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "wrong-password1"}, nil)
	if bad.code != http.StatusUnauthorized || errorCode(bad) != "unauthenticated" {
		t.Fatalf("invalid credentials = %d %s, want 401 unauthenticated", bad.code, bad.raw)
	}
	if after := sessions(); after != before {
		t.Fatalf("refused logins changed the session count %d -> %d", before, after)
	}
	// The administrators keep signing in, so they can lift the stored posture.
	if ok := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, nil); ok.code != http.StatusOK {
		t.Fatalf("the administrator's login = %d %s, want 200", ok.code, ok.raw)
	}
}

func TestSetupGateAndFlow(t *testing.T) {
	h := newHarness(t)

	// Before setup: protected routes are gated, health/server-info are not.
	if r := h.do("GET", "/v1/agents", "", nil, nil); r.code != http.StatusConflict {
		t.Fatalf("pre-setup agents = %d, want 409", r.code)
	}
	if r := h.do("GET", "/healthz", "", nil, nil); r.code != http.StatusOK {
		t.Fatalf("healthz = %d", r.code)
	}
	if r := h.do("GET", "/v1/server-info", "", nil, nil); r.code != http.StatusOK || r.body["setup_required"] != true {
		t.Fatalf("server-info pre-setup = %d %v", r.code, r.body)
	}

	// Wrong setup token is rejected.
	if r := h.do("POST", "/v1/setup", "", map[string]any{"token": "olst_wrong", "email": "a@b.c", "password": "longenough1"}, nil); r.code != http.StatusForbidden {
		t.Fatalf("bad-token setup = %d %s", r.code, r.raw)
	}
	// Correct setup creates the superadmin and consumes the token.
	if r := h.do("POST", "/v1/setup", "", map[string]any{"token": h.setupTok, "email": "root@x.io", "password": "supersecret1"}, nil); r.code != http.StatusCreated {
		t.Fatalf("setup = %d %s", r.code, r.raw)
	}
	// Re-running setup is rejected (token consumed / setup complete).
	if r := h.do("POST", "/v1/setup", "", map[string]any{"token": h.setupTok, "email": "x@y.z", "password": "anotherone1"}, nil); r.code == http.StatusCreated {
		t.Fatalf("second setup unexpectedly succeeded: %s", r.raw)
	}
	if r := h.do("GET", "/v1/server-info", "", nil, nil); r.body["setup_required"] != false {
		t.Fatalf("server-info post-setup = %v", r.body)
	}
}

func TestAuthzAndMultiTenantIsolation(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenantA := h.createOrg(admin, "acme")
	tenantB := h.createOrg(admin, "globex")

	// Create an editor on A and a viewer on A.
	mkUser := func(email, pass, role string, tenant model.TenantID) string {
		r := h.do("POST", "/v1/users", admin, map[string]any{"email": email, "password": pass, "tenant": tenant.String(), "role": role}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create user %s = %d %s", email, r.code, r.raw)
		}
		lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": pass}, nil)
		if lr.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", email, lr.code, lr.raw)
		}
		return lr.body["token"].(string)
	}
	editor := mkUser("editor@acme.com", "editorpass1", auth.RoleEditor, tenantA)
	viewer := mkUser("viewer@acme.com", "viewerpass1", auth.RoleViewer, tenantA)

	// Editor creates an agent in A.
	r := h.do("POST", "/v1/agents", editor, map[string]any{"name": "bot", "kind": "claude-code"}, tenantHdr(tenantA))
	if r.code != http.StatusCreated {
		t.Fatalf("editor create agent = %d %s", r.code, r.raw)
	}
	agentID := r.body["id"].(string)

	// Editor cannot act in tenant B (not a member) — forbidden, not "not found".
	if r := h.do("GET", "/v1/agents", editor, nil, tenantHdr(tenantB)); r.code != http.StatusForbidden {
		t.Fatalf("editor in B = %d, want 403", r.code)
	}

	// Viewer can read but not write in A.
	if r := h.do("GET", "/v1/agents", viewer, nil, tenantHdr(tenantA)); r.code != http.StatusOK {
		t.Fatalf("viewer list = %d %s", r.code, r.raw)
	}
	if r := h.do("POST", "/v1/agents", viewer, map[string]any{"name": "x", "kind": "y"}, tenantHdr(tenantA)); r.code != http.StatusForbidden {
		t.Fatalf("viewer create = %d, want 403", r.code)
	}

	// Multi-tenant isolation: tenant B (via superadmin) does not see A's agent.
	if r := h.do("GET", "/v1/agents", admin, nil, tenantHdr(tenantB)); r.code != http.StatusOK {
		t.Fatalf("admin list B = %d %s", r.code, r.raw)
	} else if items := r.body["items"].([]any); len(items) != 0 {
		t.Fatalf("tenant B leaked %d agents from A", len(items))
	}

	// Unauthenticated and not-found.
	if r := h.do("GET", "/v1/agents", "", nil, tenantHdr(tenantA)); r.code != http.StatusUnauthorized {
		t.Fatalf("no-auth = %d, want 401", r.code)
	}
	if r := h.do("GET", "/v1/agents/"+model.NewID().String(), editor, nil, tenantHdr(tenantA)); r.code != http.StatusNotFound {
		t.Fatalf("missing agent = %d, want 404", r.code)
	}
	// Reading the just-created agent works.
	if r := h.do("GET", "/v1/agents/"+agentID, editor, nil, tenantHdr(tenantA)); r.code != http.StatusOK {
		t.Fatalf("get agent = %d %s", r.code, r.raw)
	}
}

func TestBoundTokenCannotSwitchTenant(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenantA := h.createOrg(admin, "acme")
	tenantB := h.createOrg(admin, "globex")

	// Issue an admin-bound token for A.
	r := h.do("POST", "/v1/tokens", admin, map[string]any{"name": "ci", "tenant": tenantA.String(), "role": auth.RoleAdmin}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("issue token = %d %s", r.code, r.raw)
	}
	tok := r.body["token"].(string)

	// The token works for A with no header (its bound tenant is authoritative).
	if r := h.do("GET", "/v1/agents", tok, nil, nil); r.code != http.StatusOK {
		t.Fatalf("bound token list A = %d %s", r.code, r.raw)
	}
	// A header naming a DIFFERENT tenant is rejected (confused-deputy guard).
	if r := h.do("GET", "/v1/agents", tok, nil, tenantHdr(tenantB)); r.code != http.StatusForbidden {
		t.Fatalf("bound token to B = %d, want 403", r.code)
	}
	// whoami shows a token principal bound to A.
	if r := h.do("GET", "/v1/auth/whoami", tok, nil, nil); r.code != http.StatusOK || r.body["kind"] != "token" {
		t.Fatalf("whoami = %d %v", r.code, r.body)
	}
}

func TestAuditEndpoints(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// Generate some audited activity.
	for i := 0; i < 3; i++ {
		if r := h.do("POST", "/v1/agents", admin, map[string]any{"name": "a", "kind": "k"}, tenantHdr(tenant)); r.code != http.StatusCreated {
			t.Fatalf("create = %d %s", r.code, r.raw)
		}
	}
	// Read the ledger.
	if r := h.do("GET", "/v1/audit", admin, nil, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("audit list = %d %s", r.code, r.raw)
	} else if len(r.body["items"].([]any)) == 0 {
		t.Fatal("audit list empty")
	}
	// Checkpoint then verify: chain + checkpoints both OK.
	if _, _, err := h.signer.Checkpoint(context.Background(), h.st, tenant); err != nil {
		t.Fatal(err)
	}
	r := h.do("GET", "/v1/audit/verify", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("verify = %d %s", r.code, r.raw)
	}
	if r.code == http.StatusOK {
		if r.body["ok"] != true {
			t.Fatalf("verify = %d %s", r.code, r.raw)
		}
		cps := r.body["checkpoints"].(map[string]any)
		if cps["ok"] != true || cps["count"].(float64) < 1 {
			t.Fatalf("checkpoints = %v", cps)
		}
	}
	// Export in CEF.
	ex := h.do("GET", "/v1/audit/export?format=cef", admin, nil, tenantHdr(tenant))
	if ex.code != auditExportStatus || len(ex.raw) == 0 {
		t.Fatalf("export = %d", ex.code)
	}
	// Pubkey is available for offline verification.
	if r := h.do("GET", "/v1/audit/pubkey", admin, nil, tenantHdr(tenant)); r.code != http.StatusOK || r.body["public_key"] == "" {
		t.Fatalf("pubkey = %d %s", r.code, r.raw)
	}
	// OpenAPI document is served.
	if r := h.do("GET", "/openapi.json", "", nil, nil); r.code != http.StatusOK || r.body["openapi"] != "3.1.0" {
		t.Fatalf("openapi = %d %v", r.code, r.body["openapi"])
	}
}

func TestWhoamiSignedInEmail(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	r := h.do("GET", "/v1/auth/whoami", admin, nil, nil)
	if r.code != http.StatusOK || r.body["email"] != "root@x.io" {
		t.Fatalf("whoami email = %v (status %d), want signed-in email", r.body["email"], r.code)
	}
	tenant := h.createOrg(admin, "email-scope")
	issued := h.do("POST", "/v1/tokens", admin, map[string]any{"name": "ci", "tenant": tenant.String(), "role": auth.RoleAdmin}, nil)
	if issued.code != http.StatusCreated {
		t.Fatalf("issue token = %d", issued.code)
	}
	r = h.do("GET", "/v1/auth/whoami", issued.body["token"].(string), nil, nil)
	if r.code != http.StatusOK {
		t.Fatalf("token whoami = %d", r.code)
	}
	if _, exists := r.body["email"]; exists {
		t.Fatal("token principal exposed its owner's email")
	}
}

// A superadmin API token belongs to no organization, so a client that was given none has to
// be told the installation's only one; of several, none is named.
func TestWhoamiNamesTheOnlyOrganizationToAnInstallationCredential(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	issued := h.do("POST", "/v1/tokens", admin, map[string]any{"name": "ops", "superadmin": true}, nil)
	if issued.code != http.StatusCreated {
		t.Fatalf("issue token = %d %s", issued.code, issued.raw)
	}
	token := issued.body["token"].(string)
	var own []model.Org
	for _, o := range h.storedOrgs() {
		if !o.TenantID.IsSystem() {
			own = append(own, o)
		}
	}
	if len(own) != 1 {
		t.Fatalf("setup left %d organizations, want one", len(own))
	}
	if r := h.do("GET", "/v1/auth/whoami", token, nil, nil); r.body["only_tenant"] != own[0].TenantID.String() {
		t.Fatalf("only_tenant = %v, want the one organization %s", r.body["only_tenant"], own[0].TenantID)
	}
	if r := h.do("GET", "/v1/auth/whoami", admin, nil, nil); r.body["only_tenant"] != nil {
		t.Fatalf("a member of an organization was told another way to find it: %s", r.raw)
	}
	h.createOrg(admin, "second")
	if r := h.do("GET", "/v1/auth/whoami", token, nil, nil); r.body["only_tenant"] != nil {
		t.Fatalf("one of two organizations was named the only one: %s", r.raw)
	}
}

func (h *harness) storedOrgs() []model.Org {
	h.t.Helper()
	var orgs []model.Org
	if err := h.st.System(context.Background(), func(sys store.SystemScope) error {
		var err error
		orgs, err = sys.ListOrgs(context.Background())
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	visible := orgs[:0]
	for _, org := range orgs {
		if org.TenantID != model.SystemTenantID {
			visible = append(visible, org)
		}
	}
	return visible
}
