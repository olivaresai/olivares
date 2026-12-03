// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

// A grant to stop, to work or both stops only the sessions its holder reaches by the
// session's owner rule, as it reads only those: another person's session answers every act
// with the 404 its read answers, so no grant stops a session its holder cannot see. The
// Business helpdesk preset is such a grant: «the stop of a session that person can already
// reach». A refusal is told as a refusal (403) only to a caller who reaches the session.

// workGrantActions are the session actions a managed grant of a working role lists
// (governance projectManagedCedar for member and editor).
const workGrantActions = `[Action::"sessions:output:read", Action::"sessions:run:read", Action::"sessions:run:write", Action::"sessions:stop:write"]`

// stopGrantFixture is Ana's running session on a login nobody owns, in a tenant with the
// real governance engine, and Luis, a colleague who is no administrator.
type stopGrantFixture struct {
	*streamConfinementFixture
	tenant          model.TenantID
	hdr             map[string]string
	root, ana, luis string
	luisID          string
	ref             string
	slug, folder    string
}

func newStopGrantFixture(t *testing.T, luisRole string, configure ...func(*api.Options)) *stopGrantFixture {
	t.Helper()
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, configure...)
	WithRunner(&fakeRunner{initSID: "work-grant-stop"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	g := &stopGrantFixture{streamConfinementFixture: f}
	g.root = f.adminLogin()
	g.tenant = f.createOrg(g.root, "work-grant")
	g.hdr = tenantHdr(g.tenant)
	g.ana = f.userToken(g.root, g.tenant, "ana@work.test", auth.RoleEditor)
	g.luis = f.userToken(g.root, g.tenant, "luis@work.test", luisRole)
	p, err := f.authr.Authenticate(context.Background(), g.luis)
	if err != nil {
		t.Fatal(err)
	}
	g.luisID = p.UserID.String()
	r := f.doJSON("POST", "/v1/m/sessions/workspaces", g.root, map[string]any{"root_path": t.TempDir()}, g.hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("workspace: %d %s", r.code, r.raw)
	}
	g.folder = r.body["workspace_ref"].(string)
	// Profiles are default-deny: the administrator who launches is assigned the tool and its profile.
	profile := ensureRuntimeTestProfileRef(t, f.m, g.tenant)
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, g.tenant, "claude", g.root).withProfiles(profile)
	r = f.doJSON("POST", "/v1/m/sessions/runs", g.root, map[string]any{"provider_profile_ref": profile, "workspace_ref": g.folder, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, g.hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("launch: %d %s", r.code, r.raw)
	}
	g.ref = r.body["run_ref"].(string)
	launched, err := f.m.getRun(context.Background(), g.tenant, g.ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.View(context.Background(), g.tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Get(context.Background(), model.ID(launched.AuthzWorkspaceID))
		g.slug = ws.Slug
		return err
	}); err != nil {
		t.Fatalf("the run's workspace %q: %v", launched.AuthzWorkspaceID, err)
	}
	t.Cleanup(func() { f.doJSON("POST", g.base()+"/stop", g.root, nil, g.hdr) })
	// Ana launched it: the launcher column is what the owner rule reads.
	launchedBy(t, f.harness, g.tenant, g.ana, g.ref)
	g.requireState(stateRunning)
	return g
}

func (g *stopGrantFixture) base() string { return "/v1/m/sessions/runs/" + g.ref }

func (g *stopGrantFixture) requireState(want string) {
	g.t.Helper()
	if d, err := g.m.getRun(context.Background(), g.tenant, g.ref); err != nil || d.State != want {
		g.t.Fatalf("Ana's session is %q (%v), want %q", d.State, err, want)
	}
}

func (g *stopGrantFixture) stop(token string) resp {
	return g.doJSON("POST", g.base()+"/stop", token, map[string]any{}, g.hdr)
}

// managedWorkGrant is a managed grant of a working role to user, in the projection's shape:
// tenant-wide, under one workspace (a department), or on one folder.
func managedWorkGrant(scope string) func(user, slug, folder string) string {
	return func(user, slug, folder string) string {
		when := ""
		switch scope {
		case "workspace":
			when = fmt.Sprintf(` when { resource in Workspace::%q }`, slug)
		case "folder":
			when = fmt.Sprintf(` when { resource in Resource::%q }`, folder)
		}
		return fmt.Sprintf("@olivares_session_permissions(\"2\")\npermit(principal in User::%q, action in %s, resource)%s;", user, workGrantActions, when)
	}
}

func TestAWorkGrantDoesNotStopAnotherPersonsSession(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	for _, tc := range []struct {
		name      string
		role      string
		policy    func(user, slug, folder string) string
		oversight bool
	}{
		{"tenant-scoped work grant", auth.RoleViewer, managedWorkGrant("tenant"), false},
		{"tenant-scoped work grant, Business oversight", auth.RoleViewer, managedWorkGrant("tenant"), true},
		{"workspace-scoped work grant (a department)", auth.RoleViewer, managedWorkGrant("workspace"), false},
		{"workspace-scoped work grant (a department), editor, Business oversight", auth.RoleEditor, managedWorkGrant("workspace"), true},
		{"folder-scoped work grant, editor", auth.RoleEditor, managedWorkGrant("folder"), false},
		{"authored sessions:run:write policy that never names the stop", auth.RoleViewer, func(user, _, _ string) string {
			return fmt.Sprintf(`permit(principal in User::%q, action in [Action::"sessions:run:read", Action::"sessions:run:write"], resource);`, user)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newStopGrantFixture(t, tc.role)
			if tc.oversight {
				g.m.rt.SteerOthers = steerOthersLicensed
			}
			testsupport.SeedCedar(t, g.st, g.tenant, tc.policy(g.luisID, g.slug, g.folder), g.gov)
			if got := g.do("GET", g.base(), g.luis, g.hdr); got.code != http.StatusNotFound {
				t.Fatalf("fixture: the colleague's read of Ana's session = %d, want 404", got.code)
			}
			if got := g.stop(g.luis); got.code != http.StatusNotFound {
				t.Errorf("a colleague with a work grant: stop of Ana's session = %d %s, want 404", got.code, got.raw)
			}
			g.requireState(stateRunning)
		})
	}
}

// The help desk's grant to stop (the helpdesk preset's sessions:stop:write on a viewer)
// does not stop Ana's session, which it cannot read: the stop answers the 404 the read
// answers, over the API the CLI uses too, and the session keeps running. A viewer with no
// grant to stop is told the same 404, never a 403 that says the session exists, and so is
// either of them asking the session's output. The launcher and an administrator under
// Business oversight, who reach it, stop it and get the whole run.
func TestAStopGrantStopsOnlyTheSessionsItsHolderReaches(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	for _, tc := range []struct {
		name  string
		grant bool
	}{{"the help desk", true}, {"a viewer with no grant to stop", false}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newStopGrantFixture(t, auth.RoleViewer)
			if tc.grant {
				testsupport.SeedCedar(t, g.st, g.tenant, fmt.Sprintf(`permit(principal in User::%q, action in [Action::"authenticator:write", Action::"sessions:stop:write"], resource);`, g.luisID), g.gov)
			}
			if got := g.do("GET", g.base(), g.luis, g.hdr); got.code != http.StatusNotFound {
				t.Fatalf("fixture: the caller's read of Ana's session = %d, want 404", got.code)
			}
			if got := g.stop(g.luis); got.code != http.StatusNotFound {
				t.Errorf("stop of Ana's session = %d %s, want the read's 404", got.code, got.raw)
			}
			g.requireState(stateRunning)
			for _, path := range []string{"/events", "/changes", "/messages"} {
				if got := g.do("GET", g.base()+path, g.luis, g.hdr); got.code != http.StatusNotFound {
					t.Errorf("GET %s of Ana's session = %d %s, want the read's 404", path, got.code, got.raw)
				}
			}
			for _, path := range []string{"/input", "/interrupt", "/resume"} {
				if got := g.doJSON("POST", g.base()+path, g.luis, map[string]any{}, g.hdr); got.code != http.StatusNotFound {
					t.Errorf("POST %s on Ana's session = %d %s, want the read's 404", path, got.code, got.raw)
				}
			}
		})
	}
	for _, tc := range []struct {
		name      string
		oversight bool
		token     func(g *stopGrantFixture) string
	}{
		{"the launcher", false, func(g *stopGrantFixture) string { return g.ana }},
		{"an administrator under Business oversight", true, func(g *stopGrantFixture) string { return g.root }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newStopGrantFixture(t, auth.RoleViewer)
			if tc.oversight {
				g.m.rt.SteerOthers = steerOthersLicensed
			}
			got := g.stop(tc.token(g))
			if got.code != http.StatusOK {
				t.Fatalf("stop = %d %s, want 200", got.code, got.raw)
			}
			g.requireState(stateStopped)
			if _, ok := got.body["transport"]; !ok || got.body["workspace_path"] == nil {
				t.Errorf("the answer = %s, want the whole run", got.raw)
			}
		})
	}
}
