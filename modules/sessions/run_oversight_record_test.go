// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// An administrator under Business oversight who reads, lists or acts on a session another
// person started through the run routes leaves one entry of the record per request, with their
// name, the run and its launcher (EDITIONS.md O1; journey 8 step 4: «Marta opens Ana's session
// under oversight; the act is in the record with her name»). The launcher's own reads leave none.
func TestAnOverseersReadOfAnotherPersonsRunIsRecordedOnceWithTheirName(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	h := f.harness
	root := h.adminLogin()
	tenant := h.createOrg(root, "run-oversight-record")
	ctx := context.Background()
	var folder model.ID
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		id := model.NewID()
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: id.String(), Slug: id.String(), Status: model.StatusActive})
		folder = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	member := func(email, role string) (string, auth.Principal) {
		t.Helper()
		if r := h.doJSON("POST", "/v1/users", root, map[string]any{"email": email, "password": "oversight-pass-1", "tenant": tenant.String(), "role": role, "workspace_id": folder.String()}, nil); r.code != http.StatusCreated {
			t.Fatalf("member %s = %d %s", email, r.code, r.raw)
		}
		r := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "oversight-pass-1"}, nil)
		if r.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", email, r.code, r.raw)
		}
		token := r.body["token"].(string)
		p, err := auth.NewAuthenticator(h.st, nil).Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return token, p
	}
	ana, _ := member("ana@oversight-record.test", auth.RoleEditor)
	marta, martaP := member("marta@oversight-record.test", auth.RoleAdmin)

	runRef := model.NewID().String()
	var runID string
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		created, err := repo.Create(ctx, model.Record{
			colRunRef: runRef, colRunName: "ana-session", colTransport: string(TransportStreamJSON),
			colPermissionMode: "default", colIsolation: string(IsolationNative),
			colState: stateStopped, colLastEventSeq: int64(0), colRunAuthzWorkspaceID: folder.String(),
		})
		runID = created.String(model.ColID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	launchedBy(t, h, tenant, ana, runRef)
	h.m.rt.SteerOthers = steerOthersLicensed

	// entries are the record's oversight entries, by action, as "actor target". The record keeps
	// each entry's metadata (run_ref, launcher, route) committed and does not carry it on a walk.
	entries := func() map[string][]string {
		t.Helper()
		out := map[string][]string{}
		if err := h.st.View(ctx, tenant, func(sc store.Scope) error {
			return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
				switch ev.Action {
				case auditRunOversightRead, auditRunOversightAct, auditRunOversightList:
					out[ev.Action] = append(out[ev.Action], ev.Actor+" "+ev.TargetID.String())
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	get := func(token, path string) {
		t.Helper()
		if r := h.do("GET", path, token, tenantHdr(tenant)); r.code != http.StatusOK {
			t.Fatalf("GET %s = %d %s, want 200", path, r.code, r.raw)
		}
	}

	// The launcher's own reads leave no oversight entry.
	get(ana, "/v1/m/sessions/runs/"+runRef)
	get(ana, "/v1/m/sessions/runs")
	if got := entries(); len(got) != 0 {
		t.Fatalf("the launcher's own reads left oversight entries: %v", got)
	}

	// The administrator's read of Ana's run leaves exactly one, with her name.
	get(marta, "/v1/m/sessions/runs/"+runRef)
	want := martaP.Actor() + " " + runID
	if got := entries()[auditRunOversightRead]; len(got) != 1 || got[0] != want {
		t.Fatalf("the administrator's read of another person's run left %v, want exactly [%s]", got, want)
	}
	// A list page that shows her another person's run leaves one entry, and an act one more.
	get(marta, "/v1/m/sessions/runs")
	if got := entries()[auditRunOversightList]; len(got) != 1 || got[0] != martaP.Actor()+" "+model.ID("").String() {
		t.Errorf("the administrator's list of other people's runs left %v, want one entry with her name", got)
	}
	if r := h.do("POST", "/v1/m/sessions/runs/"+runRef+"/stop", marta, tenantHdr(tenant)); r.code == http.StatusNotFound {
		t.Fatalf("the administrator's stop of another person's run = 404 %s, want it reached", r.raw)
	}
	if got := entries()[auditRunOversightAct]; len(got) != 1 || got[0] != want {
		t.Errorf("the administrator's act on another person's run left %v, want exactly [%s]", got, want)
	}
	if got := entries()[auditRunOversightRead]; len(got) != 1 {
		t.Errorf("reads recorded after the list and the act = %v, want still the one", got)
	}
}
