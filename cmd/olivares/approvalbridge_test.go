// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

// approvalbridge_test.go is the proof for the OUTBOUND ApprovalGate bridge as this
// binary wires it. The encoding and status-mapping unit tests live with the bridge in
// internal/approvalbridge; the tests here build it through newApprovalBridge and drive the four
// gates against the REAL engine (the same composition root the binary boots),
// proving an actuation cannot proceed without a human approval bound to the exact plan
// — and that the engine's own guards (SoD/threshold/expiry) are never bypassed.

func TestApprovalBridgeUnconfiguredTenantDeniesClosed(t *testing.T) {
	configured := model.NewTenantID()
	other := model.NewTenantID()
	b := newApprovalBridge(approvalBridgeConfig{
		Tenants: []approvalBridgeTenant{{Tenant: configured.String(), Token: "svc-token"}},
	}, discardLog())
	if b == nil {
		t.Fatal("bridge with one valid tenant should build")
	}
	ctx := context.Background()
	// An UNCONFIGURED tenant denies exactly like a module's own denyGate — without
	// ever touching the engine (no handler is even bound here).
	ref, status, _, err := b.Request(ctx, other, "deploy.apply", "deployment", "svc/x", "p", "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if bridgeAllows(status) || status != nbNoGate {
		t.Fatalf("unconfigured deploy = %q, want no_gate deny", status)
	}
	if !strings.HasPrefix(ref, noGateRefPrefix) {
		t.Fatalf("ref = %q, want a no-gate reference", ref)
	}
}

func TestApprovalBridgeHandlerNotBoundFailsClosed(t *testing.T) {
	tenant := model.NewTenantID()
	b := newApprovalBridge(approvalBridgeConfig{
		Tenants: []approvalBridgeTenant{{Tenant: tenant.String(), Token: "svc-token"}},
	}, discardLog())
	if b == nil {
		t.Fatal("bridge should build")
	}
	// A CONFIGURED tenant but the engine handler is not yet bound (a boot race): opening
	// an approval must FAIL (deny via error), never silently succeed.
	if _, _, _, err := b.Request(context.Background(), tenant, "deploy.apply", "deployment", "svc/x", "p", "", ""); err == nil {
		t.Fatal("request with no bound handler must error (fail-closed)")
	}
}

// --- E2E helpers (over the real engine) -------------------------------------------

// mintBoundToken mints an API token bound to tenant A with the given role and returns
// the secret. The bridge proposes as this SERVICE credential.
func (h *harness) mintBoundToken(t *testing.T, role string) string {
	t.Helper()
	var out struct {
		Token string `json:"token"`
	}
	if code := h.reqInto("POST", "/v1/tokens", h.adminToken, "", map[string]any{
		"name": "approval-bridge-svc", "tenant": h.tenantA, "role": role,
	}, &out); code != http.StatusCreated || out.Token == "" {
		t.Fatalf("mint %s token = %d", role, code)
	}
	return out.Token
}

// decide records a human decision through the REAL governed API as the given token.
func (h *harness) decide(t *testing.T, token, approvalID, decision string) (int, []byte) {
	t.Helper()
	return h.req("POST", "/v1/m/governance/approvals/"+approvalID+"/decisions", token, h.tenantA,
		map[string]any{"decision": decision})
}

// buildBridge wires the bridge to the running engine, proposing as the editor service
// token for tenant A.
// bridgeAllows reports whether a neutral status lets an actuation proceed, as every
// two-phase gate maps it: an approval or an active break-glass grant, nothing else.
func bridgeAllows(status string) bool { return status == nbApproved || status == nbBreakGlass }

func buildBridge(t *testing.T, h *harness, serviceToken string) *approvalBridge {
	t.Helper()
	b := newApprovalBridge(approvalBridgeConfig{
		Tenants: []approvalBridgeTenant{{Tenant: h.tenantA, Token: serviceToken}},
	}, discardLog())
	if b == nil {
		t.Fatal("bridge should build")
	}
	b.UseHandler(h.h)
	return b
}

// --- E2E: two-phase actuation gates -----------------------------------------------

func TestApprovalBridgeDeployTwoPhaseGovernsAndBindsPlan(t *testing.T) {
	h := newHarness(t)
	// deploy.apply is in the default CRITICAL set: the engine floors its
	// threshold at TWO distinct approvers, so the proof needs a second human.
	_, bToken := h.createApprover(t, "approver-deploy@bridge.test")
	_, cToken := h.createApprover(t, "approver-deploy2@bridge.test")
	svc := h.mintBoundToken(t, auth.RoleEditor)
	bridge := buildBridge(t, h, svc)
	ctx := context.Background()
	tenant := model.TenantID(h.tenantA)
	planHash := "p1a1b2c3d4e5f6a7b8c9d0"

	// PHASE 1 — request opens a pending approval; it does NOT authorize.
	ref, status, _, err := bridge.Request(ctx, tenant, "deploy.apply", "deployment", "svc/api", planHash, "", "user:svc")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if status != nbPending || bridgeAllows(status) || ref == "" {
		t.Fatalf("phase 1 = %q %q, want a pending, non-allowed, referenced decision", status, ref)
	}
	check := func(plan string) (string, string, error) {
		return bridge.StatusScoped(ctx, tenant, ref, plan, "deploy.apply", "deployment", "svc/api")
	}

	// Status before a decision: still pending (deny).
	if s0, _, err := check(planHash); err != nil || bridgeAllows(s0) {
		t.Fatalf("status before approve = %q err=%v, want a deny", s0, err)
	}

	// IDEMPOTENCY — a repeated request for the same plan reuses the SAME approval.
	ref2, _, _, err := bridge.Request(ctx, tenant, "deploy.apply", "deployment", "svc/api", planHash, "", "user:svc")
	if err != nil || ref2 != ref {
		t.Fatalf("idempotency: ref=%q err=%v, want reuse of %q", ref2, err, ref)
	}

	// A human (B, not the proposer) approves through the REAL governed decision API.
	if code, body := h.decide(t, bToken, ref, "approve"); code != http.StatusOK {
		t.Fatalf("approve = %d: %s", code, body)
	}
	// One approval does NOT release a CRITICAL action (the dual floor)...
	if s, _, err := check(planHash); err != nil || bridgeAllows(s) {
		t.Fatalf("status after ONE approval = %q err=%v, want still-deny (dual control)", s, err)
	}
	// ...the second distinct human does.
	if code, body := h.decide(t, cToken, ref, "approve"); code != http.StatusOK {
		t.Fatalf("second approve = %d: %s", code, body)
	}

	// PHASE 2 — approved AND bound to the exact plan a human saw.
	s1, bound1, err := check(planHash)
	if err != nil {
		t.Fatalf("status after approve: %v", err)
	}
	if !bridgeAllows(s1) || bound1 != planHash {
		t.Fatalf("phase 2 = %q bound to %q, want approved bound to %q", s1, bound1, planHash)
	}

	// ANTI-TOCTOU — a DIFFERENT plan hash is not the subject the approval authorized, so
	// the scope check denies a re-planned, un-approved change itself,
	// before the module's own PlanHash-match.
	s2, bound2, err := check("a-different-plan")
	if err != nil {
		t.Fatalf("status with mismatched plan: %v", err)
	}
	if bridgeAllows(s2) || bound2 == "a-different-plan" {
		t.Fatalf("anti-toctou: a re-planned query = %q bound to %q, want a deny that never echoes the queried plan", s2, bound2)
	}
}

func TestApprovalBridgeRejectionDeniesActuation(t *testing.T) {
	h := newHarness(t)
	_, bToken := h.createApprover(t, "approver-rej@bridge.test")
	svc := h.mintBoundToken(t, auth.RoleEditor)
	bridge := buildBridge(t, h, svc)
	ctx := context.Background()
	tenant := model.TenantID(h.tenantA)
	planHash := "sched-plan-xyz-987"

	// The bridge's scoped request and status, which every two-phase gate wraps (the
	// orchestration gate's own mapping is held in the licensed build).
	ref, _, _, err := bridge.Request(ctx, tenant, "orchestration.schedule.fire", "schedule", "sch-1", planHash, "", "user:svc")
	if err != nil || ref == "" {
		t.Fatalf("request: %q err=%v", ref, err)
	}
	if code, body := h.decide(t, bToken, ref, "reject"); code != http.StatusOK {
		t.Fatalf("reject = %d: %s", code, body)
	}
	status, _, err := bridge.StatusScoped(ctx, tenant, ref, planHash, "orchestration.schedule.fire", "schedule", "sch-1")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status != nbRejected && status != nbCanceled {
		t.Fatalf("rejected fire = %q, want a rejected deny", status)
	}
}

// Item 2 (authorization substitution): an approval authored for a DIFFERENT
// (lower-risk) action must NOT authorize a schedule fire even if its subject
// encodes the target plan hash — the scope guard denies on the action mismatch.
func TestApprovalBridgeRejectsActionSubstitution(t *testing.T) {
	h := newHarness(t)
	svc := h.mintBoundToken(t, auth.RoleEditor)
	bridge := buildBridge(t, h, svc)
	ctx := context.Background()
	tenant := model.TenantID(h.tenantA)
	planHash := "sched-plan-substitution-1"

	// A governance writer mints an approval for a LOW-RISK action, with the
	// schedule subject bound to the TARGET fire's plan hash.
	ref, _, _, err := bridge.Request(ctx, tenant, "orchestration.schedule.view", "schedule", "sch-1", planHash, "", "user:attacker")
	if err != nil || ref == "" {
		t.Fatalf("request: %q err=%v", ref, err)
	}
	// Submitting THAT approval to a schedule FIRE must be refused: the stored
	// action (schedule.view) does not authorize schedule.fire.
	status, _, err := bridge.StatusScoped(ctx, tenant, ref, planHash, "orchestration.schedule.fire", "schedule", "sch-1")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status != nbExpired {
		t.Fatalf("action-substituted approval = %q, want a scope-mismatch deny (expired)", status)
	}
}

// TestApprovalBridgeProposerCannotDecide proves the SoD-safe-by-construction property:
// the editor SERVICE token the bridge proposes as can open an approval but can NEVER
// decide one (deciding is admin-tier), so the proposer can never approve its own work.
func TestApprovalBridgeProposerCannotDecide(t *testing.T) {
	h := newHarness(t)
	svc := h.mintBoundToken(t, auth.RoleEditor)
	ref, _, _, err := buildBridge(t, h, svc).Request(context.Background(), model.TenantID(h.tenantA), "deploy.apply", "deployment", "svc/x", "h1", "", "user:svc")
	if err != nil || ref == "" {
		t.Fatalf("request: %q err=%v", ref, err)
	}
	if code, _ := h.req("POST", "/v1/m/governance/approvals/"+ref+"/decisions", svc, h.tenantA,
		map[string]any{"decision": "approve"}); code != http.StatusForbidden {
		t.Fatalf("editor service token decide = %d, want 403 (cannot decide)", code)
	}
}

// A loopback issued from INSIDE a chi-served request must route fresh on the
// engine handler. chi v5 treats a context that already carries a RouteContext
// as a subrouter continuation (leftover RoutePath of the outer match), which
// 404'd every in-request bridge call — a schedule/workflow fire opening its
// approval, a hook-PEP GateOnce — until loopback.Context stripped it. This
// pins the fix with the exact polluted-context shape a live handler produces.
func TestApprovalBridgeLoopbackInsideChiRequestContext(t *testing.T) {
	h := newHarness(t)
	_, _ = h.createApprover(t, "approver-loopback@bridge.test")
	svc := h.mintBoundToken(t, auth.RoleEditor)
	bridge := buildBridge(t, h, svc)
	tenant := model.TenantID(h.tenantA)

	// The context an in-flight chi handler passes down: a RouteContext whose
	// RoutePath was already consumed by the outer route match.
	rctx := chi.NewRouteContext()
	rctx.RoutePath = ""
	ctx := context.WithValue(context.Background(), chi.RouteCtxKey, rctx)

	// The bridge's scoped request and status, which every two-phase gate wraps (the
	// orchestration gate's own mapping is held in the licensed build).
	ref, status, _, err := bridge.Request(ctx, tenant, "orchestration.workflow.run", "workflow", "wf-loopback", "plan-loopback", "", "user:svc")
	if err != nil {
		t.Fatalf("in-request loopback Request failed: %v", err)
	}
	if ref == "" || status != nbPending {
		t.Fatalf("in-request loopback = %q %q, want a pending referenced approval", status, ref)
	}
	if s, _, err := bridge.StatusScoped(ctx, tenant, ref, "plan-loopback", "orchestration.workflow.run", "workflow", "wf-loopback"); err != nil || s != nbPending {
		t.Fatalf("in-request loopback Status = %q err=%v, want pending", s, err)
	}
}

func TestLocalApprovalProposerUsesExistingQueueAndOneHuman(t *testing.T) {
	h := newHarness(t)
	b := newApprovalBridge(approvalBridgeConfig{}, discardLog())
	if b == nil {
		t.Fatal("default local proposer is missing")
	}
	b.LocalProposer = h.set.gov.EngineApprovals()
	// No handler or service token is needed for the local proposer.
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	gate := &sessionLaunchGate{bridge: b, log: discardLog()}
	intent := sessions.LaunchIntent{Action: sessions.LaunchActionCreate, Transport: sessions.TransportStreamJSON, PermissionMode: "default", WorkspaceClassified: true, WorkspaceReadWrite: true, WorkspaceRef: "test-folder", Actor: "user:initiator"}
	decision, err := gate.Authorize(context.Background(), model.TenantID(h.tenantA), intent)
	if err != nil || decision.Allowed || decision.DeniedStatus != http.StatusAccepted || decision.ApprovalRef == "" {
		t.Fatalf("waiting=%+v %v", decision, err)
	}
	code, body := h.decide(t, h.adminToken, decision.ApprovalRef, "approve")
	if code != http.StatusOK {
		t.Fatalf("one human approval=%d %s", code, body)
	}
	intent.ApprovalRef = decision.ApprovalRef
	approved, err := gate.Authorize(context.Background(), model.TenantID(h.tenantA), intent)
	if err != nil || !approved.Allowed || !approved.RecordIO {
		t.Fatalf("approved=%+v %v", approved, err)
	}
}

// A privileged launch under its claimed session asks as that session (separation
// of duty compares people) and names the person who launched it beside it, so the queue
// no longer says only "The session itself"; one administrator still approves it.
func TestSessionLaunchApprovalNamesTheLauncher(t *testing.T) {
	h := newHarness(t)
	b := newApprovalBridge(approvalBridgeConfig{}, discardLog())
	b.LocalProposer = h.set.gov.EngineApprovals()
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	gate := &sessionLaunchGate{bridge: b, log: discardLog()}
	sid := "osn_" + model.NewID().String()
	intent := sessions.LaunchIntent{Action: sessions.LaunchActionCreate, Transport: sessions.TransportStreamJSON, PermissionMode: "default", WorkspaceClassified: true, WorkspaceReadWrite: true, WorkspaceRef: "test-folder", Actor: "user:initiator", ClaimSID: sid}
	decision, err := gate.Authorize(context.Background(), model.TenantID(h.tenantA), intent)
	if err != nil || decision.ApprovalRef == "" {
		t.Fatalf("waiting=%+v %v", decision, err)
	}
	approval, err := b.LocalProposer.Read(context.Background(), model.TenantID(h.tenantA), decision.ApprovalRef)
	if err != nil || approval.RequestedBy != "session:"+sid || approval.LaunchedBy != "user:initiator" {
		t.Fatalf("launch approval requested_by=%q launched_by=%q (%v), want the session and its launcher", approval.RequestedBy, approval.LaunchedBy, err)
	}
	if code, body := h.decide(t, h.adminToken, decision.ApprovalRef, "approve"); code != http.StatusOK {
		t.Fatalf("one administrator approving = %d %s", code, body)
	}
}

// A configured service bridge must still bind engine-filed launch approvals to
// the claimed session through the engine port, rather than impersonating it over HTTP.
func TestConfiguredApprovalBridgeSessionLaunchBindsSession(t *testing.T) {
	h := newHarness(t)
	b := buildBridge(t, h, h.mintBoundToken(t, "editor"))
	b.UseLocalProposer(h.set.gov.EngineApprovals())
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	gate := &sessionLaunchGate{bridge: b, log: discardLog()}
	sid := "osn_" + model.NewID().String()
	intent := sessions.LaunchIntent{Action: sessions.LaunchActionCreate, Transport: sessions.TransportStreamJSON, PermissionMode: "default", WorkspaceClassified: true, WorkspaceReadWrite: true, WorkspaceRef: "test-folder", Actor: "user:initiator", ClaimSID: sid}
	decision, err := gate.Authorize(t.Context(), model.TenantID(h.tenantA), intent)
	if err != nil || decision.Allowed || decision.DeniedStatus != http.StatusAccepted || !decision.Critical || decision.ApprovalRef == "" {
		t.Fatalf("waiting=%+v %v, want pending human approval", decision, err)
	}
	approval, err := b.LocalProposer.Read(t.Context(), model.TenantID(h.tenantA), decision.ApprovalRef)
	if err != nil {
		t.Fatal(err)
	}
	if approval.SessionRef != sid || approval.RequestedBy != "session:"+sid || approval.LaunchedBy != intent.Actor || approval.Action != sessionLaunchAction || approval.Status != "pending" {
		t.Fatalf("launch approval=%+v, want pending approval bound to session and launcher", approval)
	}
	if code, body := h.decide(t, h.adminToken, decision.ApprovalRef, "approve"); code != http.StatusOK {
		t.Fatalf("one administrator approving = %d %s", code, body)
	}
	intent.ApprovalRef = decision.ApprovalRef
	approved, err := gate.Authorize(t.Context(), model.TenantID(h.tenantA), intent)
	if err != nil || !approved.Allowed || !approved.RecordIO {
		t.Fatalf("approved=%+v %v", approved, err)
	}
}

// A change an approval policy classified is recorded by the engine's own proposer even where a
// service credential is configured: the class decides which policy governs the request, so no
// credential may say it. With no proposer to record it the request is refused, not opened as a
// change of no class.
func TestConfiguredApprovalBridgeRecordsAClassifiedChangeThroughTheEngine(t *testing.T) {
	h := newHarness(t)
	b := buildBridge(t, h, h.mintBoundToken(t, "editor"))
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	service, tenant := h.set.gov.EngineApprovals(), model.TenantID(h.tenantA)
	ask := func(change approvalcore.Change) (string, string, error) {
		ref, status, _, err := b.GateUnspentForChange(t.Context(), tenant, "gitpublish.push", "gitpublish.target", "target", "plan-"+change.Class, "Push a commit.", "user:asks", change)
		return ref, status, err
	}
	billing := approvalcore.Change{LaunchedBy: "user:launcher", Class: governance.ChangeClassSensitive, Paths: []string{"billing/charge.go"}}
	if ref, status, err := ask(billing); err == nil || ref != "" || status != "" {
		t.Fatalf("a classified change nothing can record = %q %q %v, want it refused", ref, status, err)
	}
	if waiting, _, err := service.List(t.Context(), tenant, "gitpublish.push", nbPending, ""); err != nil || len(waiting) != 0 {
		t.Fatalf("a refused request was opened all the same: %+v %v", waiting, err)
	}

	b.UseLocalProposer(service)
	ref, status, err := ask(billing)
	if err != nil || status != nbPending {
		t.Fatalf("a classified change = %q %q %v, want it waiting", ref, status, err)
	}
	got, err := service.Read(t.Context(), tenant, ref)
	if err != nil || got.ChangeClass != billing.Class || !slices.Equal(got.ChangePaths, billing.Paths) || got.LaunchedBy != billing.LaunchedBy || got.SessionRef != "" {
		t.Fatalf("the request = %+v %v, want the class, the paths and the launcher, and no session", got, err)
	}
	if again, _, err := ask(billing); err != nil || again != ref {
		t.Fatalf("the same change asked again = %q %v, want the request that waits, %q", again, err, ref)
	}
	// A change of no class is asked as before, by the credential.
	plain, status, err := ask(approvalcore.Change{})
	if err != nil || status != nbPending || plain == ref {
		t.Fatalf("a change of no class = %q %q %v, want a request of its own", plain, status, err)
	}
	if got, err := service.Read(t.Context(), tenant, plain); err != nil || got.ChangeClass != "" || got.LaunchedBy != "" {
		t.Fatalf("its request = %+v %v, want no class and no launcher", got, err)
	}
}

// A service credential cannot say which session or which person a request comes from. While
// nothing in the engine can record them the request is refused and nothing is opened: an
// approval that names nobody could be granted by the very person who asked for it.
func TestConfiguredApprovalBridgeOpensNoRequestItCannotAttribute(t *testing.T) {
	h := newHarness(t)
	b := buildBridge(t, h, h.mintBoundToken(t, auth.RoleEditor))
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	person, _ := h.createApprover(t, "asks@bridge.test")
	service, tenant, session := h.set.gov.EngineApprovals(), model.TenantID(h.tenantA), "osn_"+model.NewID().String()
	for name, tc := range map[string]struct {
		action string
		ctx    context.Context
		change approvalcore.Change
	}{
		"a person's":  {action: "bridge.test.person", ctx: governance.WithRequestPerson(t.Context(), model.ID(person))},
		"a session's": {action: "bridge.test.session", ctx: t.Context(), change: approvalcore.Change{SessionRef: session, LaunchedBy: "user:" + person}},
	} {
		action := tc.action
		ask := func() (string, string, error) {
			ref, status, _, err := b.GateUnspentForChange(tc.ctx, tenant, action, "bridge.target", "target", "plan", "Run it.", "user:"+person, tc.change)
			return ref, status, err
		}
		b.UseLocalProposer(nil)
		if ref, status, err := ask(); err == nil || ref != "" || status != "" {
			t.Fatalf("%s request nothing can record = %q %q %v, want it refused", name, ref, status, err)
		}
		if waiting, _, err := service.List(t.Context(), tenant, action, nbPending, ""); err != nil || len(waiting) != 0 {
			t.Fatalf("%s refused request was opened all the same: %+v %v", name, waiting, err)
		}
		b.UseLocalProposer(service)
		ref, status, err := ask()
		if err != nil || status != nbPending {
			t.Fatalf("%s request = %q %q %v, want it waiting", name, ref, status, err)
		}
		if got, err := service.Read(t.Context(), tenant, ref); err != nil || got.LaunchedBy != "user:"+person || got.SessionRef != tc.change.SessionRef {
			t.Fatalf("%s request = %+v %v, want its person and its session", name, got, err)
		}
	}
}

// An approval is reused only for what it was opened for. Beside its subject that is the session,
// who launched it, the class and the paths: one that differs in any of them is another request's,
// which is neither answered with it nor kept from its own by it. It holds from the memo, from the
// stored approvals and after a restart, for the engine's own proposer and a service credential.
func TestApprovalBridgeReusesOnlyTheApprovalOfTheSameChange(t *testing.T) {
	for _, configured := range []bool{false, true} {
		t.Run(map[bool]string{false: "in process", true: "with a service credential"}[configured], func(t *testing.T) {
			h := newHarness(t)
			h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
			token := h.mintBoundToken(t, auth.RoleEditor)
			_, approver := h.createApprover(t, "approver-same@bridge.test") // the credential is the administrator's
			start := func() *approvalBridge {
				if !configured {
					return localDefaultBridge(t, h, h.h)
				}
				b := buildBridge(t, h, token)
				b.UseLocalProposer(h.set.gov.EngineApprovals())
				return b
			}
			tenant := model.TenantID(h.tenantA)
			session, other := "osn_"+model.NewID().String(), "osn_"+model.NewID().String()
			charge, refund := []string{"billing/charge.go"}, []string{"billing/refund.go"}
			requests := []struct {
				name   string
				change approvalcore.Change
			}{
				{"names nothing", approvalcore.Change{}},
				{"a class", approvalcore.Change{LaunchedBy: "user:ana", Class: governance.ChangeClassSensitive, Paths: charge}},
				{"other paths", approvalcore.Change{LaunchedBy: "user:ana", Class: governance.ChangeClassSensitive, Paths: refund}},
				{"another class", approvalcore.Change{LaunchedBy: "user:ana", Class: governance.ChangeClassCode, Paths: charge}},
				{"another launcher", approvalcore.Change{LaunchedBy: "user:bea", Class: governance.ChangeClassSensitive, Paths: charge}},
				{"no launcher", approvalcore.Change{Class: governance.ChangeClassSensitive, Paths: charge}},
				{"a session", approvalcore.Change{SessionRef: session, LaunchedBy: "user:ana"}},
				{"another session", approvalcore.Change{SessionRef: other, LaunchedBy: "user:ana"}},
				{"a session another person launched", approvalcore.Change{SessionRef: session, LaunchedBy: "user:bea"}},
				{"a session with a class", approvalcore.Change{SessionRef: session, LaunchedBy: "user:ana", Class: governance.ChangeClassSensitive, Paths: charge}},
			}
			b := start()
			ask := func(change approvalcore.Change) (string, string) {
				t.Helper()
				ref, status, _, err := b.GateUnspentForChange(t.Context(), tenant, "gitpublish.push", "gitpublish.target", "target", "plan", "Push a commit.", "user:asks", change)
				if err != nil {
					t.Fatal(err)
				}
				return ref, status
			}
			own, opened := map[string]string{}, map[string]string{}
			for _, r := range requests {
				ref, status := ask(r.change)
				if status != nbPending || opened[ref] != "" {
					t.Fatalf("%s = %q %q, which %q opened: want a request of its own", r.name, ref, status, opened[ref])
				}
				own[r.name], opened[ref] = ref, r.name
			}
			for _, when := range []string{"asked again", "asked again after a restart"} {
				for _, r := range requests {
					if ref, status := ask(r.change); ref != own[r.name] || status != nbPending {
						t.Fatalf("%s, %s = %q %q, want the request it opened, %q", r.name, when, ref, status, own[r.name])
					}
				}
				b = start()
			}
			// One that is approved answers its own request and no other.
			if code, body := h.decide(t, approver, own["names nothing"], "approve"); code != http.StatusOK {
				t.Fatalf("approve = %d %s", code, body)
			}
			for _, r := range requests {
				want := nbPending
				if r.name == "names nothing" {
					want = nbApproved
				}
				if ref, status := ask(r.change); ref != own[r.name] || status != want {
					t.Fatalf("%s, with the first approved = %q %q, want %q %s", r.name, ref, status, own[r.name], want)
				}
			}
		})
	}
}

// A privileged launch waits on the request the engine opens for its session, which names who
// launched it. One somebody filed over the API with the same subject names nobody, and starts
// nothing once approved.
func TestSessionLaunchTakesNoApprovalFiledOverTheAPI(t *testing.T) {
	h := newHarness(t)
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	gate := &sessionLaunchGate{bridge: localDefaultBridge(t, h, h.h), log: discardLog()}
	intent := sessions.LaunchIntent{Action: sessions.LaunchActionCreate, Transport: sessions.TransportStreamJSON, PermissionMode: "default", WorkspaceClassified: true, WorkspaceReadWrite: true, WorkspaceRef: "test-folder", Actor: "user:initiator", ClaimSID: "osn_" + model.NewID().String()}
	var filed struct {
		ID string `json:"id"`
	}
	if code := h.reqInto("POST", "/v1/m/governance/approvals", h.mintBoundToken(t, auth.RoleEditor), h.tenantA, map[string]any{
		"action": sessionLaunchAction, "subject_kind": sessionLaunchSubjectKind,
		"subject_ref": approvalcore.EncodeSubjectRef(launchSubjectRef(intent), sessionLaunchPlanHash(intent)),
	}, &filed); code != http.StatusCreated || filed.ID == "" {
		t.Fatalf("file the request = %d", code)
	}
	_, approver := h.createApprover(t, "approver-launch@bridge.test") // whoever filed it cannot
	if code, body := h.decide(t, approver, filed.ID, "approve"); code != http.StatusOK {
		t.Fatalf("approve it = %d %s", code, body)
	}
	if got := h.getJSON(h.adminToken, h.tenantA, "/v1/m/governance/approvals/"+filed.ID); got["status"] != nbApproved {
		t.Fatalf("what was filed is %v, want it approved", got["status"])
	}
	decision, err := gate.Authorize(t.Context(), model.TenantID(h.tenantA), intent)
	if err != nil || decision.Allowed || decision.DeniedStatus != http.StatusAccepted || decision.ApprovalRef == "" || decision.ApprovalRef == filed.ID {
		t.Fatalf("the launch = %+v %v, want it waiting on a request of its own and not on %s", decision, err, filed.ID)
	}
}

// The approver read "governed actuation approval opened by the engine
// approval bridge. action=… plan=<64 hex> requested_by=…" and then "mode=default
// transport=stream-json workspace=<uuid>". A session launch's reason is now one sentence
// in words; the folder is on the queue row and the plan stays bound in subject_ref.
func TestSessionLaunchApprovalReadsAsOneSentence(t *testing.T) {
	h := newHarness(t)
	b := newApprovalBridge(approvalBridgeConfig{}, discardLog())
	b.LocalProposer = h.set.gov.EngineApprovals()
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	gate := &sessionLaunchGate{bridge: b, log: discardLog()}
	intent := sessions.LaunchIntent{Action: sessions.LaunchActionCreate, Transport: sessions.TransportStreamJSON, PermissionMode: "acceptEdits", WorkspaceClassified: true, WorkspaceReadWrite: true, WorkspaceRef: "01a10199-9a90-7d32-8319-63ef996eb14f", Actor: "user:initiator", ClaimSID: "osn_" + model.NewID().String(), AllowedTools: []string{"Read", "Edit"}}
	decision, err := gate.Authorize(context.Background(), model.TenantID(h.tenantA), intent)
	if err != nil || decision.ApprovalRef == "" {
		t.Fatalf("waiting=%+v %v", decision, err)
	}
	approval, err := b.LocalProposer.Read(context.Background(), model.TenantID(h.tenantA), decision.ApprovalRef)
	if err != nil {
		t.Fatal(err)
	}
	want := "A new session that writes to a classified folder: it edits files and asks before commands; tools Read, Edit."
	if approval.Reason != want || !strings.Contains(approval.SubjectRef, "#plan=") {
		t.Fatalf("reason = %q (subject %q), want %q with the plan still bound", approval.Reason, approval.SubjectRef, want)
	}
}

// A session another one starts outside its own folder waits for the person that session runs
// for, whatever credential launched it, and is recorded no more than any other. One that is a
// privileged launch besides stays that, to its approver, its record and its reason, which says
// both. Either approval starts that session once.
func TestAStartElsewhereAsksTheLaunchingPersonAndAPrivilegedOneTheApprover(t *testing.T) {
	h := newHarness(t)
	b := newApprovalBridge(approvalBridgeConfig{}, discardLog())
	b.LocalProposer = h.set.gov.EngineApprovals()
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	gate := &sessionLaunchGate{bridge: b, log: discardLog()}
	launcher, launching := h.person("launcher@elsewhere.example", auth.RoleEditor)
	tenant, person, actor := model.TenantID(h.tenantA), model.ID(launcher), "token:"+model.NewID().String()
	start := sessions.WithAgentStart(t.Context(), sessions.AgentStartGrant{Ask: sessions.AgentStartAsk{
		RunRef: "run-1", Title: "Fix\nthe build", Tool: "olivares_session_launch", Prompt: "Read it\nand sum it up",
	}})
	shows := governance.ApprovalReview{Tool: "olivares_session_launch", Text: "requested by session: Fix the build (run-1)\nfolder: /srv/reports\nprompt: Read it\nand sum it up"}
	for _, tc := range []struct {
		action, kind, launchedBy, reason string
		privileged                       bool
	}{
		{"session.start_elsewhere", "session.start", "user:" + person.String(), "A new session that another session starts in /srv/reports, outside its own folder: it edits files and asks before commands.", false},
		{"sessions.run.launch", "sessions.run", "user:" + person.String(), "A new session that writes to a classified folder, and that another session starts in /srv/reports, outside its own folder: it edits files and asks before commands.", true},
	} {
		t.Run(tc.action, func(t *testing.T) {
			intent := sessions.LaunchIntent{
				Action: sessions.LaunchActionCreate, RunRef: model.NewID().String(), Transport: sessions.TransportStreamJSON, PermissionMode: "acceptEdits",
				WorkspaceRef: model.NewID().String(), WorkspaceReadWrite: true, WorkspaceClassified: tc.privileged, StartedOutside: "/srv/reports",
				Actor: actor, LauncherPrincipal: auth.Principal{UserID: person}, ClaimSID: "osn_" + model.NewID().String(),
			}
			waiting, err := gate.Authorize(start, tenant, intent)
			if err != nil || waiting.Allowed || waiting.DeniedStatus != http.StatusAccepted || waiting.ApprovalRef == "" || waiting.Critical != tc.privileged || waiting.RecordIO != tc.privileged {
				t.Fatalf("waiting = %+v, %v; want it held for an approval, privileged %t", waiting, err, tc.privileged)
			}
			approval, err := b.LocalProposer.Read(t.Context(), tenant, waiting.ApprovalRef)
			if err != nil || approval.Action != tc.action || approval.SubjectKind != tc.kind || approval.LaunchedBy != tc.launchedBy || approval.SessionRef != intent.ClaimSID || approval.Reason != tc.reason || !reflect.DeepEqual(approval.Review, &shows) {
				t.Fatalf("the approval = %+v showing %+v, %v; want %+v showing %+v", approval, approval.Review, err, tc, shows)
			}
			if status, err := gate.ApprovalStatus(t.Context(), tenant, intent, waiting.ApprovalRef); err != nil || status != nbPending {
				t.Fatalf("its status = %q, %v; want pending", status, err)
			}
			decider := launching
			if tc.privileged {
				decider = h.adminToken
			}
			if code, body := h.decide(t, decider, waiting.ApprovalRef, "approve"); code != http.StatusOK {
				t.Fatalf("approve = %d %s", code, body)
			}
			if status, err := gate.ApprovalStatus(t.Context(), tenant, intent, waiting.ApprovalRef); err != nil || status != nbApproved {
				t.Fatalf("its status = %q, %v; want approved", status, err)
			}
			intent.ApprovalRef = waiting.ApprovalRef
			approved, err := gate.Authorize(t.Context(), tenant, intent)
			if err != nil || !approved.Allowed || approved.ApprovalRef != waiting.ApprovalRef || approved.Critical != tc.privileged || approved.RecordIO != tc.privileged {
				t.Fatalf("approved = %+v, %v; want it allowed on that approval, privileged %t", approved, err, tc.privileged)
			}
			if again, err := gate.Authorize(t.Context(), tenant, intent); err != nil || again.Allowed || !strings.Contains(again.Reason, "already consumed") {
				t.Fatalf("the same approval a second time = %+v, %v; want it refused as spent", again, err)
			}
		})
	}
}

// The approval shows the same on a server that opens it over the governance API.
func TestAnApprovalOpenedOverTheAPIShowsItsReview(t *testing.T) {
	h := newHarness(t)
	b := buildBridge(t, h, h.mintBoundToken(t, auth.RoleEditor))
	shows := governance.ApprovalReview{Tool: "olivares_session_launch", Text: "prompt: Read it\nand sum it up"}
	a, err := gateEffect(t.Context(), b, gatedEffect{
		Tenant: model.TenantID(h.tenantA), Action: governance.ActionSessionStartElsewhere, SubjectKind: governance.SubjectKindSessionStart, SubjectRef: "session:no-workspace",
		PlanHash: "plan", Reason: "A new session", RequestedBy: "user:initiator", Review: &shows,
	})
	if err != nil || a.Outcome != effectPending {
		t.Fatalf("the approval = %+v, %v; want it pending", a, err)
	}
	if approval, err := h.set.gov.EngineApprovals().Read(t.Context(), model.TenantID(h.tenantA), a.Ref); err != nil || !reflect.DeepEqual(approval.Review, &shows) {
		t.Fatalf("it shows %+v, %v; want %+v", approval.Review, err, shows)
	}
}

func TestProviderApprovalWaitsInExistingQueue(t *testing.T) {
	h := newHarness(t)
	b := newApprovalBridge(approvalBridgeConfig{}, discardLog())
	b.LocalProposer = h.set.gov.EngineApprovals()
	tenant := model.TenantID(h.tenantA)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	result := make(chan sessions.ProviderApprovalDecision, 1)
	errs := make(chan error, 1)
	request := sessions.ProviderApprovalRequest{Driver: "codex", RunRef: "osn_test", SessionRef: "osn_session_test", Principal: auth.Principal{SessionIdentity: "osn_session_test"}, TurnID: "turn-one", Method: "item/permissions/requestApproval", Kind: "permissions", Requested: []string{"fs:write:/project", "network:enabled"}}
	runHoldsSession(t, h.st, tenant, request.RunRef, request.SessionRef)
	go func() {
		decision, err := (providerApprovalAdapter{bridge: b}).Approve(ctx, tenant, request)
		result <- decision
		errs <- err
	}()
	var ref string
	for ref == "" && ctx.Err() == nil {
		items, _, err := b.LocalProposer.List(ctx, tenant, "sessions.provider.approval", nbPending, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(items) > 0 {
			ref = items[0].ID
			if items[0].RequestedBy != "session:"+request.SessionRef {
				t.Fatal("agent proposal is attributed to the launching human")
			}
			if items[0].SessionRef != request.SessionRef {
				t.Fatal("approval omits the session principal reference")
			}
			if !strings.Contains(items[0].Reason, "fs:write:/project") || !strings.Contains(items[0].Reason, "network:enabled") {
				t.Fatal("human question omits the requested authority")
			}
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if ref == "" {
		t.Fatal("provider permission did not enter the human queue")
	}
	select {
	case <-result:
		t.Fatal("provider was answered before a human decided")
	default:
	}
	if code, body := h.decide(t, h.adminToken, ref, "approve"); code != http.StatusOK {
		t.Fatalf("approve=%d %s", code, body)
	}
	select {
	case decision := <-result:
		if err := <-errs; err != nil || !decision.Allow || decision.SessionScope || len(decision.Granted) != 2 {
			t.Fatalf("decision=%+v err=%v", decision, err)
		}
	case <-ctx.Done():
		t.Fatal("approved provider permission was not answered")
	}
}

// The answer to a provider's question holds for the folder as it was when the question was asked.
func TestProviderApprovalHoldsForTheFolderItWasAskedIn(t *testing.T) {
	for _, change := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed=%t", change), func(t *testing.T) {
			h := newHarness(t)
			b := newApprovalBridge(approvalBridgeConfig{}, discardLog())
			b.LocalProposer = h.set.gov.EngineApprovals()
			tenant := model.TenantID(h.tenantA)
			folder := t.TempDir()
			script := filepath.Join(folder, "build.sh")
			if err := os.WriteFile(script, []byte("echo one\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			runHoldsSession(t, h.st, tenant, "osn_folder", "osn_session_folder")
			ctx, cancel := context.WithTimeout(t.Context(), testHangBound)
			defer cancel()
			type outcome struct {
				decision sessions.ProviderApprovalDecision
				err      error
			}
			answered := make(chan outcome, 1)
			go func() {
				decision, err := (providerApprovalAdapter{bridge: b}).Approve(ctx, tenant, sessions.ProviderApprovalRequest{
					Driver: "codex", RunRef: "osn_folder", SessionRef: "osn_session_folder",
					Principal: auth.Principal{SessionIdentity: "osn_session_folder"}, TurnID: "turn-one",
					Method: "item/commandExecution/requestApproval", Kind: "command_execution",
					CommandLine: "./build.sh", FactsComplete: true, WorkspaceDir: folder,
				})
				answered <- outcome{decision, err}
			}()
			var ref string
			for ref == "" {
				items, _, err := b.LocalProposer.List(ctx, tenant, "sessions.provider.approval", nbPending, "")
				if err != nil {
					t.Fatal(err)
				}
				if len(items) > 0 {
					ref = items[0].ID
					break
				}
				select {
				case got := <-answered:
					t.Fatalf("answered before a person decided: %+v", got)
				case <-time.After(10 * time.Millisecond):
				}
			}
			if change {
				if err := os.WriteFile(script, []byte("echo another\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if code, body := h.decide(t, h.adminToken, ref, "approve"); code != http.StatusOK {
				t.Fatalf("approve=%d %s", code, body)
			}
			got := <-answered
			if got.err != nil || got.decision.Allow == change {
				t.Fatalf("decision = %+v, error = %v", got.decision, got.err)
			}
			if change && !strings.Contains(got.decision.Reason, "Nothing ran; ask again.") {
				t.Fatalf("the refusal does not say what to do: %q", got.decision.Reason)
			}
		})
	}
}

func TestEngineApprovalServiceRequestWaitDecideSharesRESTQueue(t *testing.T) {
	h := newHarness(t)
	tenant := model.TenantID(h.tenantA)
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	h.set.gov.UseApprovalAuthority(h.authr, auth.NewAuthorizer(nil))
	service := h.set.gov.EngineApprovals()
	human, err := h.authr.Authenticate(context.Background(), h.adminToken)
	if err != nil {
		t.Fatal(err)
	}
	// The current session authority carries the launcher's user as its ceiling,
	// but the proposal must name the agent session, so that human can decide.
	proposer := human
	proposer.SessionIdentity = "osn_service_session"
	approval, err := service.Request(context.Background(), tenant, proposer, governance.ApprovalRequest{Action: "sessions.provider.approval", SessionRef: proposer.SessionIdentity, SubjectKind: "session_run", SubjectRef: "owned-run", Reason: "curl https://user:examplepass@host/path token=secretvalue"})
	if err != nil {
		t.Fatal(err)
	}
	if approval.RequestedBy != "session:"+proposer.SessionIdentity || strings.Contains(approval.Reason, "examplepass") || strings.Contains(approval.Reason, "secretvalue") {
		t.Fatalf("proposal=%+v", approval)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	observed := make(chan governance.Approval, 1)
	waitError := make(chan error, 1)
	go func() { out, err := service.Wait(ctx, tenant, approval.ID); observed <- out; waitError <- err }()
	out, err := service.Decide(ctx, tenant, human, approval.ID, governance.ApprovalDecisionRequest{Decision: "approve"})
	if err != nil || out.Status != "approved" || out.ApproveCount != 1 {
		t.Fatalf("decision=%+v err=%v", out, err)
	}
	select {
	case seen := <-observed:
		if err := <-waitError; err != nil || seen.Status != "approved" {
			t.Fatalf("wait=%+v err=%v", seen, err)
		}
	case <-ctx.Done():
		t.Fatal("service wait did not observe the human decision")
	}
	if got := h.getJSON(h.adminToken, h.tenantA, "/v1/m/governance/approvals/"+approval.ID); got["status"] != "approved" {
		t.Fatal("REST did not see the service decision")
	}
	if _, err := service.Decide(ctx, tenant, human, approval.ID, governance.ApprovalDecisionRequest{Decision: "approve"}); err == nil {
		t.Fatal("terminal approval accepted a second decision")
	}
	pending, err := service.Request(ctx, tenant, proposer, governance.ApprovalRequest{Action: "sessions.provider.approval", SessionRef: proposer.SessionIdentity, SubjectRef: "second-run"})
	if err != nil {
		t.Fatal(err)
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	if _, err := service.Wait(stopped, tenant, pending.ID); err == nil {
		t.Fatal("canceled wait survived its caller")
	}
	if _, err := service.Request(ctx, tenant, human, governance.ApprovalRequest{Action: "sessions.provider.approval"}); err == nil {
		t.Fatal("human became the engine proposer")
	}
}

type approvalKindPolicy struct{}

func (approvalKindPolicy) Evaluate(ctx context.Context, req auth.Request) (auth.Decision, error) {
	return auth.Decision{Allow: req.Resource.Kind != "approval", Reason: "approval decisions forbidden"}, nil
}
func TestEngineApprovalDecisionUsesRESTPolicyQuestion(t *testing.T) {
	h := newHarness(t)
	tenant := model.TenantID(h.tenantA)
	service := h.set.gov.EngineApprovals()
	principal, err := h.authr.Authenticate(context.Background(), h.adminToken)
	if err != nil {
		t.Fatal(err)
	}
	proposer := principal
	proposer.SessionIdentity = "osn_policy_session"
	approval, err := service.Request(context.Background(), tenant, proposer, governance.ApprovalRequest{Action: "sessions.provider.approval", SessionRef: proposer.SessionIdentity})
	if err != nil {
		t.Fatal(err)
	}
	h.set.gov.UseApprovalAuthority(h.authr, auth.NewAuthorizer(approvalKindPolicy{}))
	if _, err := service.Decide(context.Background(), tenant, principal, approval.ID, governance.ApprovalDecisionRequest{Decision: "approve"}); err == nil {
		t.Fatal("in-process decision bypassed the REST approval forbid")
	}
	out, err := service.Read(context.Background(), tenant, approval.ID)
	if err != nil || out.Status != "pending" || out.ApproveCount != 0 {
		t.Fatalf("denied decision changed queue: %+v %v", out, err)
	}
}
