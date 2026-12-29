// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// An administrator's privileged launch waited for approval and the queue said
// "Asked by: The session itself", a session that did not exist yet. The launch approval
// now names the person who launched it (launched_by, display only) while the session
// stays the proposer, so that administrator can still approve their own launch on an
// install with one administrator. Anything but a person's actor is dropped, never refused.
func TestEngineLaunchApprovalNamesTheLauncherAndKeepsSeparationOfDuty(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "launched-by")
	principal := cancellationSession(t, h, tenant, admin, "launch")
	launcher, err := h.authr.Authenticate(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	service := h.gov.EngineApprovals()
	request := func(launchedBy string) governance.Approval {
		t.Helper()
		out, err := service.Request(context.Background(), tenant, principal, governance.ApprovalRequest{
			Action: "sessions.run.launch", SubjectKind: "sessions.run", SubjectRef: "run-launch-" + launchedBy,
			SessionRef: principal.SessionIdentity, LaunchedBy: launchedBy,
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	pending := request(launcher.Actor())
	if pending.LaunchedBy != launcher.Actor() || pending.RequestedBy != "session:"+principal.SessionIdentity {
		t.Fatalf("launch approval launched_by=%q requested_by=%q, want the launcher beside the session", pending.LaunchedBy, pending.RequestedBy)
	}
	if r := h.do("GET", govPath+"/approvals/"+pending.ID, admin, nil, tenantHdr(tenant)); r.code != http.StatusOK || r.body["launched_by"] != launcher.Actor() {
		t.Fatalf("approval read = %d %s, want launched_by", r.code, r.raw)
	}
	if r := h.do("POST", govPath+"/approvals/"+pending.ID+"/decisions", admin, map[string]any{"decision": "approve"}, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("the launcher approving their own launch = %d %s, want separation of duty unchanged", r.code, r.raw)
	}
	if other := request("agent:somebody"); other.LaunchedBy != "" {
		t.Fatalf("a non-person launched_by = %q, want it dropped", other.LaunchedBy)
	}
}

// The person who launched a session decides its own tool requests: an
// editor without governance:approval:admin sees may_decide and approves the request their own
// session opened, while a colleague, also an editor, meets a missing request.
func TestLauncherDecidesTheirOwnSessionsToolRequest(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "own-tool")
	ivan := h.loginNoStepUp(admin, tenant, "ivan@own-tool.test", auth.RoleEditor)
	luis := h.loginNoStepUp(admin, tenant, "luis@own-tool.test", auth.RoleEditor)
	session := cancellationSession(t, h, tenant, ivan, "own-tool")
	pending, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
		Action: "claude.tool.use", SubjectKind: "claude.tool", SubjectRef: "run-own-tool", SessionRef: session.SessionIdentity,
	})
	if err != nil {
		t.Fatal(err)
	}
	path := govPath + "/approvals/" + pending.ID
	if r := h.do("GET", path, luis, nil, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Errorf("colleague read = %d %s, want 404", r.code, r.raw)
	}
	if r := h.do("POST", path+"/decisions", luis, map[string]any{"decision": "approve"}, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Errorf("colleague decision = %d %s, want 404", r.code, r.raw)
	}
	if r := h.do("GET", path, ivan, nil, tenantHdr(tenant)); r.code != http.StatusOK || r.body["may_decide"] != true {
		t.Errorf("launcher read = %d %s, want may_decide true", r.code, r.raw)
	}
	if r := h.do("POST", path+"/decisions", ivan, map[string]any{"decision": "approve"}, tenantHdr(tenant)); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Errorf("launcher decision = %d %s, want 200 approved", r.code, r.raw)
	}

	// A privileged launch of the same session is not one of its tool requests: someone with
	// approval rights signs it off, never the person who launched it.
	launcher, err := h.authr.Authenticate(context.Background(), ivan)
	if err != nil {
		t.Fatal(err)
	}
	launch, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
		Action: "sessions.run.launch", SubjectKind: "sessions.run", SubjectRef: "run-own-tool-launch",
		SessionRef: session.SessionIdentity, LaunchedBy: launcher.Actor(),
	})
	if err != nil {
		t.Fatal(err)
	}
	launchPath := govPath + "/approvals/" + launch.ID
	if r := h.do("GET", launchPath, ivan, nil, tenantHdr(tenant)); r.code != http.StatusOK || r.body["may_decide"] != false {
		t.Errorf("launcher read of their own privileged launch = %d %s, want may_decide false", r.code, r.raw)
	}
	if r := h.do("POST", launchPath+"/decisions", ivan, map[string]any{"decision": "approve"}, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Errorf("launcher decision on their own privileged launch = %d %s, want 403", r.code, r.raw)
	}
}

// Ruling (c) for row B2-ASK. The console's «Ask first» on an MCP server opens an
// mcp.tool.call from the session. A member holds no governance:approval:read: they read and
// decide only the tool requests of the sessions they launched, as themselves; anything else
// answers exactly as a missing request; a matching policy that requires another person
// wins; their own token never answers; the ledger says the decision came from the launcher.
func TestMemberDecidesOnlyTheirOwnSessionsAsks(t *testing.T) {
	h := newHarness(t)
	h.authr.SetMemberRoleGate(func() error { return nil })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "own-mcp")
	ivan := h.loginNoStepUp(admin, tenant, "ivan@own-mcp.test", auth.RoleMember)
	luis := h.loginNoStepUp(admin, tenant, "luis@own-mcp.test", auth.RoleMember)
	session := cancellationSession(t, h, tenant, ivan, "own-mcp")
	launcher, err := h.authr.Authenticate(context.Background(), ivan)
	if err != nil {
		t.Fatal(err)
	}
	request := func(action, kind, ref string) string {
		t.Helper()
		pending, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
			Action: action, SubjectKind: kind, SubjectRef: ref, SessionRef: session.SessionIdentity,
			LaunchedBy: "user:" + launcher.UserID.String(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return pending.ID
	}
	plain := request("mcp.tool.call", "tool", "run-own-mcp:server:plan-a")
	launch := request("sessions.run.launch", "sessions.run", "run-own-mcp-launch")
	missing := model.NewID().String()
	read := func(token, id string) resp {
		return h.do("GET", govPath+"/approvals/"+id, token, nil, tenantHdr(tenant))
	}
	sameAsMissing := func(who, token, id string) {
		t.Helper()
		if got, want := read(token, id), read(token, missing); got.code != http.StatusNotFound || got.raw != want.raw {
			t.Errorf("%s reading %s = %d %s, want the missing request's %d %s", who, id, got.code, got.raw, want.code, want.raw)
		}
		if got, want := h.decide(token, tenant, id, "approve"), h.decide(token, tenant, missing, "approve"); got.code != http.StatusNotFound || got.raw != want.raw {
			t.Errorf("%s deciding %s = %d %s, want the missing request's %d %s", who, id, got.code, got.raw, want.code, want.raw)
		}
	}

	// Another member neither lists, reads nor decides Ivan's session's call.
	if r := h.do("GET", govPath+"/approvals", luis, nil, tenantHdr(tenant)); r.code != http.StatusOK || len(items(r)) != 0 {
		t.Errorf("colleague list = %d %s, want 200 and none of Ivan's", r.code, r.raw)
	}
	sameAsMissing("colleague", luis, plain)
	// The launcher lists and reads their own session's tool request, not its privileged launch.
	if r := h.do("GET", govPath+"/approvals", ivan, nil, tenantHdr(tenant)); r.code != http.StatusOK || len(items(r)) != 1 || items(r)[0].(map[string]any)["id"] != plain {
		t.Errorf("launcher list = %d %s, want only the MCP ask", r.code, r.raw)
	}
	sameAsMissing("launcher", ivan, launch)
	if r := read(ivan, plain); r.code != http.StatusOK || r.body["may_decide"] != true {
		t.Errorf("launcher read = %d %s, want may_decide true", r.code, r.raw)
	}
	// Ivan's own API token is not Ivan in a signed-in session: it never answers the call.
	if r := h.decide(ownToken(t, h, ivan, tenant, auth.RoleMember), tenant, plain, "approve"); r.code != http.StatusForbidden || !strings.Contains(r.raw, "never answers") {
		t.Errorf("the launcher's token deciding = %d %s, want 403", r.code, r.raw)
	}
	// The launcher decides a plain «Ask first», and the ledger says so.
	if r := h.decide(ivan, tenant, plain, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Errorf("launcher deciding their own MCP ask = %d %s, want approved", r.code, r.raw)
	}
	if meta := h.decisionMeta(tenant, plain); meta["as_launcher"] != true {
		t.Errorf("the launcher's decision meta = %v, want as_launcher true", meta)
	}
	// Where a policy requires another person, the launcher is told who decides.
	storePolicy(t, h, tenant, "four eyes on MCP", map[string]any{
		"require_other_than_launcher": true, "match": map[string]any{"action": "mcp.tool.call"},
	})
	guarded := request("mcp.tool.call", "tool", "run-own-mcp:server:plan-b")
	if r := h.decide(ivan, tenant, guarded, "approve"); r.code != http.StatusForbidden || !strings.Contains(r.raw, "approval rights other than the person who launched") {
		t.Errorf("launcher deciding a four-eyes MCP ask = %d %s, want 403 naming who decides", r.code, r.raw)
	}
	if r := h.decide(admin, tenant, guarded, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Errorf("an administrator deciding it = %d %s, want approved", r.code, r.raw)
	}
	if meta := h.decisionMeta(tenant, guarded); meta["as_launcher"] != false {
		t.Errorf("the administrator's decision meta = %v, want as_launcher false", meta)
	}
}

// decisionMeta returns the ledger meta of the one decision recorded on approval id.
func (h *harness) decisionMeta(tenant model.TenantID, id string) map[string]any {
	h.t.Helper()
	var out map[string]any
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			h.t.Fatal("the audit store has no canonical walker")
		}
		return walker.WalkCanonical(context.Background(), 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action != "governance.approval.decision" || e.TargetID.String() != id {
				return nil
			}
			return json.Unmarshal([]byte(meta), &out)
		})
	}); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// Condition 4 as the Supervisor accepted it: the launcher rule decides only from the person's
// own signed-in session, and a token never takes that path. A holder of approval rights who
// decides with an API token is judged as before: the same answer as their signed-in session
// gives on the same request. A holder of governance:approval:write without :admin cannot
// decide for others, as on main, where the route itself asked governance:approval:admin;
// the 403 now comes from the handler, whose sentence says who decides.
func TestATokenOfAnApprovalHolderDecidesAsBefore(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "token-decides")
	_, requester := h.roleUser(admin, tenant, "req@token-decides.test", auth.RoleEditor)
	_, editor := h.roleUser(admin, tenant, "ed@token-decides.test", auth.RoleEditor)
	_, approver := h.roleUser(admin, tenant, "a2@token-decides.test", auth.RoleAdmin)
	token := func(owner, role string) string {
		t.Helper()
		return ownToken(t, h, owner, tenant, role)
	}
	open := func() string {
		t.Helper()
		return h.createApproval(requester, tenant, map[string]any{"action": "deploy"}).body["id"].(string)
	}
	bySession := h.decide(approver, tenant, open(), "approve")
	byToken := h.decide(token(approver, auth.RoleAdmin), tenant, open(), "approve")
	if byToken.code != bySession.code || byToken.body["status"] != bySession.body["status"] {
		t.Errorf("the approver's token = %d %s, want what their session got: %d %s", byToken.code, byToken.raw, bySession.code, bySession.raw)
	}
	for name, decider := range map[string]string{"session": editor, "token": token(editor, auth.RoleEditor)} {
		if r := h.decide(decider, tenant, open(), "approve"); r.code != http.StatusForbidden || !strings.Contains(r.raw, "someone with approval rights") {
			t.Errorf("an editor's %s deciding another person's request = %d %s, want 403", name, r.code, r.raw)
		}
	}
}

// ownToken is an API token of the person signed in with sessionToken, at role in tenant.
// The token route asks token:write, an administrator's permission, so a member or an editor
// cannot mint one there; a token issued to them (before a role change, say) is still theirs,
// and the test issues it directly.
func ownToken(t *testing.T, h *harness, sessionToken string, tenant model.TenantID, role string) string {
	t.Helper()
	p, err := h.authr.Authenticate(context.Background(), sessionToken)
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := h.authr.IssueToken(context.Background(), p, auth.TokenSpec{Name: "own", BoundTenant: tenant, Role: role})
	if err != nil {
		t.Fatalf("issue own token: %v", err)
	}
	return tok
}

// A publication of a session's Changes to its folder's own remote is the
// session's request, as a tool call is: in Community the person who launched the session
// approves it in their own signed-in session, with no approval rights; another person
// does not decide it.
func TestTheLauncherDecidesAPublicationToTheFoldersRemote(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "folder-pub")
	ivan := h.loginNoStepUp(admin, tenant, "ivan@folder-pub.test", auth.RoleEditor)
	luis := h.loginNoStepUp(admin, tenant, "luis@folder-pub.test", auth.RoleEditor)
	session := cancellationSession(t, h, tenant, ivan, "folder-pub")
	launcher, err := h.authr.Authenticate(context.Background(), ivan)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
		Action: "gitpublish.push", SubjectKind: "gitpublish.folder", SubjectRef: model.NewID().String(), SessionRef: session.SessionIdentity,
		LaunchedBy: "user:" + launcher.UserID.String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	path := govPath + "/approvals/" + pending.ID
	// Another developer may read the organization's approvals, and does not decide this one.
	if r := h.do("GET", path, luis, nil, tenantHdr(tenant)); r.code == http.StatusOK && r.body["may_decide"] != false {
		t.Errorf("another person reading the publication = %d %s, want may_decide false", r.code, r.raw)
	}
	if r := h.decide(luis, tenant, pending.ID, "approve"); r.code != http.StatusForbidden && r.code != http.StatusNotFound {
		t.Errorf("another person deciding the publication = %d %s, want it refused", r.code, r.raw)
	}
	if r := h.do("GET", path, ivan, nil, tenantHdr(tenant)); r.code != http.StatusOK || r.body["may_decide"] != true {
		t.Errorf("the launcher reading the publication = %d %s, want may_decide true", r.code, r.raw)
	}
	if r := h.decide(ivan, tenant, pending.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Errorf("the launcher approving the publication = %d %s, want approved", r.code, r.raw)
	}
}

// A request that no session makes names the person the engine verified behind it, and not one
// that the caller states. A session's request keeps its own launcher.
func TestAnEngineRequestWithoutASessionNamesOnlyItsVerifiedPerson(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "request-person")
	session := cancellationSession(t, h, tenant, admin, "request-person")
	person, other := model.NewID(), model.NewID()
	verified := governance.WithRequestPerson(context.Background(), person)
	for name, tc := range map[string]struct {
		ctx       context.Context
		principal auth.Principal
		stated    string
		want      string
	}{
		"the verified person":                   {verified, auth.Principal{}, "", "user:" + person.String()},
		"not one the caller states":             {verified, auth.Principal{}, "user:" + other.String(), "user:" + person.String()},
		"nobody when none is verified":          {context.Background(), auth.Principal{}, "user:" + other.String(), ""},
		"nobody for an empty person":            {governance.WithRequestPerson(context.Background(), ""), auth.Principal{}, "", ""},
		"a session's own launcher, still":       {verified, session, "", "user:" + session.UserID.String()},
		"the one its launcher's token acts for": {context.Background(), session.WithActAs(other), "", "user:" + other.String()},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := h.gov.EngineApprovals().Request(tc.ctx, tenant, tc.principal, governance.ApprovalRequest{
				Action: "claude.tool.use", SubjectKind: "claude.tool", SubjectRef: "call of " + name,
				SessionRef: tc.principal.SessionIdentity, LaunchedBy: tc.stated,
			})
			if err != nil {
				t.Fatal(err)
			}
			if out.LaunchedBy != tc.want {
				t.Errorf("launched_by = %q, want %q", out.LaunchedBy, tc.want)
			}
		})
	}
}

// A session that starts another one in a folder that is not its own asks the person it runs
// for: a member reads, approves or refuses the start their own session asked for, with no
// approval rights, and another member is not told it exists.
func TestTheLauncherDecidesAStartInAnotherFolder(t *testing.T) {
	h := newHarness(t)
	h.authr.SetMemberRoleGate(func() error { return nil })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "start-elsewhere")
	ivan := h.loginNoStepUp(admin, tenant, "ivan@start-elsewhere.test", auth.RoleMember)
	luis := h.loginNoStepUp(admin, tenant, "luis@start-elsewhere.test", auth.RoleMember)
	session := cancellationSession(t, h, tenant, ivan, "start-elsewhere")
	launcher, err := h.authr.Authenticate(context.Background(), ivan)
	if err != nil {
		t.Fatal(err)
	}
	for decision, status := range map[string]string{"approve": "approved", "reject": "rejected"} {
		pending, err := h.gov.EngineApprovals().Request(context.Background(), tenant, session, governance.ApprovalRequest{
			Action: "session.start_elsewhere", SubjectKind: "session.start", SubjectRef: "run-start-elsewhere-" + decision,
			SessionRef: session.SessionIdentity, LaunchedBy: "user:" + launcher.UserID.String(),
		})
		if err != nil {
			t.Fatal(err)
		}
		path := govPath + "/approvals/" + pending.ID
		if r := h.do("GET", path, luis, nil, tenantHdr(tenant)); r.code != http.StatusNotFound {
			t.Errorf("another member reading the start = %d %s, want 404", r.code, r.raw)
		}
		if r := h.decide(luis, tenant, pending.ID, decision); r.code != http.StatusNotFound {
			t.Errorf("another member's %s = %d %s, want 404", decision, r.code, r.raw)
		}
		listed := h.do("GET", govPath+"/approvals?status=pending", ivan, nil, tenantHdr(tenant))
		if listed.code != http.StatusOK || len(items(listed)) != 1 || items(listed)[0].(map[string]any)["id"] != pending.ID {
			t.Errorf("the launcher's list = %d %s, want the start", listed.code, listed.raw)
		}
		if r := h.do("GET", path, ivan, nil, tenantHdr(tenant)); r.code != http.StatusOK || r.body["may_decide"] != true {
			t.Errorf("the launcher reading the start = %d %s, want may_decide true", r.code, r.raw)
		}
		if r := h.decide(ivan, tenant, pending.ID, decision); r.code != http.StatusOK || r.body["status"] != status {
			t.Errorf("the launcher's %s = %d %s, want %s", decision, r.code, r.raw, status)
		}
	}
}
