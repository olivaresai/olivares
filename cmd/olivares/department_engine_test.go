// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Who may use which AI tool and account, on the real engine and through the real routes.
// Departments are directory groups here (a group nested under another is inside it), the
// way a person who is not confined to one workspace belongs to a department; the request
// context of a person carries the boundary of their workspace if they have one, which the
// decision must not be confined by. Assignments are stored the way a Business install
// stores them: the Community build refuses to write them, which these tests also pin.
type departmentEngine struct {
	t      *testing.T
	s      stubSessionEngine
	tenant model.TenantID
}

const departmentPassword = "fixture-password-2026!"

func newDepartmentEngine(t *testing.T) departmentEngine {
	t.Helper()
	return newDepartmentEngineAs(t, false)
}

// newDepartmentEngineAs is newDepartmentEngine booted as serve boots when serve is true.
func newDepartmentEngineAs(t *testing.T, serve bool) departmentEngine {
	t.Helper()
	return newDepartmentEngineOn(t, store.Config{Engine: store.EngineSQLite}, serve)
}

// newDepartmentEngineOn is newDepartmentEngineAs on the store db names (bootStubSessionEngineOn),
// with the named modules running too.
func newDepartmentEngineOn(t *testing.T, db store.Config, serve bool, modules ...string) departmentEngine {
	t.Helper()
	s := bootStubSessionEngineOn(t, db, serve, false, append([]string{"sourcescope", "claude-policy", "skills"}, modules...)...)
	return departmentEngine{t: t, s: s, tenant: model.TenantID(s.tenant)}
}

func (d departmentEngine) profile(home, name string) string {
	d.t.Helper()
	got := d.s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "config_home": home, "user_home": home, "auth_source": "provider_account_home", "display_name": name,
	}, http.StatusCreated)
	return got["profile_ref"].(string)
}

// keyProfile is a profile on a key from Providers (a key of its own, so assigning one profile
// limits no other): shareable, so an assignment to a department or a group gives it to everyone in
// it. A profile on a tool's own login is a subscription seat, one person's (profile_seat_test.go).
func (d departmentEngine) keyProfile(name string) string {
	d.t.Helper()
	saved := thisEdition.routeGate
	thisEdition.routeGate = nil
	key := d.s.do("POST", "/v1/m/sessions/providers", map[string]any{
		"kind": "anthropic", "display_name": name + " key", "api_key": "sk-ant-fixture-0123456789", "organization": true,
	}, http.StatusCreated)["provider_ref"].(string)
	thisEdition.routeGate = saved
	return d.s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "auth_source": "managed_injection", "provider_record_ref": key, "display_name": name,
	}, http.StatusCreated)["profile_ref"].(string)
}

// sharedProfile is profile, shared on purpose: open to every launcher unless an assignment says
// otherwise. A profile that is not shared is the administrators' on a server with several people
// until an assignment names it, which is what the assignment tests rely on.
func (d departmentEngine) sharedProfile(home, name string) string {
	d.t.Helper()
	ref := d.profile(home, name)
	shareProfile(d.t, d.s.eng.store, model.TenantID(d.s.tenant), ref)
	return ref
}

func (d departmentEngine) user(email string) model.ID {
	d.t.Helper()
	out := d.s.do("POST", "/v1/users", map[string]any{
		"email": email, "password": departmentPassword, "tenant": d.s.tenant, "role": "editor",
	}, http.StatusCreated)
	return model.ID(out["id"].(string))
}

func (d departmentEngine) group(name string, parent model.ID, members ...model.ID) model.ID {
	d.t.Helper()
	var id model.ID
	if err := d.s.eng.store.AuthMutate(d.t.Context(), func(as store.AuthScope) error {
		g, err := as.Groups().Create(d.t.Context(), model.UserGroup{TargetTenantID: d.tenant, DisplayName: name, ParentGroupID: parent})
		if err != nil {
			return err
		}
		id = g.ID
		for _, u := range members {
			if _, err := as.GroupMembers().Create(d.t.Context(), model.UserGroupMember{GroupID: g.ID, UserID: u}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		d.t.Fatal(err)
	}
	return id
}

// assign stores an assignment the way a Business install does.
func (d departmentEngine) assign(sourceType, sourceRef string, g model.ID) {
	d.t.Helper()
	d.bind(sourceType, sourceRef, g, "allow")
}

// forbid binds the source to a group with a forbid: it assigns nothing to anyone.
func (d departmentEngine) forbid(sourceType, sourceRef string, g model.ID) {
	d.t.Helper()
	d.bind(sourceType, sourceRef, g, "forbid")
}

func (d departmentEngine) bind(sourceType, sourceRef string, g model.ID, effect string) {
	d.t.Helper()
	if err := d.s.eng.store.Mutate(d.t.Context(), d.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sourcescope.binding")
		if err != nil {
			return err
		}
		_, err = repo.Create(d.t.Context(), model.Record{
			"source_type": sourceType, "source_ref": sourceRef, "scope_tree": "user_group", "scope_ref": g.String(),
			"enabled": true, "created_by": "fixture", "effect": effect,
		})
		return err
	}); err != nil {
		d.t.Fatal(err)
	}
}

func (d departmentEngine) login(email string) string {
	d.t.Helper()
	code, out, raw := doDemoViewJSON(d.t, d.s.eng.api.Handler(), "POST", "/v1/auth/login", "", "", map[string]any{"email": email, "password": departmentPassword})
	if code != http.StatusOK {
		d.t.Fatalf("login %s = %d %s", email, code, raw)
	}
	return out["token"].(string)
}

func (d departmentEngine) as(token, method, path string, body any) (int, map[string]any, string) {
	return doDemoViewJSON(d.t, d.s.eng.api.Handler(), method, path, token, d.s.tenant, body)
}

func (d departmentEngine) listed(token string) []string {
	d.t.Helper()
	code, body, raw := d.as(token, "GET", "/v1/m/sessions/provider-profiles", nil)
	if code != http.StatusOK {
		d.t.Fatalf("list = %d %s", code, raw)
	}
	return profileRefsOf(body)
}

// readyTools are the tools the readiness answer lists for this person.
func (d departmentEngine) readyTools(token string) []string {
	d.t.Helper()
	code, body, raw := d.as(token, "GET", "/v1/m/sessions/provider-profiles/readiness", nil)
	if code != http.StatusOK {
		d.t.Fatalf("readiness = %d %s", code, raw)
	}
	var tools []string
	items, _ := body["tools"].([]any)
	for _, it := range items {
		tools = append(tools, it.(map[string]any)["driver"].(string))
	}
	return tools
}

// launch starts a session under the profile and stops it when it started.
func (d departmentEngine) launch(token, profileRef string) (int, string) {
	d.t.Helper()
	code, body, raw := d.as(token, "POST", "/v1/m/sessions/runs", map[string]any{
		"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": profileRef,
	})
	if code == http.StatusCreated {
		d.as(token, "POST", "/v1/m/sessions/runs/"+body["run_ref"].(string)+"/stop", map[string]any{})
	}
	return code, raw
}

// unlicensedBusinessWrite is how this build refuses a department assignment made with no license:
// Community withholds sourcescope and refuses with 403 edition_required; the Business build serves
// the route and refuses it for want of the license that holds it.
func unlicensedBusinessWrite() (status int, codes []string) {
	return http.StatusForbidden, []string{"addon_requires_license", "edition_required"}
}

func profileRefsOf(body map[string]any) []string {
	var refs []string
	items, _ := body["items"].([]any)
	for _, it := range items {
		refs = append(refs, it.(map[string]any)["profile_ref"].(string))
	}
	return refs
}

// holdOrganizationKeys runs the test on an engine whose edition holds organization keys
// (Engineer and above): this Community build's route gate refuses them, so the test lifts it
// the way a licensed build answers, and puts it back after.
func holdOrganizationKeys(t *testing.T) {
	t.Helper()
	saved := thisEdition.routeGate
	thisEdition.routeGate = nil
	t.Cleanup(func() { thisEdition.routeGate = saved })
}

// asBusinessLicensed runs the engine as a Business build under a live Business license: the
// edition its grants are authored at is Business and its license covers assigning providers.
func asBusinessLicensed(t *testing.T) { //nolint:unused // used by enterprise tests (//go:build enterprise)
	t.Helper()
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.routeGate = nil
	thisEdition.grantEdition = func() string { return license.EditionBusiness }
	thisEdition.profileAssignment = func() error { return nil }
	thisEdition.providersGranted = func() bool { return true }
}
