// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	ctxpolicy "github.com/olivaresai/olivares/modules/schema/knowledge"
	"github.com/olivaresai/olivares/modules/sessions"
)

// sessiongov_test.go exercises the cmd-side governance adapters that wire an
// operated session through the existing controls: the budget/HITL/PEP LaunchGate, the
// kill-switch StopGate, and the ledger-anchored I/O Recorder.

// --- fakes ------------------------------------------------------------------

type fakeBudget struct {
	chk coreadmission.BudgetCheck
	err error
}

func (f fakeBudget) CheckBudget(context.Context, model.TenantID, coreadmission.SpendDims) (coreadmission.BudgetCheck, error) {
	return f.chk, f.err
}

func (f fakeBudget) CheckSpendLimit(context.Context, model.TenantID, string, []string) (coreadmission.SpendLimitCheck, error) {
	return coreadmission.SpendLimitCheck{Allowed: true}, nil
}

func (f fakeBudget) Reserve(_ context.Context, _ model.TenantID, req coreadmission.AdmissionRequest) (coreadmission.Reservation, error) {
	return fakeAdmissionReserve(f.chk, f.err, req)
}

func (f fakeBudget) Commit(context.Context, model.TenantID, string, int64) error { return nil }
func (f fakeBudget) Release(context.Context, model.TenantID, string) error       { return nil }

type fakeSessionContextPolicy struct {
	pol   ctxpolicy.EffectivePolicy
	err   error
	calls int
	last  ctxpolicy.ContextPolicyQuery
}

func (f *fakeSessionContextPolicy) HasContextPolicies(context.Context, model.TenantID) (bool, error) {
	return true, nil
}

func (f *fakeSessionContextPolicy) Apply(_ context.Context, _ model.TenantID, q ctxpolicy.ContextPolicyQuery) (ctxpolicy.EffectivePolicy, error) {
	f.calls++
	f.last = q
	return f.pol, f.err
}

type fakeOpener struct {
	status string
	err    error
	calls  int
	// consume* back the single-use spend. The zero value grants (granted=true,
	// no replay, no error), so a fake reporting nbApproved still allows — tests that
	// need a replay/deny set these explicitly.
	consumeReplay bool
	consumeErr    error
	consumeCalls  int
}

func (f *fakeOpener) GateOnceForSession(_ context.Context, _ model.TenantID, _, _, _, _, _, _, _ string) (string, string, string, error) {
	f.calls++
	return "appr-1", f.status, "ph", f.err
}

func (f *fakeOpener) GateUnspentForSession(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef, planHash, reason, requestedBy, sessionRef string) (string, string, string, error) {
	return f.GateOnceForSession(ctx, tenant, action, subjectKind, subjectRef, planHash, reason, requestedBy, sessionRef)
}

func (f *fakeOpener) StatusScoped(_ context.Context, _ model.TenantID, _, _, _, _, _ string) (string, string, error) {
	f.calls++
	return f.status, "ph", f.err
}

func (f *fakeOpener) ConsumeApproval(_ context.Context, _ model.TenantID, _, _, _ string) (bool, bool, error) {
	f.consumeCalls++
	if f.consumeErr != nil {
		return false, false, f.consumeErr
	}
	if f.consumeReplay {
		return false, true, nil
	}
	return true, false, nil
}

type fakeKillSwitch struct {
	st  governance.StopState
	err error
}

func (f fakeKillSwitch) KillSwitchState(context.Context, model.TenantID) (governance.StopState, error) {
	return f.st, f.err
}

// --- LaunchGate: budget ------------------------------------------------------

// holdEdition makes the route gate this build binds answer as a license of edition does, for
// the rest of the test.
func holdEdition(t *testing.T, edition string) {
	t.Helper()
	saved := thisEdition.routeGate
	thisEdition.routeGate = func(method, pattern string) error { return api.EditionRouteRefusal(edition, method, pattern) }
	t.Cleanup(func() { thisEdition.routeGate = saved })
}

// The limits the server sets per person are Olivares AI Engineer's and bind
// where FinOps does not run: on an Engineer server the launch gate asks admission, which refuses
// a person at their limit. Below Engineer, with FinOps off, nothing is in force and nothing is
// asked.
func TestSessionLaunchGate_AsksAdmissionForPersonLimitsWithoutFinops(t *testing.T) {
	g := &sessionLaunchGate{
		fin:    fakeBudget{chk: coreadmission.BudgetCheck{Allowed: false, Action: "block"}},
		active: func(m string) bool { return m != "finops" },
		log:    slog.Default(),
	}
	intent := sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "default", Actor: "user:ana", RunRef: "run-1"}
	holdEdition(t, license.EditionEngineer)
	if dec, err := g.Authorize(context.Background(), "t1", intent); err != nil || dec.Allowed || dec.DeniedStatus != http.StatusPaymentRequired {
		t.Fatalf("Engineer launch of a person at their limit = %+v, %v; want refused with 402", dec, err)
	}
	holdEdition(t, license.EditionCommunity)
	if dec, err := g.Authorize(context.Background(), "t1", intent); err != nil || !dec.Allowed {
		t.Fatalf("Community launch with FinOps off = %+v, %v; want started, no limit in force", dec, err)
	}
}

// A turn of an open session gets the budget's answer a launch would get now, asked for the
// person the session is of and the groups they are in; where nothing is in force nothing is
// asked, and a person or a ledger that cannot be read follows the gate's posture.
func TestSessionTurnGate_AsksTheBudgetsForThePersonOfTheSession(t *testing.T) {
	holdEdition(t, license.EditionEngineer)
	ctx := context.Background()
	turn := sessions.TurnIntent{RunRef: "run-1", SessionRef: "osn_1", ProviderRef: "claude", Launcher: model.NewID(), AgentRef: "agent-1", Model: "opus", WorkspaceRef: "ws-1"}
	budget := &spyProberBudget{hasTargets: true, fakeBudget: fakeBudget{chk: coreadmission.BudgetCheck{Allowed: false, Action: "block"}}}
	var groupsErr error
	accountActive := true
	g := &sessionLaunchGate{fin: budget, active: func(m string) bool { return m != "finops" }, log: slog.Default(),
		groupsOf: func(_ context.Context, _ model.TenantID, user model.ID) ([]string, bool, error) {
			if user != turn.Launcher {
				t.Fatalf("groups asked of %s; want the session's person", user)
			}
			return []string{"g2", "g1"}, accountActive, groupsErr
		}}
	if dec, err := g.authorizeTurn(ctx, "t1", turn); err != nil || dec.Allowed || dec.DeniedStatus != http.StatusPaymentRequired {
		t.Fatalf("turn at the limit = %+v, %v; want refused with 402", dec, err)
	}
	got := budget.reserveReqs[0]
	if got.ActorRef != "user:"+turn.Launcher.String() || !slices.Equal(got.Groups, []string{"g1", "g2"}) || got.Dims.AgentRef != "agent-1" ||
		got.Dims.SessionRef != "osn_1" || got.Dims.ProviderRef != "claude" || got.Dims.ModelRef != "opus" || got.Dims.WorkspaceRef != "ws-1" || got.EstimateMicroUSD != engineGateNoEstimate {
		t.Fatalf("the turn was asked as %+v; want the session, its person, groups, agent, provider, model and workspace, and no amount held", got)
	}
	budget.chk = coreadmission.BudgetCheck{Allowed: false, Action: "throttle"}
	if dec, _ := g.authorizeTurn(ctx, "t1", turn); dec.Allowed || dec.DeniedStatus != http.StatusTooManyRequests {
		t.Fatalf("turn under a throttle = %+v; want refused with 429", dec)
	}

	groupsErr, g.budgetPosture = errors.New("unreadable"), availabilityFailClosed
	if dec, _ := g.authorizeTurn(ctx, "t1", turn); dec.Allowed || dec.DeniedStatus != http.StatusServiceUnavailable {
		t.Fatalf("turn of a person who cannot be read, fail-closed = %+v; want refused with 503", dec)
	}
	g.budgetPosture = availabilityFailOpen
	if dec, _ := g.authorizeTurn(ctx, "t1", turn); !dec.Allowed {
		t.Fatalf("turn of a person who cannot be read, fail-open = %+v; want taken", dec)
	}

	groupsErr, accountActive, budget.reserveReqs = nil, false, nil
	for _, posture := range []availabilityPosture{availabilityFailClosed, availabilityFailOpen} {
		g.budgetPosture = posture
		if dec, err := g.authorizeTurn(ctx, "t1", turn); err != nil || dec.Allowed || !strings.Contains(dec.Reason, "no longer has an active account") || len(budget.reserveReqs) != 0 {
			t.Fatalf("turn of a person whose account ended, %s = %+v, %v after %d reserves; want refused for it before any", posture, dec, err, len(budget.reserveReqs))
		}
	}

	budget.hasTargets, budget.reserveReqs = false, nil
	if dec, _ := g.authorizeTurn(ctx, "t1", turn); !dec.Allowed || len(budget.reserveReqs) != 0 {
		t.Fatalf("turn with no limit anywhere = %+v after %d reserves; want taken without one", dec, len(budget.reserveReqs))
	}
	budget.hasTargets = true
	holdEdition(t, license.EditionCommunity)
	if dec, _ := g.authorizeTurn(ctx, "t1", turn); !dec.Allowed || len(budget.reserveReqs) != 0 {
		t.Fatalf("turn in Community = %+v after %d reserves; want taken, no limit in force", dec, len(budget.reserveReqs))
	}
}

func TestSessionLaunchGate_BudgetDeniesWithStatus(t *testing.T) {
	cases := []struct {
		action     string
		wantStatus int
	}{
		{"block", 402},
		{"throttle", 429},
	}
	for _, tc := range cases {
		g := &sessionLaunchGate{fin: fakeBudget{chk: coreadmission.BudgetCheck{Allowed: false, Action: tc.action}}, log: slog.Default()}
		dec, err := g.Authorize(context.Background(), "t1", sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "default"})
		if err != nil {
			t.Fatalf("Authorize(%s): %v", tc.action, err)
		}
		if dec.Allowed {
			t.Fatalf("%s: budget over cap must deny the launch", tc.action)
		}
		if dec.DeniedStatus != tc.wantStatus {
			t.Fatalf("%s: want status %d, got %d", tc.action, tc.wantStatus, dec.DeniedStatus)
		}
		if bytes.Contains([]byte(dec.Reason), []byte("$")) {
			t.Fatalf("%s: deny reason must be money-free, got %q", tc.action, dec.Reason)
		}
	}
}

func TestSessionLaunchGate_BudgetFailsOpen(t *testing.T) {
	g := &sessionLaunchGate{fin: fakeBudget{err: errors.New("finops down")}, budgetPosture: availabilityFailOpen, log: slog.Default()}
	dec, err := g.Authorize(context.Background(), "t1", sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "default"})
	if err != nil || !dec.Allowed {
		t.Fatalf("a FinOps read error must fail OPEN (allow), got allowed=%v err=%v", dec.Allowed, err)
	}
}

// --- LaunchGate: CRITICAL determination + HITL -------------------------------

func TestIsCriticalLaunch(t *testing.T) {
	cases := []struct {
		name string
		in   sessions.LaunchIntent
		want bool
	}{
		// "full" is an administrator's own decision (checked at create/resume), not CRITICAL.
		{"bypass", sessions.LaunchIntent{PermissionMode: "bypassPermissions"}, false},
		{"dontAsk", sessions.LaunchIntent{PermissionMode: "dontAsk"}, true},
		// Auto is the tool's own reviewed automatic mode, chosen from the same picker as the
		// others. A critical launch always opens a human approval, so classing it so makes
		// every Auto session wait for one (measured on the built binary: waiting_approval).
		// The hook policy, the kill switch and the audit apply to it as to every mode.
		{"auto", sessions.LaunchIntent{PermissionMode: "auto"}, false},
		// A built-in template's allowlist confines a dontAsk launch: not privileged.
		{"dontAsk under a built-in allowlist", sessions.LaunchIntent{PermissionMode: "dontAsk", TemplateRef: "tpl", TemplateBuiltin: true, AllowedTools: []string{"Read", "Bash"}}, false},
		{"dontAsk under a custom template", sessions.LaunchIntent{PermissionMode: "dontAsk", TemplateRef: "tpl", AllowedTools: []string{"Read", "Bash"}}, true},
		{"dontAsk under a built-in template with no allowlist", sessions.LaunchIntent{PermissionMode: "dontAsk", TemplateRef: "tpl", TemplateBuiltin: true}, true},
		{"bypass under a built-in template", sessions.LaunchIntent{PermissionMode: "bypassPermissions", TemplateBuiltin: true, AllowedTools: []string{"Read"}}, false},
		{"classified-rw", sessions.LaunchIntent{PermissionMode: "default", WorkspaceClassified: true, WorkspaceReadWrite: true}, true},
		{"classified-ro", sessions.LaunchIntent{PermissionMode: "default", WorkspaceClassified: true, WorkspaceReadWrite: false}, false},
		{"plain", sessions.LaunchIntent{PermissionMode: "default"}, false},
		{"unclassified-rw", sessions.LaunchIntent{PermissionMode: "acceptEdits", WorkspaceReadWrite: true}, false},
	}
	for _, tc := range cases {
		if got, _ := isCriticalLaunch(tc.in); got != tc.want {
			t.Errorf("%s: isCriticalLaunch=%v want %v", tc.name, got, tc.want)
		}
	}
}

func TestSessionLaunchGate_CriticalHITL(t *testing.T) {
	critical := sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "dontAsk", Actor: "user:u1"}

	// Pending approval ⇒ the launch is DENIED (with the ref) until approved out-of-band.
	op := &fakeOpener{status: nbPending}
	g := &sessionLaunchGate{bridge: op, log: slog.Default()}
	dec, _ := g.Authorize(context.Background(), "t1", critical)
	if dec.Allowed {
		t.Fatal("a pending approval must deny a CRITICAL launch")
	}
	if op.calls != 1 {
		t.Fatalf("the HITL bridge should be consulted once, got %d", op.calls)
	}

	// Approved ⇒ allowed, and the run is recorded (privileged ⇒ RecordIO).
	g2 := &sessionLaunchGate{bridge: &fakeOpener{status: nbApproved}, log: slog.Default()}
	dec2, _ := g2.Authorize(context.Background(), "t1", critical)
	if !dec2.Allowed {
		t.Fatal("an approved CRITICAL launch must be allowed")
	}
	if !dec2.RecordIO {
		t.Fatal("a CRITICAL/privileged launch must be flagged for I/O recording")
	}

	// Rejected/other ⇒ denied.
	g3 := &sessionLaunchGate{bridge: &fakeOpener{status: nbRejected}, log: slog.Default()}
	if dec3, _ := g3.Authorize(context.Background(), "t1", critical); dec3.Allowed {
		t.Fatal("a rejected approval must deny the launch")
	}
}

// TestSessionLaunchGate_CriticalApprovalIsSingleUse pins-FIX §F4: a human approval of
// a CRITICAL launch authorizes ONE launch, not a 24h-reusable pass —
// the same replay root as the tool-call PEP on a MORE privileged surface. The gate SPENDS
// the approval single-use; a launch reusing an already-consumed grant is denied would-replay;
// break-glass is NOT double-consumed (the engine recorded its one-shot use at grant time).
// RED before the fix (nbApproved allowed without any consume), GREEN after.
func TestSessionLaunchGate_CriticalApprovalIsSingleUse(t *testing.T) {
	critical := sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "dontAsk", Actor: "user:u1"}

	// Approved: the launch proceeds and SPENDS the approval exactly once.
	op := &fakeOpener{status: nbApproved}
	g := &sessionLaunchGate{bridge: op, log: slog.Default()}
	if dec, _ := g.Authorize(context.Background(), "t1", critical); !dec.Allowed {
		t.Fatal("an approved privileged launch must be allowed on first use")
	}
	if op.consumeCalls != 1 {
		t.Fatalf("a privileged launch must SPEND the approval single-use, got %d consume calls", op.consumeCalls)
	}

	// Replay: the approval was already consumed ⇒ the launch is denied would-replay.
	opReplay := &fakeOpener{status: nbApproved, consumeReplay: true}
	g2 := &sessionLaunchGate{bridge: opReplay, log: slog.Default()}
	if dec, _ := g2.Authorize(context.Background(), "t1", critical); dec.Allowed {
		t.Fatal("a privileged launch reusing an already-consumed approval must be denied (would-replay)")
	}

	// Break-glass: allowed, but NOT double-consumed (the engine already recorded the use).
	opBG := &fakeOpener{status: nbBreakGlass}
	g3 := &sessionLaunchGate{bridge: opBG, log: slog.Default()}
	if dec, _ := g3.Authorize(context.Background(), "t1", critical); !dec.Allowed {
		t.Fatal("a break-glass privileged launch must be allowed")
	}
	if opBG.consumeCalls != 0 {
		t.Fatalf("break-glass must NOT double-consume the approval, got %d consume calls", opBG.consumeCalls)
	}
}

func TestSessionLaunchGate_CriticalDenyClosed(t *testing.T) {
	critical := sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "dontAsk"}

	// No HITL bridge ⇒ a CRITICAL launch is denied (deny-closed).
	g := &sessionLaunchGate{bridge: nil, log: slog.Default()}
	if dec, _ := g.Authorize(context.Background(), "t1", critical); dec.Allowed {
		t.Fatal("a CRITICAL launch with no HITL bridge must be denied (deny-closed)")
	}
}

// TestSessionLaunchGate_CriticalLaunchIsFlaggedForRecording pins the gate's half of
// "a privileged session is recorded": every way a CRITICAL launch goes on (approved,
// break-glass) or waits (pending approval) carries RecordIO, and a plain launch is not
// forced. The other half, the recorder wired with the gate, is
// TestComposedEngineRecordsAFlaggedRun.
func TestSessionLaunchGate_CriticalLaunchIsFlaggedForRecording(t *testing.T) {
	critical := sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "dontAsk", Actor: "user:u1"}
	for _, status := range []string{nbApproved, nbBreakGlass, nbPending} {
		t.Run(status, func(t *testing.T) {
			g := &sessionLaunchGate{bridge: &fakeOpener{status: status}, log: slog.Default()}
			dec, err := g.Authorize(context.Background(), "t1", critical)
			if err != nil {
				t.Fatal(err)
			}
			if status == nbPending {
				if dec.Allowed || dec.DeniedStatus != http.StatusAccepted || dec.ApprovalRef == "" {
					t.Fatalf("a pending CRITICAL launch must wait for its approval (202), got %+v", dec)
				}
			} else if !dec.Allowed {
				t.Fatalf("an approved or break-glass CRITICAL launch must go on, got %+v", dec)
			}
			if !dec.RecordIO || !dec.Critical {
				t.Fatalf("a CRITICAL launch must be flagged critical and for I/O recording, got %+v", dec)
			}
		})
	}
	plain := &sessionLaunchGate{log: slog.Default()}
	dec, err := plain.Authorize(context.Background(), "t1", sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "default"})
	if err != nil || !dec.Allowed || dec.RecordIO {
		t.Fatalf("a plain launch is allowed and not forced to record: %+v %v", dec, err)
	}
}

// --- LaunchGate: non-critical allow + PEP env --------------------------------

func TestSessionLaunchGate_AllowsWithPEPEnv(t *testing.T) {
	prov := &sessionPEPProvisioner{url: "http://127.0.0.1:8447/", mint: func(context.Context, model.TenantID, string) (string, error) {
		return "bearer-xyz", nil
	}}
	g := &sessionLaunchGate{pep: prov, log: slog.Default()}
	dec, err := g.Authorize(context.Background(), "t1", sessions.LaunchIntent{
		Transport: sessions.TransportStreamJSON, PermissionMode: "default", AgentRef: "agent:a1",
	})
	if err != nil || !dec.Allowed {
		t.Fatalf("a non-critical launch must be allowed, got allowed=%v err=%v", dec.Allowed, err)
	}
	if dec.RecordIO {
		t.Fatal("a non-critical, non-opted-in launch must not be flagged for recording")
	}
	want := map[string]string{
		envHookPEPURL:    "http://127.0.0.1:8447/",
		envHookPEPTenant: "t1",
		envHookPEPAgent:  "agent:a1",
		envHookPEPToken:  "bearer-xyz",
	}
	got := map[string]string{}
	for _, e := range dec.InjectEnv {
		got[e.Name] = e.Value
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("injected PEP env %s = %q, want %q", k, got[k], v)
		}
	}

	// Opt-in recording on a non-critical run.
	dec2, _ := g.Authorize(context.Background(), "t1", sessions.LaunchIntent{
		Transport: sessions.TransportStreamJSON, PermissionMode: "default", RecordRequested: true,
	})
	if !dec2.RecordIO {
		t.Fatal("RecordRequested must flag a non-critical run for recording")
	}
}

func TestSessionLaunchGate_ContextPolicyInjectsAndSummarizes(t *testing.T) {
	cp := &fakeSessionContextPolicy{pol: ctxpolicy.EffectivePolicy{
		MaxContextTokens: 2048,
		Strategy:         "summarize",
		WinningScope:     "agent:agent:a1",
	}}
	g := &sessionLaunchGate{contextPolicy: cp, log: slog.Default()}
	dec, err := g.Authorize(context.Background(), "t1", sessions.LaunchIntent{
		Transport: sessions.TransportStreamJSON, PermissionMode: "default",
		AgentRef: "agent:a1", WorkspaceRef: "workspace:w1", Model: "claude-opus-4-8",
	})
	if err != nil || !dec.Allowed {
		t.Fatalf("context-allowed launch must be allowed, got allowed=%v err=%v", dec.Allowed, err)
	}
	got := map[string]string{}
	for _, e := range dec.InjectEnv {
		got[e.Name] = e.Value
	}
	if got[envContextMaxTokens] != "2048" {
		t.Fatalf("%s = %q, want 2048", envContextMaxTokens, got[envContextMaxTokens])
	}
	if got[envContextStrategy] != "summarize" {
		t.Fatalf("%s = %q, want summarize", envContextStrategy, got[envContextStrategy])
	}
	wantSummary := "ctx max=2048 strategy=summarize scope=agent:agent:a1"
	if dec.ContextPolicySummary != wantSummary {
		t.Fatalf("ContextPolicySummary = %q, want %q", dec.ContextPolicySummary, wantSummary)
	}
	if cp.calls != 1 {
		t.Fatalf("context policy resolver calls = %d, want 1", cp.calls)
	}
	if cp.last.AgentRef != "agent:a1" || cp.last.WorkspaceRef != "workspace:w1" || cp.last.Model != "claude-opus-4-8" {
		t.Fatalf("context policy query = %+v, want agent/workspace/model refs", cp.last)
	}
	if cp.last.Principal.UserID != "" || cp.last.SessionRef != "" || cp.last.KBRef != "" {
		t.Fatalf("launch-time context policy query must not infer unavailable scopes, got %+v", cp.last)
	}
}

func TestSessionLaunchGate_ContextPolicyDenyBlocksLaunch(t *testing.T) {
	cp := &fakeSessionContextPolicy{pol: ctxpolicy.EffectivePolicy{Deny: true}}
	g := &sessionLaunchGate{contextPolicy: cp, log: slog.Default()}
	dec, err := g.Authorize(context.Background(), "t1", sessions.LaunchIntent{
		Transport: sessions.TransportStreamJSON, PermissionMode: "default", AgentRef: "agent:a1",
	})
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if dec.Allowed {
		t.Fatal("a denying context policy must block the launch")
	}
	if dec.DeniedStatus != http.StatusForbidden {
		t.Fatalf("DeniedStatus = %d, want %d", dec.DeniedStatus, http.StatusForbidden)
	}
	if dec.Reason != "context policy forbids this agent" {
		t.Fatalf("Reason = %q", dec.Reason)
	}
}

func TestSessionLaunchGate_ContextPolicyFailsOpen(t *testing.T) {
	cp := &fakeSessionContextPolicy{err: errors.New("knowledge unavailable")}
	g := &sessionLaunchGate{contextPolicy: cp, contextPosture: availabilityFailOpen, log: slog.Default()}
	dec, err := g.Authorize(context.Background(), "t1", sessions.LaunchIntent{
		Transport: sessions.TransportStreamJSON, PermissionMode: "default", AgentRef: "agent:a1",
	})
	if err != nil || !dec.Allowed {
		t.Fatalf("a context-policy read error must fail OPEN, got allowed=%v err=%v", dec.Allowed, err)
	}
	for _, e := range dec.InjectEnv {
		if e.Name == envContextMaxTokens || e.Name == envContextStrategy {
			t.Fatalf("context env must not be injected after resolver error, got %+v", dec.InjectEnv)
		}
	}
	if dec.ContextPolicySummary != "" {
		t.Fatalf("ContextPolicySummary after resolver error = %q, want empty", dec.ContextPolicySummary)
	}
}

// --- StopGate ----------------------------------------------------------------

func TestSessionStopGate(t *testing.T) {
	_, st, tenant := newSessionsStore(t)
	rec := newStopDenyRecorder(st, slog.Default())

	// Estate stop ⇒ stopped (records deny evidence).
	g := sessionStopGate{guard: fakeKillSwitch{st: governance.StopState{EstateStopped: true, EstateStopID: model.NewID()}}, rec: rec}
	dec, err := g.Check(context.Background(), tenant, sessions.StopDims{RunRef: "run-1", AgentRef: "agent:a1"})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !dec.Stopped {
		t.Fatal("an estate stop must stop the launch")
	}

	// Not stopped ⇒ allowed.
	g2 := sessionStopGate{guard: fakeKillSwitch{}, rec: rec}
	if dec2, _ := g2.Check(context.Background(), tenant, sessions.StopDims{}); dec2.Stopped {
		t.Fatal("no stop state must allow the launch")
	}

	// A9 row 9.2: a stop scoped to a person, a group, a provider or a node stops the
	// sessions of that subject, names its scope, and leaves every other session running.
	person, group, provider, node := model.NewID(), model.NewID(), model.NewID(), model.NewID()
	scoped := sessionStopGate{guard: fakeKillSwitch{st: governance.StopState{
		PersonRefs: map[string]model.ID{"acct-marta": person}, GroupRefs: map[string]model.ID{"grp-compras": group},
		ProviderRefs: map[string]model.ID{"codex": provider}, NodeRefs: map[string]model.ID{"node-7": node},
	}}, rec: rec}
	for _, c := range []struct {
		dims  sessions.StopDims
		id    model.ID
		scope string
	}{
		{sessions.StopDims{RunRef: "r1", OwnerRef: "acct-marta", ProviderRefs: []string{"claude"}}, person, "person"},
		{sessions.StopDims{RunRef: "r2", OwnerRef: "acct-luis", GroupRefs: []string{"grp-compras"}}, group, "group"},
		{sessions.StopDims{RunRef: "r3", OwnerRef: "acct-luis", ProviderRefs: []string{"codex"}}, provider, "provider"},
		{sessions.StopDims{RunRef: "r4", OwnerRef: "acct-luis", NodeRef: "node-7"}, node, "node"},
	} {
		dec, err := scoped.Check(context.Background(), tenant, c.dims)
		if err != nil || !dec.Stopped || dec.StopRef != c.id.String() || dec.Scope != c.scope {
			t.Fatalf("%+v: decision %+v err %v, want the %s stop", c.dims, dec, err, c.scope)
		}
	}
	if dec, _ := scoped.Check(context.Background(), tenant, sessions.StopDims{RunRef: "r5", OwnerRef: "acct-luis",
		GroupRefs: []string{"grp-legal"}, ProviderRefs: []string{"claude"}, NodeRef: "node-1"}); dec.Stopped {
		t.Fatal("a session no scoped stop names must launch")
	}

	// State read error ⇒ error returned (the module fails CLOSED on it).
	g3 := sessionStopGate{guard: fakeKillSwitch{err: errors.New("state unreadable")}, rec: rec}
	if _, err := g3.Check(context.Background(), tenant, sessions.StopDims{}); err == nil {
		t.Fatal("an unreadable stop state must return an error (deny-closed at the module)")
	}
}

// --- I/O recorder: ledger anchoring + verify --------------------------------

func TestSessionIORecorder_VerifyChain(t *testing.T) {
	_, st, tenant := newSessionsStore(t)
	ctx := context.Background()
	rec := newSessionIORecorder(st, slog.Default())
	const runRef = "run-rec-1"

	// Feed enough frames to cross a periodic anchor (64) plus a tail batch.
	const n = 70
	frames := make([]sessions.RecordedFrame, n)
	for i := 0; i < n; i++ {
		stream := streamStdoutT(i)
		data := []byte("frame-" + itoa(i))
		frames[i] = sessions.RecordedFrame{Seq: int64(i + 1), Stream: stream, Data: data}
		if err := rec.Record(ctx, tenant, runRef, frames[i]); err != nil {
			t.Fatalf("Record %d: %v", i, err)
		}
	}
	if err := rec.Finalize(ctx, tenant, runRef); err != nil {
		t.Fatalf("Finalize: %v", err)
	}

	// Recompute the expected chain tip from the SAME frames (an auditor holding the I/O
	// can prove it is the exact, unaltered stream).
	expected := make([]byte, sha256.Size)
	for _, f := range frames {
		sha := sha256.Sum256(f.Data)
		expected = sessionIOFrameHash(expected, runRef, f.Seq, f.Stream, int64(len(f.Data)), sha[:])
	}

	// WalkCanonical the ledger: collect the run's I/O anchors, assert the sealed anchor's
	// PayloadHash equals the recomputed tip and its canonical meta carries the run + seal.
	var sealedHash []byte
	var sealedMeta string
	anchors := 0
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		cw, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("audit log does not expose WalkCanonical")
		}
		return cw.WalkCanonical(ctx, 0, func(ev model.AuditEvent, metaCanonical string, _ []byte) error {
			if ev.Action != sessionIOAction || ev.TargetID != model.ID(runRef) {
				return nil
			}
			anchors++
			if bytes.Contains([]byte(metaCanonical), []byte("\"sealed\"")) {
				sealedHash = ev.PayloadHash
				sealedMeta = metaCanonical
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("WalkCanonical: %v", err)
	}
	if anchors < 2 {
		t.Fatalf("expected at least a periodic + a seal anchor, got %d", anchors)
	}
	if sealedHash == nil {
		t.Fatal("no sealed I/O anchor found")
	}
	if !bytes.Equal(sealedHash, expected) {
		t.Fatalf("sealed anchor PayloadHash does not match the recomputed I/O chain tip\n got %x\nwant %x", sealedHash, expected)
	}
	if !bytes.Contains([]byte(sealedMeta), []byte(runRef)) {
		t.Fatalf("sealed anchor meta missing run_ref: %s", sealedMeta)
	}

	// The ledger chain itself verifies intact (hash/link/seq/sig).
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		rep, err := sc.Audit().Verify(ctx, 0)
		if err != nil {
			return err
		}
		if !rep.OK {
			t.Fatalf("ledger Verify reported a break at seq %d: %s", rep.BreakAt, rep.Reason)
		}
		return nil
	}); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

// TestSessionIORecorder_BoundaryAndInjectivity covers the exact-multiple-of-64 seal
// boundary (an empty tail batch must NOT emit a phantom from_seq=0/to_seq=stale anchor)
// and the hash chain's sensitivity to frame order/content (tamper-evidence).
func TestSessionIORecorder_BoundaryAndInjectivity(t *testing.T) {
	_, st, tenant := newSessionsStore(t)
	ctx := context.Background()
	rec := newSessionIORecorder(st, slog.Default())
	const runRef = "run-boundary"

	// Exactly two full periodic batches (128 = 2*64): Finalize lands on a boundary with
	// an EMPTY tail batch.
	const n = 2 * sessionIOAnchorEvery
	expected := make([]byte, sha256.Size)
	for i := 0; i < n; i++ {
		f := sessions.RecordedFrame{Seq: int64(i + 1), Stream: streamStdoutT(i), Data: []byte("f" + itoa(i))}
		if err := rec.Record(ctx, tenant, runRef, f); err != nil {
			t.Fatalf("Record %d: %v", i, err)
		}
		sha := sha256.Sum256(f.Data)
		expected = sessionIOFrameHash(expected, runRef, f.Seq, f.Stream, int64(len(f.Data)), sha[:])
	}
	if err := rec.Finalize(ctx, tenant, runRef); err != nil {
		t.Fatalf("Finalize: %v", err)
	}

	var sealedHash []byte
	var sealedMeta string
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		cw := sc.Audit().(store.CanonicalWalker)
		return cw.WalkCanonical(ctx, 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != sessionIOAction || ev.TargetID != model.ID(runRef) {
				return nil
			}
			// No anchor may claim from_seq=0 (the phantom-seal bug): an empty seal omits
			// the range entirely; a real batch starts at from_seq>=1.
			if bytes.Contains([]byte(meta), []byte("\"from_seq\":0")) {
				t.Fatalf("phantom anchor with from_seq=0: %s", meta)
			}
			if bytes.Contains([]byte(meta), []byte("\"sealed\"")) {
				sealedHash = ev.PayloadHash
				sealedMeta = meta
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("WalkCanonical: %v", err)
	}
	if sealedHash == nil {
		t.Fatal("the end-of-recording seal anchor must always be emitted, even on a batch boundary")
	}
	if !bytes.Equal(sealedHash, expected) {
		t.Fatalf("seal PayloadHash must commit the full chain tip\n got %x\nwant %x", sealedHash, expected)
	}
	// The empty seal reports frames=0 and total_frames=n, with no stale range.
	if !bytes.Contains([]byte(sealedMeta), []byte("\"frames\":0")) || bytes.Contains([]byte(sealedMeta), []byte("\"to_seq\"")) {
		t.Fatalf("empty seal must report frames=0 and omit to_seq, got %s", sealedMeta)
	}

	// Injectivity / tamper-evidence: swapping two frames' content yields a different tip.
	tampered := make([]byte, sha256.Size)
	for i := 0; i < n; i++ {
		data := []byte("f" + itoa(i))
		switch i {
		case 10: // swap the content of frame 10 with frame 11's
			data = []byte("f" + itoa(11))
		case 11:
			data = []byte("f" + itoa(10))
		}
		sha := sha256.Sum256(data)
		tampered = sessionIOFrameHash(tampered, runRef, int64(i+1), streamStdoutT(i), int64(len(data)), sha[:])
	}
	if bytes.Equal(tampered, expected) {
		t.Fatal("a reordered/altered I/O stream must produce a different chain tip (tamper-evidence)")
	}

	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		rep, err := sc.Audit().Verify(ctx, 0)
		if err == nil && !rep.OK {
			t.Fatalf("ledger Verify break at %d: %s", rep.BreakAt, rep.Reason)
		}
		return err
	}); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

// --- managed-settings render -------------------------------------------------

func TestManagedSettingsRender(t *testing.T) {
	cmd := newAgentManagedSettingsCmd()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"--pep-command", "olivares claude-hook"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("render: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("render output is not JSON: %v\n%s", err, buf.String())
	}
	if doc["allowManagedHooksOnly"] != true {
		t.Fatal("rendered managed-settings must retain the published managed-only hook posture")
	}
	if !bytes.Contains(buf.Bytes(), []byte("PreToolUse")) || !bytes.Contains(buf.Bytes(), []byte("olivares claude-hook")) {
		t.Fatalf("rendered managed-settings must carry the PreToolUse PEP hook command:\n%s", buf.String())
	}
}

// small helpers (avoid extra imports).
func streamStdoutT(i int) string {
	if i%2 == 0 {
		return "stdout"
	}
	return "stderr"
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

func TestSessionLaunchPlanBindsProviderToolSurface(t *testing.T) {
	original := sessions.LaunchIntent{Action: sessions.LaunchActionCreate, Actor: "user:original", ToolSurfaceDeclared: true, ToolSurface: []string{"Read"}}
	widened := original
	widened.ToolSurface = []string{"Read", "Bash"}
	if sessionLaunchPlanHash(original) == sessionLaunchPlanHash(widened) {
		t.Fatal("provider tool widening must invalidate the original approval")
	}
	undeclared := original
	undeclared.ToolSurfaceDeclared = false
	if sessionLaunchPlanHash(original) == sessionLaunchPlanHash(undeclared) {
		t.Fatal("unrestricted tools must differ from an explicit tool list")
	}
}

// --- LaunchGate: B2 conditional budget admission ------------------------------

// spyProberBudget adds the optional HasAdmissionTargets capability to fakeBudget
// and counts the calls, so the gate's conditional reserve is observable.
type spyProberBudget struct {
	fakeBudget
	hasTargets  bool
	probeErr    error
	probeCalls  int
	reserveReqs []coreadmission.AdmissionRequest
}

func (s *spyProberBudget) HasAdmissionTargets(context.Context, model.TenantID) (bool, error) {
	s.probeCalls++
	return s.hasTargets, s.probeErr
}

func (s *spyProberBudget) Reserve(ctx context.Context, tenant model.TenantID, req coreadmission.AdmissionRequest) (coreadmission.Reservation, error) {
	s.reserveReqs = append(s.reserveReqs, req)
	return s.fakeBudget.Reserve(ctx, tenant, req)
}

// CUTS B2: with no admission target the gate asks the probe once and never
// reserves — zero finops writes at launch.
func TestSessionLaunchGate_NoAdmissionTargetsSkipsReserve(t *testing.T) {
	spy := &spyProberBudget{fakeBudget: fakeBudget{chk: coreadmission.BudgetCheck{Allowed: true}}, hasTargets: false}
	g := &sessionLaunchGate{fin: spy, log: slog.Default()}
	dec, err := g.Authorize(context.Background(), "t1", sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "default"})
	if err != nil || !dec.Allowed {
		t.Fatalf("a targetless tenant must launch, got allowed=%v err=%v", dec.Allowed, err)
	}
	if spy.probeCalls != 1 {
		t.Fatalf("probe calls = %d, want 1", spy.probeCalls)
	}
	if len(spy.reserveReqs) != 0 {
		t.Fatalf("Reserve called %d times with no admission target — the launch paid the full admission for nothing", len(spy.reserveReqs))
	}
}

// CUTS B2: with one admission target the gate reserves exactly as before — the
// decision is byte-equal to the unconditional path.
func TestSessionLaunchGate_WithTargetsDecisionIsByteEqual(t *testing.T) {
	intent := sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "default", AgentRef: "agent:a1"}
	baseline := &sessionLaunchGate{fin: fakeBudget{chk: coreadmission.BudgetCheck{Allowed: true}}, log: slog.Default()}
	wantDec, err := baseline.Authorize(context.Background(), "t1", intent)
	if err != nil {
		t.Fatalf("baseline Authorize: %v", err)
	}
	spy := &spyProberBudget{fakeBudget: fakeBudget{chk: coreadmission.BudgetCheck{Allowed: true}}, hasTargets: true}
	gotDec, err := (&sessionLaunchGate{fin: spy, log: slog.Default()}).Authorize(context.Background(), "t1", intent)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if len(spy.reserveReqs) != 1 {
		t.Fatalf("with a target the reserve runs exactly once, got %d", len(spy.reserveReqs))
	}
	wantJSON, _ := json.Marshal(wantDec)
	gotJSON, _ := json.Marshal(gotDec)
	if !bytes.Equal(wantJSON, gotJSON) {
		t.Fatalf("the conditional path changed the decision:\n unconditional: %s\n conditional:   %s", wantJSON, gotJSON)
	}
}

// CUTS B2: a probe that cannot answer is not a skip — the gate falls through to
// Reserve, which owns the unreachable postures.
func TestSessionLaunchGate_ProbeErrorKeepsReserve(t *testing.T) {
	spy := &spyProberBudget{fakeBudget: fakeBudget{chk: coreadmission.BudgetCheck{Allowed: true}}, probeErr: errors.New("ledger down")}
	g := &sessionLaunchGate{fin: spy, log: slog.Default()}
	dec, err := g.Authorize(context.Background(), "t1", sessions.LaunchIntent{Transport: sessions.TransportStreamJSON, PermissionMode: "default"})
	if err != nil || !dec.Allowed {
		t.Fatalf("probe error must keep today's behavior (reserve then allow), got allowed=%v err=%v", dec.Allowed, err)
	}
	if len(spy.reserveReqs) != 1 {
		t.Fatalf("a probe error must fall through to Reserve, got %d calls", len(spy.reserveReqs))
	}
}

// The approval receipt says every mode in an approver's words, auto included: a
// read-write mount of a classified workspace is critical in any mode, and "permission
// mode auto" tells the approver nothing.
func TestDescribeLaunchSaysEveryModeInWords(t *testing.T) {
	for _, mode := range []string{"default", "acceptEdits", "plan", "dontAsk", "auto", "bypassPermissions"} {
		if got := describeLaunch(sessions.LaunchIntent{PermissionMode: mode}); strings.Contains(got, "permission mode") {
			t.Errorf("%s reads %q, want it in words", mode, got)
		}
	}
}

// The approval of a start in another folder shows all of a usual prompt. One too long for it is
// cut, which the text says before it, and no part of a secret in it shows. Another launch, and
// one no session asked for, show nothing.
func TestStartReviewShowsThePromptAndSaysWhenItIsCut(t *testing.T) {
	asks := func(prompt string) context.Context {
		return sessions.WithAgentStart(t.Context(), sessions.AgentStartGrant{Ask: sessions.AgentStartAsk{RunRef: "run-1", Tool: "olivares_session_launch", Prompt: prompt}})
	}
	elsewhere := sessions.LaunchIntent{StartedOutside: "/srv/reports"}
	const who = "requested by session: untitled (run-1)\nfolder: /srv/reports\n"

	usual := strings.Repeat("ø\n", startPromptShown/3)
	if got := startReview(asks(usual), elsewhere); got == nil || got.Tool != "olivares_session_launch" || got.Text != who+"prompt: "+usual {
		t.Errorf("a prompt of %d bytes is not shown whole", len(usual))
	}
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	long := strings.Repeat("ø", startPromptShown/2-4) + " " + secret + " " + usual
	got := startReview(asks(long), elsewhere)
	if got == nil || !strings.HasPrefix(got.Text, who+"prompt (its first part; all of it is in the new session's queue): ø") || len(got.Text) > startPromptShown+1024 || !utf8.ValidString(got.Text) || strings.Contains(got.Text, "ghp_") {
		t.Errorf("a prompt of %d bytes with a secret where it is cut shows %+v", len(long), got)
	}
	if got := startReview(asks("Read it"), sessions.LaunchIntent{}); got != nil {
		t.Errorf("a start in the session's own folder shows %+v", got)
	}
	if got := startReview(t.Context(), elsewhere); got != nil {
		t.Errorf("a launch no session asked for shows %+v", got)
	}
}
