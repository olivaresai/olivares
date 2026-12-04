// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

// sessionIn is cancellationSession for a launcher placed in a department: the session's
// scope is that department, as the engine mints it for such a person.
func sessionIn(t *testing.T, h *harness, tenant model.TenantID, launcherToken, name string, workspace model.ID) auth.Principal {
	t.Helper()
	ctx := context.Background()
	launcher, err := h.authr.Authenticate(ctx, launcherToken)
	if err != nil {
		t.Fatal(err)
	}
	credentials := auth.NewSessionCredentials(h.authr, func(context.Context, auth.SessionScope) error { return nil })
	scope := auth.SessionScope{TenantID: tenant, WorkspaceID: workspace, FolderRef: "folder-" + name, SessionRef: "session-" + name, RunRef: "run-" + name}
	token, err := credentials.Mint(ctx, launcher, scope)
	if err != nil {
		t.Fatal(err)
	}
	principal, _, err := credentials.Resolve(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	return principal
}

func queueIDs(r resp) map[string]bool {
	out := map[string]bool{}
	items, _ := r.body["items"].([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			id, _ := m["id"].(string)
			out[id] = true
		}
	}
	return out
}

// A person placed in a department reads the requests of the sessions they launched:
// the queue answers 200, never workspace_confined, and holds
// their own requests only. A colleague's request in the same department, a tenant-wide
// person's and a request of the organization are not listed and read as missing, and a
// department administrator, who holds governance:approval:read, is kept to their own as
// well: a department is never a license to the organization's queue.
func TestConfinedPersonReadsOnlyTheirOwnApprovals(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "dept-approvals")
	dept := h.createWorkspace(tenant, "sales")
	_, ana := h.confinedUser(admin, tenant, "ana@dept-approvals.test", auth.RoleEditor, dept)
	_, bea := h.confinedUser(admin, tenant, "bea@dept-approvals.test", auth.RoleEditor, dept)
	_, boss := h.confinedUser(admin, tenant, "boss@dept-approvals.test", auth.RoleAdmin, dept)
	wide := h.loginNoStepUp(admin, tenant, "wide@dept-approvals.test", auth.RoleEditor)

	ask := func(session auth.Principal, subject string) string {
		t.Helper()
		out, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
			Action: "claude.tool.use", SubjectKind: "claude.tool", SubjectRef: subject, SessionRef: session.SessionIdentity,
		})
		if err != nil {
			t.Fatal(err)
		}
		return out.ID
	}
	own := ask(sessionIn(t, h, tenant, ana, "ana", dept), "run-ana")
	colleague := ask(sessionIn(t, h, tenant, bea, "bea", dept), "run-bea")
	tenantWide := ask(cancellationSession(t, h, tenant, wide, "wide"), "run-wide")
	r := h.createApproval(admin, tenant, map[string]any{"action": "deploy.apply", "subject_kind": "deployment", "subject_ref": "prod"})
	if r.code != http.StatusCreated {
		t.Fatalf("organization request = %d %s", r.code, r.raw)
	}
	organization, _ := r.body["id"].(string)

	r = h.do("GET", govPath+"/approvals", ana, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("confined editor's queue = %d %s, want 200", r.code, r.raw)
	}
	if got := queueIDs(r); len(got) != 1 || !got[own] {
		t.Fatalf("confined editor's queue = %s, want only their own request %s", r.raw, own)
	}
	if r := h.do("GET", govPath+"/approvals/"+own, ana, nil, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("confined editor reads their own request = %d %s, want 200", r.code, r.raw)
	}
	for name, id := range map[string]string{"colleague": colleague, "tenant-wide": tenantWide, "organization": organization} {
		if r := h.do("GET", govPath+"/approvals/"+id, ana, nil, tenantHdr(tenant)); r.code != http.StatusNotFound {
			t.Errorf("confined editor reads the %s request = %d %s, want 404", name, r.code, r.raw)
		}
	}

	r = h.do("GET", govPath+"/approvals", boss, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("department administrator's queue = %d %s, want 200", r.code, r.raw)
	}
	if got := queueIDs(r); len(got) != 0 {
		t.Fatalf("department administrator's queue = %s, want none of the department's or the organization's", r.raw)
	}
	// The tenant-wide administrator still reads the whole queue.
	if got := queueIDs(h.do("GET", govPath+"/approvals", admin, nil, tenantHdr(tenant))); !got[own] || !got[colleague] || !got[tenantWide] || !got[organization] {
		t.Fatalf("tenant administrator's queue = %v, want every request", got)
	}
}

// A person placed in a department learns whether they are stopped: the stop
// posture answers 200 with the stops that cover them — the estate's and their own — and
// never another person's stop, an agent's or a provider's.
func TestConfinedPersonReadsTheStopsThatCoverThem(t *testing.T) {
	h := newHarnessWith(t, harnessOpts{scopedStops: func() error { return nil }})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "dept-stops")
	dept := h.createWorkspace(tenant, "sales")
	anaID, ana := h.confinedUser(admin, tenant, "ana@dept-stops.test", auth.RoleEditor, dept)
	beaID, _ := h.confinedUser(admin, tenant, "bea@dept-stops.test", auth.RoleEditor, dept)
	_, viewer := h.confinedUser(admin, tenant, "val@dept-stops.test", auth.RoleViewer, dept)
	h.createAgent(tenant, "x-bot", "agent-x")

	state := func(token string) (bool, map[string]string) {
		t.Helper()
		r := h.do("GET", "/v1/m/governance/killswitch/state", token, nil, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("stop posture = %d %s, want 200", r.code, r.raw)
		}
		out := map[string]string{}
		active, _ := r.body["active"].([]any)
		for _, it := range active {
			m := it.(map[string]any)
			ref, _ := m["scope_ref"].(string)
			out[m["scope_kind"].(string)+":"+ref] = m["id"].(string)
		}
		stopped, _ := r.body["estate_stopped"].(bool)
		return stopped, out
	}
	if stopped, got := state(ana); stopped || len(got) != 0 {
		t.Fatalf("no stop yet: estate=%v active=%v, want none", stopped, got)
	}
	for _, s := range []struct{ kind, ref string }{{"person", beaID}, {"agent", "agent-x"}, {"provider", "anthropic"}, {"person", anaID}} {
		if r := engage(h, admin, tenant, s.kind, s.ref, "incident "+s.kind); r.code != http.StatusCreated && r.code != http.StatusOK {
			t.Fatalf("engage %s %s = %d %s", s.kind, s.ref, r.code, r.raw)
		}
	}
	if stopped, got := state(ana); stopped || len(got) != 1 || got["person:"+anaID] == "" {
		t.Fatalf("confined person's posture = estate %v %v, want only their own stop", stopped, got)
	}
	if _, got := state(viewer); len(got) != 0 {
		t.Fatalf("confined viewer's posture = %v, want no stop of anyone else", got)
	}
	if r := engage(h, admin, tenant, "estate", "", "estate incident"); r.code != http.StatusCreated && r.code != http.StatusOK {
		t.Fatalf("engage estate = %d %s", r.code, r.raw)
	}
	for name, token := range map[string]string{"editor": ana, "viewer": viewer} {
		stopped, got := state(token)
		if !stopped || got["estate:"] == "" || got["person:"+beaID] != "" || got["agent:agent-x"] != "" || got["provider:anthropic"] != "" {
			t.Fatalf("confined %s after the estate stop = estate %v %v, want the estate and nobody else's stop", name, stopped, got)
		}
	}
}

// A person placed in a department decides the tool requests of the sessions they launched:
// approving and denying their own answer 200 and resolve the request as
// for a tenant-wide launcher, where both answered 403 workspace_confined. Any other request —
// a colleague's in the department, the organization's — answers exactly as a missing one,
// as it does to a tenant-wide member without the right to read the queue, and a department
// administrator decides none of them either: the department is never a license to the
// organization's queue.
func TestConfinedPersonDecidesOnlyTheirOwnSessionsRequests(t *testing.T) {
	h := newHarness(t)
	h.authr.SetMemberRoleGate(func() error { return nil })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "dept-decide")
	dept := h.createWorkspace(tenant, "sales")
	_, ana := h.confinedUser(admin, tenant, "ana@dept-decide.test", auth.RoleEditor, dept)
	_, bea := h.confinedUser(admin, tenant, "bea@dept-decide.test", auth.RoleEditor, dept)
	_, boss := h.confinedUser(admin, tenant, "boss@dept-decide.test", auth.RoleAdmin, dept)
	member := h.loginNoStepUp(admin, tenant, "mem@dept-decide.test", auth.RoleMember)

	ask := func(session auth.Principal, subject string) string {
		t.Helper()
		out, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
			Action: "claude.tool.use", SubjectKind: "claude.tool", SubjectRef: subject, SessionRef: session.SessionIdentity,
		})
		if err != nil {
			t.Fatal(err)
		}
		return out.ID
	}
	anaSession := sessionIn(t, h, tenant, ana, "ana", dept)
	approveOwn := ask(anaSession, "run-ana-1")
	denyOwn := ask(anaSession, "run-ana-2")
	colleague := ask(sessionIn(t, h, tenant, bea, "bea", dept), "run-bea")
	r := h.createApproval(admin, tenant, map[string]any{"action": "deploy.apply", "subject_kind": "deployment", "subject_ref": "prod"})
	if r.code != http.StatusCreated {
		t.Fatalf("organization request = %d %s", r.code, r.raw)
	}
	organization, _ := r.body["id"].(string)

	if r := h.decide(ana, tenant, approveOwn, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("confined launcher approves their own session's request = %d %s, want 200 approved", r.code, r.raw)
	}
	if r := h.decide(ana, tenant, denyOwn, "reject"); r.code != http.StatusOK || r.body["status"] != "rejected" {
		t.Fatalf("confined launcher denies their own session's request = %d %s, want 200 rejected", r.code, r.raw)
	}
	missing := model.NewID().String()
	sameAsMissing := func(who, token, id string) {
		t.Helper()
		got, want := h.decide(token, tenant, id, "approve"), h.decide(token, tenant, missing, "approve")
		if got.code != http.StatusNotFound || got.raw != want.raw {
			t.Errorf("%s deciding %s = %d %s, want the missing request's %d %s", who, id, got.code, got.raw, want.code, want.raw)
		}
	}
	sameAsMissing("tenant-wide member", member, colleague)
	sameAsMissing("confined editor", ana, colleague)
	sameAsMissing("confined editor", ana, organization)
	sameAsMissing("department administrator", boss, colleague)
	sameAsMissing("department administrator", boss, organization)
	for name, id := range map[string]string{"colleague": colleague, "organization": organization} {
		if r := h.do("GET", govPath+"/approvals/"+id, admin, nil, tenantHdr(tenant)); r.code != http.StatusOK || r.body["status"] != "pending" {
			t.Errorf("the %s request after the refusals = %d %s, want still pending", name, r.code, r.raw)
		}
	}
}
