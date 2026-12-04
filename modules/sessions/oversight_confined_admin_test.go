// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// An administrator confined to one workspace (a department's administrator) oversees, under
// Business oversight, the sessions other people run in that workspace, and no other
// workspace's: the oversight question (sessions:run:admin through the admission seam) is
// answered with the engine's authority, as the route that admitted the administrator was.
// It ran under the request's confinement mark, so the governance engine's own read of the
// inheritance filters was refused and the question became a deny: the administrator got 404.
func TestAConfinedAdministratorOverseesTheSessionsOfItsWorkspace(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	h := f.harness
	root := h.adminLogin()
	tenant := h.createOrg(root, "department-oversight")
	var department, otherDepartment model.ID
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		for _, target := range []*model.ID{&department, &otherDepartment} {
			id := model.NewID()
			ws, err := sc.Workspaces().Create(context.Background(), model.Workspace{Name: id.String(), Slug: id.String(), Status: model.StatusActive})
			if err != nil {
				return err
			}
			*target = ws.ID
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	member := func(email, role string, ws model.ID) string {
		t.Helper()
		if r := h.doJSON("POST", "/v1/users", root, map[string]any{"email": email, "password": "oversight-pass-1", "tenant": tenant.String(), "role": role, "workspace_id": ws.String()}, nil); r.code != http.StatusCreated {
			t.Fatalf("member %s = %d %s", email, r.code, r.raw)
		}
		r := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "oversight-pass-1"}, nil)
		if r.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", email, r.code, r.raw)
		}
		return r.body["token"].(string)
	}
	ana := member("ana@oversight.test", auth.RoleEditor, department)
	marta := member("marta@oversight.test", auth.RoleAdmin, department)
	otherAdmin := member("other-admin@oversight.test", auth.RoleAdmin, otherDepartment)

	runRef := model.NewID().String()
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(context.Background(), model.Record{
			colRunRef: runRef, colRunName: "ana-session", colTransport: string(TransportStreamJSON),
			colPermissionMode: "default", colIsolation: string(IsolationNative),
			colState: stateStopped, colLastEventSeq: int64(0), colRunAuthzWorkspaceID: department.String(),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	launchedBy(t, h, tenant, ana, runRef)
	h.m.rt.SteerOthers = steerOthersLicensed

	get := func(token string) resp {
		return h.do("GET", "/v1/m/sessions/runs/"+runRef, token, tenantHdr(tenant))
	}
	if r := get(marta); r.code != http.StatusOK {
		t.Errorf("the department's administrator under oversight: GET = %d %s, want 200", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/m/sessions/runs", marta, tenantHdr(tenant)); r.code != http.StatusOK || !strings.Contains(r.raw, runRef) {
		t.Errorf("the department's administrator under oversight: list = %d %s, want the session listed", r.code, r.raw)
	}
	if r := get(otherAdmin); r.code != http.StatusNotFound {
		t.Errorf("another department's administrator: GET = %d %s, want 404", r.code, r.raw)
	}
	if r := get(ana); r.code != http.StatusOK {
		t.Errorf("the launcher: GET = %d %s, want 200", r.code, r.raw)
	}
	// Without oversight the department's administrator does not read it either.
	h.m.rt.SteerOthers = nil
	if r := get(marta); r.code != http.StatusNotFound {
		t.Errorf("the department's administrator without oversight: GET = %d %s, want 404", r.code, r.raw)
	}
}
