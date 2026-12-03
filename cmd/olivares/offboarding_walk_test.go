// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// offboardingWalk is every kind of grant that can give a person reach in an organization,
// and what ends it when the person is removed. There is one walk: the offboard
// (core/auth scopedOffboard), which every removal runs in its own transaction (an
// administrator's DELETE /v1/members/{id}, the directory's deprovision and deactivate, an
// invitation's revoke), and the retirement steps it wakes, one per declared module
// (cmd/olivares retirementpump.go). Its keys are named from the code:
//
//   - "grant subject <kind>": who a scoped grant is made to. Folders, shared vaults and the
//     secrets that agents use are all scoped grants (modules/governance); the kinds are the
//     ones the grants catalog publishes.
//   - "mcp target <kind>": what an MCP server's target may name (core/auth MCPGatewayTargetKinds).
//   - "connection holder <kind>": who a governed connection may be granted to (Business;
//     modules/sessions ConnectionHolderKinds).
//   - "auth <kind>.<column>": a column of the auth partition that keeps authority or a duty
//     for its account, as the census counts it.
//
// The columns a module stores that name a person are the census's: each one has a
// retirement case in TestTheTStepRetiresEveryDeclaredKind, run by that module's step.
var offboardingWalk = map[string]string{
	"grant subject user":  "the governance step deletes the person's own grants (governance.rbac.retire)",
	"grant subject group": "the offboard deletes the person's rows in the organization's groups",
	"grant subject role":  "the offboard deletes the membership that gives the person a role",
	// core/auth loadGrants: a person is in a department by their membership's confinement or a
	// group of theirs filed in it; the walk below proves both end with the removal.
	"grant subject department": "the offboard deletes the membership confined to it and the person's rows in the groups filed in it",

	"mcp target user":        "the offboard takes the person out of every server's targets (mcp_gateway.target.retire)",
	"mcp target group":       "the offboard deletes the person's rows in the organization's groups",
	"mcp target workspace":   "names a node of a run's folder tree, not a person: it ends with the person's sessions",
	"mcp target folder":      "names a node of a run's folder tree, not a person: it ends with the person's sessions",
	"mcp target template":    "names a node of a run's folder tree, not a person: it ends with the person's sessions",
	"mcp target agent_group": "names a node of a run's folder tree, not a person: it ends with the person's sessions",
	"mcp target agent":       "names a node of a run's folder tree, not a person: it ends with the person's sessions",
	"mcp target session":     "names one session, not a person: it ends when the sessions step stops it",

	"connection holder user":       "the sessions step takes the person out of every connection's holders (connections.subject.retire, Business)",
	"connection holder group":      "the offboard deletes the person's rows in the organization's groups",
	"connection holder department": "names a department, not a person: it reaches only the sessions of that department, which end with the person's",

	"auth core.membership.user_id":                "the offboard deletes the membership",
	"auth core.user_group_member.user_id":         "the offboard deletes the person's rows in the organization's groups",
	"auth core.auth_session.user_id":              "the offboard revokes the sign-in sessions scoped to the organization",
	"auth core.api_token.user_id":                 "the offboard revokes the tokens bound to the organization",
	"auth core.api_token.act_as_user_id":          "the offboard revokes the tokens that act as the person",
	"auth core.delegation_handle.subject_user_id": "refused while the organization excludes the person (core/auth delegation.go)",
	"auth core.delegation_handle.act_as_user_id":  "refused while the organization excludes the person (core/auth delegation.go)",
	"auth core.user_invite.email":                 "redeems only for a member of the invitation's organization (core/auth onboarding.go)",
	"auth core.account_offer.user_id":             "has no writer: it joins the person to nothing",
	"auth core.webauthn_credential.user_id":       "the person's own passkey, not the organization's: it opens nothing there once they are excluded",
	"auth core.totp_credential.account_id":        "the person's own second factor, not the organization's: it opens nothing there once they are excluded",
	"auth core.totp_recovery_code.account_id":     "the person's own second factor, not the organization's: it opens nothing there once they are excluded",
}

// TestEveryGrantKindIsInTheOffboardingWalk: every kind the code can grant a person,
// or store as authority for one, is in the walk with what ends it, and nothing is in the walk
// that the code no longer has. A new subject of a grant, a new target of an MCP server or a
// new column of the auth partition fails here until someone says what ends it.
//
// A kind the census cannot see is proved on the engine: a target that names a person is kept
// in the MCP roster, inside a column the census does not count. After the removal and the
// retirement pass no server names that person, so re-admitting them gives them nothing back.
// A department is a subject that names no person: what puts a person in it is their
// membership's confinement or a group of theirs filed in it, and re-admitting them after the
// removal puts them in neither department.
func TestEveryGrantKindIsInTheOffboardingWalk(t *testing.T) {
	saved := thisEdition.grantEdition
	t.Cleanup(func() { thisEdition.grantEdition = saved })
	thisEdition.grantEdition = func() string { return license.EditionBusiness }

	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		var inCode []string
		r := e.do("GET", "/v1/m/governance/rbac/catalog", e.admin, e.tT, nil)
		subjects, _ := r.body["subject_kinds"].([]any)
		if r.code != http.StatusOK || len(subjects) == 0 {
			t.Fatalf("the grants catalog = %d %s, want the subject kinds", r.code, r.raw)
		}
		for _, s := range subjects {
			inCode = append(inCode, "grant subject "+s.(string))
		}
		for _, kind := range auth.MCPGatewayTargetKinds() {
			inCode = append(inCode, "mcp target "+kind)
		}
		for _, kind := range sessions.ConnectionHolderKinds() {
			inCode = append(inCode, "connection holder "+kind)
		}
		if e.eng.census == nil {
			t.Fatal("the composed store exposes no census")
		}
		auth0 := len(inCode)
		for _, d := range e.eng.census.CensusDescriptors() {
			// The auth partition's own rows; core.policy is a module's, retired by its step.
			if d.Kind.Namespace() != model.CoreNamespace || d.Kind == "core.policy" {
				continue
			}
			for _, col := range d.CountedColumns() {
				inCode = append(inCode, "auth "+string(d.Kind)+"."+col)
			}
		}
		if len(inCode) == auth0 {
			t.Fatal("the census declares no counted column of the auth partition")
		}
		sort.Strings(inCode)
		for _, kind := range inCode {
			if offboardingWalk[kind] == "" {
				t.Errorf("%q can give a person reach, and the offboarding walk does not say what ends it", kind)
			}
		}
		for kind := range offboardingWalk {
			if !slices.Contains(inCode, kind) {
				t.Errorf("the offboarding walk names %q, which the code no longer has", kind)
			}
		}

		// The target that names a person, through the console's own route.
		ivan := e.onboard(e.tT, "ivan@walk.test", auth.RoleEditor)
		ana := e.onboard(e.tT, "ana@walk.test", auth.RoleEditor)
		version := e.do("GET", "/v1/console/mcp-gateway", e.admin, e.tT, nil).body["version"]
		if r := e.do("POST", "/v1/console/mcp-gateway/servers", e.admin, e.tT, map[string]any{"version": version, "server": map[string]any{
			"name": "Ledger", "command": "npx", "targets": []map[string]any{mcpTargetOf("user", ivan), mcpTargetOf("user", ana)},
		}}); r.code != http.StatusCreated {
			t.Fatalf("add a server targeted at Ivan and Ana = %d %s", r.code, r.raw)
		}
		finance, sales := e.placeInDepartments(t, ivan)
		if in := e.departmentsOf(t, ivan, finance, sales); len(in) != 2 {
			t.Fatalf("before his removal Ivan is in departments %v, want Finance by his membership and Sales by his group", in)
		}
		if r := e.do("DELETE", "/v1/members/"+ivan.String(), e.admin, e.tT, nil); r.code != http.StatusNoContent {
			t.Fatalf("remove Ivan = %d %s", r.code, r.raw)
		}
		e.runPump()
		snapshot, err := auth.NewMCPGatewayStore(e.eng.store).Get(t.Context(), e.tT)
		if err != nil {
			t.Fatal(err)
		}
		var targets []auth.MCPGatewayTarget
		for _, server := range snapshot.Servers {
			if server.Name == "Ledger" {
				targets = server.Targets
			}
		}
		if slices.Contains(targets, auth.MCPGatewayTarget{Kind: "user", ID: ivan.String()}) {
			t.Errorf("after Ivan's removal and the retirement pass a server is still targeted at him: %+v", targets)
		}
		if !slices.Contains(targets, auth.MCPGatewayTarget{Kind: "user", ID: ana.String()}) {
			t.Errorf("Ana, who stays, lost the server targeted at her with Ivan's removal: %+v", targets)
		}
		if rec, found := e.record(ivan, e.tT); !found || rec.RetirementState != model.RetirementRetired {
			t.Errorf("Ivan's retirement = %+v (found %v), want retired", rec, found)
		}

		// The departments: re-admitted, Ivan is a member again and in neither of them.
		if r := e.readmit(e.tT, "ivan@walk.test", auth.RoleViewer); r.code != http.StatusCreated {
			t.Fatalf("re-admit Ivan after his retirement = %d %s, want 201", r.code, r.raw)
		}
		if in := e.departmentsOf(t, ivan, finance, sales); len(in) != 0 {
			t.Errorf("re-admitted after his removal, Ivan is still in departments %v: a grant made to them reaches him again", in)
		}
	})
}

// placeInDepartments places a member in two departments of the test organization, the two
// ways core/auth reads: Finance by confining their membership to it, Sales by a group of
// theirs filed in it. It returns the two departments' ids.
func (e *consentEstate) placeInDepartments(t *testing.T, user model.ID) (finance, sales model.ID) {
	t.Helper()
	ctx := context.Background()
	if err := e.eng.store.Mutate(ctx, e.tT, func(sc store.Scope) error {
		organization, err := sc.DefaultWorkspace(ctx)
		if err != nil {
			return err
		}
		for _, d := range []struct {
			slug string
			id   *model.ID
		}{{"walk-finance", &finance}, {"walk-sales", &sales}} {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: d.slug, Slug: d.slug, Status: model.StatusActive, ParentID: organization.ID})
			if err != nil {
				return err
			}
			*d.id = ws.ID
		}
		return nil
	}); err != nil {
		t.Fatalf("make the departments: %v", err)
	}
	if err := e.eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		ms, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "user_id", Op: model.OpEq, Value: user.String()},
			{Column: "target_tenant_id", Op: model.OpEq, Value: e.tT.String()},
		}, Limit: 1})
		if err != nil {
			return err
		}
		if len(ms) != 1 {
			t.Fatalf("the member has %d memberships in the organization, want 1", len(ms))
		}
		ms[0].WorkspaceID = finance
		if _, err := as.Memberships().Update(ctx, ms[0]); err != nil {
			return err
		}
		group, err := as.Groups().Create(ctx, model.UserGroup{TargetTenantID: e.tT, DisplayName: "walk-sales-team", WorkspaceID: sales})
		if err != nil {
			return err
		}
		_, err = as.GroupMembers().Create(ctx, model.UserGroupMember{GroupID: group.ID, UserID: user})
		return err
	}); err != nil {
		t.Fatalf("place the member in the departments: %v", err)
	}
	return finance, sales
}

// departmentsOf is which of departments the member's principal carries as a subject in the
// test organization: the departments a grant made to reaches them through. A member who is
// not one, or has no role there, fails the test, so an empty answer is never vacuous.
func (e *consentEstate) departmentsOf(t *testing.T, user model.ID, departments ...model.ID) []model.ID {
	t.Helper()
	p, found, err := e.eng.authr.PrincipalForUser(context.Background(), user.String(), auth.AAL1)
	if err != nil || !found {
		t.Fatalf("the principal of %s = found %v, %v", user, found, err)
	}
	if role, ok := p.RoleIn(e.tT); !ok || role == "" {
		t.Fatalf("%s has no role in the organization: their departments would say nothing", user)
	}
	var in []model.ID
	for _, d := range departments {
		if slices.Contains(p.GroupsIn(e.tT), d.String()) {
			in = append(in, d)
		}
	}
	return in
}
