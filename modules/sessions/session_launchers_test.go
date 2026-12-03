// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The access map draws the person who started each session in front of it. Who
// started a session is a fact of that session, so a caller learns it only for the
// sessions the owner rule lets them read (readableRuns): their own; for an
// administrator under Business oversight, everyone's. A session no person's account
// is recorded on names nobody, and a session the plane never ran is not answered.
func TestSessionLaunchersAskTheSessionOwnerRule(t *testing.T) {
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
	seedUsageRuns(t, h, tenant, []model.Record{
		{colRunLauncherUserID: ana.Principal.UserID.String(), colRunCoreSessionID: anas.String()},
		{colRunLauncherUserID: luis.Principal.UserID.String(), colRunCoreSessionID: luiss.String()},
		{colRunCoreSessionID: nobodys.String()},
	})
	asked := []model.ID{anas, luiss, nobodys, never}

	for _, tc := range []struct {
		name      string
		mc        api.ModuleContext
		oversight bool
		want      map[model.ID]model.ID
	}{
		{"the launcher", ana, false, map[model.ID]model.ID{anas: ana.Principal.UserID}},
		{"a colleague", luis, true, map[model.ID]model.ID{luiss: luis.Principal.UserID}},
		{"an administrator in Community", it, false, map[model.ID]model.ID{}},
		{"an administrator under oversight", it, true, map[model.ID]model.ID{
			anas: ana.Principal.UserID, luiss: luis.Principal.UserID,
		}},
		{"a caller with no admission seam", api.ModuleContext{Tenant: tenant, Principal: it.Principal}, true, map[model.ID]model.ID{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.rt.SteerOthers = nil
			if tc.oversight {
				m.rt.SteerOthers = steerOthersLicensed
			}
			got, err := m.SessionLaunchers(ctx, tc.mc, asked)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("launchers = %v, want %v", got, tc.want)
			}
		})
	}
	m.rt.SteerOthers = nil

	// Nothing asked, nothing read.
	if got, err := m.SessionLaunchers(ctx, it, nil); err != nil || len(got) != 0 {
		t.Fatalf("no sessions = %v, %v", got, err)
	}
}
