// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/model"
	ctxpolicy "github.com/olivaresai/olivares/modules/schema/knowledge"
	"github.com/olivaresai/olivares/modules/sessions"
)

type switchBearerProcess struct {
	output      chan sessions.OutputFrame
	done        chan struct{}
	once        sync.Once
	answering   sync.Mutex
	refuseModel *atomic.Bool
}

func (p *switchBearerProcess) Send(ctx context.Context, line []byte) error {
	if answer := claudeConfirmation(line); answer != nil {
		p.emit(answer)
		return ctx.Err()
	}
	var req struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype string `json:"subtype"`
			Model   string `json:"model"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &req) == nil && req.Type == "control_request" && req.Request.Subtype == "set_model" {
		if p.refuseModel != nil && p.refuseModel.Load() {
			p.emit([]byte(`{"type":"control_response","response":{"subtype":"error","request_id":"` + req.RequestID + `","error":"model unavailable"}}`))
		} else {
			p.emit([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"` + req.RequestID + `"}}`))
		}
	}
	return ctx.Err()
}

func (p *switchBearerProcess) emit(data []byte) {
	p.answering.Lock()
	defer p.answering.Unlock()
	select {
	case <-p.done:
	default:
		p.output <- sessions.OutputFrame{Stream: "stdout", Data: data}
	}
}

func (p *switchBearerProcess) Output() <-chan sessions.OutputFrame { return p.output }
func (p *switchBearerProcess) Wait() (int, error)                  { <-p.done; return 0, nil }
func (p *switchBearerProcess) Stop(context.Context) error {
	p.once.Do(func() {
		p.answering.Lock()
		defer p.answering.Unlock()
		close(p.output)
		close(p.done)
	})
	return nil
}
func (p *switchBearerProcess) PID() int { return 0 }

type switchBearerRunner struct {
	mu          sync.Mutex
	bearer      string
	refuseModel atomic.Bool
}

func (r *switchBearerRunner) Launch(_ context.Context, spec sessions.LaunchSpec) (sessions.Process, error) {
	for _, kv := range spec.Env {
		if kv.Name == envHookPEPToken && kv.Value != "" {
			r.mu.Lock()
			r.bearer = kv.Value
			r.mu.Unlock()
		}
	}
	p := &switchBearerProcess{
		output:      make(chan sessions.OutputFrame, 8),
		done:        make(chan struct{}),
		refuseModel: &r.refuseModel,
	}
	p.output <- sessions.OutputFrame{Stream: "stdout", Data: []byte(`{"type":"system","subtype":"init","session_id":"switch-bearer-sid"}`)}
	return p, nil
}

func (r *switchBearerRunner) capturedBearer() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bearer
}

// TestSessionGovLiveHotSwitchKeepsActiveSessionBearer verifies with the REAL composed
// sessionLaunchGate and real auth.SessionCredentials issuer that:
//   - a dry_run switch never revokes the running session's bearer,
//   - a succeeding live_hot model switch keeps the session's ORIGINAL bearer authenticating,
//   - a mid-wire failing live_hot model switch also keeps the ORIGINAL bearer authenticating,
//   - an active estate kill-switch still refuses live_hot switches.
func TestSessionGovLiveHotSwitchKeepsActiveSessionBearer(t *testing.T) {
	h := newHarness(t)
	m := h.set.sessions
	runner := &switchBearerRunner{}
	sessions.WithRunner(runner)(m)
	m.UseExecutionEnvironmentRef("switch-bearer-test")
	credentials := newSessionHookCredentials(h.authr, h.st, m, h.set.gov)
	if err := credentials.bindEndpoint("127.0.0.1:8447"); err != nil {
		t.Fatal(err)
	}
	rec := newStopDenyRecorder(h.st, nil)
	wireSessionGovernance(h.set, h.st, rec, nil, func(string) string { return "" }, nil, credentials.provisioner())

	var profile struct {
		Ref string `json:"profile_ref"`
	}
	if code := h.reqInto(http.MethodPost, "/v1/m/sessions/provider-profiles", h.adminToken, h.tenantA, map[string]any{
		"driver": "claude", "auth_source": "provider_account_home",
		"config_home": t.TempDir(), "user_home": t.TempDir(),
	}, &profile); code != http.StatusCreated {
		t.Fatalf("create profile=%d", code)
	}
	shareProfile(t, h.st, model.TenantID(h.tenantA), profile.Ref)

	var run struct {
		Ref string `json:"run_ref"`
	}
	code := h.reqInto(http.MethodPost, "/v1/m/sessions/runs", h.adminToken, h.tenantA, map[string]any{
		"transport": "stream-json", "permission_mode": "plan", "isolation": "native", "provider_profile_ref": profile.Ref,
	}, &run)
	if code != http.StatusCreated || run.Ref == "" {
		t.Fatalf("launch=%d ref=%q", code, run.Ref)
	}
	t.Cleanup(func() { h.req(http.MethodPost, "/v1/m/sessions/runs/"+run.Ref+"/stop", h.adminToken, h.tenantA, nil) })

	origToken := runner.capturedBearer()
	if origToken == "" {
		t.Fatal("expected launch to provision OLIVARES_HOOK_PEP_TOKEN")
	}
	ctx := context.Background()
	if _, err := credentials.Authenticate(ctx, origToken); err != nil {
		t.Fatalf("original session bearer failed before switch: %v", err)
	}

	// 1. dry_run live_hot switch keeps the original bearer valid.
	dryCode, dryRaw := h.req(http.MethodPost, "/v1/m/sessions/runs/"+run.Ref+"/switch", h.adminToken, h.tenantA, map[string]any{
		"model": "opus", "dry_run": true,
	})
	if dryCode != http.StatusOK || !strings.Contains(string(dryRaw), `"allowed":true`) {
		t.Fatalf("dry_run switch=%d %s", dryCode, dryRaw)
	}
	if _, err := credentials.Authenticate(ctx, origToken); err != nil {
		t.Fatalf("original bearer failed after dry_run: %v", err)
	}

	// 2. Succeeding live_hot model switch must NOT revoke the running session's bearer.
	swCode, swRaw := h.req(http.MethodPost, "/v1/m/sessions/runs/"+run.Ref+"/switch", h.adminToken, h.tenantA, map[string]any{
		"model": "opus",
	})
	if swCode != http.StatusOK || !strings.Contains(string(swRaw), `"mode_applied":"live_hot"`) {
		t.Fatalf("live_hot switch=%d %s", swCode, swRaw)
	}
	if _, err := credentials.Authenticate(ctx, origToken); err != nil {
		t.Fatalf("original bearer was revoked by succeeding live_hot switch: %v", err)
	}

	// 3. Failing mid-wire live_hot model switch must ALSO keep the original bearer valid.
	runner.refuseModel.Store(true)
	failCode, failRaw := h.req(http.MethodPost, "/v1/m/sessions/runs/"+run.Ref+"/switch", h.adminToken, h.tenantA, map[string]any{
		"model": "sonnet",
	})
	if failCode != http.StatusConflict {
		t.Fatalf("refused live_hot switch=%d %s, want 409", failCode, failRaw)
	}
	if _, err := credentials.Authenticate(ctx, origToken); err != nil {
		t.Fatalf("original bearer was revoked by failing live_hot switch: %v", err)
	}

	// 4. An engaged kill-switch still refuses live_hot switches.
	engageEstateStop(t, h)
	runner.refuseModel.Store(false)
	stopCode, stopRaw := h.req(http.MethodPost, "/v1/m/sessions/runs/"+run.Ref+"/switch", h.adminToken, h.tenantA, map[string]any{
		"model": "sonnet",
	})
	if stopCode != http.StatusForbidden || !strings.Contains(string(stopRaw), "emergency stop active") {
		t.Fatalf("live_hot switch under active kill-switch=%d %s, want 403", stopCode, stopRaw)
	}
}

type spyDryRunBudget struct {
	chk             coreadmission.BudgetCheck
	spendLimit      coreadmission.SpendLimitCheck
	err             error
	checkCalls      int
	spendLimitCalls int
	reserveCalls    int
}

func (s *spyDryRunBudget) CheckBudget(context.Context, model.TenantID, coreadmission.SpendDims) (coreadmission.BudgetCheck, error) {
	s.checkCalls++
	return s.chk, s.err
}

func (s *spyDryRunBudget) CheckSpendLimit(context.Context, model.TenantID, string, []string) (coreadmission.SpendLimitCheck, error) {
	s.spendLimitCalls++
	return s.spendLimit, s.err
}

func (s *spyDryRunBudget) Reserve(_ context.Context, _ model.TenantID, req coreadmission.AdmissionRequest) (coreadmission.Reservation, error) {
	s.reserveCalls++
	return fakeAdmissionReserve(s.chk, s.err, req)
}

func (s *spyDryRunBudget) Commit(context.Context, model.TenantID, string, int64) error { return nil }
func (s *spyDryRunBudget) Release(context.Context, model.TenantID, string) error       { return nil }

// TestSessionLaunchGate_DryRunAndKeepLiveBearerAvoidSideEffects verifies:
//   - DryRun checks CheckBudget / CheckSpendLimit read-only (zero Reserve calls), detects
//     CRITICAL launches without calling the HITL bridge (zero approvals opened/spent), skips
//     PEP minting, and still runs context policy on the target model.
//   - KeepLiveBearer skips PEP minting while still enforcing budget, approval, and context policy.
func TestSessionLaunchGate_DryRunAndKeepLiveBearerAvoidSideEffects(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("t-switch-dry")

	// 1. DryRun on a CRITICAL launch: zero Reserve, zero bridge calls, zero PEP mints, returns 202.
	budget := &spyDryRunBudget{
		chk:        coreadmission.BudgetCheck{Allowed: true},
		spendLimit: coreadmission.SpendLimitCheck{Allowed: true},
	}
	opener := &fakeOpener{status: nbPending}
	mintCalls := 0
	pep := &sessionPEPProvisioner{
		url: "http://127.0.0.1:8447/",
		mintLaunch: func(context.Context, model.TenantID, sessions.LaunchIntent) (string, error) {
			mintCalls++
			return "olvsess_should_not_mint", nil
		},
	}
	cp := &fakeSessionContextPolicy{pol: ctxpolicy.EffectivePolicy{MaxContextTokens: 8192, Strategy: "compact"}}
	g := &sessionLaunchGate{
		fin:           budget,
		bridge:        opener,
		pep:           pep,
		contextPolicy: cp,
		log:           slog.Default(),
	}
	critDry, err := g.Authorize(ctx, tenant, sessions.LaunchIntent{
		Action:         sessions.LaunchActionResume,
		RunRef:         "run-dry-1",
		PermissionMode: "dontAsk",
		Model:          "claude-opus-5-5",
		Actor:          "user:u1",
		DryRun:         true,
		KeepLiveBearer: true,
	})
	if err != nil || critDry.Allowed || critDry.DeniedStatus != http.StatusAccepted || !critDry.Critical {
		t.Fatalf("critical dry_run = %+v, err=%v; want Allowed=false 202 Critical=true", critDry, err)
	}
	if budget.reserveCalls != 0 || budget.checkCalls != 1 || budget.spendLimitCalls != 1 {
		t.Fatalf("dry_run budget calls: reserve=%d check=%d spendLimit=%d, want 0/1/1", budget.reserveCalls, budget.checkCalls, budget.spendLimitCalls)
	}
	if opener.calls != 0 || opener.consumeCalls != 0 {
		t.Fatalf("dry_run touched HITL bridge: calls=%d consume=%d, want 0/0", opener.calls, opener.consumeCalls)
	}
	if mintCalls != 0 {
		t.Fatalf("dry_run minted %d bearers, want 0", mintCalls)
	}

	// 2. DryRun on a non-critical launch with denying context policy refuses 403 without writing.
	cp.pol = ctxpolicy.EffectivePolicy{Deny: true}
	denyDry, err := g.Authorize(ctx, tenant, sessions.LaunchIntent{
		Action:         sessions.LaunchActionResume,
		RunRef:         "run-dry-2",
		PermissionMode: "default",
		Model:          "forbidden-ctx-model",
		Actor:          "user:u1",
		DryRun:         true,
		KeepLiveBearer: true,
	})
	if err != nil || denyDry.Allowed || denyDry.DeniedStatus != http.StatusForbidden {
		t.Fatalf("context-denied dry_run = %+v, err=%v; want 403", denyDry, err)
	}
	if budget.reserveCalls != 0 || mintCalls != 0 || cp.last.Model != "forbidden-ctx-model" {
		t.Fatalf("unexpected dry_run side effects: reserve=%d mint=%d ctxModel=%q", budget.reserveCalls, mintCalls, cp.last.Model)
	}

	// 3. DryRun on a blown spend limit refuses 402 without writing Reserve.
	cp.pol = ctxpolicy.EffectivePolicy{}
	budget.spendLimit = coreadmission.SpendLimitCheck{Allowed: false}
	limDry, err := g.Authorize(ctx, tenant, sessions.LaunchIntent{
		Action:         sessions.LaunchActionResume,
		RunRef:         "run-dry-3",
		PermissionMode: "default",
		Model:          "claude-opus-5-5",
		Actor:          "user:u1",
		DryRun:         true,
	})
	if err != nil || limDry.Allowed || limDry.DeniedStatus != http.StatusPaymentRequired || budget.reserveCalls != 0 {
		t.Fatalf("spend-limit dry_run = %+v, err=%v reserve=%d; want 402 with 0 reserves", limDry, err, budget.reserveCalls)
	}

	// 4. KeepLiveBearer (real live_hot execution) runs Reserve + context policy and skips Mint.
	budget.spendLimit = coreadmission.SpendLimitCheck{Allowed: true}
	liveDec, err := g.Authorize(ctx, tenant, sessions.LaunchIntent{
		Action:         sessions.LaunchActionResume,
		RunRef:         "run-live-1",
		PermissionMode: "default",
		Model:          "claude-opus-5-5",
		Actor:          "user:u1",
		KeepLiveBearer: true,
	})
	if err != nil || !liveDec.Allowed {
		t.Fatalf("KeepLiveBearer Authorize = %+v, err=%v; want Allowed=true", liveDec, err)
	}
	if budget.reserveCalls != 1 || mintCalls != 0 || len(liveDec.InjectEnv) != 2 {
		t.Fatalf("KeepLiveBearer side effects: reserve=%d mint=%d injectEnv=%+v, want 1/0/context-only", budget.reserveCalls, mintCalls, liveDec.InjectEnv)
	}
	for _, ev := range liveDec.InjectEnv {
		if ev.Name == envHookPEPToken {
			t.Fatalf("KeepLiveBearer unexpectedly injected PEP token %+v", ev)
		}
	}
}
