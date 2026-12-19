// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// aboveInfo keeps every log record above INFO: what an administrator reads as a fault.
type aboveInfo struct {
	mu    sync.Mutex
	lines []string
}

func (l *aboveInfo) Enabled(context.Context, slog.Level) bool { return true }
func (l *aboveInfo) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *aboveInfo) WithGroup(string) slog.Handler            { return l }
func (l *aboveInfo) Handle(_ context.Context, r slog.Record) error {
	if r.Level <= slog.LevelInfo {
		return nil
	}
	line := r.Level.String() + " " + r.Message
	r.Attrs(func(a slog.Attr) bool { line += " " + a.String(); return true })
	l.mu.Lock()
	l.lines = append(l.lines, line)
	l.mu.Unlock()
	return nil
}

func (l *aboveInfo) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.lines
	l.lines = nil
	return out
}

// abandonHarness is a harness whose engine and sign-in service log to logs.
func abandonHarness(t *testing.T, configure func(*api.Options), modules ...api.Module) (*harness, *aboveInfo) {
	t.Helper()
	logs := new(aboveInfo)
	previous := slog.Default()
	slog.SetDefault(slog.New(logs)) // the sign-in service logs to the default logger
	t.Cleanup(func() { slog.SetDefault(previous) })
	h := newHarnessOpts(t, func(o *api.Options) {
		o.Logger = slog.New(logs)
		if configure != nil {
			configure(o)
		}
	}, modules...)
	return h, logs
}

// leftAnswer is what one request was answered when its caller left after limit reads of
// the request's context. left is false when the request ended before that read.
type leftAnswer struct {
	limit int64
	left  bool
	code  int
	raw   string
	logs  []string
}

func (h *harness) serveWithin(ctx context.Context, method, path, token string, body any, hdr map[string]string) resp {
	h.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b)).WithContext(ctx)
	req.RemoteAddr = "10.0.0.1:1234"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	out := resp{code: rec.Code, raw: rec.Body.String(), hdr: rec.Header()}
	_ = json.Unmarshal(rec.Body.Bytes(), &out.body)
	return out
}

// leaveAtEveryPoint serves the request to a caller that stays, then once for each read of
// the request's context after which the caller can leave. after, when not nil, runs after
// each abandoned request.
func (h *harness) leaveAtEveryPoint(logs *aboveInfo, method, path, token string, body any, hdr map[string]string, after func(leftAnswer)) (resp, []leftAnswer) {
	h.t.Helper()
	stays := authtest.Staying(context.Background())
	whole := h.serveWithin(stays, method, path, token, body, hdr)
	stays.Close()
	logs.take()
	var answers []leftAnswer
	for limit := int64(0); limit < stays.Reads(); limit++ {
		leaves := authtest.NewLeaving(context.Background(), limit)
		r := h.serveWithin(leaves, method, path, token, body, hdr)
		a := leftAnswer{limit: limit, left: leaves.Left(), code: r.code, raw: r.raw, logs: logs.take()}
		leaves.Close()
		answers = append(answers, a)
		if after != nil {
			after(a)
		}
	}
	return whole, answers
}

// requireAbandoned408 holds the rule for a request whose caller holds the right: every
// answer is the whole request's or 408 request_abandoned, at least one is the 408, and
// nothing above INFO is logged.
func requireAbandoned408(t *testing.T, what string, whole resp, answers []leftAnswer) {
	t.Helper()
	abandoned := 0
	for _, a := range answers {
		switch {
		case a.code == http.StatusRequestTimeout && strings.Contains(a.raw, `"request_abandoned"`):
			abandoned++
		case a.code != whole.code:
			t.Errorf("%s: caller left after %d reads: %d %s, want 408 request_abandoned (or the whole request's %d)",
				what, a.limit, a.code, strings.TrimSpace(a.raw), whole.code)
		}
		if len(a.logs) > 0 {
			t.Errorf("%s: caller left after %d reads (answer %d): logged above INFO: %s",
				what, a.limit, a.code, strings.Join(a.logs, " | "))
		}
	}
	if abandoned == 0 {
		t.Errorf("%s: no point of %d was answered 408 request_abandoned; the sweep did not reach the decision", what, len(answers))
	}
}

// , path 1. The console leaves a page while the engine is still reading the
// credential of a request it sent: the read fails with the request, and the engine answered
// 401, which is the answer that tells a console its person is signed out.
func TestAbandonedRequestIsNotAnsweredAsSignedOut(t *testing.T) {
	h, logs := abandonHarness(t, nil)
	session := h.adminLogin()
	issued := h.do("POST", "/v1/tokens", session, map[string]any{"name": "ci", "superadmin": true}, nil)
	if issued.code != http.StatusCreated {
		t.Fatalf("issue token = %d %s", issued.code, issued.raw)
	}
	for name, credential := range map[string]string{"session": session, "API token": issued.body["token"].(string)} {
		whole, answers := h.leaveAtEveryPoint(logs, "GET", "/v1/auth/whoami", credential, nil, nil, nil)
		if whole.code != http.StatusOK {
			t.Fatalf("%s: whoami = %d %s", name, whole.code, whole.raw)
		}
		requireAbandoned408(t, name, whole, answers)
	}
}

// A credential the engine read and refused stays refused, whether or not its caller waits:
// the refusal is a decision, and only a decision that could not be made is abandoned.
func TestRefusedCredentialStaysRefusedWhenItsCallerLeaves(t *testing.T) {
	h, logs := abandonHarness(t, nil)
	h.adminLogin()
	second := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, nil)
	revoked := second.body["token"].(string)
	if out := h.do("POST", "/v1/auth/logout", revoked, nil, nil); out.code != http.StatusNoContent {
		t.Fatalf("logout = %d %s", out.code, out.raw)
	}
	whole, answers := h.leaveAtEveryPoint(logs, "GET", "/v1/auth/whoami", revoked, nil, nil, nil)
	if whole.code != http.StatusUnauthorized {
		t.Fatalf("a revoked session = %d %s, want 401", whole.code, whole.raw)
	}
	refusedAfterLeaving := 0
	for _, a := range answers {
		if a.code != http.StatusUnauthorized && a.code != http.StatusRequestTimeout {
			t.Errorf("caller left after %d reads: %d %s, want the 401 or 408", a.limit, a.code, a.raw)
		}
		if a.code == http.StatusUnauthorized && a.left {
			refusedAfterLeaving++
		}
	}
	if refusedAfterLeaving == 0 {
		t.Error("no request whose caller left after the credential was read kept its 401")
	}
}

// failingAuthStore fails the credential read with err while the caller is still there:
// the server's own dependency, not the caller.
type failingAuthStore struct {
	store.Store
	err atomic.Pointer[error]
}

func (s *failingAuthStore) AuthView(ctx context.Context, fn func(store.AuthScope) error) error {
	if err := s.err.Load(); err != nil {
		return *err
	}
	return s.Store.AuthView(ctx, fn)
}

// A credential that could not be read because the store failed, because a deadline of the
// server's own passed, or because the server canceled the read, is the retryable 503
// store_unavailable (uncheckableCredential): it says nothing about the credential, so it is
// neither a 401 nor, with its caller still there, the 408 of a caller who left.
func TestCredentialReadTheServerFailedKeepsItsAnswer(t *testing.T) {
	failing := new(failingAuthStore)
	h, _ := abandonHarness(t, func(o *api.Options) {
		failing.Store = o.Store
		o.Store = failing
		o.Authenticator = auth.NewAuthenticator(failing, nil)
	})
	admin := h.adminLogin()
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"store unavailable", fmt.Errorf("%w: connection refused", store.ErrStoreUnavailable), http.StatusServiceUnavailable},
		{"a deadline of the server's own", context.DeadlineExceeded, http.StatusServiceUnavailable},
		// The error names a cancellation, but the request's context is alive: the caller
		// is still there, so this is the server's failure and the answer stays closed.
		{"a cancellation that is not the caller's", context.Canceled, http.StatusServiceUnavailable},
	} {
		failing.err.Store(&tc.err)
		if r := h.do("GET", "/v1/auth/whoami", admin, nil, nil); r.code != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, r.code, r.raw, tc.want)
		}
	}
}

// lineageRead is an entity lineage read as the store serves it: it fails with the
// request's context, or with err when the server's side fails.
type lineageRead struct{ err atomic.Pointer[error] }

func (l *lineageRead) ResolveCoreEntity(ctx context.Context, tenant model.TenantID, _ api.CoreKind, id model.ID) (api.CoreEntityFacts, error) {
	if err := l.err.Load(); err != nil {
		return api.CoreEntityFacts{}, *err
	}
	if err := ctx.Err(); err != nil {
		return api.CoreEntityFacts{}, err
	}
	return api.CoreEntityFacts{ID: id, Tenant: tenant, Exists: true}, nil
}

// , path 2. An entity route reads the entity's lineage before it decides. When the
// caller leaves during that read the engine answered 503 entity_authorization_unavailable
// on a concealing route and the permission's 403 on a plain one, and logged an ERROR.
func TestAbandonedEntityRequestIsNotAnsweredAsUnavailableOrRefused(t *testing.T) {
	lineage := new(lineageRead)
	h, logs := abandonHarness(t, func(o *api.Options) {
		o.CoreEntityResolver = lineage
		o.PrincipalEvidenceProducer = presentEvidenceProducer{} // the module also mounts governed routes
	}, new(concealModule))
	admin := h.adminLogin()
	hdr := tenantHdr(h.createOrg(admin, "abandoned-entity"))
	for _, route := range []string{"conceal", "plain"} {
		path := "/v1/m/govconceal/" + route + "/" + model.NewID().String()
		whole, answers := h.leaveAtEveryPoint(logs, "GET", path, admin, nil, hdr, nil)
		if whole.code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, whole.code, whole.raw)
		}
		requireAbandoned408(t, route, whole, answers)

		// The lineage read the server failed keeps its closed answer and its ERROR line.
		failed := fmt.Errorf("%w: connection refused", store.ErrStoreUnavailable)
		lineage.err.Store(&failed)
		want := map[string]int{"conceal": http.StatusServiceUnavailable, "plain": http.StatusForbidden}[route]
		if r := h.do("GET", path, admin, nil, hdr); r.code != want {
			t.Errorf("%s with a failed lineage read = %d %s, want %d", route, r.code, r.raw, want)
		}
		if got := logs.take(); len(got) == 0 {
			t.Errorf("%s: a lineage read the server failed logged nothing above INFO", route)
		}
		lineage.err.Store(nil)
	}
}

// storeBackedPolicy is a scoped-grant engine and a deny overlay that read the store: each
// fails with the request's context, or with err when the server's side fails.
type storeBackedPolicy struct {
	scoped bool // fail in the scoped engine; otherwise in the overlay
	err    atomic.Pointer[error]
}

func (p *storeBackedPolicy) read(ctx context.Context) error {
	if err := p.err.Load(); err != nil {
		return *err
	}
	return ctx.Err()
}

func (p *storeBackedPolicy) Scoped(ctx context.Context, _ auth.Request) (auth.ScopedDecision, error) {
	if p.scoped {
		if err := p.read(ctx); err != nil {
			return auth.ScopedDecision{}, err
		}
	}
	return auth.ScopedDecision{}, nil
}

func (p *storeBackedPolicy) Evaluate(ctx context.Context, _ auth.Request) (auth.Decision, error) {
	if !p.scoped {
		if err := p.read(ctx); err != nil {
			return auth.Decision{}, err
		}
	}
	return auth.Decision{Allow: true}, nil
}

// , path 3's cause. The decision itself reads the store (scoped grants, the deny
// overlay). When the caller leaves during it, the authorizer fails closed, and the engine
// answered the permission's 403 and kept the denial in the authorization history, for a
// person who holds the right.
func TestAbandonedDecisionIsNeitherARefusalNorARecordedDenial(t *testing.T) {
	for _, engine := range []string{"scoped grants", "deny overlay"} {
		t.Run(engine, func(t *testing.T) {
			policy := &storeBackedPolicy{scoped: engine == "scoped grants"}
			recorder := new(recordedAuthorizations)
			h, logs := abandonHarness(t, func(o *api.Options) {
				o.Authorizer = auth.NewAuthorizer(policy, auth.WithScopedGrants(policy))
				o.AuthorizationRecorder = recorder
			})
			admin := h.adminLogin()
			hdr := tenantHdr(h.createOrg(admin, "abandoned-decision"))
			denials := func() (n int) {
				recorder.mu.Lock()
				defer recorder.mu.Unlock()
				for _, r := range recorder.records {
					if r.Outcome == auth.EvidenceDeny {
						n++
					}
				}
				return n
			}
			whole, answers := h.leaveAtEveryPoint(logs, "GET", "/v1/agents", admin, nil, hdr, nil)
			if whole.code != http.StatusOK {
				t.Fatalf("list agents = %d %s", whole.code, whole.raw)
			}
			requireAbandoned408(t, engine, whole, answers)
			if n := denials(); n != 0 {
				t.Errorf("%d abandoned decisions were kept as denied authorizations", n)
			}

			// The same engine failing on the server's side is a denial, as today, and is kept.
			failed := fmt.Errorf("%w: connection refused", store.ErrStoreUnavailable)
			policy.err.Store(&failed)
			if r := h.do("POST", "/v1/agents", admin, map[string]any{"name": "a", "kind": "claude-code"}, hdr); r.code != http.StatusForbidden {
				t.Errorf("a decision the server could not evaluate = %d %s, want 403", r.code, r.raw)
			}
			if n := denials(); n != 1 {
				t.Errorf("a decision the server could not evaluate left %d recorded denials, want 1", n)
			}
		})
	}
}

// A person without the right is refused wherever their request is abandoned, and a refusal
// the engine reached stays the refusal it is.
//
// The sweep checks that no point answers anything but the refusal or 408: nothing refused
// is ever answered as allowed, and a caller who leaves before the decision gets the 408.
// Which of those points come after the decision cannot be told from their order: the
// number of context reads a request makes changes from run to run (measured 83 to 104
// against 99 for the whole request), so "the last read" is not a fixed place past the
// decision. The refusal is therefore checked at the one place that is: the caller leaves
// in the authorization sink, which Authorize calls as the denial returns.
func TestRefusalStaysARefusalWhenItsCallerLeaves(t *testing.T) {
	policy := &storeBackedPolicy{scoped: true}
	h, logs := abandonHarness(t, func(o *api.Options) {
		o.Authorizer = auth.NewAuthorizer(policy, auth.WithScopedGrants(policy))
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "refused")
	_, viewer := h.authzMember(admin, "viewer@refused.test", "viewer-password-1", auth.RoleViewer, tenant)
	body := map[string]any{"name": "a", "kind": "claude-code"}
	whole, answers := h.leaveAtEveryPoint(logs, "POST", "/v1/agents", viewer, body, tenantHdr(tenant), nil)
	if whole.code != http.StatusForbidden {
		t.Fatalf("a viewer creating an agent = %d %s, want 403", whole.code, whole.raw)
	}
	abandoned := 0
	for _, a := range answers {
		switch a.code {
		case http.StatusRequestTimeout:
			abandoned++
		case http.StatusForbidden:
		default:
			t.Errorf("caller left after %d reads: %d %s, want the 403 or 408", a.limit, a.code, a.raw)
		}
	}
	if abandoned == 0 {
		t.Errorf("no point of %d was answered 408: a caller who left before the decision was not told so", len(answers))
	}

	// The caller leaves the moment the denial of agent:write returns from Authorize.
	leaves := authtest.Staying(context.Background())
	defer leaves.Close()
	var denied atomic.Bool
	ctx := auth.WithAuthorizationRecording(leaves, func(r auth.AuthorizationRecord) {
		if r.Outcome == auth.EvidenceDeny && r.Snapshot.Permission == "agent:write" && !denied.Swap(true) {
			leaves.Close()
		}
	})
	r := h.serveWithin(ctx, "POST", "/v1/agents", viewer, body, tenantHdr(tenant))
	if !denied.Load() || !leaves.Left() {
		t.Fatalf("the denial never returned (denied=%v, left=%v): %d %s", denied.Load(), leaves.Left(), r.code, r.raw)
	}
	if r.code != http.StatusForbidden {
		t.Errorf("a refusal whose caller left after it returned = %d %s, want its 403", r.code, r.raw)
	}
}

// , rule 4. A request abandoned during its check leaves nothing behind that a later
// request could use: after each one, the same person without the right is refused, and the
// person who holds it is served.
func TestAbandonedDecisionLeavesNothingForALaterRequest(t *testing.T) {
	policy := &storeBackedPolicy{scoped: true}
	lineage := new(lineageRead)
	h, logs := abandonHarness(t, func(o *api.Options) {
		o.Authorizer = auth.NewAuthorizer(policy, auth.WithScopedGrants(policy))
		o.CoreEntityResolver = lineage
		o.PrincipalEvidenceProducer = presentEvidenceProducer{}
	}, new(concealModule))
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "nothing-later")
	hdr := tenantHdr(tenant)
	_, outsider := h.authzMember(admin, "outsider@other.test", "outsider-password-1", auth.RoleViewer, h.createOrg(admin, "other"))
	_, viewer := h.authzMember(admin, "viewer@nothing-later.test", "viewer-password-1", auth.RoleViewer, tenant)
	write := map[string]any{"name": "a", "kind": "claude-code"}
	entity := "/v1/m/govconceal/conceal/" + model.NewID().String()
	plain := "/v1/m/govconceal/plain/" + model.NewID().String()
	for _, tc := range []struct {
		name, method, path, token string
		body                      any
		want                      int
	}{
		{"a viewer's write", "POST", "/v1/agents", viewer, write, http.StatusForbidden},
		{"another organization's member", "GET", "/v1/agents", outsider, nil, http.StatusForbidden},
		{"another organization's member on an entity", "GET", plain, outsider, nil, http.StatusForbidden},
		{"the administrator", "GET", "/v1/agents", admin, nil, http.StatusOK},
		{"the administrator on an entity", "GET", entity, admin, nil, http.StatusOK},
	} {
		whole, _ := h.leaveAtEveryPoint(logs, tc.method, tc.path, tc.token, tc.body, hdr, func(a leftAnswer) {
			if r := h.do(tc.method, tc.path, tc.token, tc.body, hdr); r.code != tc.want {
				t.Errorf("%s, after a request abandoned at read %d (answered %d): %d %s, want %d",
					tc.name, a.limit, a.code, r.code, r.raw, tc.want)
			}
		})
		if whole.code != tc.want {
			t.Fatalf("%s = %d %s, want %d", tc.name, whole.code, whole.raw, tc.want)
		}
	}
}

// A sign-in abandoned before its verdict is not a failed sign-in: it is answered 408,
// never 401, it is not written to the ledger as one, and it never counts toward the
// lockout, however many there are.
func TestAbandonedSignInIsNotAFailedSignIn(t *testing.T) {
	h, logs := abandonHarness(t, nil)
	admin := h.adminLogin()
	body := map[string]any{"email": "root@x.io", "password": "supersecret1"}
	for round := 0; round < 3; round++ { // more abandoned attempts than the lockout allows failures
		whole, answers := h.leaveAtEveryPoint(logs, "POST", "/v1/auth/login", "", body, nil, nil)
		if whole.code != http.StatusOK {
			t.Fatalf("round %d: sign-in = %d %s; abandoned sign-ins counted toward the lockout", round, whole.code, whole.raw)
		}
		requireAbandoned408(t, "sign-in", whole, answers)
	}

	// The window the sweep above cannot place, because it needs two goroutines: the caller
	// leaves while the sign-in's transaction runs, database/sql rolls the transaction back,
	// and the statement that restores the directory writer's tenant presentation, having
	// found the context live, meets the ended transaction. The seam ends the transaction at
	// the last point before that restore; the caller leaves at the next read of Err.
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	leaves := &leavesAfterTxEnd{Context: base, cancel: cancel}
	restore := sqlstore.SetAuthAuditBeforeRestoreHookForTest(func(ctx context.Context, tx *sql.Tx) {
		if ctx.Value(leavesAfterTxEndKey{}) != leaves || leaves.ended.Load() {
			return
		}
		if err := tx.Rollback(); err != nil {
			t.Errorf("end the sign-in's transaction before the restore: %v", err)
		}
		leaves.ended.Store(true)
	})
	t.Cleanup(restore) // a test that stops early still puts the hook back
	r := h.serveWithin(leaves, "POST", "/v1/auth/login", "", body, nil)
	restore()
	logged := logs.take()
	if !leaves.ended.Load() {
		t.Fatalf("the sign-in never reached the restore of its tenant presentation: %d %s", r.code, r.raw)
	}
	if base.Err() == nil {
		t.Fatalf("the caller never left: %d %s", r.code, r.raw)
	}
	if r.code != http.StatusRequestTimeout || !strings.Contains(r.raw, `"request_abandoned"`) {
		t.Errorf("sign-in whose transaction ended before the restore: %d %s, want 408 request_abandoned",
			r.code, strings.TrimSpace(r.raw))
	}
	// The 408 says what happened and nothing of how: the error under it names the store's
	// statement and the ended transaction, which are the server's and never the client's.
	if e, _ := r.body["error"].(map[string]any); e["message"] != "request abandoned" {
		t.Errorf("sign-in whose transaction ended before the restore: answer %s, want the message %q and no cause",
			strings.TrimSpace(r.raw), "request abandoned")
	}
	if len(logged) > 0 {
		t.Errorf("sign-in whose transaction ended before the restore: logged above INFO: %s", strings.Join(logged, " | "))
	}
	if again := h.do("POST", "/v1/auth/login", "", body, nil); again.code != http.StatusOK {
		t.Errorf("a sign-in after the abandoned one = %d %s, want 200", again.code, again.raw)
	}

	events := h.do("GET", "/v1/audit/system?limit=500", admin, nil, nil)
	if events.code != http.StatusOK {
		t.Fatalf("system audit = %d %s", events.code, events.raw)
	}
	if strings.Contains(events.raw, "auth.login.failed") {
		t.Errorf("abandoned sign-ins with the right password were recorded as failed: %s", events.raw)
	}
}

// leavesAfterTxEnd is a caller who leaves at the first read of Err after its sign-in's
// transaction was ended, and never at a read of Done. database/sql checks Done before a
// statement of a transaction, so the restore's statement finds the context live and the
// transaction ended, and the caller has left before the store answers: the order of the
// window between two goroutines, with no timing in it.
type leavesAfterTxEnd struct {
	context.Context
	cancel context.CancelFunc
	ended  atomic.Bool
}

type leavesAfterTxEndKey struct{}

func (c *leavesAfterTxEnd) Err() error {
	if c.ended.Load() {
		c.cancel()
	}
	return c.Context.Err()
}

func (c *leavesAfterTxEnd) Value(key any) any {
	if key == (leavesAfterTxEndKey{}) {
		return c
	}
	return c.Context.Value(key)
}

// The refusal test, at the entity door. A person without the right is refused there; when
// their caller leaves as that denial returns, in the authorization sink, the answer is
// still the refusal. The ungoverned collection door is
// TestRefusalStaysARefusalWhenItsCallerLeaves; the governed door's decision is
// core/auth TestGovernedDenialStaysADenialWhenItsCallerLeaves, because this harness
// cannot bring a denial through the governed HTTP door: a person who is no member is
// answered 503 route_decision_unavailable there (measured, job CGF7-wip2).
func TestRefusalAtTheEntityDoorStaysARefusalWhenItsCallerLeaves(t *testing.T) {
	h, _ := abandonHarness(t, func(o *api.Options) {
		o.CoreEntityResolver = new(lineageRead)
		o.PrincipalEvidenceProducer = presentEvidenceProducer{}
	}, new(concealModule))
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "refused-doors")
	_, outsider := h.authzMember(admin, "outsider@doors.test", "outsider-password-1", auth.RoleViewer, h.createOrg(admin, "other-doors"))
	hdr := tenantHdr(tenant)
	path := "/v1/m/govconceal/plain/" + model.NewID().String()
	whole := h.do("GET", path, outsider, nil, hdr)
	if whole.code != http.StatusForbidden {
		t.Fatalf("a person without the right = %d %s, want 403", whole.code, whole.raw)
	}
	leaves := authtest.Staying(context.Background())
	defer leaves.Close()
	var denied atomic.Bool
	ctx := auth.WithAuthorizationRecording(leaves, func(r auth.AuthorizationRecord) {
		if r.Outcome == auth.EvidenceDeny && r.Snapshot.Permission == concealPerm && !denied.Swap(true) {
			leaves.Close()
		}
	})
	r := h.serveWithin(ctx, "GET", path, outsider, nil, hdr)
	if !denied.Load() || !leaves.Left() {
		t.Fatalf("the denial never returned (denied=%v, left=%v): %d %s", denied.Load(), leaves.Left(), r.code, r.raw)
	}
	if r.code != http.StatusForbidden {
		t.Errorf("a refusal whose caller left after it returned = %d %s, want its 403", r.code, r.raw)
	}
}

// allLevelLogs captures every log record at INFO and above so tests can verify that
// abandoned entity reads do not emit misleading 503 entity_authorization_unavailable lines
// even at INFO level.
type allLevelLogs struct {
	mu    sync.Mutex
	lines []string
}

func (l *allLevelLogs) Enabled(context.Context, slog.Level) bool { return true }
func (l *allLevelLogs) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *allLevelLogs) WithGroup(string) slog.Handler            { return l }
func (l *allLevelLogs) Handle(_ context.Context, r slog.Record) error {
	line := r.Level.String() + " " + r.Message
	r.Attrs(func(a slog.Attr) bool { line += " " + a.String(); return true })
	l.mu.Lock()
	l.lines = append(l.lines, line)
	l.mu.Unlock()
	return nil
}

func (l *allLevelLogs) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.lines
	l.lines = nil
	return out
}

// Regression test: when a caller leaves during an entity lineage read on a
// concealing route, the engine answers 408 request_abandoned and must NOT log a spurious
// 503 entity_authorization_unavailable record at any log level.
func TestAbandonedEntityLineageDoesNotLog503Unavailable(t *testing.T) {
	allLogs := new(allLevelLogs)
	previous := slog.Default()
	slog.SetDefault(slog.New(allLogs))
	t.Cleanup(func() { slog.SetDefault(previous) })

	lineage := new(lineageRead)
	h := newHarnessOpts(t, func(o *api.Options) {
		o.Logger = slog.New(allLogs)
		o.CoreEntityResolver = lineage
		o.PrincipalEvidenceProducer = presentEvidenceProducer{}
	}, new(concealModule))
	admin := h.adminLogin()
	hdr := tenantHdr(h.createOrg(admin, "abandoned-entity-log"))
	path := "/v1/m/govconceal/conceal/" + model.NewID().String()

	stays := authtest.Staying(context.Background())
	whole := h.serveWithin(stays, "GET", path, admin, nil, hdr)
	stays.Close()
	if whole.code != http.StatusOK {
		t.Fatalf("%s = %d %s, want 200", path, whole.code, whole.raw)
	}
	allLogs.take()

	abandoned := 0
	for limit := int64(0); limit < stays.Reads(); limit++ {
		leaves := authtest.NewLeaving(context.Background(), limit)
		r := h.serveWithin(leaves, "GET", path, admin, nil, hdr)
		lines := allLogs.take()
		leaves.Close()
		if r.code == http.StatusRequestTimeout && strings.Contains(r.raw, `"request_abandoned"`) {
			abandoned++
		} else if r.code != http.StatusOK {
			t.Errorf("caller left after %d reads: %d %s, want 408 request_abandoned or 200", limit, r.code, r.raw)
		}
		for _, line := range lines {
			if strings.Contains(line, "entity_authorization_unavailable") || strings.Contains(line, "status=503") {
				t.Errorf("caller left after %d reads (answer %d): logged misleading 503 unavailability: %s", limit, r.code, line)
			}
		}
	}
	if abandoned == 0 {
		t.Fatalf("no point of %d was answered 408 request_abandoned", stays.Reads())
	}
}
