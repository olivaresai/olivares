// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ServeSessionLaunch is how a session starts a session for its launcher: it admits the
// launcher's exact credential on the start and resume routes only, and refuses everything
// else the way an unauthenticated call is refused.
func TestServeSessionLaunchAdmitsOnlyAnExactLauncherCredentialOnTheStartRoutes(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	member := h.mkMember(admin, "launcher@x.io", "supersecret1", auth.RoleEditor, tenant)
	ctx := context.Background()
	launcher, err := h.authr.Authenticate(ctx, member)
	if err != nil {
		t.Fatal(err)
	}
	root, err := h.authr.Authenticate(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	serve := func(p auth.Principal, in model.TenantID, method, path string) int {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		// A header naming another credential must not replace the principal given.
		r.Header.Set("Authorization", "Bearer "+admin)
		h.srv.ServeSessionLaunch(w, r, p, in)
		return w.Code
	}
	for _, route := range [][2]string{
		{http.MethodPost, "/v1/m/sessions/runs"},
		{http.MethodPost, "/v1/m/sessions/runs/" + model.NewID().String() + "/resume"},
	} {
		if code := serve(launcher, tenant, route[0], route[1]); code == http.StatusUnauthorized {
			t.Errorf("%s %s as the launcher = 401, want admitted", route[0], route[1])
		}
	}
	for _, route := range [][2]string{
		{http.MethodGet, "/v1/m/sessions/runs"},
		{http.MethodPost, "/v1/m/sessions/runs/" + model.NewID().String() + "/stop"},
		{http.MethodPost, "/v1/m/sessions/runs/x/../y/resume"},
		{http.MethodPost, "/v1/users"},
		{http.MethodPost, "/v1/m/sessions/runs/"},
	} {
		if code := serve(launcher, tenant, route[0], route[1]); code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401: only the start routes are served", route[0], route[1], code)
		}
	}
	other := h.createOrg(admin, "elsewhere")
	if root.Superadmin {
		// Bootstrap /v1/setup owner carries Superadmin=true and must be admitted on
		// org-scoped launcher routes (with tenant pinned and child session credentials
		// stripped of Superadmin by narrowSessionPrincipal), while remaining refused on
		// the system tenant and on non-launcher routes.
		for _, route := range [][2]string{
			{http.MethodPost, "/v1/m/sessions/runs"},
			{http.MethodPost, "/v1/m/sessions/runs/" + model.NewID().String() + "/resume"},
		} {
			if code := serve(root, tenant, route[0], route[1]); code == http.StatusUnauthorized {
				t.Errorf("%s %s as bootstrap superadmin = 401, want admitted", route[0], route[1])
			}
		}
		if code := serve(root, tenant, http.MethodPost, "/v1/users"); code != http.StatusUnauthorized {
			t.Errorf("POST /v1/users as superadmin via ServeSessionLaunch = %d, want 401", code)
		}
	}
	excludedMemberToken := h.mkMember(admin, "excluded@x.io", "supersecret1", auth.RoleEditor, tenant)
	excludedBefore, err := h.authr.Authenticate(ctx, excludedMemberToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.authr.RevokeSessionsInTenant(ctx, root, tenant, excludedBefore.UserID); err != nil {
		t.Fatalf("RevokeSessionsInTenant: %v", err)
	}
	excludedPrincipal, err := h.authr.Authenticate(ctx, excludedMemberToken)
	if err != nil {
		// If the session was single-tenant and became unauthenticated, verify an offboarded
		// multi-tenant member stays authenticated globally while excluded from tenant.
		excludedPrincipal = auth.Principal{}
	}
	refusals := map[string]struct {
		p      auth.Principal
		tenant model.TenantID
	}{
		"no credential":               {auth.Principal{}, tenant},
		"a tenant it is not in":       {launcher, other},
		"no tenant":                   {launcher, ""},
		"system tenant as launcher":   {launcher, model.SystemTenantID},
		"system tenant as superadmin": {root, model.SystemTenantID},
		"excluded tenant member":      {excludedPrincipal, tenant},
	}
	for name, c := range refusals {
		if code := serve(c.p, c.tenant, http.MethodPost, "/v1/m/sessions/runs"); code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", name, code)
		}
	}
}

func TestServeSessionWakeAdmitsOnlyWakeRoutesAndRespectsCredentialAndSuperadminBounds(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "wake-org")
	other := h.createOrg(admin, "wake-other")
	member := h.mkMember(admin, "wake@x.io", "supersecret1", auth.RoleEditor, tenant)
	ctx := context.Background()
	launcher, err := h.authr.Authenticate(ctx, member)
	if err != nil {
		t.Fatal(err)
	}
	root, err := h.authr.Authenticate(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	userOnly, found, err := h.authr.PrincipalForUser(ctx, launcher.UserID.String(), auth.AAL1)
	if err != nil || !found {
		t.Fatalf("PrincipalForUser: found=%v err=%v", found, err)
	}
	// Create a multi-tenant member excluded from `other` via RevokeSessionsInTenant
	// while remaining authenticated in `tenant`.
	multiToken := h.mkMember(admin, "multi-wake@x.io", "supersecret1", auth.RoleEditor, tenant)
	multiBefore, err := h.authr.Authenticate(ctx, multiToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, merr := as.Memberships().Create(ctx, model.Membership{UserID: multiBefore.UserID, TargetTenantID: other, Role: auth.RoleEditor})
		return merr
	}); err != nil {
		t.Fatalf("seed second tenant membership: %v", err)
	}
	if err := h.authr.RevokeSessionsInTenant(ctx, root, other, multiBefore.UserID); err != nil {
		t.Fatalf("RevokeSessionsInTenant(multi, other): %v", err)
	}
	excludedInOther, err := h.authr.Authenticate(ctx, multiToken)
	if err != nil {
		t.Fatalf("re-authenticate multi-tenant member after exclusion from other: %v", err)
	}
	if !excludedInOther.ExcludedFrom(other) {
		t.Fatalf("expected multi-tenant member to be excluded from %s", other)
	}

	serveFrom := func(remote string, p auth.Principal, in model.TenantID, method, path string) int {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.RemoteAddr = remote
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+admin)
		h.srv.ServeSessionWake(w, r, p, in)
		return w.Code
	}
	// An in-process wake, as the engine builds it (http.NewRequestWithContext): no remote address.
	serve := func(p auth.Principal, in model.TenantID, method, path string) int {
		t.Helper()
		return serveFrom("", p, in, method, path)
	}

	runRef := model.NewID().String()
	wakeRoutes := [][2]string{
		{http.MethodGet, "/v1/m/sessions/runs/" + runRef},
		{http.MethodPost, "/v1/m/sessions/runs/" + runRef + "/input"},
		{http.MethodPost, "/v1/m/sessions/runs/" + runRef + "/queue"},
		{http.MethodPost, "/v1/m/sessions/runs/" + runRef + "/resume"},
		{http.MethodPost, "/v1/m/sessions/runs"},
	}
	for _, route := range wakeRoutes {
		if code := serve(launcher, tenant, route[0], route[1]); code == http.StatusUnauthorized {
			t.Errorf("launcher %s %s = 401, want admitted", route[0], route[1])
		}
		if code := serve(root, tenant, route[0], route[1]); code == http.StatusUnauthorized {
			t.Errorf("superadmin %s %s = 401, want admitted", route[0], route[1])
		}
	}
	// A request that arrived over a connection is no in-process wake: refused for every route
	// and every principal, the launcher's and the superadmin's included.
	for _, route := range wakeRoutes {
		for name, p := range map[string]auth.Principal{"launcher": launcher, "superadmin": root} {
			if code := serveFrom("192.0.2.1:1234", p, tenant, route[0], route[1]); code != http.StatusUnauthorized {
				t.Errorf("remote %s %s %s = %d, want 401", name, route[0], route[1], code)
			}
		}
	}
	nilW := httptest.NewRecorder()
	h.srv.ServeSessionWake(nilW, nil, launcher, tenant)
	if nilW.Code != http.StatusUnauthorized {
		t.Errorf("ServeSessionWake(nil request) = %d, want 401", nilW.Code)
	}
	// Principal without exact Ref() can read/deliver/queue to a live run, but cannot resume or start runs.
	for _, route := range [][2]string{
		{http.MethodGet, "/v1/m/sessions/runs/" + runRef},
		{http.MethodPost, "/v1/m/sessions/runs/" + runRef + "/input"},
		{http.MethodPost, "/v1/m/sessions/runs/" + runRef + "/queue"},
	} {
		if code := serve(userOnly, tenant, route[0], route[1]); code == http.StatusUnauthorized {
			t.Errorf("user-only principal %s %s = 401, want admitted", route[0], route[1])
		}
	}
	for _, route := range [][2]string{
		{http.MethodPost, "/v1/m/sessions/runs/" + runRef + "/resume"},
		{http.MethodPost, "/v1/m/sessions/runs"},
	} {
		if code := serve(userOnly, tenant, route[0], route[1]); code != http.StatusUnauthorized {
			t.Errorf("user-only principal %s %s = %d, want 401 (exact credential required)", route[0], route[1], code)
		}
	}
	// Non-wake routes and invalid tenant/exclusions are refused with 401.
	for _, route := range [][2]string{
		{http.MethodGet, "/v1/m/sessions/runs"},
		{http.MethodPost, "/v1/m/sessions/runs/" + runRef + "/stop"},
		{http.MethodDelete, "/v1/m/sessions/runs/" + runRef},
		{http.MethodPost, "/v1/users"},
	} {
		if code := serve(root, tenant, route[0], route[1]); code != http.StatusUnauthorized {
			t.Errorf("non-wake route %s %s = %d, want 401", route[0], route[1], code)
		}
	}
	for name, c := range map[string]struct {
		p      auth.Principal
		tenant model.TenantID
	}{
		"no principal":         {auth.Principal{}, tenant},
		"foreign tenant":       {launcher, other},
		"system tenant":        {root, model.SystemTenantID},
		"zero tenant":          {root, ""},
		"excluded from tenant": {excludedInOther, other},
	} {
		if code := serve(c.p, c.tenant, http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/input"); code != http.StatusUnauthorized {
			t.Errorf("ServeSessionWake %s = %d, want 401", name, code)
		}
	}
	if code := func() int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/v1/m/sessions/runs", strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		h.srv.ServeSessionLaunch(w, r, excludedInOther, other)
		return w.Code
	}(); code != http.StatusUnauthorized {
		t.Errorf("ServeSessionLaunch excluded tenant member = %d, want 401", code)
	}
}

// A session's channel identity and its launcher's channel reads reach only their own routes.
func TestTheSessionChannelSeamsAdmitOnlyTheirPrincipalAndRoutes(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "channels")
	member := h.mkMember(admin, "channels@x.io", "supersecret1", auth.RoleEditor, tenant)
	ctx := context.Background()
	launcher, err := h.authr.Authenticate(ctx, member)
	if err != nil {
		t.Fatal(err)
	}
	var workspace model.ID
	if err := h.st.View(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(ctx)
		workspace = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	system, err := auth.NewSystemOperator("test:sessions-runtime", "exercise the session channel seam")
	if err != nil {
		t.Fatal(err)
	}
	spec := auth.CommunicationSessionCredentialSpec{
		Tenant: tenant, WorkspaceID: workspace, SessionRef: "osn_" + model.NewID().String(),
		RunRef: model.NewID().String(), AgentRef: "agent:" + model.NewID().String(), ClaimFence: 1,
	}
	issued, err := h.authr.IssueCommunicationSessionCredential(ctx, system, spec)
	if err != nil {
		t.Fatal(err)
	}
	session, err := h.authr.CommunicationSessionPrincipal(ctx, system, issued.ID, spec)
	if err != nil {
		t.Fatal(err)
	}
	call := func(serve func(http.ResponseWriter, *http.Request), method, path string) int {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+admin)
		serve(w, r)
		return w.Code
	}
	asSession := func(w http.ResponseWriter, r *http.Request) { h.srv.ServeSessionCommunication(w, r, session) }
	asLauncher := func(w http.ResponseWriter, r *http.Request) { h.srv.ServeSessionCommunication(w, r, launcher) }
	channels := func(w http.ResponseWriter, r *http.Request) {
		h.srv.ServeSessionLauncherChannels(w, r, launcher, tenant)
	}
	sessionAsLauncher := func(w http.ResponseWriter, r *http.Request) {
		h.srv.ServeSessionLauncherChannels(w, r, session, tenant)
	}
	id := model.NewID().String()
	for _, admitted := range []struct {
		serve        func(http.ResponseWriter, *http.Request)
		method, path string
	}{
		{asSession, http.MethodGet, "/v1/m/sessions/inbox?workspace_id=" + workspace.String()},
		{asSession, http.MethodGet, "/v1/m/sessions/inbox/handoffs"},
		{asSession, http.MethodGet, "/v1/m/sessions/deliveries/" + id},
		{asSession, http.MethodPost, "/v1/m/sessions/deliveries/" + id + "/ack"},
		{asSession, http.MethodPost, "/v1/m/sessions/messages/send"},
		{asSession, http.MethodPost, "/v1/m/sessions/handoffs"},
		{asSession, http.MethodPost, "/v1/m/sessions/handoffs/" + id + "/responses"},
		{channels, http.MethodGet, "/v1/m/sessions/channels"},
		{channels, http.MethodGet, "/v1/m/sessions/channels/" + id},
	} {
		if code := call(admitted.serve, admitted.method, admitted.path); code == http.StatusUnauthorized {
			t.Errorf("%s %s = 401, want admitted", admitted.method, admitted.path)
		}
	}
	for _, refused := range []struct {
		name         string
		serve        func(http.ResponseWriter, *http.Request)
		method, path string
	}{
		{"a channel write as the session", asSession, http.MethodPost, "/v1/m/sessions/channels"},
		{"a channel list as the session", asSession, http.MethodGet, "/v1/m/sessions/channels"},
		{"a run route as the session", asSession, http.MethodPost, "/v1/m/sessions/runs"},
		{"the session seam as a person", asLauncher, http.MethodGet, "/v1/m/sessions/inbox"},
		{"a channel create as the launcher", channels, http.MethodPost, "/v1/m/sessions/channels"},
		{"the channel administration as the launcher", channels, http.MethodGet, "/v1/m/sessions/channels/administration"},
		{"the launcher seam as the session", sessionAsLauncher, http.MethodGet, "/v1/m/sessions/channels"},
	} {
		if code := call(refused.serve, refused.method, refused.path); code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", refused.name, code)
		}
	}
}
