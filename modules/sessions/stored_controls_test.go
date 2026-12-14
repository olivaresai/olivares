// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// grantTo authorizes every request of the listed people, as a scoped grant or a custom role
// that carries the routes' permissions would: what refuses them is the lift's own role check.
type grantTo map[string]bool

func (g grantTo) Scoped(_ context.Context, req auth.Request) (auth.ScopedDecision, error) {
	if g[req.Principal.Email] {
		return auth.ScopedDecision{Effect: auth.EffectGrant, Reason: "test grant"}, nil
	}
	return auth.ScopedDecision{Effect: auth.EffectAbstain}, nil
}

// fakeControl is a stored control whose state the test sets.
type fakeControl struct {
	mu    sync.Mutex
	state StoredControlState
}

func (c *fakeControl) set(s StoredControlState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state = s
}

func (c *fakeControl) read(context.Context, model.TenantID) (StoredControlState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state, nil
}

// rewriteMembership changes email's membership of tenant in the store, as a server of another
// edition wrote it, and answers a fresh token for that person.
func rewriteMembership(t *testing.T, f *streamConfinementFixture, tenant model.TenantID, email string, change func(*model.Membership)) string {
	t.Helper()
	ctx := context.Background()
	r := f.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "userpass12"}, nil)
	token, _ := r.body["token"].(string)
	p, err := f.authr.Authenticate(ctx, token)
	if err != nil {
		t.Fatalf("authenticate %s: %v", email, err)
	}
	if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
		ms, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "user_id", Op: model.OpEq, Value: p.UserID.String()},
			{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
		}, Limit: 1})
		if err != nil || len(ms) != 1 {
			t.Fatalf("membership of %s: %v %d", email, err, len(ms))
		}
		change(&ms[0])
		_, err = as.Memberships().Update(ctx, ms[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r = f.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "userpass12"}, nil)
	token, _ = r.body["token"].(string)
	if r.code != http.StatusOK || token == "" {
		t.Fatalf("login %s after the membership change = %d %s", email, r.code, r.raw)
	}
	return token
}

// A stored control this build cannot enforce refuses, and an administrator of the organization
// lifts it: GET says what is stored and the refusal it answers, POST with its confirmation
// lifts it and the audit log records it under that administrator. The lift holds for exactly
// what is stored: when the edition stores something else, the control is in force again. A
// build that enforces the control refuses the lift. Nobody but an administrator or owner of the
// organization reads or lifts it: an editor, an administrator confined to one department and a
// person holding a custom role each get 403 from the lift's own role check, on every
// restriction route, even where a grant carries the routes' permissions.
func TestAnAdministratorLiftsAStoredControlThisBuildCannotEnforce(t *testing.T) {
	administratorLiftsAStoredControl(t, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "olivares.db"), Debug: true})
}

func administratorLiftsAStoredControl(t *testing.T, cfg store.Config) {
	t.Helper()
	const (
		confinedEmail = "confined-admin@stored.test"
		customEmail   = "custom-role@stored.test"
	)
	f := newStreamConfinementFixtureWith(t, cfg, nil, func(o *api.Options) {
		o.Authorizer = auth.NewAuthorizer(nil, auth.WithScopedGrants(grantTo{confinedEmail: true, customEmail: true}))
	})
	// The list reads the folders and the providers too, which name the people a lift opens to,
	// as the composition root wires it.
	f.m.rt.TenantPeople = func(ctx context.Context, tenant model.TenantID) ([]auth.Person, error) {
		return f.authr.TenantPeople(ctx, tenant, auth.AAL3)
	}
	pins := &fakeControl{}
	pins.set(StoredControlState{Stored: []StoredItem{{Kind: "tool_pin", Ref: "github/create_issue"}}})
	f.m.UseStoredControl(auth.ControlToolPins, StoredControl{Edition: "business", Read: pins.read})

	admin := f.adminLogin()
	tenant := f.createOrg(admin, "stored-controls")
	hdr := tenantHdr(tenant)
	orgAdmin := f.userToken(admin, tenant, "marta@stored.test", auth.RoleAdmin)
	editor := f.userToken(admin, tenant, "nora@stored.test", auth.RoleEditor)
	_ = f.userToken(admin, tenant, confinedEmail, auth.RoleAdmin)
	confined := rewriteMembership(t, f, tenant, confinedEmail, func(m *model.Membership) { m.WorkspaceID = model.NewID() })
	_ = f.userToken(admin, tenant, customEmail, auth.RoleEditor)
	custom := rewriteMembership(t, f, tenant, customEmail, func(m *model.Membership) { m.Role = "auditor" })

	base := "/v1/m/sessions/restrictions"
	reads := []string{base, base + "/folders", base + "/providers", base + "/" + auth.ControlToolPins}
	lifts := []string{base + "/folders/lift", base + "/providers/lift", base + "/" + auth.ControlToolPins + "/lift"}
	for _, who := range []struct{ name, token string }{{"editor", editor}, {"department-confined administrator", confined}, {"custom role", custom}} {
		for _, path := range reads {
			if r := f.do("GET", path, who.token, hdr); r.code != http.StatusForbidden {
				t.Fatalf("%s GET %s = %d %s, want 403", who.name, path, r.code, r.raw)
			}
		}
		for _, path := range lifts {
			r := f.doJSON("POST", path, who.token, map[string]any{"confirm": true}, hdr)
			if r.code != http.StatusForbidden {
				t.Fatalf("%s POST %s = %d %s, want 403", who.name, path, r.code, r.raw)
			}
			// The two the grant admits past the route reach the lift's own check.
			if who.token != editor && !strings.Contains(r.raw, "only an administrator of the organization") {
				t.Fatalf("%s POST %s was refused by something other than the lift's role check: %s", who.name, path, r.raw)
			}
		}
	}

	view := f.do("GET", base+"/"+auth.ControlToolPins, orgAdmin, hdr)
	if view.code != http.StatusOK || view.body["in_force"] != true || view.body["lifted"] != false || view.body["scope"] != "organization" {
		t.Fatalf("GET the stored tool pins = %d %s, want in force for the organization", view.code, view.raw)
	}
	if view.body["refusal"] != auth.StoredRestrictionRefusal(auth.ControlToolPins) {
		t.Fatalf("GET names the refusal %q, want %q", view.body["refusal"], auth.StoredRestrictionRefusal(auth.ControlToolPins))
	}
	if stored, _ := view.body["stored"].([]any); len(stored) != 1 {
		t.Fatalf("GET lists %d stored items, want 1: %s", len(stored), view.raw)
	}
	ctx := context.Background()
	if inForce, _, err := f.m.StoredControlInForce(ctx, tenant, auth.ControlToolPins); err != nil || !inForce {
		t.Fatalf("in force before the lift = %t, %v", inForce, err)
	}
	if list := f.do("GET", base, orgAdmin, hdr); list.code != http.StatusOK || !strings.Contains(list.raw, `"restriction":"`+auth.ControlToolPins+`"`) {
		t.Fatalf("GET the restrictions = %d %s, want the stored tool pins listed", list.code, list.raw)
	}

	if r := f.doJSON("POST", base+"/"+auth.ControlToolPins+"/lift", orgAdmin, map[string]any{}, hdr); r.code != http.StatusBadRequest || liftErrorCode(r) != codeConfirmationRequired {
		t.Fatalf("an unconfirmed lift = %d %s, want 400 %s", r.code, r.raw, codeConfirmationRequired)
	}
	lifted := f.doJSON("POST", base+"/"+auth.ControlToolPins+"/lift", orgAdmin, map[string]any{"confirm": true}, hdr)
	if lifted.code != http.StatusOK || lifted.body["lifted"] != true || lifted.body["in_force"] != false {
		t.Fatalf("lift = %d %s, want 200 lifted", lifted.code, lifted.raw)
	}
	if inForce, _, err := f.m.StoredControlInForce(ctx, tenant, auth.ControlToolPins); err != nil || inForce {
		t.Fatalf("in force after the lift = %t, %v", inForce, err)
	}
	if actors := auditedBy(t, f.st, tenant, "sessions.restrictions.lifted"); len(actors) != 1 || !strings.HasPrefix(actors[0], "user:") {
		t.Fatalf("the lift's audit actors = %v, want the administrator once", actors)
	}
	if again := f.doJSON("POST", base+"/"+auth.ControlToolPins+"/lift", orgAdmin, map[string]any{"confirm": true}, hdr); again.code != http.StatusConflict || liftErrorCode(again) != codeNothingToLift {
		t.Fatalf("a second lift = %d %s, want 409 %s", again.code, again.raw, codeNothingToLift)
	}

	// The edition stores another pin: the lift was for what was stored, so the control holds again.
	pins.set(StoredControlState{Stored: []StoredItem{{Kind: "tool_pin", Ref: "github/create_issue"}, {Kind: "tool_pin", Ref: "github/delete_repo"}}})
	if inForce, _, err := f.m.StoredControlInForce(ctx, tenant, auth.ControlToolPins); err != nil || !inForce {
		t.Fatalf("in force after the edition stored more = %t, %v", inForce, err)
	}

	// A build that enforces the control refuses the lift.
	pins.set(StoredControlState{Enforced: true, Stored: []StoredItem{{Kind: "tool_pin", Ref: "github/create_issue"}}})
	if r := f.doJSON("POST", base+"/"+auth.ControlToolPins+"/lift", orgAdmin, map[string]any{"confirm": true}, hdr); r.code != http.StatusConflict || liftErrorCode(r) != codeEditionInForce {
		t.Fatalf("a lift where the build enforces it = %d %s, want 409 %s", r.code, r.raw, codeEditionInForce)
	}
	if v := f.do("GET", base+"/"+auth.ControlToolPins, orgAdmin, hdr); v.body["edition_in_force"] != true || v.body["in_force"] != false {
		t.Fatalf("GET where the build enforces it = %d %s", v.code, v.raw)
	}
}

// A control the deployment stored is read and lifted by a superadmin only: an administrator of
// an organization gets 403 and does not see it listed. The superadmin's lift is recorded under
// the system tenant and audited there.
func TestOnlyASuperadminLiftsAControlTheDeploymentStored(t *testing.T) {
	superadminLiftsADeploymentControl(t, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "olivares.db"), Debug: true})
}

func superadminLiftsADeploymentControl(t *testing.T, cfg store.Config) {
	t.Helper()
	f := newStreamConfinementFixtureWith(t, cfg, nil)
	// The list reads the folders and the providers too, which name the people a lift opens to,
	// as the composition root wires it.
	f.m.rt.TenantPeople = func(ctx context.Context, tenant model.TenantID) ([]auth.Person, error) {
		return f.authr.TenantPeople(ctx, tenant, auth.AAL3)
	}
	decoys := &fakeControl{}
	decoys.set(StoredControlState{Stored: []StoredItem{{Kind: "decoy_config", Ref: "/etc/olivares/decoys.json"}}})
	f.m.UseStoredControl(auth.ControlDecoys, StoredControl{Edition: "business", Deployment: true, Read: decoys.read})

	root := f.adminLogin()
	tenant := f.createOrg(root, "deployment-control")
	hdr := tenantHdr(tenant)
	orgAdmin := f.userToken(root, tenant, "marta@deployment.test", auth.RoleAdmin)
	path := "/v1/m/sessions/restrictions/" + auth.ControlDecoys

	if r := f.do("GET", path, orgAdmin, hdr); r.code != http.StatusForbidden {
		t.Fatalf("an organization's administrator GET = %d %s, want 403", r.code, r.raw)
	}
	if r := f.doJSON("POST", path+"/lift", orgAdmin, map[string]any{"confirm": true}, hdr); r.code != http.StatusForbidden {
		t.Fatalf("an organization's administrator lift = %d %s, want 403", r.code, r.raw)
	}
	if list := f.do("GET", "/v1/m/sessions/restrictions", orgAdmin, hdr); list.code != http.StatusOK || strings.Contains(list.raw, `"restriction":"`+auth.ControlDecoys+`"`) {
		t.Fatalf("an organization's administrator lists = %d %s, want the deployment's control withheld", list.code, list.raw)
	}

	view := f.do("GET", path, root, hdr)
	if view.code != http.StatusOK || view.body["scope"] != "deployment" || view.body["in_force"] != true {
		t.Fatalf("the superadmin GET = %d %s, want in force for the deployment", view.code, view.raw)
	}
	if r := f.doJSON("POST", path+"/lift", root, map[string]any{"confirm": true}, hdr); r.code != http.StatusOK || r.body["lifted"] != true {
		t.Fatalf("the superadmin lift = %d %s, want 200 lifted", r.code, r.raw)
	}
	ctx := context.Background()
	if inForce, _, err := f.m.StoredControlInForce(ctx, tenant, auth.ControlDecoys); err != nil || inForce {
		t.Fatalf("in force after the lift = %t, %v", inForce, err)
	}
	// Recorded for the deployment: another organization sees it lifted too.
	other := f.createOrg(root, "deployment-control-2")
	if inForce, _, err := f.m.StoredControlInForce(ctx, other, auth.ControlDecoys); err != nil || inForce {
		t.Fatalf("in force for another organization after the lift = %t, %v", inForce, err)
	}
	if actors := auditedBy(t, f.st, model.SystemTenantID, "sessions.restrictions.lifted"); len(actors) != 1 {
		t.Fatalf("the deployment lift's audit actors = %v, want one under the system tenant", actors)
	}
}

// Every stored control has its read and its lift under /v1/m/sessions/restrictions/, and
// no route there names a control that is not stored: the routes are written out so the
// published document reads them, and this holds them to auth.StoredControlKeys.
func TestEveryStoredControlHasItsReadAndItsLift(t *testing.T) {
	routes := sessionRouteCensus{}
	(&Module{}).restrictionRoutes(routes)
	want := map[string]bool{
		"GET /restrictions": true, "GET /restrictions/folders": true, "POST /restrictions/folders/lift": true,
		"GET /restrictions/providers": true, "POST /restrictions/providers/lift": true,
	}
	for _, key := range auth.StoredControlKeys {
		want["GET /restrictions/"+key] = true
		want["POST /restrictions/"+key+"/lift"] = true
	}
	for route := range routes {
		if !want[route] {
			t.Errorf("%s is mounted but names no stored restriction", route)
		}
	}
	for route := range want {
		if _, ok := routes[route]; !ok {
			t.Errorf("%s is not mounted", route)
		}
	}
}

// A control with its own lift (the login posture) is in force whenever something is stored,
// and its lift is the control's: the route calls it under the administrator.
func TestAControlWithItsOwnLiftIsLiftedByIt(t *testing.T) {
	cfg := store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "olivares.db"), Debug: true}
	f := newStreamConfinementFixtureWith(t, cfg, nil)
	posture := &fakeControl{}
	posture.set(StoredControlState{Stored: []StoredItem{{Kind: "login_posture", Ref: "require_sso"}}})
	var liftedBy []string
	f.m.UseStoredControl(auth.ControlLoginPosture, StoredControl{Edition: "business", Read: posture.read,
		Lift: func(_ context.Context, admin auth.Principal) (bool, error) {
			liftedBy = append(liftedBy, admin.Email)
			posture.set(StoredControlState{})
			return true, nil
		}})
	root := f.adminLogin()
	tenant := f.createOrg(root, "own-lift")
	hdr := tenantHdr(tenant)
	orgAdmin := f.userToken(root, tenant, "marta@own-lift.test", auth.RoleAdmin)
	path := "/v1/m/sessions/restrictions/" + auth.ControlLoginPosture
	if v := f.do("GET", path, orgAdmin, hdr); v.code != http.StatusOK || v.body["in_force"] != true {
		t.Fatalf("GET = %d %s, want in force", v.code, v.raw)
	}
	if r := f.doJSON("POST", path+"/lift", orgAdmin, map[string]any{"confirm": true}, hdr); r.code != http.StatusOK {
		t.Fatalf("lift = %d %s, want 200", r.code, r.raw)
	}
	if len(liftedBy) != 1 || liftedBy[0] != "marta@own-lift.test" {
		t.Fatalf("the control's own lift ran for %v, want the administrator once", liftedBy)
	}
	if r := f.doJSON("POST", path+"/lift", orgAdmin, map[string]any{"confirm": true}, hdr); r.code != http.StatusConflict || liftErrorCode(r) != codeNothingToLift {
		t.Fatalf("a second lift = %d %s, want 409 %s", r.code, r.raw, codeNothingToLift)
	}
}

// Row 8. A server Olivares AI Business ran keeps data under names in the data directory that
// the Community build does not list. Served by the Community build, a folder over such a name
// is refused as over any of its own: every name inside the data directory is the server's.
func TestAFolderOverANameOnlyALicensedBuildKeepsIsRefused(t *testing.T) {
	n := newServerDataNode(t)
	dir := filepath.Join(n.data, "a-licensed-modules-own-data", "inside")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	n.refused(t, "a folder over a name only a licensed build keeps", filepath.Dir(dir))
	n.refused(t, "a folder inside a name only a licensed build keeps", dir)
}
