// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"errors"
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
	"github.com/olivaresai/olivares/core/model"
)

// faultLines keeps every log record above INFO: what an administrator reads as a fault.
type faultLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *faultLines) Enabled(context.Context, slog.Level) bool { return true }
func (l *faultLines) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *faultLines) WithGroup(string) slog.Handler            { return l }
func (l *faultLines) Handle(_ context.Context, r slog.Record) error {
	if r.Level > slog.LevelInfo {
		l.mu.Lock()
		l.lines = append(l.lines, r.Level.String()+" "+r.Message)
		l.mu.Unlock()
	}
	return nil
}

func (l *faultLines) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.lines
	l.lines = nil
	return out
}

// storeRead is a decision's read of the store as a test double serves it: it fails with
// the request's context, or with failed when the server's side fails.
type storeRead struct{ failed atomic.Bool }

var errStoreReadFailed = errors.New("the store read failed")

func (s *storeRead) read(ctx context.Context) error {
	if s.failed.Load() {
		return errStoreReadFailed
	}
	return ctx.Err()
}

// Evaluate is the deny overlay of the authorizer.
func (s *storeRead) Evaluate(ctx context.Context, _ auth.Request) (auth.Decision, error) {
	if err := s.read(ctx); err != nil {
		return auth.Decision{}, err
	}
	return auth.Decision{Allow: true}, nil
}

// MayUse, Limited and Assigned are the provider-profile assignments.
func (s *storeRead) MayUse(ctx context.Context, _ model.TenantID, _ auth.Principal, _, _ string) (bool, error) {
	return true, s.read(ctx)
}

func (s *storeRead) Limited(ctx context.Context, _ model.TenantID, _ auth.Principal, _, _ string) (bool, error) {
	return false, s.read(ctx)
}

func (s *storeRead) Forbidden(ctx context.Context, _ model.TenantID, _ auth.Principal, _ string) (bool, error) {
	return false, s.read(ctx)
}

func (s *storeRead) Assigned(ctx context.Context, _ model.TenantID, _ auth.Principal, _ string) (bool, error) {
	return true, s.read(ctx)
}

// requireLeavingIs408 serves a GET whole, then once for each read of the request's context
// after which its caller can leave, and holds the rule: every answer is the whole
// request's or 408, at least one is the 408, and nothing above INFO is logged.
//
// One answer is counted and not judged: the 500 the module family gives a store read of
// the handler's own that was canceled. It is no decision about the caller, and teaching
// that mapper 408 is's change (core/api/moduleerrors.go), not this one's.
func requireLeavingIs408(t *testing.T, h *harness, logs *faultLines, path, token string, hdr map[string]string) {
	t.Helper()
	requireLeavingKeeps(t, h, logs, path, token, hdr, http.StatusOK)
}

// requireLeavingKeeps is requireLeavingIs408 for a request whose whole answer is want: a
// person who holds the right (200), or one who does not (the refusal). For the second it
// is the other half of the rule: no point is answered as allowed.
func requireLeavingKeeps(t *testing.T, h *harness, logs *faultLines, path, token string, hdr map[string]string, want int) {
	t.Helper()
	serve := func(ctx context.Context) (int, string) {
		req := httptest.NewRequest(http.MethodGet, path, bytes.NewReader(nil)).WithContext(ctx)
		req.RemoteAddr = "10.0.0.1:1234"
		req.Header.Set("Authorization", "Bearer "+token)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.srv.Handler().ServeHTTP(rec, req)
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	stays := authtest.Staying(context.Background())
	whole, body := serve(stays)
	stays.Close()
	if whole != want {
		t.Fatalf("%s = %d %s, want %d", path, whole, body, want)
	}
	logs.take()
	abandoned, internal := 0, 0
	for limit := int64(0); limit < stays.Reads(); limit++ {
		leaves := authtest.NewLeaving(context.Background(), limit)
		code, body := serve(leaves)
		leaves.Close()
		switch {
		case code == http.StatusRequestTimeout:
			abandoned++
		case code == http.StatusInternalServerError:
			internal++
			logs.take()
			continue
		case code != whole:
			t.Errorf("%s: caller left after %d reads: %d %s, want 408 (or the whole request's %d)", path, limit, code, body, whole)
		}
		if lines := logs.take(); len(lines) > 0 {
			t.Errorf("%s: caller left after %d reads (answer %d): logged above INFO: %s", path, limit, code, strings.Join(lines, " | "))
		}
	}
	if abandoned == 0 {
		t.Errorf("%s: no point of %d was answered 408; the sweep did not reach the decision", path, stays.Reads())
	}
	t.Logf("%s: %d points, %d answered 408, %d answered the module family's 500", path, stays.Reads(), abandoned, internal)
}

// , path 3. The folder routes ask the folder right through the request's admission.
// When the caller leaves while the decision reads the store, the authorizer fails closed
// and the route answered 403 "you do not have this right on the folder" to a person who
// holds it.
func TestAbandonedFolderRequestIsNotAnsweredAsARefusal(t *testing.T) {
	decision, logs := new(storeRead), new(faultLines)
	m := New(WithSessionWorkspaceRoot(t.TempDir()))
	h := newHarnessWithPolicy(t, m, decision, func(o *api.Options) { o.Logger = slog.New(logs) })
	m.log = slog.New(logs)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "abandoned-folder")
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	path := "/v1/m/sessions/workspaces/" + folder.WorkspaceRef + "/files"
	requireLeavingIs408(t, h, logs, path, admin, tenantHdr(tenant))

	// A decision the server could not evaluate is no refusal and says nothing of the folder:
	// 503, the answer a reference never issued gets under the same outage.
	decision.failed.Store(true)
	r := h.do("GET", path, admin, tenantHdr(tenant))
	if r.code != http.StatusServiceUnavailable {
		t.Errorf("a folder decision the server could not evaluate = %d %s, want 503", r.code, r.raw)
	}
	if absent := h.do("GET", "/v1/m/sessions/workspaces/ws_never_issued_outage/files", admin, tenantHdr(tenant)); absent.code != r.code || absent.raw != r.raw {
		t.Errorf("under the same outage a reference never issued = %d %s, the folder %d %s; want the same answer", absent.code, absent.raw, r.code, r.raw)
	}
}

// , path 4. The provider-profile reads ask the profile's assignments. When the caller
// leaves during that read the route answered 503 "provider profile assignment could not be
// read" and logged a warning: sixteen of them in one green first-hour run.
func TestAbandonedProfileReadIsNotAnsweredAsUnavailable(t *testing.T) {
	f, assignments, logs := newMoveFixture(t), new(storeRead), new(faultLines)
	f.m.rt.ProfileAccess = assignments
	f.m.log = slog.New(logs)
	for _, path := range []string{
		"/v1/m/sessions/provider-profiles",
		"/v1/m/sessions/provider-profiles/" + f.a,
	} {
		requireLeavingIs408(t, f.h, logs, path, f.admin, f.hdr)
	}

	// An assignment read the server failed keeps its 503 and its warning.
	assignments.failed.Store(true)
	logs.take()
	r := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+f.a, f.admin, f.hdr)
	if r.code != http.StatusServiceUnavailable {
		t.Errorf("an assignment read the server failed = %d %s, want 503", r.code, r.raw)
	}
	if len(logs.take()) == 0 {
		t.Error("an assignment read the server failed logged nothing above INFO")
	}
}

// withoutTheRight is every decision of this module read from the store for a person who
// does not hold the right: the folder's own right is refused, and no profile and no model
// is assigned. A read cut with the request's context fails with it, as a store read does.
type withoutTheRight struct{}

func (withoutTheRight) Evaluate(ctx context.Context, req auth.Request) (auth.Decision, error) {
	if err := ctx.Err(); err != nil {
		return auth.Decision{}, err
	}
	if req.Route.CedarAction != "" {
		// The folder's canonical right, the second question of CheckFolderRight.
		return auth.Decision{Allow: false, Reason: "no right on this folder", Class: auth.ClassPolicy}, nil
	}
	return auth.Decision{Allow: true}, nil
}

func (withoutTheRight) MayUse(ctx context.Context, _ model.TenantID, _ auth.Principal, _, _ string) (bool, error) {
	return false, ctx.Err()
}

func (withoutTheRight) Limited(ctx context.Context, _ model.TenantID, _ auth.Principal, _, _ string) (bool, error) {
	return false, ctx.Err()
}

func (withoutTheRight) Forbidden(ctx context.Context, _ model.TenantID, _ auth.Principal, _ string) (bool, error) {
	return false, ctx.Err()
}

func (withoutTheRight) Assigned(ctx context.Context, _ model.TenantID, _ auth.Principal, _ string) (bool, error) {
	return false, ctx.Err()
}

func (withoutTheRight) MayRunModel(ctx context.Context, _ model.TenantID, _ auth.Principal, _ string) (bool, error) {
	return false, ctx.Err()
}

// A person without the right on the folder is refused wherever their request is
// abandoned: every point is the refusal or 408, and none is answered as allowed. A folder
// they may not read is not theirs to see: the refusal is the 404 of a folder never issued.
func TestPersonWithoutTheFolderRightIsRefusedWhereverTheRequestIsAbandoned(t *testing.T) {
	logs := new(faultLines)
	m := New(WithSessionWorkspaceRoot(t.TempDir()))
	h := newHarnessWithPolicy(t, m, withoutTheRight{}, func(o *api.Options) { o.Logger = slog.New(logs) })
	m.log = slog.New(logs)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "refused-folder")
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	requireLeavingKeeps(t, h, logs, "/v1/m/sessions/workspaces/"+folder.WorkspaceRef+"/files", admin, tenantHdr(tenant), http.StatusNotFound)
}

// A person the tool is not assigned to is refused its provider profile wherever their
// request is abandoned. The assignment reads still answer the refusal they answered.
func TestPersonWithoutTheAssignmentIsRefusedWhereverTheRequestIsAbandoned(t *testing.T) {
	f, logs := newMoveFixture(t), new(faultLines)
	f.m.rt.ProfileAccess = withoutTheRight{}
	f.m.log = slog.New(logs)
	requireLeavingKeeps(t, f.h, logs, "/v1/m/sessions/provider-profiles/resolve?driver=claude", f.admin, f.hdr, http.StatusForbidden)
}

// modelAnswers is a model assignment read that answers as told.
type modelAnswers struct {
	assigned bool
	err      error
}

func (a modelAnswers) MayRunModel(context.Context, model.TenantID, auth.Principal, string) (bool, error) {
	return a.assigned, a.err
}

// The model assignment read (askModelAccess), the launch's question about its model. A
// person the model is not assigned to is refused, as before. A read that could not be
// made refuses too: it is filed as abandoned and warns nobody when the request's caller
// went away during it, and it is the server's failure, with its warning, otherwise.
func TestModelAssignmentReadRefusesAndIsAFaultOnlyWhenTheServerFailedIt(t *testing.T) {
	const sonnet = "claude-sonnet-5-5"
	logs := new(faultLines)
	m := New()
	m.log = slog.New(logs)
	tenant, person := model.TenantID(model.NewID().String()), auth.Principal{UserID: model.NewID()}
	request := func(left bool) context.Context {
		own, leave := context.WithCancel(context.Background())
		t.Cleanup(leave)
		if left {
			leave()
		}
		return auth.WithRequest(own)
	}

	// Not assigned: the refusal, and the one for a launch that names no model.
	m.rt.ModelAccess = modelAnswers{}
	for _, left := range []bool{false, true} {
		ctx := request(left)
		if err := m.askModelAccess(ctx, tenant, person)(sonnet); err != ErrModelNotAssigned {
			t.Errorf("a model that is not assigned (caller left: %v) = %v, want ErrModelNotAssigned", left, err)
		}
		if err := m.askModelAccess(ctx, tenant, person)(""); err != errModelNotNamed {
			t.Errorf("a launch that names no model (caller left: %v) = %v, want the refusal that asks for one", left, err)
		}
		if auth.DecisionAbandoned(ctx) {
			t.Errorf("a refusal the assignment read reached was filed as abandoned (caller left: %v)", left)
		}
	}
	m.rt.ModelAccess = modelAnswers{assigned: true}
	if err := m.askModelAccess(request(false), tenant, person)(sonnet); err != nil {
		t.Errorf("an assigned model = %v, want it admitted", err)
	}
	logs.take()

	// The read fails with the request because its caller went away.
	m.rt.ModelAccess = withoutTheRight{}
	ctx := request(true)
	err := m.askModelAccess(ctx, tenant, person)(sonnet)
	if statusOf(err) != http.StatusServiceUnavailable {
		t.Errorf("a model assignment read the caller did not wait for = %v, want the closed 503", err)
	}
	if !auth.DecisionAbandoned(ctx) {
		t.Error("a model assignment read the caller did not wait for was not filed as abandoned: its 503 would be answered as an outage")
	}
	if lines := logs.take(); len(lines) > 0 {
		t.Errorf("a model assignment read the caller did not wait for logged above INFO: %s", strings.Join(lines, " | "))
	}

	// The read fails on the server's side, the caller still there.
	m.rt.ModelAccess = modelAnswers{err: errStoreReadFailed}
	ctx = request(false)
	err = m.askModelAccess(ctx, tenant, person)(sonnet)
	if statusOf(err) != http.StatusServiceUnavailable {
		t.Errorf("a model assignment read the server failed = %v, want 503", err)
	}
	if auth.DecisionAbandoned(ctx) {
		t.Error("a model assignment read the server failed was filed as abandoned by its caller")
	}
	if len(logs.take()) == 0 {
		t.Error("a model assignment read the server failed logged nothing above INFO")
	}
}

// standingRead is LauncherStanding as a test double serves it: it finds nobody, and it
// fails as storeRead does.
type standingRead struct{ storeRead }

func (s *standingRead) LauncherNow(ctx context.Context, _ model.TenantID, p auth.Principal) (auth.Principal, error) {
	return p, s.read(ctx)
}

func (s *standingRead) PrincipalForUser(ctx context.Context, _ string, _ int) (auth.Principal, bool, error) {
	return auth.Principal{}, false, s.read(ctx)
}

// A personal key is asked about with its owner's name alone when it is tested: the policy
// and the right to a custom endpoint each read who that person is. A read that could not be
// made refuses: it is filed as abandoned when the request's caller went away during it, and
// it is the server's failure otherwise.
func TestPersonalKeyOwnerReadRefusesAndIsAFaultOnlyWhenTheServerFailedIt(t *testing.T) {
	standing := new(standingRead)
	m := New()
	m.Data, m.LauncherStanding, m.WorkAuthorizer = &errInjectingModuleData{}, standing, auth.NewAuthorizer(new(storeRead))
	tenant, owner := model.TenantID(model.NewID().String()), model.NewID().String()
	for _, left := range []bool{true, false} {
		standing.failed.Store(!left)
		request := func() context.Context {
			own, leave := context.WithCancel(context.Background())
			t.Cleanup(leave)
			if left {
				leave()
			}
			return auth.WithRequest(own)
		}

		ctx := request()
		if err := m.enforceOwnVendorKeyPolicy(ctx, tenant, auth.Principal{}, owner); statusOf(err) != http.StatusServiceUnavailable {
			t.Errorf("the key policy whose owner could not be read (caller left: %v) = %v, want the closed 503", left, err)
		}
		if abandoned := auth.DecisionAbandoned(ctx); abandoned != left {
			t.Errorf("the key policy whose owner could not be read (caller left: %v) was filed as abandoned: %v", left, abandoned)
		}

		ctx = request()
		if !m.requiresCustomProviderPermission(ctx, tenant, auth.Principal{}, owner) {
			t.Errorf("the custom endpoint of an owner who could not be read (caller left: %v) was allowed", left)
		}
		if abandoned := auth.DecisionAbandoned(ctx); abandoned != left {
			t.Errorf("the custom endpoint of an owner who could not be read (caller left: %v) was filed as abandoned: %v", left, abandoned)
		}
	}
}

// Abandoned reads of stored-restriction routes must answer 408 request_abandoned,
// never 503 unavailable, while a server-side failure still answers 503.
func TestAbandonedRestrictionReadIsNotAnsweredAsUnavailable(t *testing.T) {
	f, reader, logs := newMoveFixture(t), new(storeRead), new(faultLines)
	f.m.log = slog.New(logs)
	f.m.UseStoredControl(auth.ControlToolPins, StoredControl{
		Edition: "business",
		Read: func(ctx context.Context, _ model.TenantID) (StoredControlState, error) {
			if err := reader.read(ctx); err != nil {
				return StoredControlState{}, err
			}
			return StoredControlState{}, nil
		},
	})
	for _, path := range []string{
		"/v1/m/sessions/restrictions",
		"/v1/m/sessions/restrictions/providers",
		"/v1/m/sessions/restrictions/tool-pins",
	} {
		requireLeavingIs408(t, f.h, logs, path, f.admin, f.hdr)
	}

	// A stored-control read that fails on the server's side keeps its 503.
	reader.failed.Store(true)
	if r := f.h.do("GET", "/v1/m/sessions/restrictions/tool-pins", f.admin, f.hdr); r.code != http.StatusServiceUnavailable {
		t.Errorf("a stored-control read the server failed = %d %s, want 503", r.code, r.raw)
	}
}
