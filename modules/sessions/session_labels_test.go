// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// The access map tells each session by its title, its folder and the person who started it.
// Those are facts of that session, so a caller learns them only for the sessions the owner
// rule lets them read (readableRuns): their own; for an administrator, also the ones no
// person started and, under Business oversight, everyone's. The program is told of every
// session, an earlier attempt of a run that started again reads like its latest, and a
// session the plane never ran is not answered.
func TestSessionLabelsAskTheSessionOwnerRule(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	ctx := context.Background()
	root := h.adminLogin()
	tenant := h.createOrg(root, "launchers")
	authr := auth.NewAuthenticator(h.st, nil)
	caller := func(email, role string) api.ModuleContext {
		t.Helper()
		p, err := authr.Authenticate(ctx, h.userToken(root, tenant, email, role))
		if err != nil || p.UserID.IsZero() {
			t.Fatalf("%s = account %q, %v", email, p.UserID, err)
		}
		return api.ModuleContext{Tenant: tenant, Principal: p, Admission: func(ctx context.Context, q auth.Request) bool {
			return m.WorkAuthorizer.Authorize(ctx, q).Allow
		}}
	}
	ana, luis, it := caller("ana@launchers.test", auth.RoleEditor),
		caller("luis@launchers.test", auth.RoleEditor), caller("it@launchers.test", auth.RoleAdmin)

	anas, luiss, nobodys, never := model.NewID(), model.NewID(), model.NewID(), model.NewID()
	folder := filepath.Join(t.TempDir(), "billing")
	seedUsageRuns(t, h, tenant, []model.Record{
		{colRunRef: "run-ana", colRunLauncherUserID: ana.Principal.UserID.String(), colRunCoreSessionID: anas.String(),
			colRunName: "Fix the invoices", colRunTitle: "please fix", colWorkspaceRef: "ws-1", colRunWorkspacePath: folder},
		{colRunRef: "run-luis", colRunLauncherUserID: luis.Principal.UserID.String(), colRunCoreSessionID: luiss.String(),
			colRunProfileDriver: "codex", colRunTitle: "Read the logs"},
		{colRunRef: "run-nobody", colRunCoreSessionID: nobodys.String()},
	})
	var earlier model.ID
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		s, err := sc.Sessions().Create(ctx, model.Session{ExternalID: model.NewID().String(), State: model.SessionCompleted, Metadata: map[string]any{metaRunRef: "run-ana"}})
		earlier = s.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	asked := []model.ID{anas, luiss, nobodys, never, earlier}

	anasLabel := api.SessionLabel{RunRef: "run-ana", Engine: "claude", Title: "Fix the invoices", Folder: "billing", PersonID: ana.Principal.UserID}
	luissLabel := api.SessionLabel{RunRef: "run-luis", Engine: "codex", Title: "Read the logs", PersonID: luis.Principal.UserID}
	nobodysLabel := api.SessionLabel{RunRef: "run-nobody", Engine: "claude"}
	type labels = map[model.ID]api.SessionLabel
	claude, codex := api.SessionLabel{Engine: "claude"}, api.SessionLabel{Engine: "codex"}
	for _, tc := range []struct {
		name      string
		mc        api.ModuleContext
		oversight bool
		want      labels
	}{
		{"the launcher", ana, false, labels{anas: anasLabel, earlier: anasLabel, luiss: codex, nobodys: claude}},
		{"a colleague", luis, true, labels{anas: claude, earlier: claude, luiss: luissLabel, nobodys: claude}},
		{"an administrator in Community", it, false, labels{anas: claude, earlier: claude, luiss: codex, nobodys: nobodysLabel}},
		{"a caller with no admission seam", api.ModuleContext{Tenant: tenant, Principal: it.Principal}, true, labels{anas: claude, earlier: claude, luiss: codex, nobodys: claude}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.rt.SteerOthers = nil
			if tc.oversight {
				m.rt.SteerOthers = steerOthersLicensed
			}
			got, err := m.SessionLabels(ctx, tc.mc, asked)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("labels = %+v, want %+v", got, tc.want)
			}
		})
	}
	t.Run("an administrator under oversight", func(t *testing.T) {
		m.rt.SteerOthers = steerOthersLicensed
		got, err := m.SessionLabels(ctx, it, asked)
		if err != nil {
			t.Fatal(err)
		}
		if got[anas].PersonID != ana.Principal.UserID || got[luiss].PersonID != luis.Principal.UserID || got[nobodys].RunRef != "run-nobody" {
			t.Errorf("labels = %+v, want everyone's sessions named", got)
		}
	})
	m.rt.SteerOthers = nil

	// Nothing asked, nothing read.
	if got, err := m.SessionLabels(ctx, it, nil); err != nil || len(got) != 0 {
		t.Fatalf("no sessions = %v, %v", got, err)
	}
}

// The access map can ask for more sessions than one statement takes values: they are asked in
// parts, and the ones among them are told.
func TestSessionLabelsTakeMoreSessionsThanOneStatement(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	tenant := h.createOrg(h.adminLogin(), "many")
	first, last := model.NewID(), model.NewID()
	seedUsageRuns(t, h, tenant, []model.Record{
		{colRunRef: "run-first", colRunCoreSessionID: first.String()},
		{colRunRef: "run-last", colRunCoreSessionID: last.String(), colRunProfileDriver: "codex"},
	})
	asked := []model.ID{first}
	for range store.DistinctProjectionMaxBoundValues {
		asked = append(asked, model.NewID())
	}
	got, err := m.SessionLabels(context.Background(), api.ModuleContext{Tenant: tenant}, append(asked, last))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[first].Engine != "claude" || got[last].Engine != "codex" {
		t.Errorf("labels = %+v, want the two sessions of this server", got)
	}
}

// An edge an earlier release stored under a session's canonical sid is told as one is told
// today: of the Session the newest run of that sid opened, covered by what is still known of
// its launch, and undecided where nothing is.
func TestAttributeStoredSessionEdge(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	ctx := context.Background()
	tenant := h.createOrg(h.adminLogin(), "stored")
	const sid, older = "osn_aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", "osn_99999999-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	folder := t.TempDir()
	core := model.NewID()
	seedUsageRuns(t, h, tenant, []model.Record{
		{colRunRef: "run-before", colRunClaimSID: sid, colRunCoreSessionID: model.NewID().String(), colRunWorkspacePath: t.TempDir()},
		{colRunRef: "run-now", colRunClaimSID: sid, colRunCoreSessionID: core.String(), colRunWorkspacePath: folder},
		{colRunRef: "run-old", colRunClaimSID: older},
	})
	if session, found, err := m.CoreSessionOfSID(ctx, tenant, sid); err != nil || !found || session != core {
		t.Errorf("session of the sid = %q, %v, %v, want the newest run's %s", session, found, err, core)
	}
	for _, tc := range []struct{ kind, ref, wantRef, grant string }{
		{"file", filepath.Join(folder, "a.txt"), filepath.Join(folder, "a.txt"), event.SessionGrantFolder},
		{"file", "/etc/hosts", "/etc/hosts", event.SessionGrantUndecided},
		{"shell", "pwd;", "pwd", event.SessionGrantLaunch},
		{"http.url", "https://example.com/a", "https://example.com/a", event.SessionGrantUndecided},
		{"mcp.tool", "lab/tools/env_check", "lab/tools/env_check", event.SessionGrantUndecided},
	} {
		out, found, err := m.AttributeStoredSessionEdge(ctx, tenant, sdkmodel.EdgeObservation{OriginKind: "session", OriginRef: sid,
			ResourceKind: tc.kind, ResourceRef: tc.ref, Mode: sdkmodel.ModeRead, Source: sdkmodel.SignalOTEL})
		if err != nil || !found {
			t.Fatalf("%s %s = %v, %v, want it known", tc.kind, tc.ref, found, err)
		}
		if out.ResourceRef != tc.wantRef || out.Labels[event.SessionGrantLabel] != tc.grant || out.Labels[event.SessionCoreIDLabel] != core.String() {
			t.Errorf("%s %s = %s with %v, want %s under %q of %s", tc.kind, tc.ref, out.ResourceRef, out.Labels, tc.wantRef, tc.grant, core)
		}
	}
	// A run from before core Sessions and a sid no run holds keep their edges as they are.
	for _, unknown := range []string{older, "osn_11111111-bbbb-4ccc-8ddd-eeeeeeeeeeee", "run-now"} {
		edge := sdkmodel.EdgeObservation{OriginKind: "session", OriginRef: unknown, ResourceKind: "file", ResourceRef: "/etc/hosts"}
		if out, found, err := m.AttributeStoredSessionEdge(ctx, tenant, edge); err != nil || found || !reflect.DeepEqual(out, edge) {
			t.Errorf("%s = %+v, %v, %v, want it left alone", unknown, out, found, err)
		}
	}
}
