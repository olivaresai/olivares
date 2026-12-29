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
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

const (
	bodyEntityKind           model.Kind      = "bodyentity.thing"
	bodyEntityPermission     auth.Permission = "bodyentity:thing:write"
	bodyEntityReadPermission auth.Permission = "bodyentity:thing:read"
	bodyEntityIDField                        = "thing_id"
	bodyEntityWorkspace                      = "workspace_id"
	bodyEntityLabel                          = "label"
)

func registerBodyEntityTestDescriptor(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  bodyEntityKind,
		Table: "bodyentity_thing",
		Fields: []model.FieldSpec{
			{Name: bodyEntityWorkspace, Kind: model.KindUUID, Indexed: true},
			{Name: bodyEntityLabel, Kind: model.KindText},
		},
		WorkspaceLineage: model.WorkspaceLineageSpec{
			Column: bodyEntityWorkspace, Encoding: model.WorkspaceLineageID,
			Unset: model.WorkspaceUnsetHidden,
		},
	})
}

type bodyEntityObservation struct {
	body      string
	resource  auth.ResourceAttrs
	selectors map[string]string
}

type bodyEntityTestModule struct {
	mu           sync.Mutex
	observations []bodyEntityObservation
	// hideAsks is what HiddenFrom was asked: the label of each row, "" for an absent one.
	hideAsks []string
}

// hides is the /hidden/{id} route's module rule: a row labeled "hidden" does not exist for
// anyone, and a row labeled "unreadable" stands for a fact the module could not read.
func (m *bodyEntityTestModule) hides(_ context.Context, _ auth.Principal, _ model.TenantID, _ auth.ResourceAttrs, row model.Record) (bool, error) {
	label := ""
	if row != nil {
		label = row.String(bodyEntityLabel)
	}
	m.mu.Lock()
	m.hideAsks = append(m.hideAsks, label)
	m.mu.Unlock()
	if label == "unreadable" {
		return false, errors.New("test: the rule's fact is unavailable")
	}
	return label == "hidden", nil
}

func (*bodyEntityTestModule) APINamespace() string { return "bodyentity" }

func (*bodyEntityTestModule) Permissions() []auth.Permission {
	return []auth.Permission{bodyEntityPermission, bodyEntityReadPermission}
}

func (m *bodyEntityTestModule) APIRoutes(reg api.RouteRegistrar) {
	bodyRef := api.EntityRef{
		Kind: bodyEntityKind, BodyIDField: bodyEntityIDField,
		WorkspaceColumn: bodyEntityWorkspace, ResourceKind: string(bodyEntityKind),
	}
	pathRef := api.EntityRef{
		Kind: bodyEntityKind, IDParam: "id",
		WorkspaceColumn: bodyEntityWorkspace, ResourceKind: string(bodyEntityKind),
		ConcealDeniedAsNotFound: true,
	}
	unknownRef := api.EntityRef{
		Kind: "bodyentity.unregistered", IDParam: "id",
		WorkspaceColumn: bodyEntityWorkspace, ResourceKind: string(bodyEntityKind),
		ConcealDeniedAsNotFound: true,
	}
	reg.HandleEntity("POST", "/body", bodyEntityPermission, bodyRef, m.handle)
	lookupBodyRef := bodyRef
	lookupBodyRef.LookupColumn = bodyEntityLabel
	reg.HandleEntity("POST", "/selected-reference", bodyEntityPermission, api.EntityRef{BodyKindField: "target_kind", BodyKinds: map[string]api.EntityRef{"thing": lookupBodyRef}}, m.handle)
	reg.HandleEntity("POST", "/selected", bodyEntityPermission, api.EntityRef{
		BodyKindField: "target_kind", BodyKinds: map[string]api.EntityRef{"thing": bodyRef},
	}, m.handle)
	concealedBodyRef := bodyRef
	concealedBodyRef.ConcealDeniedAsNotFound = true
	concealedBodyRef.DeniedReadPermission = bodyEntityReadPermission
	reg.HandleEntity("POST", "/selected-concealed", bodyEntityPermission, api.EntityRef{
		BodyKindField: "target_kind", ConcealDeniedAsNotFound: true, DeniedReadRoleOnly: true,
		BodyKinds: map[string]api.EntityRef{"thing": concealedBodyRef},
	}, m.handle)
	reg.HandleEntity("POST", "/path/{id}", bodyEntityPermission, pathRef, m.handle)
	reg.HandleEntity("POST", "/unknown/{id}", bodyEntityPermission, unknownRef, m.handle)
	hiddenRef := pathRef
	hiddenRef.HiddenFrom = m.hides
	reg.HandleEntity("POST", "/hidden/{id}", bodyEntityPermission, hiddenRef, m.handle)
	alsoRef := hiddenRef
	alsoRef.AlsoAdmits = func(_ context.Context, _ auth.Principal, _ model.TenantID, row model.Record) (auth.Permission, auth.ResourceAttrs, bool) {
		on := auth.ResourceFor(bodyEntityReadPermission)
		if row != nil {
			on.ID = row.String(model.ColID)
		}
		return bodyEntityReadPermission, on, true
	}
	reg.HandleEntity("POST", "/also/{id}", bodyEntityPermission, alsoRef, m.handle)
	roleToldRef := hiddenRef
	roleToldRef.DeniedRoleDisclosed = true
	reg.HandleEntity("POST", "/role-told/{id}", bodyEntityPermission, roleToldRef, m.handle)
	readVisibleRef := pathRef
	readVisibleRef.DeniedReadPermission = bodyEntityReadPermission
	reg.HandleEntity("POST", "/read-visible/{id}", bodyEntityPermission, readVisibleRef, m.handle)
	pathRef.LookupColumn = bodyEntityLabel
	reg.HandleEntity("POST", "/reference/{id}", bodyEntityPermission, pathRef, m.handle)
	pathRef.WorkspaceColumn = ""
	pathRef.ConcealDeniedAsNotFound = false
	reg.HandleEntity("POST", "/reference-only/{id}", bodyEntityPermission, pathRef, m.handle)
}

func TestReferenceEntityRouteUsesCanonicalStoredLineage(t *testing.T) {
	f := newBodyEntityFixture(t)
	for _, tc := range []struct {
		ref  string
		code int
	}{
		{"A", http.StatusOK},
		{"B", http.StatusNotFound},
		{"missing", http.StatusNotFound},
		{f.idA.String(), http.StatusNotFound},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			before := len(f.module.snapshot())
			r := f.rawRequest("POST", "/v1/m/bodyentity/reference/"+tc.ref, f.viewer, "")
			if r.code != tc.code {
				t.Fatalf("reference = %d %s, want %d", r.code, r.raw, tc.code)
			}
			if tc.code == http.StatusOK {
				if r.body["resource_id"] != f.idA.String() || r.body["resource_workspace"] != f.wsA.String() {
					t.Fatalf("authorization did not use canonical stored facts: %s", r.raw)
				}
			} else if len(f.module.snapshot()) != before {
				t.Fatal("denied reference entered the handler")
			}
		})
	}
	f.gate.configure("", false)
	r := f.rawRequest("POST", "/v1/m/bodyentity/reference-only/A", f.viewer, "")
	if r.code != http.StatusOK || r.body["resource_id"] != f.idA.String() {
		t.Fatalf("reference without workspace column lost canonical row lookup: %d %s", r.code, r.raw)
	}
	f.gate.configure(f.wsA, false)
	if err := f.st.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(bodyEntityKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(context.Background(), model.Record{bodyEntityWorkspace: f.wsA.String(), bodyEntityLabel: "A"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	before := len(f.module.snapshot())
	r = f.rawRequest("POST", "/v1/m/bodyentity/reference/A", f.viewer, "")
	if r.code != http.StatusServiceUnavailable || len(f.module.snapshot()) != before {
		t.Fatalf("ambiguous stored reference must fail closed before handler: %d %s", r.code, r.raw)
	}
}

func (m *bodyEntityTestModule) handle(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read body", http.StatusInternalServerError)
		return
	}
	m.mu.Lock()
	m.observations = append(m.observations, bodyEntityObservation{
		body: string(raw), resource: mc.Resource, selectors: mc.BodyEntityFields,
	})
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"body":               string(raw),
		"resource_kind":      mc.Resource.Kind,
		"resource_id":        mc.Resource.ID,
		"resource_workspace": mc.Resource.WorkspaceID.String(),
	})
}

func (m *bodyEntityTestModule) snapshot() []bodyEntityObservation {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]bodyEntityObservation(nil), m.observations...)
}

// bodyEntityScopedGate makes the test caller depend entirely on the resource
// attributes presented by the route wrapper: viewer RBAC cannot grant :write.
type bodyEntityScopedGate struct {
	mu               sync.Mutex
	allowedWorkspace model.ID
	allowCollection  bool
	requests         []auth.Request
	deniedReadID     string
}

func (g *bodyEntityScopedGate) configure(workspace model.ID, allowCollection bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.allowedWorkspace = workspace
	g.allowCollection = allowCollection
}

func (g *bodyEntityScopedGate) resetRequests() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = nil
}

func (g *bodyEntityScopedGate) snapshotRequests() []auth.Request {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]auth.Request(nil), g.requests...)
}

func (g *bodyEntityScopedGate) Scoped(_ context.Context, req auth.Request) (auth.ScopedDecision, error) {
	if req.Permission == bodyEntityReadPermission {
		g.mu.Lock()
		defer g.mu.Unlock()
		if req.Resource.ID == g.deniedReadID {
			return auth.ScopedDecision{Effect: auth.EffectForbid, Reason: "test row read forbid", Class: auth.ClassPolicy}, nil
		}
		return auth.ScopedDecision{Effect: auth.EffectAbstain}, nil
	}
	if req.Permission != bodyEntityPermission {
		return auth.ScopedDecision{Effect: auth.EffectAbstain}, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, req)
	if req.Resource.ID == "" {
		if g.allowCollection {
			return auth.ScopedDecision{Effect: auth.EffectGrant, Reason: "test collection grant"}, nil
		}
		return auth.ScopedDecision{Effect: auth.EffectAbstain}, nil
	}
	if req.Resource.WorkspaceID == g.allowedWorkspace {
		return auth.ScopedDecision{Effect: auth.EffectGrant, Reason: "test workspace grant"}, nil
	}
	return auth.ScopedDecision{
		Effect: auth.EffectForbid, Reason: "test foreign workspace",
		Class: auth.ClassInvariant,
	}, nil
}

func TestConcealedActionDisclosesDenialOnlyToRowReaders(t *testing.T) {
	f := newBodyEntityFixture(t)
	// Refuse writes to every stored workspace. Viewer RBAC can read, but the
	// scoped read forbid below proves visibility must use the full authorizer.
	f.gate.configure(model.NewID(), false)
	f.gate.mu.Lock()
	f.gate.deniedReadID = f.idB.String()
	f.gate.mu.Unlock()
	for _, tc := range []struct {
		name, ref, code string
		status          int
	}{
		{"readable action denied", f.idA.String(), "forbidden", http.StatusForbidden},
		{"read forbidden despite viewer role", f.idB.String(), "not_found", http.StatusNotFound},
		{"missing with viewer role", model.NewID().String(), "not_found", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(f.module.snapshot())
			r := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/read-visible/"+tc.ref, f.viewer, "")
			if r.code != tc.status {
				t.Fatalf("status=%d body=%s, want %d", r.code, r.raw, tc.status)
			}
			errorObject, _ := r.body["error"].(map[string]any)
			if errorObject["code"] != tc.code || len(f.module.snapshot()) != before {
				t.Fatalf("denial must keep its envelope and never invoke the action: %s", r.raw)
			}
		})
	}
	// Scoped authority for the action still admits it independently of read
	// permission: the new field chooses denial presentation, never authority.
	f.gate.configure(f.wsB, false)
	if r := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/read-visible/"+f.idB.String(), f.viewer, ""); r.code != http.StatusOK {
		t.Fatalf("existing scoped action authority changed: %d %s", r.code, r.raw)
	}
}

// TestBodyKindConcealedActionDisclosesDenialOnlyToRowReaders pins the same
// doctrine for a body-kind route: the denial-read permission a selected
// reference declares reaches the conceal evaluation, so a caller who could
// read the named row learns the refusal itself while foreign, forbidden and
// absent rows keep the same concealed 404.
func TestBodyKindConcealedActionDisclosesDenialOnlyToRowReaders(t *testing.T) {
	f := newBodyEntityFixture(t)
	// Refuse writes to every stored workspace. Viewer RBAC can read, but the
	// scoped read forbid below proves visibility must use the full authorizer.
	f.gate.configure(model.NewID(), false)
	f.gate.mu.Lock()
	f.gate.deniedReadID = f.idB.String()
	f.gate.mu.Unlock()
	body := func(id string) string {
		return `{"target_kind":"thing","thing_id":"` + id + `"}`
	}
	for _, tc := range []struct {
		name, ref, code string
		status          int
	}{
		{"readable action denied", f.idA.String(), "forbidden", http.StatusForbidden},
		{"read forbidden despite viewer role", f.idB.String(), "not_found", http.StatusNotFound},
		{"missing with viewer role", model.NewID().String(), "not_found", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(f.module.snapshot())
			r := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/selected-concealed", f.viewer, body(tc.ref))
			if r.code != tc.status {
				t.Fatalf("status=%d body=%s, want %d", r.code, r.raw, tc.status)
			}
			errorObject, _ := r.body["error"].(map[string]any)
			if errorObject["code"] != tc.code || len(f.module.snapshot()) != before {
				t.Fatalf("denial must keep its envelope and never invoke the action: %s", r.raw)
			}
		})
	}
	// A caller whose own role grants the action keeps the concealed answer even
	// on a row they can read: the refusal itself would name which row refused
	// them. The gate's scoped forbid denies the owner's write everywhere.
	f.gate.configure(model.NewID(), false)
	if r := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/selected-concealed", f.owner, body(f.idA.String())); r.code != http.StatusNotFound {
		t.Fatalf("role-holding caller's scoped refusal = %d %s, want the concealed 404", r.code, r.raw)
	}
	// Scoped authority for the action still admits it independently of read
	// permission: the selected reference's field chooses denial presentation,
	// never authority.
	f.gate.configure(f.wsB, false)
	if r := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/selected-concealed", f.viewer, body(f.idB.String())); r.code != http.StatusOK {
		t.Fatalf("existing scoped action authority changed: %d %s", r.code, r.raw)
	}
}

type bodyEntityFixture struct {
	*harness
	module *bodyEntityTestModule
	gate   *bodyEntityScopedGate
	tenant model.TenantID
	wsA    model.ID
	wsB    model.ID
	idA    model.ID
	idB    model.ID
	owner  string
	viewer string
}

func newBodyEntityFixture(t *testing.T) *bodyEntityFixture {
	t.Helper()
	module, gate := &bodyEntityTestModule{}, &bodyEntityScopedGate{}
	return newBodyEntityFixtureOf(t, module, module, gate, auth.NewAuthorizer(nil, auth.WithScopedGrants(gate)))
}

// newBodyEntityFixtureOf is newBodyEntityFixture with what the server mounts and who decides.
func newBodyEntityFixtureOf(t *testing.T, module *bodyEntityTestModule, mounted api.Module, gate *bodyEntityScopedGate, authorizer *auth.Authorizer) *bodyEntityFixture {
	t.Helper()
	ctx := context.Background()
	st, err := sqlstore.Open(ctx, store.Config{
		Engine: store.EngineSQLite, DSN: ":memory:", Debug: true,
	}, registerBodyEntityTestDescriptor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error {
		_, ensureErr := sys.EnsureSystemTenant(ctx)
		return ensureErr
	}); err != nil {
		t.Fatal(err)
	}

	_, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	setupToken := secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token"))
	plaintext, _, err := setupToken.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	authenticator := auth.NewAuthenticator(st, nil)
	srv, err := api.New(api.Options{
		Store: st, Authenticator: authenticator, PrincipalEvidenceProducer: authenticator,
		Authorizer: authorizer,
		Signer:     signer, SetupToken: setupToken, Version: "test",
		Modules: []api.Module{mounted},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{
		t: t, srv: srv, st: st, authr: authenticator, signer: signer,
		setupTok: plaintext, setupTokFile: setupToken,
	}
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bodyentity")

	var wsA, wsB, idA, idB model.ID
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		first, createErr := sc.Workspaces().Create(ctx, model.Workspace{
			Name: "Workspace A", Slug: "workspace-a", Status: model.StatusActive,
		})
		if createErr != nil {
			return createErr
		}
		second, createErr := sc.Workspaces().Create(ctx, model.Workspace{
			Name: "Workspace B", Slug: "workspace-b", Status: model.StatusActive,
		})
		if createErr != nil {
			return createErr
		}
		wsA, wsB = first.ID, second.ID
		repo, createErr := sc.Ext(bodyEntityKind)
		if createErr != nil {
			return createErr
		}
		rowA, createErr := repo.Create(ctx, model.Record{
			bodyEntityWorkspace: wsA.String(), bodyEntityLabel: "A",
		})
		if createErr != nil {
			return createErr
		}
		rowB, createErr := repo.Create(ctx, model.Record{
			bodyEntityWorkspace: wsB.String(), bodyEntityLabel: "B",
		})
		if createErr != nil {
			return createErr
		}
		idA, idB = model.ID(rowA.String(model.ColID)), model.ID(rowB.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	created := h.do("POST", "/v1/users", admin, map[string]any{
		"email": "viewer@bodyentity.test", "password": "viewerpass1",
		"tenant": tenant.String(), "role": auth.RoleViewer,
	}, nil)
	if created.code != http.StatusCreated {
		t.Fatalf("create viewer = %d %s", created.code, created.raw)
	}
	login := h.do("POST", "/v1/auth/login", "", map[string]any{
		"email": "viewer@bodyentity.test", "password": "viewerpass1",
	}, nil)
	if login.code != http.StatusOK {
		t.Fatalf("viewer login = %d %s", login.code, login.raw)
	}
	gate.configure(wsA, false)
	gate.resetRequests()
	return &bodyEntityFixture{
		harness: h, module: module, gate: gate, tenant: tenant,
		wsA: wsA, wsB: wsB, idA: idA, idB: idB, owner: admin, viewer: login.body["token"].(string),
	}
}

func (f *bodyEntityFixture) rawRequest(method, path, token, raw string) resp {
	f.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(raw))
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Olivares-Tenant", f.tenant.String())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(recorder, req)
	out := resp{code: recorder.Code, raw: recorder.Body.String()}
	_ = json.Unmarshal(recorder.Body.Bytes(), &out.body)
	return out
}

func TestBodyEntityRouteAuthorizesStoredWorkspace(t *testing.T) {
	f := newBodyEntityFixture(t)

	// A caller-supplied workspace is irrelevant. The row says A, so the scoped
	// grant for A admits the viewer even though viewer RBAC does not carry write.
	ownRaw := `{"thing_id":"` + f.idA.String() + `","workspace_id":"` + f.wsB.String() + `"}`
	own := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/body", f.viewer, ownRaw)
	if own.code != http.StatusOK {
		t.Fatalf("own body entity = %d %s", own.code, own.raw)
	}
	if own.body["resource_id"] != f.idA.String() ||
		own.body["resource_workspace"] != f.wsA.String() ||
		own.body["resource_kind"] != string(bodyEntityKind) {
		t.Fatalf("authorized resource = %#v", own.body)
	}

	// The inverse lie also fails: the body says A, but the stored row belongs to B.
	foreignRaw := `{"thing_id":"` + f.idB.String() + `","workspace_id":"` + f.wsA.String() + `"}`
	foreign := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/body", f.viewer, foreignRaw)
	if foreign.code != http.StatusForbidden {
		t.Fatalf("foreign body entity = %d %s, want 403", foreign.code, foreign.raw)
	}
	if got := len(f.module.snapshot()); got != 1 {
		t.Fatalf("handler calls = %d, want only the authorized request", got)
	}
}

func TestBodyKindEntityRouteUsesOnlyDeclaredKindsAndRestoresTheBody(t *testing.T) {
	f := newBodyEntityFixture(t)
	// Admit collection-level malformed input so the exact locator error is observable.
	f.gate.configure(f.wsA, true)
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"own", `{"target_kind":"thing","thing_id":"` + f.idA.String() + `","workspace_id":"` + f.wsB.String() + `"}`, http.StatusOK},
		{"foreign", `{"target_kind":"thing","thing_id":"` + f.idB.String() + `"}`, http.StatusForbidden},
		{"unknown", `{"target_kind":"credentials","thing_id":"` + f.idA.String() + `"}`, http.StatusBadRequest},
		{"duplicate kind", `{"target_kind":"thing","target_kind":"credentials","thing_id":"` + f.idA.String() + `"}`, http.StatusBadRequest},
		{"duplicate id", `{"target_kind":"thing","thing_id":"` + f.idA.String() + `","thing_id":"` + f.idB.String() + `"}`, http.StatusBadRequest},
		{"case alias kind", `{"target_kind":"thing","TARGET_KIND":"credentials","thing_id":"` + f.idA.String() + `"}`, http.StatusBadRequest},
		{"case alias id", `{"target_kind":"thing","thing_id":"` + f.idA.String() + `","THING_ID":"` + f.idB.String() + `"}`, http.StatusBadRequest},
		{"alias before kind", `{"TARGET_KIND":"credentials","target_kind":"thing","thing_id":"` + f.idA.String() + `"}`, http.StatusBadRequest},
		{"alias before id", `{"target_kind":"thing","THING_ID":"` + f.idB.String() + `","thing_id":"` + f.idA.String() + `"}`, http.StatusBadRequest},
		{"missing kind", `{"thing_id":"` + f.idA.String() + `"}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(f.module.snapshot())
			reply := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/selected", f.viewer, tc.body)
			if reply.code != tc.status {
				t.Fatalf("selected entity = %d %s, want %d", reply.code, reply.raw, tc.status)
			}
			if tc.status == http.StatusOK {
				observed := f.module.snapshot()
				if len(observed) != before+1 || observed[before].body != tc.body || observed[before].resource.WorkspaceID != f.wsA || observed[before].selectors["target_kind"] != "thing" || observed[before].selectors["thing_id"] != f.idA.String() {
					t.Fatalf("selected route did not preserve the body and stored lineage: %+v", observed)
				}
			} else if len(f.module.snapshot()) != before {
				t.Fatal("refused selector reached the handler")
			}
		})
	}
}

func TestConcealedEntityRouteUnifiesAbsenceForeignAndDenial(t *testing.T) {
	f := newBodyEntityFixture(t)
	before := len(f.module.snapshot())

	// A row in another workspace and a clean authorization denial are concealed
	// alike. The ordinary body route above intentionally retains its default 403,
	// proving the option does not change the rest of HandleEntity.
	foreign := f.rawRequest(http.MethodPost,
		"/v1/m/bodyentity/path/"+f.idB.String(), f.viewer, "")
	if foreign.code != http.StatusNotFound {
		t.Fatalf("foreign concealed entity = %d %s, want 404", foreign.code, foreign.raw)
	}

	f.gate.configure(model.NewID(), false)
	denied := f.rawRequest(http.MethodPost,
		"/v1/m/bodyentity/path/"+f.idA.String(), f.viewer, "")
	if denied.code != http.StatusNotFound {
		t.Fatalf("denied concealed entity = %d %s, want 404", denied.code, denied.raw)
	}

	// Grant the zero-workspace resource presented by an absent row. Without the
	// explicit found witness this request would reach the deliberately oblivious
	// test handler and return 200, so the assertion kills that mutation.
	f.gate.configure("", false)
	absent := f.rawRequest(http.MethodPost,
		"/v1/m/bodyentity/path/"+model.NewID().String(), f.viewer, "")
	if absent.code != http.StatusNotFound {
		t.Fatalf("absent concealed entity = %d %s, want 404", absent.code, absent.raw)
	}
	for name, got := range map[string]resp{
		"foreign": foreign, "denied": denied, "absent": absent,
	} {
		errBody, _ := got.body["error"].(map[string]any)
		if errBody["code"] != "not_found" {
			t.Fatalf("%s concealed code = %#v, want not_found", name, errBody["code"])
		}
	}
	if after := len(f.module.snapshot()); after != before {
		t.Fatalf("concealed requests reached handler: calls %d -> %d", before, after)
	}
}

// A row the module hides from the caller is, from the door on, the row that does not exist:
// the decision is asked about the very resource an unknown id gets, the answer is the same
// 404 byte for byte, the handler is never reached, the rule is asked of the absent row too,
// and a rule that cannot read its fact answers 503, never 404. A row it does not hide is
// served as before.
func TestAHiddenRowIsAnsweredExactlyAsAnAbsentOne(t *testing.T) {
	f := newBodyEntityFixture(t)
	f.gate.configure(f.wsA, false)
	ids := map[string]model.ID{}
	if err := f.st.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(bodyEntityKind)
		if err != nil {
			return err
		}
		for _, label := range []string{"hidden", "unreadable"} {
			row, err := repo.Create(context.Background(), model.Record{bodyEntityWorkspace: f.wsA.String(), bodyEntityLabel: label})
			if err != nil {
				return err
			}
			ids[label] = model.ID(row.String(model.ColID))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	visible := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/hidden/"+f.idA.String(), f.viewer, "")
	if visible.code != http.StatusOK || visible.body["resource_workspace"] != f.wsA.String() {
		t.Fatalf("a row the rule does not hide = %d %s, want 200 with its stored lineage", visible.code, visible.raw)
	}

	before := len(f.module.snapshot())
	question := func(id string) auth.Request {
		t.Helper()
		f.gate.resetRequests()
		got := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/hidden/"+id, f.viewer, "")
		if got.code != http.StatusNotFound {
			t.Fatalf("POST /hidden/%s = %d %s, want 404", id, got.code, got.raw)
		}
		asked := f.gate.snapshotRequests()
		if len(asked) != 1 {
			t.Fatalf("POST /hidden/%s asked the decision %d times, want once", id, len(asked))
		}
		return asked[0]
	}
	absentID := model.NewID().String()
	absentQ := question(absentID)
	hiddenQ := question(ids["hidden"].String())
	if hiddenQ.Resource.WorkspaceID != absentQ.Resource.WorkspaceID || hiddenQ.Resource.Kind != absentQ.Resource.Kind || hiddenQ.Resource.ID != ids["hidden"].String() || !hiddenQ.Resource.WorkspaceID.IsZero() {
		t.Fatalf("the decision about a hidden row (%+v) is not the one about an absent row (%+v)", hiddenQ.Resource, absentQ.Resource)
	}
	hidden := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/hidden/"+ids["hidden"].String(), f.viewer, "")
	absent := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/hidden/"+absentID, f.viewer, "")
	if hidden.raw != absent.raw || hidden.code != absent.code {
		t.Fatalf("hidden = %d %q, absent = %d %q, want the same answer", hidden.code, hidden.raw, absent.code, absent.raw)
	}
	if after := len(f.module.snapshot()); after != before {
		t.Fatalf("hidden or absent rows reached the handler: calls %d -> %d", before, after)
	}
	f.module.mu.Lock()
	asks := append([]string(nil), f.module.hideAsks...)
	f.module.mu.Unlock()
	if !slices.Contains(asks, "") || !slices.Contains(asks, "hidden") {
		t.Fatalf("the rule was asked %q, want it asked of the absent row and of the hidden one", asks)
	}

	unreadable := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/hidden/"+ids["unreadable"].String(), f.viewer, "")
	errBody, _ := unreadable.body["error"].(map[string]any)
	if unreadable.code != http.StatusServiceUnavailable || errBody["code"] != "entity_authorization_unavailable" {
		t.Fatalf("a rule that cannot read its fact = %d %s, want 503 entity_authorization_unavailable", unreadable.code, unreadable.raw)
	}
	unauthenticated := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/hidden/"+ids["hidden"].String(), "", "")
	if unauthenticated.code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated hidden row = %d %s, want 401", unauthenticated.code, unauthenticated.raw)
	}
}

// A caller the route's own permission refuses is admitted by the other permission the module
// names, on the row itself; one that neither admits, and an absent or a hidden row, are not.
func TestAnotherPermissionAdmitsACallerToARowThatIsThere(t *testing.T) {
	f := newBodyEntityFixture(t)
	f.gate.configure(f.wsB, false) // the route's own permission refuses A and an absent row
	f.gate.mu.Lock()
	f.gate.deniedReadID = f.idA.String()
	f.gate.mu.Unlock()
	also := func(id string) resp {
		return f.rawRequest(http.MethodPost, "/v1/m/bodyentity/also/"+id, f.viewer, "")
	}
	if r := also(f.idA.String()); r.code != http.StatusNotFound {
		t.Fatalf("neither permission admits the caller = %d %s, want 404", r.code, r.raw)
	}
	f.gate.mu.Lock()
	f.gate.deniedReadID = ""
	f.gate.mu.Unlock()
	if r := also(f.idA.String()); r.code != http.StatusOK || r.body["resource_id"] != f.idA.String() || r.body["resource_kind"] != string(bodyEntityKind) {
		t.Fatalf("the other permission admits the caller = %d %s, want 200 on the row", r.code, r.raw)
	}
	if r := also(model.NewID().String()); r.code != http.StatusNotFound {
		t.Fatalf("an absent row = %d %s, want 404", r.code, r.raw)
	}
	if r := also(f.idB.String()); r.code != http.StatusOK {
		t.Fatalf("the route's own permission = %d %s, want 200", r.code, r.raw)
	}
	var hidden model.ID
	if err := f.st.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(bodyEntityKind)
		if err != nil {
			return err
		}
		row, err := repo.Create(context.Background(), model.Record{bodyEntityWorkspace: f.wsA.String(), bodyEntityLabel: "hidden"})
		if err == nil {
			hidden = model.ID(row.String(model.ColID))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := also(hidden.String()); r.code != http.StatusNotFound {
		t.Fatalf("a hidden row = %d %s, want 404", r.code, r.raw)
	}
}

// A caller whose role grants the route's permission nowhere is told its refusal as 403 on a
// route that discloses role denials, alike for an absent, a foreign and a hidden row, so the
// answer says nothing about any of them; a caller whose role grants it keeps the concealed 404.
func TestARoleDenialIsToldAlikeForEveryRow(t *testing.T) {
	f := newBodyEntityFixture(t)
	f.gate.configure(f.wsA, false)
	var hiddenID model.ID
	if err := f.st.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(bodyEntityKind)
		if err != nil {
			return err
		}
		row, err := repo.Create(context.Background(), model.Record{bodyEntityWorkspace: f.wsA.String(), bodyEntityLabel: "hidden"})
		hiddenID = model.ID(row.String(model.ColID))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{"absent": model.NewID().String(), "foreign": f.idB.String(), "hidden": hiddenID.String()}
	var told resp
	for name, id := range rows {
		got := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/role-told/"+id, f.viewer, "")
		if got.code != http.StatusForbidden {
			t.Fatalf("viewer on the %s row = %d %s, want 403", name, got.code, got.raw)
		}
		if told.raw != "" && got.raw != told.raw {
			t.Fatalf("viewer on the %s row = %q, want the same refusal %q", name, got.raw, told.raw)
		}
		told = got
	}
	for _, name := range []string{"absent", "foreign"} {
		if got := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/role-told/"+rows[name], f.owner, ""); got.code != http.StatusNotFound {
			t.Fatalf("owner on the %s row = %d %s, want the concealed 404", name, got.code, got.raw)
		}
	}
}

func TestConcealedEntityRoutePreservesAuthenticationAndUnknown(t *testing.T) {
	f := newBodyEntityFixture(t)

	unauthenticated := f.rawRequest(http.MethodPost,
		"/v1/m/bodyentity/path/"+f.idA.String(), "", "")
	if unauthenticated.code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated concealed entity = %d %s, want 401",
			unauthenticated.code, unauthenticated.raw)
	}
	badTenantRequest := httptest.NewRequest(http.MethodPost,
		"/v1/m/bodyentity/path/"+f.idA.String(), nil)
	badTenantRequest.RemoteAddr = "10.0.0.1:1234"
	badTenantRequest.Header.Set("Authorization", "Bearer "+f.viewer)
	badTenantRequest.Header.Set("X-Olivares-Tenant", "not-a-tenant")
	badTenantRecorder := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(badTenantRecorder, badTenantRequest)
	if badTenantRecorder.Code != http.StatusBadRequest {
		t.Fatalf("concealed route tenant resolution = %d %s, want unchanged 400",
			badTenantRecorder.Code, badTenantRecorder.Body.String())
	}

	unknown := f.rawRequest(http.MethodPost,
		"/v1/m/bodyentity/unknown/"+f.idA.String(), f.viewer, "")
	if unknown.code != http.StatusServiceUnavailable {
		t.Fatalf("unknown concealed evidence = %d %s, want 503", unknown.code, unknown.raw)
	}
	errBody, _ := unknown.body["error"].(map[string]any)
	if errBody["code"] != "entity_authorization_unavailable" {
		t.Fatalf("unknown concealed code = %#v, want entity_authorization_unavailable",
			errBody["code"])
	}
	if got := len(f.module.snapshot()); got != 0 {
		t.Fatalf("authentication/unknown requests reached handler %d times", got)
	}
}

func TestBodyEntityRouteRestoresExactBody(t *testing.T) {
	f := newBodyEntityFixture(t)
	payloadText := "á\\nβ" // language-data: multibyte JSON text fixture
	raw := "{\n  \"payload\": {\"text\":\"" + payloadText + "\"},\n  \"thing_id\" : \"" +
		f.idA.String() + "\",\n  \"array\": [1, 2, 3]\n}\n"
	got := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/body", f.viewer, raw)
	if got.code != http.StatusOK {
		t.Fatalf("body entity = %d %s", got.code, got.raw)
	}
	if got.body["body"] != raw {
		t.Fatalf("restored body differs:\n got: %q\nwant: %q", got.body["body"], raw)
	}
	observations := f.module.snapshot()
	if len(observations) != 1 || observations[0].body != raw ||
		observations[0].resource.WorkspaceID != f.wsA {
		t.Fatalf("handler observation = %#v", observations)
	}
}

func TestBodyEntityRouteRejectsMalformedDuplicateTrailingAndOversize(t *testing.T) {
	f := newBodyEntityFixture(t)
	f.gate.configure(f.wsA, true) // admit the deferred collection-level question

	tests := []struct {
		name     string
		raw      string
		wantCode int
		wireCode string
	}{
		{name: "absent", raw: `{}`, wantCode: http.StatusBadRequest, wireCode: "bad_request"},
		{name: "empty", raw: `{"thing_id":""}`, wantCode: http.StatusBadRequest, wireCode: "bad_request"},
		{name: "non object", raw: `[]`, wantCode: http.StatusBadRequest, wireCode: "bad_request"},
		{name: "non string", raw: `{"thing_id":123}`, wantCode: http.StatusBadRequest, wireCode: "bad_request"},
		{name: "duplicate", raw: `{"thing_id":"a","thing_id":"b"}`, wantCode: http.StatusBadRequest, wireCode: "bad_request"},
		{name: "malformed", raw: `{"thing_id":"x"`, wantCode: http.StatusBadRequest, wireCode: "bad_request"},
		{name: "trailing", raw: `{"thing_id":"x"} {}`, wantCode: http.StatusBadRequest, wireCode: "bad_request"},
		{name: "oversize", raw: `{"thing_id":"` + strings.Repeat("x", (1<<20)+1) + `"}`,
			wantCode: http.StatusRequestEntityTooLarge, wireCode: "request_body_too_large"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			before := len(f.module.snapshot())
			got := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/body", f.viewer, test.raw)
			if got.code != test.wantCode {
				t.Fatalf("response = %d %s, want %d", got.code, got.raw, test.wantCode)
			}
			errBody, _ := got.body["error"].(map[string]any)
			if errBody["code"] != test.wireCode {
				t.Fatalf("error code = %#v, want %q", errBody["code"], test.wireCode)
			}
			if after := len(f.module.snapshot()); after != before {
				t.Fatalf("malformed request reached handler: calls %d -> %d", before, after)
			}
		})
	}
}

func TestBodyEntityRouteDoesNotExposeParseOracleBeforeAuthorization(t *testing.T) {
	f := newBodyEntityFixture(t)
	f.gate.configure(f.wsA, false)
	f.gate.resetRequests()

	for _, raw := range []string{
		`{}`,
		`{"thing_id":"a","thing_id":"b"}`,
		`{"thing_id":"x"} {}`,
		`{"thing_id":"` + strings.Repeat("x", (1<<20)+1) + `"}`,
	} {
		got := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/body", f.viewer, raw)
		if got.code != http.StatusForbidden {
			t.Fatalf("unauthorized malformed body = %d %s, want 403", got.code, got.raw)
		}
	}
	unauthenticated := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/body", "", `{}`)
	if unauthenticated.code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated malformed body = %d %s, want 401",
			unauthenticated.code, unauthenticated.raw)
	}
	for _, req := range f.gate.snapshotRequests() {
		if req.Resource.ID != "" || !req.Resource.WorkspaceID.IsZero() {
			t.Fatalf("parse failure authorization resource = %#v, want collection-level", req.Resource)
		}
	}
	if got := len(f.module.snapshot()); got != 0 {
		t.Fatalf("parse-oracle requests reached handler %d times", got)
	}
}

func TestExistingPathEntityRouteRemainsBodyTransparent(t *testing.T) {
	f := newBodyEntityFixture(t)
	raw := "not-json\x00and a trailing document {}"
	got := f.rawRequest(http.MethodPost,
		"/v1/m/bodyentity/path/"+f.idA.String(), f.viewer, raw)
	if got.code != http.StatusOK {
		t.Fatalf("path entity = %d %s", got.code, got.raw)
	}
	if got.body["body"] != raw || got.body["resource_id"] != f.idA.String() ||
		got.body["resource_workspace"] != f.wsA.String() {
		t.Fatalf("path entity response = %#v", got.body)
	}
}

func TestBodyKindEntityRouteRetainsAdmittedLocatorBeforeReferenceResolution(t *testing.T) {
	f := newBodyEntityFixture(t)
	body := `{"target_kind":"thing","thing_id":"A"}`
	reply := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/selected-reference", f.viewer, body)
	if reply.code != http.StatusOK {
		t.Fatalf("reference entity = %d %s", reply.code, reply.raw)
	}
	observed := f.module.snapshot()
	if len(observed) != 1 || observed[0].selectors["target_kind"] != "thing" || observed[0].selectors["thing_id"] != "A" || observed[0].resource.ID != f.idA.String() || observed[0].resource.Kind != string(bodyEntityKind) {
		t.Fatalf("admission selector or stored resource changed: %+v", observed)
	}
}
