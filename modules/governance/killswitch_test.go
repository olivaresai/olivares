// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// the estate kill switch state machine: one-click engage (graduated
// scope), queued-work revocation, dual-control re-enable with the structural
// two-human floor, forced post-review with separation of duties, and the
// incident evidence pack. The actuation-gate halves (PEP/dispatchers/eventing)
// have their own tests in their packages; these prove the SOURCE OF TRUTH.

// engage posts an engage request and returns the response.
func engage(h *harness, token string, tenant model.TenantID, scopeKind, scopeRef, reason string) resp {
	h.t.Helper()
	return h.do("POST", "/v1/m/governance/killswitch", token, map[string]any{
		"scope_kind": scopeKind, "scope_ref": scopeRef, "reason": reason,
	}, tenantHdr(tenant))
}

func TestKillSwitchEngageStateAndIdempotence(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// A reason is mandatory: who is reading this later — the post-review and
	// the regulator.
	if r := engage(h, admin, tenant, "estate", "", ""); r.code != http.StatusBadRequest {
		t.Fatalf("engage without reason = %d %s", r.code, r.raw)
	}
	// Scope vocabulary is closed.
	if r := engage(h, admin, tenant, "org", "", "x"); r.code != http.StatusBadRequest {
		t.Fatalf("engage with unknown scope = %d %s", r.code, r.raw)
	}
	r := engage(h, admin, tenant, "estate", "", "prompt-injection incident, SOC bridge 4411")
	if r.code != http.StatusCreated {
		t.Fatalf("engage = %d %s", r.code, r.raw)
	}
	stopID := r.body["id"].(string)
	if r.body["status"] != "active" || r.body["scope_kind"] != "estate" {
		t.Fatalf("engaged row = %v", r.body)
	}
	if r.body["engaged_aal"].(float64) < 3 {
		// The harness admin is step-up-verified; the recorded assurance must
		// reflect the REAL session (forensic attribution of the red button).
		t.Fatalf("engaged_aal = %v, want the session's AAL recorded", r.body["engaged_aal"])
	}
	if seq := r.body["engage_audit_seq"].(float64); seq < 1 {
		t.Fatalf("engage_audit_seq = %v, want a ledger anchor", seq)
	}

	// The live posture is visible (the console banner read).
	st := h.do("GET", "/v1/m/governance/killswitch/state", admin, nil, tenantHdr(tenant))
	if st.code != http.StatusOK || st.body["estate_stopped"] != true {
		t.Fatalf("state = %d %v", st.code, st.body)
	}

	// One active stop per scope: a second estate engage conflicts and names the
	// existing stop.
	if r := engage(h, admin, tenant, "estate", "", "again"); r.code != http.StatusConflict || !strings.Contains(r.raw, stopID) {
		t.Fatalf("second engage = %d %s", r.code, r.raw)
	}

	// The live consult the actuation gates use agrees.
	state, err := h.gov.KillSwitchState(context.Background(), tenant)
	if err != nil || !state.EstateStopped {
		t.Fatalf("KillSwitchState = %+v %v", state, err)
	}
	if _, stopped := state.Stopped("any-agent"); !stopped {
		t.Fatalf("estate stop must cover every agent")
	}

	// Engage is self-audited and announced on the finding rail (CRITICAL: notify
	// is exempt from the stop, so this is the alert that always flows).
	if !contains(h.auditActions(tenant), "governance.killswitch.engage") {
		t.Fatalf("missing engage self-audit: %v", h.auditActions(tenant))
	}
	foundCritical := false
	for _, f := range h.host.findings() {
		if f.Kind == "killswitch_engaged" && string(f.Severity) == "critical" {
			foundCritical = true
		}
	}
	if !foundCritical {
		t.Fatalf("missing critical killswitch_engaged finding: %+v", h.host.findings())
	}
}

func TestKillSwitchAgentScopeMatchesEveryIdentifier(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	agent := h.createAgent(tenant, "billing-bot", "ext-billing-1")

	// Engage by EXTERNAL id; the stop must also match the resolved UUID.
	r := engage(h, admin, tenant, "agent", "ext-billing-1", "agent compromised")
	if r.code != http.StatusCreated {
		t.Fatalf("agent engage = %d %s", r.code, r.raw)
	}
	if r.body["agent_id"] != agent.ID.String() || r.body["agent_external_id"] != "ext-billing-1" {
		t.Fatalf("agent resolution = %v", r.body)
	}
	state, err := h.gov.KillSwitchState(context.Background(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	if _, stopped := state.Stopped(agent.ID.String()); !stopped {
		t.Fatalf("stop must match the agent UUID")
	}
	if _, stopped := state.Stopped("ext-billing-1"); !stopped {
		t.Fatalf("stop must match the external id")
	}
	if _, stopped := state.Stopped("other-agent"); stopped {
		t.Fatalf("an agent stop must not cover other agents")
	}
	if state.EstateStopped {
		t.Fatalf("an agent stop is not an estate stop")
	}

	// Engaging the SAME agent by UUID collides on the normalized scope key.
	if r := engage(h, admin, tenant, "agent", agent.ID.String(), "dup"); r.code != http.StatusConflict {
		t.Fatalf("same-agent engage by UUID = %d %s", r.code, r.raw)
	}
	// An UNKNOWN ref still engages (a rogue agent outside the inventory must be
	// stoppable by the ref the PEP sees) — honest string-only matching.
	if r := engage(h, admin, tenant, "agent", "ghost-agent", "rogue"); r.code != http.StatusCreated {
		t.Fatalf("unknown-agent engage = %d %s", r.code, r.raw)
	}
}

func TestKillSwitchEngageRevokesPendingActuationApprovals(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	open := func(action, subjectKind, subjectRef string) string {
		r := h.do("POST", "/v1/m/governance/approvals", admin, map[string]any{
			"action": action, "subject_kind": subjectKind, "subject_ref": subjectRef,
		}, tenantHdr(tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("open approval %s = %d %s", action, r.code, r.raw)
		}
		return r.body["id"].(string)
	}
	fire := open("orchestration.schedule.fire", "schedule", "sched-1")
	voiceA := open("voice.session.open", "agent", "agent-a#plan=abc")
	voiceB := open("voice.session.open", "agent", "agent-b#plan=def")
	rotate := open("nhi.rotate", "identity", "vault:nhi:x") // governance work — never revoked

	// An AGENT-scoped engage revokes only that agent's queued actuation.
	if r := engage(h, admin, tenant, "agent", "agent-a", "contain agent-a"); r.code != http.StatusCreated {
		t.Fatalf("agent engage = %d %s", r.code, r.raw)
	} else if int(r.body["revoked_approvals"].(float64)) != 1 {
		t.Fatalf("agent engage revoked = %v, want 1", r.body["revoked_approvals"])
	}
	status := func(id string) string {
		r := h.do("GET", "/v1/m/governance/approvals/"+id, admin, nil, tenantHdr(tenant))
		return r.body["status"].(string)
	}
	if status(voiceA) != "canceled" || status(voiceB) != "pending" || status(fire) != "pending" {
		t.Fatalf("agent-scope revocation: voiceA=%s voiceB=%s fire=%s", status(voiceA), status(voiceB), status(fire))
	}

	// An ESTATE engage revokes every pending actuation approval — and NEVER the
	// governance work that runs the controls themselves.
	r := engage(h, admin, tenant, "estate", "", "estate stop")
	if r.code != http.StatusCreated {
		t.Fatalf("estate engage = %d %s", r.code, r.raw)
	}
	if int(r.body["revoked_approvals"].(float64)) != 2 {
		t.Fatalf("estate engage revoked = %v, want 2 (fire + voiceB)", r.body["revoked_approvals"])
	}
	if status(fire) != "canceled" || status(voiceB) != "canceled" || status(rotate) != "pending" {
		t.Fatalf("estate revocation: fire=%s voiceB=%s rotate=%s", status(fire), status(voiceB), status(rotate))
	}
}

// An estate stop ends every session, so a request a session filed (session_ref) can never be
// carried out by the session that asked: the stop cancels it whatever its action, counts it in
// revoked_approvals, and a decision on it afterwards is refused. A person's request filed outside a
// session stays, and so does a session's request for governance work, one kind at a time.
func TestKillSwitchEstateStopRevokesSessionRequests(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	open := func(action, subjectKind, subjectRef, sessionRef string) string {
		body := map[string]any{"action": action, "subject_kind": subjectKind, "subject_ref": subjectRef}
		if sessionRef != "" {
			return h.engineSessionApproval(tenant, action, subjectKind, subjectRef, sessionRef)
		}
		r := h.do("POST", "/v1/m/governance/approvals", admin, body, tenantHdr(tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("open approval %s = %d %s", action, r.code, r.raw)
		}
		return r.body["id"].(string)
	}
	status := func(id string) string {
		r := h.do("GET", "/v1/m/governance/approvals/"+id, admin, nil, tenantHdr(tenant))
		return r.body["status"].(string)
	}
	// The three requests the demo estate keeps waiting, each filed for the session that asked.
	migrate := open("db.migrate", "database", "payments-staging", "sess-migrate")
	connect := open("network.connect", "network_destination", "registry.terraform.io", "sess-connect")
	write := open("github.write", "repository", "storefront-web#482", "sess-write")
	// A person's request filed outside any session.
	export := open("evidence.export", "audit", "q3-access-review", "")
	// A session's requests for governance work, one per kept family (ksKeptGovernanceActions).
	kept := map[string]string{}
	for _, action := range []string{"nhi.rotate", "security.posture.change", "compliance.attest"} {
		kept[action] = open(action, "identity", "kept-"+action, "sess-governance")
	}

	// An agent stop keeps its own rule, even for a session's request about that very agent:
	// only an estate stop ends every session.
	about := open("github.write", "agent", "contained-agent", "sess-agent")
	if r := engage(h, admin, tenant, "agent", "contained-agent", "contain one agent"); r.code != http.StatusCreated ||
		r.body["revoked_approvals"] != float64(0) {
		t.Fatalf("agent engage = %d %s, want 201 revoking no session request", r.code, r.raw)
	}
	if got := status(about); got != "pending" {
		t.Fatalf("a session's request about the stopped agent = %s after an agent stop, want pending", got)
	}

	r := engage(h, admin, tenant, "estate", "", "estate stop")
	if r.code != http.StatusCreated {
		t.Fatalf("estate engage = %d %s", r.code, r.raw)
	}
	if got := int(r.body["revoked_approvals"].(float64)); got != 4 {
		t.Fatalf("estate engage revoked = %d, want 4 (the four session requests)", got)
	}
	for name, id := range map[string]string{"db.migrate": migrate, "network.connect": connect, "github.write": write, "about the agent": about} {
		if got := status(id); got != "canceled" {
			t.Fatalf("%s of an ended session = %s, want canceled", name, got)
		}
	}
	if got := status(export); got != "pending" {
		t.Fatalf("a person's request outside a session = %s, want pending", got)
	}
	for action, id := range kept {
		t.Run("keeps "+action, func(t *testing.T) {
			if got := status(id); got != "pending" {
				t.Fatalf("a session's %s request = %s, want pending: the stop never touches governance work", action, got)
			}
		})
	}
	// Approving a canceled request of an ended session is refused by the engine.
	if r := decide(h, admin, tenant, migrate, "approve"); r.code != http.StatusConflict {
		t.Fatalf("approve after the stop = %d %s, want 409", r.code, r.raw)
	}
	if got := status(migrate); got != "canceled" {
		t.Fatalf("the refused decision changed the request: %s", got)
	}
}

// reenable posts a re-enable request.
func reenable(h *harness, token string, tenant model.TenantID, id string) resp {
	h.t.Helper()
	return h.do("POST", "/v1/m/governance/killswitch/"+id+"/reenable", token, map[string]any{}, tenantHdr(tenant))
}

// decide records one human decision on an approval.
func decide(h *harness, token string, tenant model.TenantID, approvalID, decision string) resp {
	h.t.Helper()
	return h.do("POST", "/v1/m/governance/approvals/"+approvalID+"/decisions", token,
		map[string]any{"decision": decision}, tenantHdr(tenant))
}

func TestKillSwitchReenableDualControl(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	_, approver1 := h.roleUser(admin, tenant, "ana@x.io", "admin")
	_, approver2 := h.roleUser(admin, tenant, "bea@x.io", "admin")

	r := engage(h, admin, tenant, "estate", "", "incident")
	if r.code != http.StatusCreated {
		t.Fatalf("engage = %d %s", r.code, r.raw)
	}
	stopID := r.body["id"].(string)

	// First call opens the CRITICAL dual-control request (the reserved
	// security.killswitch.* family: floor 2, AAL3 per decision — the engine's
	// controls, inherited with zero new code).
	r = reenable(h, admin, tenant, stopID)
	if r.code != http.StatusAccepted {
		t.Fatalf("reenable phase 1 = %d %s", r.code, r.raw)
	}
	appr := r.body["approval"].(map[string]any)
	approvalID := appr["id"].(string)
	if appr["action"] != "security.killswitch.reenable" || appr["risk_tier"] != "critical" || appr["required_approvals"].(float64) != 2 {
		t.Fatalf("re-enable approval = %v", appr)
	}

	// The requester cannot decide their own re-enable (engine SoD).
	if d := decide(h, admin, tenant, approvalID, "approve"); d.code != http.StatusForbidden {
		t.Fatalf("self-approval = %d %s", d.code, d.raw)
	}
	// One human is not enough — the stop stays active and the call reports 202.
	if d := decide(h, approver1, tenant, approvalID, "approve"); d.code != http.StatusOK {
		t.Fatalf("approver1 = %d %s", d.code, d.raw)
	}
	if r := reenable(h, admin, tenant, stopID); r.code != http.StatusAccepted {
		t.Fatalf("reenable with 1/2 approvals = %d %s", r.code, r.raw)
	}
	st := h.do("GET", "/v1/m/governance/killswitch/state", admin, nil, tenantHdr(tenant))
	if st.body["estate_stopped"] != true {
		t.Fatalf("estate must stay stopped with 1/2 approvals")
	}
	// The second distinct human crosses the threshold; the flip verifies the
	// floor structurally in the same transaction and lifts the stop.
	if d := decide(h, approver2, tenant, approvalID, "approve"); d.code != http.StatusOK {
		t.Fatalf("approver2 = %d %s", d.code, d.raw)
	}
	r = reenable(h, admin, tenant, stopID)
	if r.code != http.StatusOK || r.body["status"] != "reenabled" {
		t.Fatalf("reenable flip = %d %s", r.code, r.raw)
	}
	st = h.do("GET", "/v1/m/governance/killswitch/state", admin, nil, tenantHdr(tenant))
	if st.body["estate_stopped"] != false {
		t.Fatalf("estate must resume after the dual-control re-enable")
	}
	// A re-enabled stop is terminal for re-enable.
	if r := reenable(h, admin, tenant, stopID); r.code != http.StatusConflict {
		t.Fatalf("re-reenable = %d %s", r.code, r.raw)
	}
	if !contains(h.auditActions(tenant), "governance.killswitch.reenable") {
		t.Fatalf("missing reenable self-audit")
	}
}

func TestKillSwitchStructuralFloorRefusesCorruptApproval(t *testing.T) {
	// Defense in depth: even if an approval row somehow reads APPROVED with a
	// single distinct approver (legacy data, a raced policy change, manual DB
	// surgery), the flip refuses, marks the request spent, and the next attempt
	// opens a fresh dual-control request — "never unilateral" holds structurally.
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	r := engage(h, admin, tenant, "estate", "", "incident")
	stopID := r.body["id"].(string)
	r = reenable(h, admin, tenant, stopID)
	firstApproval := r.body["approval"].(map[string]any)["id"].(string)

	// Corrupt the bound approval directly in the store: approved, one decision.
	ctx := context.Background()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("governance.approval")
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(firstApproval))
		if err != nil {
			return err
		}
		rec["status"] = "approved"
		rec["required_approvals"] = int64(1)
		rec["approve_count"] = int64(1)
		if _, err := repo.Update(ctx, rec); err != nil {
			return err
		}
		decRepo, err := sc.Ext("governance.approval_decision")
		if err != nil {
			return err
		}
		_, err = decRepo.Create(ctx, model.Record{
			"approval_id": firstApproval, "decision": "approve",
			"decider": "user:ghost", "decider_user": "ghost", "decided_at": h.clk.Now().String(),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	r = reenable(h, admin, tenant, stopID)
	if r.code != http.StatusConflict || !strings.Contains(r.raw, "dual_control_required") {
		t.Fatalf("corrupt-approval flip = %d %s, want dual_control_required", r.code, r.raw)
	}
	st := h.do("GET", "/v1/m/governance/killswitch/state", admin, nil, tenantHdr(tenant))
	if st.body["estate_stopped"] != true {
		t.Fatalf("the estate must stay stopped after a floor refusal")
	}
	// The spent request is unbound: the next attempt opens a FRESH one.
	r = reenable(h, admin, tenant, stopID)
	if r.code != http.StatusAccepted {
		t.Fatalf("fresh request after spent = %d %s", r.code, r.raw)
	}
	if second := r.body["approval"].(map[string]any)["id"].(string); second == firstApproval {
		t.Fatalf("a spent request must not be reused")
	}
}

func TestKillSwitchReenableRejectedOpensFreshQuorum(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	_, approver1 := h.roleUser(admin, tenant, "ana@x.io", "admin")
	_, approver2 := h.roleUser(admin, tenant, "bea@x.io", "admin")

	r := engage(h, admin, tenant, "estate", "", "incident")
	stopID := r.body["id"].(string)
	r = reenable(h, admin, tenant, stopID)
	first := r.body["approval"].(map[string]any)["id"].(string)
	// One human REJECTS — the request is spent; nothing flips.
	if d := decide(h, approver1, tenant, first, "reject"); d.code != http.StatusOK {
		t.Fatalf("reject = %d %s", d.code, d.raw)
	}
	// The next attempt opens a FRESH request (a new quorum of two humans — a
	// rejection is never laundered, it stays in the rows and the ledger).
	r = reenable(h, admin, tenant, stopID)
	if r.code != http.StatusAccepted {
		t.Fatalf("post-rejection reenable = %d %s", r.code, r.raw)
	}
	second := r.body["approval"].(map[string]any)["id"].(string)
	if second == first {
		t.Fatalf("rejected request must not be reused")
	}
	if d := decide(h, approver1, tenant, second, "approve"); d.code != http.StatusOK {
		t.Fatalf("approver1 = %d %s", d.code, d.raw)
	}
	if d := decide(h, approver2, tenant, second, "approve"); d.code != http.StatusOK {
		t.Fatalf("approver2 = %d %s", d.code, d.raw)
	}
	if r := reenable(h, admin, tenant, stopID); r.code != http.StatusOK {
		t.Fatalf("flip = %d %s", r.code, r.raw)
	}
}

// liftStop runs the full dual-control re-enable of stopID with two approvers.
func liftStop(h *harness, admin string, tenant model.TenantID, stopID string, approver1, approver2 string) {
	h.t.Helper()
	r := reenable(h, admin, tenant, stopID)
	if r.code != http.StatusAccepted {
		h.t.Fatalf("liftStop phase 1 = %d %s", r.code, r.raw)
	}
	approvalID := r.body["approval"].(map[string]any)["id"].(string)
	if d := decide(h, approver1, tenant, approvalID, "approve"); d.code != http.StatusOK {
		h.t.Fatalf("liftStop approver1 = %d %s", d.code, d.raw)
	}
	if d := decide(h, approver2, tenant, approvalID, "approve"); d.code != http.StatusOK {
		h.t.Fatalf("liftStop approver2 = %d %s", d.code, d.raw)
	}
	if r := reenable(h, admin, tenant, stopID); r.code != http.StatusOK {
		h.t.Fatalf("liftStop flip = %d %s", r.code, r.raw)
	}
}

func TestKillSwitchPostReviewSoDAndBackpressure(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	_, approver1 := h.roleUser(admin, tenant, "ana@x.io", "admin")
	_, approver2 := h.roleUser(admin, tenant, "bea@x.io", "admin")
	_, reviewer := h.roleUser(admin, tenant, "carla@x.io", "admin")

	r := engage(h, admin, tenant, "estate", "", "incident 1")
	stop1 := r.body["id"].(string)
	liftStop(h, admin, tenant, stop1, approver1, approver2)

	review := func(token, id, note string) resp {
		return h.do("POST", "/v1/m/governance/killswitch/"+id+"/review", token, map[string]any{"note": note}, tenantHdr(tenant))
	}
	// The note is mandatory; the engager/requester/re-enabler cannot sign off
	// their own incident (separation of duties).
	if rr := review(reviewer, stop1, ""); rr.code != http.StatusBadRequest {
		t.Fatalf("review without note = %d %s", rr.code, rr.raw)
	}
	if rr := review(admin, stop1, "looks fine"); rr.code != http.StatusForbidden {
		t.Fatalf("involved review = %d %s", rr.code, rr.raw)
	}

	// Backpressure: a NEW engage of the same scope is never blocked (an
	// emergency must not queue behind paperwork)...
	r = engage(h, admin, tenant, "estate", "", "incident 2")
	if r.code != http.StatusCreated {
		t.Fatalf("engage 2 with unreviewed prior = %d %s", r.code, r.raw)
	}
	stop2 := r.body["id"].(string)
	// ...but RE-ENABLING it is blocked until incident 1's post-review lands.
	r = reenable(h, admin, tenant, stop2)
	approvalID := r.body["approval"].(map[string]any)["id"].(string)
	if d := decide(h, approver1, tenant, approvalID, "approve"); d.code != http.StatusOK {
		t.Fatalf("approver1 = %d", d.code)
	}
	if d := decide(h, approver2, tenant, approvalID, "approve"); d.code != http.StatusOK {
		t.Fatalf("approver2 = %d", d.code)
	}
	r = reenable(h, admin, tenant, stop2)
	if r.code != http.StatusConflict || !strings.Contains(r.raw, "post-review") || errCode(r) != "module_error" {
		t.Fatalf("flip with unreviewed prior = %d %s, want post-review backpressure with the published error code", r.code, r.raw)
	}
	if rr := review(reviewer, stop1, "stop justified; agent rotated; policies tightened"); rr.code != http.StatusOK {
		t.Fatalf("review = %d %s", rr.code, rr.raw)
	}
	if r := reenable(h, admin, tenant, stop2); r.code != http.StatusOK {
		t.Fatalf("flip after review = %d %s", r.code, r.raw)
	}
	// One-shot: a reviewed incident cannot be re-reviewed.
	if rr := review(reviewer, stop1, "again"); rr.code != http.StatusConflict {
		t.Fatalf("double review = %d %s", rr.code, rr.raw)
	}
	if !contains(h.auditActions(tenant), "governance.killswitch.review") {
		t.Fatalf("missing review self-audit")
	}
}

func TestKillSwitchEvidencePack(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	_, approver1 := h.roleUser(admin, tenant, "ana@x.io", "admin")
	_, approver2 := h.roleUser(admin, tenant, "bea@x.io", "admin")
	_, reviewer := h.roleUser(admin, tenant, "carla@x.io", "admin")

	// Queued actuation work that the engage revokes (evidence of revocation).
	if r := h.do("POST", "/v1/m/governance/approvals", admin, map[string]any{
		"action": "orchestration.schedule.fire", "subject_kind": "schedule", "subject_ref": "sched-1",
	}, tenantHdr(tenant)); r.code != http.StatusCreated {
		t.Fatalf("open fire approval = %d %s", r.code, r.raw)
	}

	r := engage(h, admin, tenant, "estate", "", "regulator drill")
	stopID := r.body["id"].(string)
	liftStop(h, admin, tenant, stopID, approver1, approver2)
	if rr := h.do("POST", "/v1/m/governance/killswitch/"+stopID+"/review", reviewer,
		map[string]any{"note": "drill complete"}, tenantHdr(tenant)); rr.code != http.StatusOK {
		t.Fatalf("review = %d %s", rr.code, rr.raw)
	}

	r = h.do("GET", "/v1/m/governance/killswitch/"+stopID+"/evidence", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("evidence = %d %s", r.code, r.raw)
	}
	ks := r.body["killswitch"].(map[string]any)
	if ks["id"] != stopID || ks["reviewed"] != true {
		t.Fatalf("pack killswitch = %v", ks)
	}
	integ := r.body["integrity"].(map[string]any)
	if integ["chain_verified"] != true || integ["anchor_seq"].(float64) < 1 {
		t.Fatalf("pack integrity = %v (the chain proof is the point)", integ)
	}
	if integ["canonical_meta"] != true {
		t.Fatalf("pack must export canonical ledger meta, got %v", integ)
	}
	appr := r.body["reenable_approval"].(map[string]any)
	if appr["action"] != "security.killswitch.reenable" {
		t.Fatalf("pack approval = %v", appr)
	}
	if decs := r.body["reenable_decisions"].([]any); len(decs) != 2 {
		t.Fatalf("pack decisions = %d, want the two-human proof", len(decs))
	}
	if revoked := r.body["revoked_approval_ids"].([]any); len(revoked) != 1 {
		t.Fatalf("pack revoked approvals = %v, want the canceled fire", r.body["revoked_approval_ids"])
	}
	timeline := r.body["timeline"].([]any)
	wantActions := map[string]bool{
		"governance.killswitch.engage": false, "governance.killswitch.reenable": false,
		"governance.killswitch.review": false, "governance.approval.create": false,
	}
	for _, e := range timeline {
		if a, ok := e.(map[string]any)["action"].(string); ok {
			if _, tracked := wantActions[a]; tracked {
				wantActions[a] = true
			}
		}
	}
	for a, seen := range wantActions {
		if !seen {
			t.Fatalf("timeline missing %s: %v", a, timeline)
		}
	}
	rb := r.body["rollback"].(map[string]any)
	if nr := rb["non_reversible_domains"].([]any); len(nr) == 0 {
		t.Fatalf("the pack must document where rollback does NOT apply")
	}
	if r.body["pack_sha256"].(string) == "" {
		t.Fatalf("pack must carry its own content hash")
	}
	// Exporting evidence is itself privileged and lands on the chain.
	if !contains(h.auditActions(tenant), "governance.killswitch.evidence_export") {
		t.Fatalf("missing evidence-export self-audit")
	}

	// The pack is admin-tier: a viewer cannot pull incident history.
	_, viewer := h.roleUser(admin, tenant, "viewer@x.io", "viewer")
	if r := h.do("GET", "/v1/m/governance/killswitch/"+stopID+"/evidence", viewer, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("viewer evidence = %d, want 403", r.code)
	}
}

// TestKillSwitchFindingTitlesCarrySubjectAndReason checks that distinct stops
// produce distinct titles. Measured six real stops producing identical
// rows in Security > Findings, forcing operators to open each row during an incident.
// Exercise the HTTP engage path and its emitted finding: testing only the title
// helper would not prove that the title reaches the operator.
func TestKillSwitchFindingTitlesCarrySubjectAndReason(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	if r := engage(h, admin, tenant, "agent", "billing-bot", "leaked key in prompt"); r.code != http.StatusCreated {
		t.Fatalf("engage agent = %d %s", r.code, r.raw)
	}
	if r := engage(h, admin, tenant, "agent", "deploy-bot", "runaway spend"); r.code != http.StatusCreated {
		t.Fatalf("engage second agent = %d %s", r.code, r.raw)
	}
	if r := engage(h, admin, tenant, "estate", "", "SOC bridge 4411"); r.code != http.StatusCreated {
		t.Fatalf("engage estate = %d %s", r.code, r.raw)
	}

	var titles []string
	for _, f := range h.host.findings() {
		if f.Kind == "killswitch_engaged" {
			titles = append(titles, f.Title)
		}
	}
	if len(titles) != 3 {
		t.Fatalf("engaged findings = %d, want 3: %v", len(titles), titles)
	}

	// WHAT IS REALLY ASSERTED: the three are distinct from each other. A constant title fails
	// here even if it contains the right words.
	seen := map[string]bool{}
	for _, ti := range titles {
		if seen[ti] {
			t.Fatalf("two distinct stops produced the SAME title — this is the defect this closes:\n  %s", ti)
		}
		seen[ti] = true
	}

	// And each one names ITS subject: without this, three titles that differ by accident (an id, a
	// clock) would pass anyway.
	for _, want := range []string{"billing-bot", "deploy-bot", "the whole estate"} {
		found := false
		for _, ti := range titles {
			if strings.Contains(ti, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("no title names %q; titles: %v", want, titles)
		}
	}
	// And the reason travels: it is the half that answers "why" without opening the row.
	for _, want := range []string{"leaked key in prompt", "runaway spend", "SOC bridge 4411"} {
		found := false
		for _, ti := range titles {
			if strings.Contains(ti, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("no title carries the reason %q; titles: %v", want, titles)
		}
	}
}

// TestKillSwitchFindingTitleFoldsAHostileReason pins the TWO bounds on the title, which are not
// cosmetic: the reason is free text bounded only by `maxNoteLen`.
//
// A line break splits the row the title exists to inform, and a long paragraph overflows it. The
// trim goes by RUNES: cutting by bytes would publish invalid UTF-8 inside the finding.
func TestKillSwitchFindingTitleFoldsAHostileReason(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	const multibyteRune = "ñ" // language-data: two-byte rune; the rune-wise trim must not split it
	reason := "line one\nline two\twith a tab " + strings.Repeat(multibyteRune, 200)
	if r := engage(h, admin, tenant, "agent", "verbose-bot", reason); r.code != http.StatusCreated {
		t.Fatalf("engage = %d %s", r.code, r.raw)
	}
	var title string
	for _, f := range h.host.findings() {
		if f.Kind == "killswitch_engaged" {
			title = f.Title
		}
	}
	if title == "" {
		t.Fatal("no stop finding")
	}
	if strings.ContainsAny(title, "\n\t") {
		t.Fatalf("the title keeps a line break or tab and breaks the row:\n%q", title)
	}
	if !utf8.ValidString(title) {
		t.Fatalf("the title is not valid UTF-8: the trim cut in the middle of a rune:\n%q", title)
	}
	if n := utf8.RuneCountInString(title); n > 300 {
		t.Fatalf("the title is %d runes long: it overflows the row", n)
	}
	if !strings.Contains(title, "verbose-bot") {
		t.Fatalf("the trim removed the subject: %q", title)
	}
}
