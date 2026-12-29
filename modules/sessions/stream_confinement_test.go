// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// Keep this beside the existing mounted Sessions harness: the test needs the
// real fold and broker counters as well as the HTTP bytes, with no product seam.
// Governance uses its real deny overlay and scoped-grant engine, no authored
// policies/grants. Recorder is explicitly not required in this fixture.
type streamConfinementFixture struct {
	gov *governance.Module
	ss  api.Module
	*harness
	authr  *auth.Authenticator
	authz  *auth.Authorizer
	server *httptest.Server
}

func newStreamConfinementFixture(t *testing.T, cfg store.Config, configure ...func(*api.Options)) *streamConfinementFixture {
	t.Helper()
	return newStreamConfinementFixtureWith(t, cfg, nil, configure...)
}

// newStreamConfinementFixtureWith is newStreamConfinementFixture with the governance
// module built from govOpts (the edition its grant route authors at, for one).
func newStreamConfinementFixtureWith(t *testing.T, cfg store.Config, govOpts []governance.Option, configure ...func(*api.Options)) *streamConfinementFixture {
	t.Helper()
	return newStreamConfinementFixtureScoped(t, cfg, govOpts, nil, configure...)
}

// newStreamConfinementFixtureScoped is newStreamConfinementFixtureWith with the source
// scoping module scopes builds beside governance registered and given its data, so the
// real assignment resolver decides who may use which tool. Nil registers none.
func newStreamConfinementFixtureScoped(t *testing.T, cfg store.Config, govOpts []governance.Option, scopes func(*governance.Module) api.Module, configure ...func(*api.Options)) *streamConfinementFixture {
	t.Helper()
	m, gov := New(), governance.New(govOpts...)
	var ss api.Module
	if scopes != nil {
		ss = scopes(gov)
	}
	ctx := context.Background()
	cfg.DirectoryChanged = m.DirectoryChanged // as boot binds it
	register := func(reg store.ExtensionRegistry) error {
		if err := m.RegisterSchema(reg); err != nil {
			return err
		}
		if sp, ok := ss.(interface {
			RegisterSchema(store.ExtensionRegistry) error
		}); ok {
			if err := sp.RegisterSchema(reg); err != nil {
				return err
			}
		}
		return gov.RegisterSchema(reg)
	}
	var (
		st  store.Store
		err error
	)
	if ss == nil {
		st, err = openSessionsGovernanceTemplateStore(ctx, t, cfg, register)
	} else {
		st, err = engine.Open(ctx, cfg, register)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error {
		_, err := sys.EnsureSystemTenant(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	m.UseData(api.NewModuleData(st))
	bindStoreStanding(m, st)
	gov.UseData(api.NewModuleData(st))
	if dc, ok := ss.(api.DataConsumer); ok {
		dc.UseData(api.NewModuleData(st))
	}
	m.UseFolderGuard(gov) // as boot binds it
	stopModuleAtCleanup(t, m)
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	setup := secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token"))
	plaintext, _, err := setup.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	authr := auth.NewAuthenticator(st, nil)
	authz := auth.NewAuthorizer(gov.RequestEvaluator(), auth.WithScopedGrants(gov.ScopedGrants()))
	m.WorkAuthorizer = authz // the engine's authorizer, as boot.go wires it
	m.LauncherStanding = authr
	gov.UseFolderRightsChanged(func(ctx context.Context, tenant model.TenantID) { m.StopForLostFolders(ctx, tenant) })
	opts := api.Options{
		Store: st, Authenticator: authr, Authorizer: authz, Signer: signer,
		SetupToken: setup, Version: "test", Modules: []api.Module{m, gov},
	}
	if ss != nil {
		opts.Modules = append(opts.Modules, ss)
	}
	for _, c := range configure {
		c(&opts)
	}
	srv, err := api.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	t.Log("mounted Sessions + Governance; real auth/RBAC/scoped grants; no authored policies; recorder not required")
	return &streamConfinementFixture{
		harness: &harness{t: t, m: m, srv: srv, st: st, setupTok: plaintext},
		gov:     gov, ss: ss, authr: authr, authz: authz, server: ts,
	}
}

func (f *streamConfinementFixture) member(t *testing.T, admin string, tenant model.TenantID, email string, ws model.ID) string {
	t.Helper()
	return f.memberAs(t, admin, tenant, email, ws, auth.RoleEditor)
}

// memberAs is member with role: the readers of observed rows and of runs no person
// launched are administrators.
func (f *streamConfinementFixture) memberAs(t *testing.T, admin string, tenant model.TenantID, email string, ws model.ID, role string) string {
	t.Helper()
	r := f.doJSON("POST", "/v1/users", admin, map[string]any{
		"email": email, "password": "memberpass1",
		"tenant": tenant.String(), "role": role, "workspace_id": ws.String(),
	}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("create user = %d %s", r.code, r.raw)
	}
	r = f.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "memberpass1"}, nil)
	if r.code != http.StatusOK {
		t.Fatalf("login = %d %s", r.code, r.raw)
	}
	return r.body["token"].(string)
}

func (f *streamConfinementFixture) get(t *testing.T, path, token string, tenant model.TenantID) *http.Response {
	t.Helper()
	// Same 3s bound as TestSessionsStream. Cancellation is registered after the
	// server cleanup, so a failed assertion cannot leave an open handler behind.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, "GET", f.server.URL+"/v1/m/sessions/"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("X-Olivares-Tenant", tenant.String())
	res, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// newestSubscriberWorkspace is the department filter the broker installed on its most
// recent subscription, and whether that subscription is still registered.
func newestSubscriberWorkspace(m *Module) (model.ID, bool) {
	m.broker.mu.Lock()
	defer m.broker.mu.Unlock()
	sub, ok := m.broker.subs[m.broker.next-1]
	if !ok {
		return "", false
	}
	return sub.workspace, true
}

func streamBrokerCounts(m *Module) (next, subscribers int) {
	m.broker.mu.Lock()
	defer m.broker.mu.Unlock()
	return m.broker.next, len(m.broker.subs)
}

func (f *streamConfinementFixture) publish(t *testing.T, tenant model.TenantID, ref, sentinel string) {
	t.Helper()
	if err := f.m.onEdge(context.Background(), tenant.String(), sessEdge(ref, "file", sentinel, sdkmodel.ModeRead, "Read", time.Now())); err != nil {
		t.Fatal(err)
	}
	t.Logf("fold committed and published tenant=%s ref=%s sentinel=%s", tenant, ref, sentinel)
}

func streamConnected(t *testing.T, res *http.Response) *bufio.Reader {
	t.Helper()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("stream = %d headers=%v body=%s", res.StatusCode, res.Header, body)
	}
	r := bufio.NewReader(res.Body)
	for _, want := range []string{": connected\n", "\n"} {
		line, err := r.ReadString('\n')
		if err != nil || line != want {
			t.Fatalf("connected = %q, %v; want %q", line, err, want)
		}
	}
	t.Logf("subscription acknowledged: status=%d headers=%v prelude=: connected", res.StatusCode, res.Header)
	return r
}

func streamSession(t *testing.T, r *bufio.Reader) liveDTO {
	t.Helper()
	line, err := r.ReadString('\n')
	if err != nil || line != "event: session\n" {
		t.Fatalf("event = %q, %v", line, err)
	}
	data, err := r.ReadString('\n')
	if err != nil || !strings.HasPrefix(data, "data: ") {
		t.Fatalf("data = %q, %v", data, err)
	}
	var dto liveDTO
	if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &dto); err != nil {
		t.Fatal(err)
	}
	if line, err := r.ReadString('\n'); err != nil || line != "\n" {
		t.Fatalf("frame terminator = %q, %v", line, err)
	}
	t.Logf("captured event: session\n%s", strings.TrimSpace(data))
	return dto
}

func TestSuperadminTenantOwnerStreamConfinement(t *testing.T) {
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "superadmin-stream")
	ctx := t.Context()
	principal, err := f.authr.Authenticate(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	var workspace model.ID
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		row, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Confined", Slug: "confined-owner", Status: model.StatusActive})
		workspace = row.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Seed a stored boundary; account joining still requires holder consent.
	var membership model.Membership
	if err := f.st.AuthMutate(ctx, func(sc store.AuthScope) error {
		var err error
		membership, err = sc.Memberships().Create(ctx, model.Membership{UserID: principal.UserID,
			TargetTenantID: tenant, Role: auth.RoleOwner, WorkspaceID: workspace})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	resolve := func() auth.Principal {
		t.Helper()
		current, err := f.authr.Authenticate(ctx, admin)
		if err != nil {
			t.Fatal(err)
		}
		ref, ok := current.Ref()
		if !ok {
			t.Fatal("authenticated superadmin has no session reference")
		}
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		owner, err := f.authr.ResolvePrincipalScope(bounded, ref, tenant)
		if err != nil {
			t.Fatal(err)
		}
		if role, member := owner.RoleIn(tenant); !owner.Superadmin || !member || role != auth.RoleOwner {
			t.Fatal("superadmin was not admitted as the explicit tenant owner")
		}
		return owner
	}
	owner := resolve()
	if actual, confined := owner.ConfinedWorkspaceIn(tenant); !confined || actual != workspace {
		t.Fatal("owner admission did not retain workspace confinement")
	}
	before, active := streamBrokerCounts(f.m)
	data := &streamFailingData{err: errors.New("fixture store unavailable")}
	rec := httptest.NewRecorder()
	f.m.handleStream(rec, httptest.NewRequest("GET", "/stream?live_ref="+model.NewID().String(), nil), api.ModuleContext{
		Principal: owner, Tenant: tenant, Data: data,
	})
	if rec.Code == http.StatusOK {
		t.Fatalf("confined owner's exact stream over an unreadable store = %d, want a refusal", rec.Code)
	}
	if next, subscribers := streamBrokerCounts(f.m); next != before || subscribers != active {
		t.Fatal("confined owner subscribed over an unreadable store")
	}
	// A person placed in a department works there: the confined owner's
	// stream opens, and the broker keeps it to their department, where it answered 403.
	confinedStream := f.get(t, "stream", admin, tenant)
	_ = streamConnected(t, confinedStream)
	if ws, ok := newestSubscriberWorkspace(f.m); !ok || ws != workspace {
		t.Fatalf("confined owner's subscription department = %q (registered %v), want %s", ws, ok, workspace)
	}
	_ = confinedStream.Body.Close()
	waitFor(t, "confined owner stream closes", func() bool { _, n := streamBrokerCounts(f.m); return n == active })
	if err := f.st.AuthMutate(ctx, func(sc store.AuthScope) error {
		row, err := sc.Memberships().Get(ctx, membership.ID)
		if err != nil {
			return err
		}
		row.WorkspaceID = ""
		_, err = sc.Memberships().Update(ctx, row)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, confined := resolve().ConfinedWorkspaceIn(tenant); confined {
		t.Fatal("unconfined owner retained a stale workspace boundary")
	}
	response := f.get(t, "stream", admin, tenant)
	_ = streamConnected(t, response)
	_ = response.Body.Close()
	waitFor(t, "unconfined owner stream closes", func() bool { _, n := streamBrokerCounts(f.m); return n == active })
}

func TestSessionsStreamConfinement(t *testing.T) {
	backends := []struct {
		name   string
		config func(*testing.T) store.Config
	}{{"sqlite", func(*testing.T) store.Config { return store.Config{Engine: store.EngineSQLite, DSN: ":memory:"} }}}
	if enginetest.PostgresAvailable(t) {
		backends = append(backends, struct {
			name   string
			config func(*testing.T) store.Config
		}{
			"postgres", func(t *testing.T) store.Config {
				pg := enginetest.IsolatedPostgres(t)
				return store.Config{Engine: store.EnginePostgres, DSN: pg.App, AdminDSN: pg.Admin}
			},
		})
	} else {
		t.Log("Postgres NOT exercised: no configured disposable server")
	}
	for _, be := range backends {
		t.Run(be.name, func(t *testing.T) {
			f := newStreamConfinementFixture(t, be.config(t))
			admin := f.adminLogin()
			tenant := f.createOrg(admin, "stream-s0")
			var workspace model.ID
			ctx := context.Background()
			if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
				ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Confined", Slug: "confined", Status: model.StatusActive})
				workspace = ws.ID
				return err
			}); err != nil {
				t.Fatal(err)
			}
			token := f.member(t, admin, tenant, "confined@s0.test", workspace)
			principal, err := f.authr.Authenticate(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			ws, confined := principal.ConfinedWorkspaceIn(tenant)
			if !confined || ws != workspace || principal.Superadmin {
				t.Fatalf("real membership unresolved: workspace=%s confined=%t superadmin=%t", ws, confined, principal.Superadmin)
			}
			decision := f.authz.Authorize(ctx, auth.Request{Principal: principal, Tenant: tenant, Permission: permLiveRead, Resource: auth.ResourceFor(permLiveRead)})
			if !decision.Allow {
				t.Fatalf("collection authorization must reach handler: %+v", decision)
			}
			t.Logf("authenticated user=%s tenant=%s confined=%s collection decision=%+v", principal.Actor(), tenant, ws, decision)
			f.publish(t, tenant, "s0-public-session", "s0-before-subscription")
			row, ok := getLive(t, f.m, f.st, tenant, "s0-public-session")
			if !ok {
				t.Fatal("seed fold did not create live row")
			}
			// A person placed in a department works there: /live answers 200
			// with the managed rows of their department's runs they may read, where it
			// answered 403 for every such person. The observed row carries no run and so
			// no lineage: it is hidden from the confined reader, never shown.
			live := f.get(t, "live", token, tenant)
			body, err := io.ReadAll(live.Body)
			if err != nil || live.StatusCode != http.StatusOK || strings.Contains(string(body), "s0-public-session") {
				t.Fatalf("same principal /live = %d %s err=%v, want 200 without the observed row", live.StatusCode, body, err)
			}
			t.Logf("same principal /live status=%d headers=%v body=%s", live.StatusCode, live.Header, body)
			liveID := row.String("id")
			selectors := []struct{ name, query string }{
				{"global", ""},
				{"legacy", "?ref=s0-public-session"},
				{"legacy-empty", "?ref="},
				{"exact", "?live_ref=" + liveID},
				{"exact-absent", "?live_ref=" + model.NewID().String()},
				{"exact-malformed", "?live_ref=malformed"},
				{"exact-empty", "?live_ref="},
				{"intersection", "?ref=s0-public-session&live_ref=" + liveID},
				{"intersection-empty", "?ref=another&live_ref=" + liveID},
				{"exact-empty-first", "?live_ref=&live_ref=" + liveID},
				{"exact-valid-first", "?live_ref=" + liveID + "&live_ref="},
				{"exact-malformed-first", "?live_ref=bad&live_ref=" + liveID},
				{"legacy-empty-first", "?ref=&ref=s0-public-session"},
				{"legacy-repeated", "?ref=s0-public-session&ref=another"},
				{"workspace-selectors", "?workspace_id=" + workspace.String() + "&core_workspace_id=" + workspace.String()},
				{"workspace-empty-repeated", "?workspace_id=&workspace_id=anywhere&core_workspace_id="},
			}
			// Every selector either names a row or run the confined reader cannot read,
			// answered 404 with no subscription, or opens a stream the broker keeps to
			// their department (it answered 403 to every such person). The
			// observed row names no run and so no department: the broker never offers it
			// to them (TestBrokerKeepsADepartmentReaderToItsDepartment).
			for _, tc := range selectors {
				t.Run("confined/"+tc.name, func(t *testing.T) {
					next, subs := streamBrokerCounts(f.m)
					res := f.get(t, "stream"+tc.query, token, tenant)
					if res.StatusCode == http.StatusOK {
						_ = streamConnected(t, res)
						if ws, ok := newestSubscriberWorkspace(f.m); !ok || ws != workspace {
							t.Fatalf("confined subscription department = %q (registered %v), want %s", ws, ok, workspace)
						}
						_ = res.Body.Close()
						waitFor(t, "confined subscriber cancellation", func() bool { _, n := streamBrokerCounts(f.m); return n == subs })
						return
					}
					assertStreamDenied(t, res, http.StatusNotFound, "", "")
					if after, active := streamBrokerCounts(f.m); after != next || active != subs {
						t.Fatalf("refusal registered a subscriber: before=%d/%d after=%d/%d", next, subs, after, active)
					}
				})
			}

			t.Run("unreadable-store-subscribes-nothing", func(t *testing.T) {
				// A real resolved principal, with no usable store: the exact selector
				// cannot be proven readable, so the stream is refused and nothing is
				// subscribed, never opened on the strength of the confinement alone.
				next, subs := streamBrokerCounts(f.m)
				data := &streamFailingData{err: errors.New("fixture store unavailable")}
				rec := httptest.NewRecorder()
				f.m.handleStream(rec, httptest.NewRequest("GET", "/stream?live_ref="+liveID, nil), api.ModuleContext{
					Principal: principal, Tenant: tenant, Data: data,
				})
				if rec.Code == http.StatusOK {
					t.Fatalf("exact stream over an unreadable store = %d, want a refusal", rec.Code)
				}
				if after, active := streamBrokerCounts(f.m); after != next || active != subs {
					t.Fatal("an unreadable store subscribed the confined reader")
				}
			})

			// Observed rows are an administrator's read: the readers are administrators.
			wide := f.memberAs(t, admin, tenant, "wide@s0.test", "", auth.RoleAdmin)
			other := f.createOrg(admin, "other-s0")
			otherReader := f.memberAs(t, admin, other, "other@s0.test", "", auth.RoleAdmin)
			// A user confined in T but tenant-wide in U must retain authority in U.
			root, err := f.authr.Authenticate(ctx, admin)
			if err != nil {
				t.Fatal(err)
			}
			// Both accounts below already exist and are not members of the tenant
			// they are placed in, so a grant would not join them: the memberships
			// are seeded through the store, as memberships that predate that rule.
			seedEditor := func(user model.ID, in model.TenantID, ws model.ID, role string) {
				t.Helper()
				if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
					_, err := as.Memberships().Create(ctx, model.Membership{UserID: user, TargetTenantID: in, Role: role, WorkspaceID: ws})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			// In U it reads the observed rows, an administrator's read.
			seedEditor(principal.UserID, other, "", auth.RoleAdmin)
			// A superadmin carrying this stored confinement is kept to that department too.
			seedEditor(root.UserID, tenant, workspace, auth.RoleEditor)
			root, err = f.authr.Authenticate(ctx, admin)
			if err != nil {
				t.Fatal(err)
			}
			if w, c := root.ConfinedWorkspaceIn(tenant); !root.Superadmin || !c || w != workspace {
				t.Fatal("superadmin confinement precondition missing")
			}

			t.Run("tenant-wide-selectors-and-close", func(t *testing.T) {
				testStreamAuthorizedSelectors(t, f, tenant, other, liveID, wide, otherReader)
			})
			// The preceding close exercise closes the broker permanently. Replacing
			// it is test-only fixture reset, performed after every handler reached EOF.
			f.m.broker = newBroker()
			for _, tc := range []struct {
				name, token, query string
				tenant             model.TenantID
			}{
				{"confinement-in-different-tenant", token, "", other},
			} {
				t.Run(tc.name, func(t *testing.T) {
					before, active := streamBrokerCounts(f.m)
					res := f.get(t, "stream"+tc.query, tc.token, tc.tenant)
					r := streamConnected(t, res)
					f.publish(t, tc.tenant, "s0-public-session", "s0-authorized")
					if dto := streamSession(t, r); dto.CurrentResource != "s0-authorized" {
						t.Fatalf("authorized DTO=%+v", dto)
					}
					_ = res.Body.Close()
					waitFor(t, "HTTP cancellation releases subscriber", func() bool { _, n := streamBrokerCounts(f.m); return n == active })
					if next, _ := streamBrokerCounts(f.m); next != before+1 {
						t.Fatal("missing real subscription")
					}
				})
			}
			for _, tc := range []struct {
				name, token, query string
				tenant             model.TenantID
				status             int
			}{
				{"anonymous", "", "", tenant, http.StatusUnauthorized},
				// The confined superadmin's own stream opens, kept to its department;
				// the observed row it names is not theirs to read.
				{"confined-superadmin-exact", admin, "?live_ref=" + liveID, tenant, http.StatusNotFound},
				{"foreign-tenant", wide, "", other, http.StatusForbidden},
				{"exact-foreign-row", otherReader, "?live_ref=" + liveID, other, http.StatusNotFound},
				{"exact-missing", wide, "?live_ref=" + model.NewID().String(), tenant, http.StatusNotFound},
				{"exact-malformed", wide, "?live_ref=bad", tenant, http.StatusNotFound},
			} {
				t.Run("existing-denials/"+tc.name, func(t *testing.T) {
					before, active := streamBrokerCounts(f.m)
					assertStreamDenied(t, f.get(t, "stream"+tc.query, tc.token, tc.tenant), tc.status, "", "")
					if next, n := streamBrokerCounts(f.m); next != before || n != active {
						t.Fatal("denial subscribed")
					}
				})
			}
			t.Run("backpressure", func(t *testing.T) {
				slow, cancelSlow := f.m.broker.subscribe(tenant, "")
				defer cancelSlow()
				fast, cancelFast := f.m.broker.subscribe(tenant, "")
				defer cancelFast()
				for i := 0; i < cap(slow)+2; i++ {
					f.publish(t, tenant, "s0-backpressure", "s0-progress")
					select {
					case dto := <-fast:
						if dto.EventCount != int64(i+1) {
							t.Fatalf("fast reader lost progress: %+v", dto)
						}
					default:
						t.Fatal("committed fold was not delivered to fast subscriber")
					}
				}
				if len(slow) != cap(slow) {
					t.Fatalf("slow buffer=%d want=%d", len(slow), cap(slow))
				}
				t.Logf("%d committed folds; slow buffer bounded at %d; fast reader received all", cap(slow)+2, cap(slow))
			})

			// Restore the administrator's tenant-wide membership before authoring
			// the unrelated policy control; confined owners cannot publish tenant policy.
			if err := f.st.AuthMutate(ctx, func(sc store.AuthScope) error {
				members, _, err := sc.Memberships().List(ctx, model.Query{Filters: []model.Filter{
					{Column: "user_id", Op: model.OpEq, Value: root.UserID.String()},
					{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
				}})
				if err != nil || len(members) != 1 {
					return errors.New("fixture superadmin membership unavailable")
				}
				members[0].WorkspaceID = ""
				_, err = sc.Memberships().Update(ctx, members[0])
				return err
			}); err != nil {
				t.Fatal(err)
			}
			// An authored deny removes the reader's effective Sessions permission.
			// This is the real policy path, not an Allow=true/false authorization stub.
			policy := f.doJSON("POST", "/v1/m/governance/policies", admin, map[string]any{
				"name": "deny-live-read", "kind": "abac", "enabled": true,
				"spec": map[string]any{"rules": []any{map[string]any{"deny": true, "resource": "live", "verb": "read"}}},
			}, tenantHdr(tenant))
			if policy.code != http.StatusCreated {
				t.Fatalf("deny policy = %d %s", policy.code, policy.raw)
			}
			t.Run("effective-permission-denied", func(t *testing.T) {
				before, active := streamBrokerCounts(f.m)
				assertStreamDenied(t, f.get(t, "stream", wide, tenant), http.StatusForbidden, "", "")
				if next, n := streamBrokerCounts(f.m); next != before || n != active {
					t.Fatal("policy denial subscribed")
				}
			})
		})
	}
}

func assertStreamDenied(t *testing.T, res *http.Response, status int, code, message string) {
	t.Helper()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != status {
		t.Fatalf("denial = %d %s err=%v, want %d", res.StatusCode, body, err, status)
	}
	if message != "" {
		// The documented envelope for this code, error.remedy included.
		want, err := json.Marshal(api.ErrorBody(code, message))
		if err != nil || strings.TrimSpace(string(body)) != string(want) {
			t.Fatalf("denial body=%s, want %s", body, want)
		}
	}
	if strings.Contains(res.Header.Get("Content-Type"), "event-stream") || res.Header.Get("X-Accel-Buffering") != "" || res.Header.Get("Cache-Control") == "no-cache" || res.Header.Get("Connection") == "keep-alive" {
		t.Fatalf("denial committed SSE headers: %v", res.Header)
	}
	for _, s := range []string{": connected", ": ping", "event: session", "s0-public-sentinel"} {
		if strings.Contains(string(body), s) {
			t.Fatalf("SSE bytes in denial: %s", body)
		}
	}
	t.Logf("denial completed: status=%d headers=%v body=%s", res.StatusCode, res.Header, body)
}

func testStreamAuthorizedSelectors(t *testing.T, f *streamConfinementFixture, tenant, other model.TenantID, liveID, wide, otherReader string) {
	t.Helper()
	// Sequential publication + stream EOF are the negative-delivery barriers.
	// Each subscribed stream must drain exactly its admitted frames before EOF;
	// a missing publish, missing subscription or delayed reader cannot prove absence.
	type subscription struct {
		name, query, token string
		tenant             model.TenantID
		want               []string
		reader             *bufio.Reader
	}
	subscriptions := []subscription{
		{name: "global", token: wide, tenant: tenant, want: []string{"s0-unrelated", "s0-selected"}},
		{name: "legacy", query: "?ref=s0-public-session", token: wide, tenant: tenant, want: []string{"s0-selected"}},
		{name: "exact", query: "?live_ref=" + liveID, token: wide, tenant: tenant, want: []string{"s0-selected"}},
		{name: "intersection", query: "?ref=s0-public-session&live_ref=" + liveID, token: wide, tenant: tenant, want: []string{"s0-selected"}},
		{name: "empty-intersection", query: "?ref=unrelated&live_ref=" + liveID, token: wide, tenant: tenant},
		{name: "other-tenant", token: otherReader, tenant: other, want: []string{"s0-other-progress"}},
		{name: "ignored-workspace", query: "?workspace_id=ignored&core_workspace_id=ignored", token: wide, tenant: tenant, want: []string{"s0-unrelated", "s0-selected"}},
		{name: "empty-first", query: "?live_ref=&live_ref=" + liveID, token: wide, tenant: tenant, want: []string{"s0-unrelated", "s0-selected"}},
	}
	for i := range subscriptions {
		s := &subscriptions[i]
		s.reader = streamConnected(t, f.get(t, "stream"+s.query, s.token, s.tenant))
	}
	_, n := streamBrokerCounts(f.m)
	if n != len(subscriptions) {
		t.Fatalf("subscribers=%d want %d", n, len(subscriptions))
	}
	f.publish(t, tenant, "unrelated", "s0-unrelated")
	f.publish(t, tenant, "s0-public-session", "s0-selected")
	f.publish(t, other, "s0-public-session", "s0-other-progress")
	// All folds and broker sends returned. Closing drains queued frames and
	// terminates HTTP: absence is checked against EOF, never an idle sleep.
	f.m.broker.close()
	for _, s := range subscriptions {
		t.Run(s.name, func(t *testing.T) {
			for _, sentinel := range s.want {
				if dto := streamSession(t, s.reader); dto.CurrentResource != sentinel {
					t.Fatalf("resource=%s want=%s", dto.CurrentResource, sentinel)
				}
			}
			extra, err := io.ReadAll(s.reader)
			if err != nil || len(extra) != 0 {
				t.Fatalf("unexpected frames before EOF: %s err=%v", extra, err)
			}
			t.Log("publication barrier completed; admitted frames drained; clean HTTP EOF")
		})
	}
	if _, n := streamBrokerCounts(f.m); n != 0 {
		t.Fatalf("broker close left %d subscribers", n)
	}
}

// Supplemental handler checks isolate admission from the descriptor and keep
// unrelated selector-store failures distinguishable. The causal proof above is
// mounted HTTP with real authority; these are not substitutes for that chain.
type streamFailingData struct {
	api.ScopedData
	err   error
	views int
}

func (d *streamFailingData) View(context.Context, func(store.Scope) error) error {
	d.views++
	return d.err
}

// TestRunStreamAsksTheRunReadRule: a run_ref subscription carries only that run's managed
// row, and asks the rule GET /runs/{ref} asks. A colleague whose run read an authored policy
// denies is answered as that read answers them, and subscribes nothing.
func TestRunStreamAsksTheRunReadRule(t *testing.T) {
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "run-stream")
	// run-ours has no launcher: a run no person launched is an administrator's read.
	colleague := f.memberAs(t, admin, tenant, "colleague@run-stream.test", "", auth.RoleAdmin)
	var ws model.ID
	if err := f.st.View(t.Context(), tenant, func(sc store.Scope) error {
		w, err := sc.DefaultWorkspace(t.Context())
		ws = w.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	seedRunIn(t, f.st, tenant, "run-ours", ws)
	reader := streamConnected(t, f.get(t, "stream?run_ref=run-ours", colleague, tenant))
	f.m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: "row-theirs", RunRef: "run-theirs", CurrentResource: "s0-their-run"}})
	f.m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: "row-ours", RunRef: "run-ours", CurrentResource: "s0-our-run"}})
	if dto := streamSession(t, reader); dto.CurrentResource != "s0-our-run" {
		t.Fatalf("run_ref stream carried %q first, want s0-our-run", dto.CurrentResource)
	}

	policy := f.doJSON("POST", "/v1/m/governance/policies", admin, map[string]any{
		"name": "deny-run-read", "kind": "abac", "enabled": true,
		"spec": map[string]any{"rules": []any{map[string]any{"deny": true, "permission": "sessions:run:read"}}},
	}, tenantHdr(tenant))
	if policy.code != http.StatusCreated {
		t.Fatalf("deny policy = %d %s", policy.code, policy.raw)
	}
	read := f.do("GET", "/v1/m/sessions/runs/run-ours", colleague, tenantHdr(tenant))
	if read.code == http.StatusOK {
		t.Fatalf("the run read is still allowed: %s", read.raw)
	}
	before, active := streamBrokerCounts(f.m)
	denied := f.get(t, "stream?run_ref=run-ours", colleague, tenant)
	absent := f.get(t, "stream?run_ref=run-absent", colleague, tenant)
	deniedBody, _ := io.ReadAll(denied.Body)
	absentBody, _ := io.ReadAll(absent.Body)
	// A refused run reads as an absent one: the answer never says the run exists.
	if denied.StatusCode != read.code || absent.StatusCode != read.code || string(deniedBody) != string(absentBody) {
		t.Fatalf("denied=%d %s absent=%d %s, want both %d and alike", denied.StatusCode, deniedBody, absent.StatusCode, absentBody, read.code)
	}
	if strings.Contains(denied.Header.Get("Content-Type"), "event-stream") {
		t.Fatalf("a refused run_ref stream sent SSE headers: %v", denied.Header)
	}
	if next, n := streamBrokerCounts(f.m); next != before || n != active {
		t.Fatal("a refused run_ref stream subscribed")
	}
	// Live read itself is untouched: the refusal is the run's, not the stream's.
	streamConnected(t, f.get(t, "stream", colleague, tenant))
}

func TestSessionsStreamSelectorStoreFailure(t *testing.T) {
	m := New()
	data := &streamFailingData{err: errors.New("fixture store unavailable")}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/stream?live_ref="+model.NewID().String(), nil)
	m.handleStream(rec, req, api.ModuleContext{Data: data})
	assertStreamDenied(t, rec.Result(), http.StatusInternalServerError, "", "")
	if data.views != 1 {
		t.Fatal("exact selector did not reach store")
	}
	if next, n := streamBrokerCounts(m); next != 0 || n != 0 {
		t.Fatal("store error opened subscription")
	}
}

// Supplemental transport-unit coverage. Fake time exercises the unchanged 25s
// heartbeat and 30s per-write deadline without enlarging any test timeout. Only
// the audit store is unavailable; frame bytes come from handleStream/writeFrame.
type streamAuditUnavailable struct{ api.ScopedData }

func (streamAuditUnavailable) Mutate(context.Context, func(store.Scope) error) error {
	return errors.New("fixture audit unavailable")
}

type streamFrameWriter struct {
	mu                   sync.Mutex
	recorder             *httptest.ResponseRecorder
	deadlines            []time.Time
	failWrite, failFlush bool
}

func (w *streamFrameWriter) Header() http.Header { return w.recorder.Header() }
func (w *streamFrameWriter) WriteHeader(status int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.recorder.WriteHeader(status)
}
func (w *streamFrameWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failWrite {
		return 0, io.ErrClosedPipe
	}
	return w.recorder.Write(p)
}
func (w *streamFrameWriter) SetWriteDeadline(deadline time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deadlines = append(w.deadlines, deadline)
	return nil
}
func (w *streamFrameWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failFlush {
		return io.ErrClosedPipe
	}
	w.recorder.Flush()
	return nil
}

func (w *streamFrameWriter) state() (string, []time.Time, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.recorder.Body.String(), append([]time.Time(nil), w.deadlines...), w.recorder.Flushed
}

func (w *streamFrameWriter) fail(write, flush bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failWrite, w.failFlush = write, flush
}

func TestSessionsStreamHeartbeatAndWriteFailure(t *testing.T) {
	for _, mode := range []string{"heartbeat", "write-failure", "flush-failure"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := New()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				req := httptest.NewRequest("GET", "/stream", nil).WithContext(ctx)
				w := &streamFrameWriter{recorder: httptest.NewRecorder()}
				// The stream asks its reader's right again on its schedule (B1 6.2): this
				// reader keeps it, so the heartbeat is what the test hears.
				admit := func(context.Context, auth.Request) bool { return true }
				go m.handleStream(w, req, api.ModuleContext{Data: streamAuditUnavailable{}, Admission: admit})
				synctest.Wait()
				body, deadlines, _ := w.state()
				if body != ": connected\n\n" || len(deadlines) != 2 || !deadlines[1].IsZero() {
					t.Fatal("connected frame/deadline missing")
				}
				if _, n := streamBrokerCounts(m); n != 1 {
					t.Fatal("connected stream has no subscriber")
				}
				w.fail(mode == "write-failure", mode == "flush-failure")
				time.Sleep(heartbeatInterval)
				synctest.Wait()
				body, deadlines, flushed := w.state()
				if len(deadlines) != 4 || deadlines[2].Sub(deadlines[0]) != heartbeatInterval || time.Until(deadlines[2]) != streamWriteTimeout || !deadlines[3].IsZero() {
					t.Fatalf("per-frame deadlines=%v", deadlines)
				}
				if mode == "heartbeat" {
					if body != ": connected\n\n: ping\n\n" || !flushed {
						t.Fatalf("heartbeat bytes=%q", body)
					}
					cancel()
					synctest.Wait()
				}
				if _, n := streamBrokerCounts(m); n != 0 {
					t.Fatalf("stream left %d subscribers after %s", n, mode)
				}
			})
		})
	}
}
