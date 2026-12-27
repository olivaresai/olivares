// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// The member door on the three approval routes (ruling (c)) asks a role in the request's
// tenant and nothing else: a member passes; a person with no role in this tenant, or an
// account the tenant removed, gets the refusal the plain approval routes give; a holder of
// governance:approval:read reads the organization's requests as before, and what another
// person's session asks as a missing one. A suspended account is refused like a removed one (f).
func TestApprovalMemberDoorAsksOnlyARoleInTheTenant(t *testing.T) {
	h := newHarness(t)
	h.authr.SetMemberRoleGate(func() error { return nil })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "door")
	other := h.createOrg(admin, "door-other")
	ivan := h.loginNoStepUp(admin, tenant, "ivan@door.test", auth.RoleMember)
	vera := h.loginNoStepUp(admin, tenant, "vera@door.test", auth.RoleViewer)
	outsider := h.loginNoStepUp(admin, other, "olga@door.test", auth.RoleMember)
	ritaID, rita := h.roleUser(admin, tenant, "rita@door.test", auth.RoleMember)
	session := cancellationSession(t, h, tenant, ivan, "door")
	launcher, err := h.authr.Authenticate(context.Background(), ivan)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
		Action: "mcp.tool.call", SubjectKind: "tool", SubjectRef: "run-door:server:plan", SessionRef: session.SessionIdentity,
		LaunchedBy: "user:" + launcher.UserID.String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	// The plain approval:read route beside the door: its refusal is the one to match.
	plain := govPath + "/approvals/" + pending.ID + "/decisions"
	door := map[string]string{"list": govPath + "/approvals", "read": govPath + "/approvals/" + pending.ID}

	// (a) A member passes the door.
	for name, path := range door {
		if r := h.do("GET", path, ivan, nil, tenantHdr(tenant)); r.code != http.StatusOK {
			t.Errorf("member %s = %d %s, want 200", name, r.code, r.raw)
		}
	}
	// (b) No role in THIS tenant: the same 403 as the plain route.
	want := h.do("GET", plain, outsider, nil, tenantHdr(tenant))
	if want.code != http.StatusForbidden {
		t.Fatalf("outsider on the plain route = %d %s, want 403", want.code, want.raw)
	}
	for name, path := range door {
		if r := h.do("GET", path, outsider, nil, tenantHdr(tenant)); r.code != want.code || r.raw != want.raw {
			t.Errorf("outsider %s = %d %s, want the plain route's %d %s", name, r.code, r.raw, want.code, want.raw)
		}
	}
	if r := h.decide(outsider, tenant, pending.ID, "approve"); r.code != http.StatusForbidden {
		t.Errorf("outsider decision = %d %s, want 403", r.code, r.raw)
	}
	// (c) An account the tenant removed is refused at the door as at the plain route.
	if r := h.do("GET", door["list"], rita, nil, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("member before removal = %d %s, want 200", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/members/"+ritaID, admin, nil, tenantHdr(tenant)); r.code/100 != 2 {
		t.Fatalf("remove member = %d %s", r.code, r.raw)
	}
	want = h.do("GET", plain, rita, nil, tenantHdr(tenant))
	if want.code == http.StatusOK {
		t.Fatalf("removed member on the plain route = %d %s, want a refusal", want.code, want.raw)
	}
	for name, path := range door {
		if r := h.do("GET", path, rita, nil, tenantHdr(tenant)); r.code != want.code || r.raw != want.raw {
			t.Errorf("removed member %s = %d %s, want the plain route's %d %s", name, r.code, r.raw, want.code, want.raw)
		}
	}
	// (f) A suspended account is refused at the door as at the plain route, like a removed one.
	saraID, sara := h.roleUser(admin, tenant, "sara@door.test", auth.RoleMember)
	if r := h.do("GET", door["list"], sara, nil, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("member before suspension = %d %s, want 200", r.code, r.raw)
	}
	if err := h.st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		_, err := as.TenantExclusions().Create(context.Background(), model.TenantExclusion{
			UserID: model.ID(saraID), TargetTenantID: tenant, Kind: model.ExclusionSuspend, CreatedBy: "test",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want = h.do("GET", plain, sara, nil, tenantHdr(tenant))
	if want.code == http.StatusOK {
		t.Fatalf("suspended member on the plain route = %d %s, want a refusal", want.code, want.raw)
	}
	for name, path := range door {
		if r := h.do("GET", path, sara, nil, tenantHdr(tenant)); r.code != want.code || r.raw != want.raw {
			t.Errorf("suspended member %s = %d %s, want the plain route's %d %s", name, r.code, r.raw, want.code, want.raw)
		}
	}
	if r := h.decide(sara, tenant, pending.ID, "approve"); r.code == http.StatusOK {
		t.Errorf("suspended member decision = %d %s, want a refusal", r.code, r.raw)
	}
	// (d) A holder of governance:approval:read reads the organization's requests, and not what
	// Ivan's session asks him.
	deploy := h.createApproval(admin, tenant, map[string]any{"action": "deploy"}).body["id"].(string)
	if r := h.do("GET", door["read"], vera, nil, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Errorf("viewer read of Ivan's request = %d %s, want 404", r.code, r.raw)
	}
	if r := h.do("GET", door["list"], vera, nil, tenantHdr(tenant)); r.code != http.StatusOK || len(items(r)) != 1 || !queueIDs(r)[deploy] {
		t.Errorf("viewer list = %d %s, want the organization's request alone", r.code, r.raw)
	}
}

// Supervisor ruling (b): an administrator's forbid on governance:approval:read closes the
// member door for that person. They get the plain approval route's 403 on the list, the
// read and the decision, as before the door existed; their own session's ask waits for an
// administrator. A default never widens an explicit policy.
func TestAForbidOnApprovalReadClosesTheMemberDoor(t *testing.T) {
	h := newHarness(t)
	h.authr.SetMemberRoleGate(func() error { return nil })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "door-forbid")
	piaID, pia := h.roleUser(admin, tenant, "pia@door-forbid.test", auth.RoleMember)
	session := cancellationSession(t, h, tenant, pia, "door-forbid")
	pending, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
		Action: "mcp.tool.call", SubjectKind: "tool", SubjectRef: "run-door-forbid:server:plan", SessionRef: session.SessionIdentity,
		LaunchedBy: "user:" + piaID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := h.do("GET", govPath+"/approvals/"+pending.ID, pia, nil, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("launcher before the forbid = %d %s, want 200", r.code, r.raw)
	}
	h.publishGrant(admin, tenant, `forbid(principal in User::"`+piaID+`", action == Action::"governance:approval:read", resource);`)

	want := h.do("GET", govPath+"/approvals/"+pending.ID+"/decisions", pia, nil, tenantHdr(tenant))
	if want.code != http.StatusForbidden {
		t.Fatalf("the plain read route under the forbid = %d %s, want 403", want.code, want.raw)
	}
	for _, path := range []string{govPath + "/approvals", govPath + "/approvals/" + pending.ID} {
		if r := h.do("GET", path, pia, nil, tenantHdr(tenant)); r.code != want.code || r.raw != want.raw {
			t.Errorf("forbidden launcher GET %s = %d %s, want the plain route's %d %s", path, r.code, r.raw, want.code, want.raw)
		}
	}
	if r := h.decide(pia, tenant, pending.ID, "approve"); r.code != http.StatusForbidden {
		t.Errorf("forbidden launcher deciding their own ask = %d %s, want 403", r.code, r.raw)
	}
	// The ask waits for an administrator, who still decides it.
	if r := h.decide(admin, tenant, pending.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Errorf("an administrator deciding it = %d %s, want approved", r.code, r.raw)
	}
}

// Supervisor ruling on, point 1: an overlay (ABAC) rule that refuses a member
// governance:approval:read closes the member door too. The authorizer stops at the
// member's role miss before the overlay runs, so the door asks the overlay itself. The
// rule here refuses the read to anyone signed in below AAL3: Pia (AAL1) gets today's 403
// on the list, the read and the decision, and the stepped-up administrator decides.
func TestAnOverlayRuleOnApprovalReadClosesTheMemberDoor(t *testing.T) {
	h := newHarness(t)
	h.authr.SetMemberRoleGate(func() error { return nil })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "door-overlay")
	// Pia signs in with her password only (AAL1): roleUser would step her up to AAL3.
	piaID := h.do("POST", "/v1/users", admin, map[string]any{"email": "pia@door-overlay.test", "password": "memberpass1", "tenant": tenant.String(), "role": auth.RoleMember}, nil).body["id"].(string)
	pia := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "pia@door-overlay.test", "password": "memberpass1"}, nil).body["token"].(string)
	session := cancellationSession(t, h, tenant, pia, "door-overlay")
	pending, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
		Action: "mcp.tool.call", SubjectKind: "tool", SubjectRef: "run-door-overlay:server:plan", SessionRef: session.SessionIdentity,
		LaunchedBy: "user:" + piaID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := h.do("GET", govPath+"/approvals/"+pending.ID, pia, nil, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("launcher before the overlay rule = %d %s, want 200", r.code, r.raw)
	}
	h.authorPolicy(admin, tenant, "approval reads need a step-up", map[string]any{"rules": []any{map[string]any{
		"deny": true, "permission": "governance:approval:read", "principal_kind": "user", "min_aal": 3,
	}}})

	want := h.do("GET", govPath+"/approvals/"+pending.ID+"/decisions", pia, nil, tenantHdr(tenant))
	if want.code != http.StatusForbidden {
		t.Fatalf("the plain read route = %d %s, want 403", want.code, want.raw)
	}
	for _, path := range []string{govPath + "/approvals", govPath + "/approvals/" + pending.ID} {
		if r := h.do("GET", path, pia, nil, tenantHdr(tenant)); r.code != want.code || r.raw != want.raw {
			t.Errorf("launcher under the overlay rule GET %s = %d %s, want the plain route's %d %s", path, r.code, r.raw, want.code, want.raw)
		}
	}
	r := h.decide(pia, tenant, pending.ID, "approve")
	if code, _ := r.body["error"].(map[string]any)["code"].(string); r.code != http.StatusForbidden || code != "forbidden" || !strings.Contains(r.raw, "governance:approval:write") {
		t.Errorf("launcher deciding under the overlay rule = %d %s, want the decision route's 403 for governance:approval:write", r.code, r.raw)
	}
	if r := h.decide(admin, tenant, pending.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Errorf("the stepped-up administrator deciding it = %d %s, want approved", r.code, r.raw)
	}
}

// SECB2 H1: the door's own checks are not the caller's acts. A member's admitted list, read
// and decision of their own session's ask leave no refusal in the authorization history (the
// console polls the list); a forbid that closes the door leaves exactly one.
func TestTheMemberDoorRetainsOnlyTheRefusalThatClosesIt(t *testing.T) {
	var mu sync.Mutex
	var denies []auth.AuthorizationRecord
	h := newHarnessWith(t, harnessOpts{authorizationTap: func(r auth.AuthorizationRecord) {
		if r.Outcome == auth.EvidenceDeny {
			mu.Lock()
			denies = append(denies, r)
			mu.Unlock()
		}
	}})
	h.authr.SetMemberRoleGate(func() error { return nil })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "door-history")
	ivan := h.loginNoStepUp(admin, tenant, "ivan@door-history.test", auth.RoleMember)
	session := cancellationSession(t, h, tenant, ivan, "door-history")
	launcher, err := h.authr.Authenticate(context.Background(), ivan)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(ref string) string {
		t.Helper()
		pending, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
			Action: "mcp.tool.call", SubjectKind: "tool", SubjectRef: ref, SessionRef: session.SessionIdentity,
			LaunchedBy: "user:" + launcher.UserID.String(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return pending.ID
	}
	first, second := ask("run-door-history:server:plan-a"), ask("run-door-history:server:plan-b")
	refusals := func() []auth.Permission {
		mu.Lock()
		defer mu.Unlock()
		var out []auth.Permission
		for _, r := range denies {
			if r.Snapshot.Tenant == tenant && r.Snapshot.UserID == launcher.UserID {
				out = append(out, r.Snapshot.Permission)
			}
		}
		return out
	}
	before := len(refusals())

	for _, path := range []string{govPath + "/approvals", govPath + "/approvals/" + first} {
		if r := h.do("GET", path, ivan, nil, tenantHdr(tenant)); r.code != http.StatusOK {
			t.Fatalf("member GET %s = %d %s, want 200", path, r.code, r.raw)
		}
	}
	if r := h.decide(ivan, tenant, first, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("launcher deciding their own ask = %d %s, want approved", r.code, r.raw)
	}
	if got := refusals()[before:]; len(got) != 0 {
		t.Errorf("an admitted member's list, read and decision retained refusals %v, want none", got)
	}

	before = len(refusals())
	h.publishGrant(admin, tenant, `forbid(principal in User::"`+launcher.UserID.String()+`", action == Action::"governance:approval:read", resource);`)
	if r := h.decide(ivan, tenant, second, "approve"); r.code != http.StatusForbidden {
		t.Fatalf("launcher deciding under the forbid = %d %s, want 403", r.code, r.raw)
	}
	if got := refusals()[before:]; len(got) != 1 || got[0] != "governance:approval:read" {
		t.Errorf("the refusal that closed the door retained %v, want exactly one for governance:approval:read", got)
	}
}

// SECB2 H2: the door asks the route's own published permission too. A forbid on
// governance:approval:write, the decision route's permission, closes the launcher's
// decision with the plain write route's 403; their read, published on
// governance:approval:read, stays open, and an administrator decides the ask.
func TestAForbidOnApprovalWriteClosesTheMemberDecision(t *testing.T) {
	h := newHarness(t)
	h.authr.SetMemberRoleGate(func() error { return nil })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "door-write")
	piaID, pia := h.roleUser(admin, tenant, "pia@door-write.test", auth.RoleMember)
	session := cancellationSession(t, h, tenant, pia, "door-write")
	pending, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
		Action: "mcp.tool.call", SubjectKind: "tool", SubjectRef: "run-door-write:server:plan", SessionRef: session.SessionIdentity,
		LaunchedBy: "user:" + piaID,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.publishGrant(admin, tenant, `forbid(principal in User::"`+piaID+`", action == Action::"governance:approval:write", resource);`)

	// The plain governance:approval:write route beside the door: its refusal is the one to match.
	want := h.do("POST", govPath+"/approvals/"+pending.ID+"/cancel", pia, nil, tenantHdr(tenant))
	if want.code != http.StatusForbidden {
		t.Fatalf("the plain write route under the forbid = %d %s, want 403", want.code, want.raw)
	}
	if r := h.decide(pia, tenant, pending.ID, "approve"); r.code != want.code || r.raw != want.raw {
		t.Errorf("launcher deciding under the forbid on write = %d %s, want the plain route's %d %s", r.code, r.raw, want.code, want.raw)
	}
	if r := h.do("GET", govPath+"/approvals/"+pending.ID, pia, nil, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Errorf("launcher reading under the forbid on write = %d %s, want 200", r.code, r.raw)
	}
	if r := h.decide(admin, tenant, pending.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Errorf("an administrator deciding it = %d %s, want approved", r.code, r.raw)
	}
}
