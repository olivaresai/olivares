// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

type unavailableInterruptHistory struct {
	armed atomic.Bool
	calls atomic.Int32
	wait  bool
}

func (h *unavailableInterruptHistory) RecordAuthorization(ctx context.Context, _ auth.AuthorizationRecord) error {
	if !h.armed.Load() {
		return nil
	}
	h.calls.Add(1)
	if h.wait {
		<-ctx.Done()
		return ctx.Err()
	}
	return errors.New("history storage unavailable")
}

// Exercise the actual authenticated route; a history failure must not alter the
// decision or prevent the provider control request from reaching the live turn.
func TestStopEndsTheTurnWhenItsHistoryCannotBeKept(t *testing.T) {
	for _, wait := range []bool{false, true} {
		name := "write_fails"
		if wait {
			name = "write_waits_for_retention_deadline"
		}
		t.Run(name, func(t *testing.T) {
			history := &unavailableInterruptHistory{wait: wait}
			fr := &fakeRunner{initSID: "interrupt-history"}
			m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
			h := newHarness(t, m, func(o *api.Options) { o.AuthorizationRecorder = history })
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "interrupt-history")
			principal, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
			if err != nil {
				t.Fatal(err)
			}
			dto, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{
				Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: principal.Actor(), ActorKind: principal.ActorKind(),
			})
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, "provider ready", func() bool { d, _ := m.getRun(t.Context(), tenant, dto.RunRef); return d.ClaudeSessionID != "" })
			claudeProtocolStub(t, fr.lastProc(), "success")
			history.armed.Store(true)
			start := time.Now()
			r := h.do("POST", "/v1/m/sessions/runs/"+dto.RunRef+"/interrupt", admin, tenantHdr(tenant))
			t.Logf("interrupt status=%d duration=%s history_attempts=%d body=%s", r.code, time.Since(start), history.calls.Load(), r.raw)
			if history.calls.Load() == 0 {
				t.Fatal("history fault was not exercised")
			}
			if r.code != http.StatusOK || r.body["state"] != stateIdle {
				t.Fatalf("Stop did not end the turn: %d %s", r.code, r.raw)
			}
		})
	}
}

// Reloading the page cancels its HTTP request. Hold the operation lock until
// the authenticated interrupt is waiting, then disconnect that requester.
func TestStopEndsTheTurnWhenRequesterLeavesDuringOperationWait(t *testing.T) {
	fr := &fakeRunner{initSID: "interrupt-disconnect"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "interrupt-disconnect")
	principal, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	dto, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: principal.Actor(), ActorKind: principal.ActorKind(),
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "provider ready", func() bool { d, _ := m.getRun(t.Context(), tenant, dto.RunRef); return d.ClaudeSessionID != "" })
	key := liveKey(tenant, dto.RunRef)
	release, err := m.rt.lockRunContext(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequest("POST", "/v1/m/sessions/runs/"+dto.RunRef+"/interrupt", nil).WithContext(ctx)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+admin)
	req.Header.Set("X-Olivares-Tenant", tenant.String())
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); h.srv.Handler().ServeHTTP(response, req) }()
	waitOpRefs(t, m.rt, key, 2)
	claudeProtocolStub(t, fr.lastProc(), "success")
	cancel()
	release()
	select {
	case <-done:
	case <-time.After(testHangBound):
		t.Fatal("canceled interrupt did not return")
	}
	got, err := m.getRun(t.Context(), tenant, dto.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	p := fr.lastProc()
	p.mu.Lock()
	frames := len(p.sent)
	p.mu.Unlock()
	t.Logf("interrupt status=%d state=%s provider_frames=%d body=%s", response.Code, got.State, frames, response.Body.String())
	if response.Code != http.StatusOK || got.State != stateIdle || frames == 0 {
		t.Fatalf("Stop was abandoned when the requester left: status=%d state=%s", response.Code, got.State)
	}
}

func TestStopReportsItsServerDeadlineAndFailedStage(t *testing.T) {
	for _, stage := range []string{"operation_lock", "call_cancellation", "confirmation"} {
		t.Run(stage, func(t *testing.T) {
			old := interruptTimeout
			interruptTimeout = time.Second
			t.Cleanup(func() { interruptTimeout = old })
			fr := &fakeRunner{initSID: "interrupt-deadline"}
			m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
			h := newHarness(t, m)
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "interrupt-deadline")
			principal, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
			if err != nil {
				t.Fatal(err)
			}
			dto, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{
				Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: principal.Actor(), ActorKind: principal.ActorKind(),
			})
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, "provider ready", func() bool { d, _ := m.getRun(t.Context(), tenant, dto.RunRef); return d.ClaudeSessionID != "" })
			if stage == "operation_lock" {
				release, err := m.rt.lockRunContext(t.Context(), liveKey(tenant, dto.RunRef))
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}
			if stage == "call_cancellation" {
				lr, ok := m.rt.getLive(tenant, dto.RunRef)
				if !ok {
					t.Fatal("run is not live")
				}
				call := &runtimeSessionCall{cancel: func() {}, done: make(chan struct{})}
				lr.mu.Lock()
				lr.sessionCalls = append(lr.sessionCalls, call)
				lr.mu.Unlock()
				defer close(call.done)
			}
			var logs bytes.Buffer
			m.log = slog.New(slog.NewJSONHandler(&logs, nil))
			hdr := tenantHdr(tenant)
			hdr["X-Request-ID"] = "stop-deadline-request"
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req := httptest.NewRequest("POST", "/v1/m/sessions/runs/"+dto.RunRef+"/interrupt", nil).WithContext(ctx)
			req.RemoteAddr = "10.0.0.1:1234"
			req.Header.Set("Authorization", "Bearer "+admin)
			for key, value := range hdr {
				req.Header.Set(key, value)
			}
			response := httptest.NewRecorder()
			h.srv.Handler().ServeHTTP(response, req)
			r := resp{code: response.Code, raw: response.Body.String()}
			if ctx.Err() != nil {
				t.Error("Stop used the caller deadline instead of its own bound")
			}
			if r.code != http.StatusGatewayTimeout || !strings.Contains(r.raw, "interrupt_incomplete") || !strings.Contains(r.raw, "Stop did not complete") {
				t.Errorf("deadline answer = %d %s", r.code, r.raw)
			}
			got, err := m.getRun(t.Context(), tenant, dto.RunRef)
			if err != nil || got.State != stateRunning {
				t.Errorf("unconfirmed stop state=%s err=%v", got.State, err)
			}
			for _, want := range []string{`"request_id":"stop-deadline-request"`, `"run_ref":"` + dto.RunRef + `"`, `"stage":"` + stage + `"`, `"timed_out":true`, `"error_class":"deadline_exceeded"`} {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("log missing %s: %s", want, logs.String())
				}
			}
			if strings.Count(logs.String(), "session interrupt failed") != 1 {
				t.Errorf("expected one failure line: %s", logs.String())
			}
		})
	}
}

func TestStopDoesNotRunWithoutAuthorization(t *testing.T) {
	fr := &fakeRunner{initSID: "interrupt-denied"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "interrupt-denied")
	principal, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	dto, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: principal.Actor(), ActorKind: principal.ActorKind(),
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "provider ready", func() bool { d, _ := m.getRun(t.Context(), tenant, dto.RunRef); return d.ClaudeSessionID != "" })
	viewer := h.viewerToken(admin, tenant, "viewer@interrupt.test")
	r := h.do("POST", "/v1/m/sessions/runs/"+dto.RunRef+"/interrupt", viewer, tenantHdr(tenant))
	if r.code != http.StatusForbidden && r.code != http.StatusNotFound {
		t.Errorf("unauthorized Stop = %d %s", r.code, r.raw)
	}
	p := fr.lastProc()
	p.mu.Lock()
	frames := len(p.sent)
	p.mu.Unlock()
	got, err := m.getRun(t.Context(), tenant, dto.RunRef)
	if err != nil || got.State != stateRunning || frames != 0 {
		t.Fatalf("denied Stop affected the turn: state=%s frames=%d err=%v", got.State, frames, err)
	}
}

type interruptSQLiteFailure struct{}

func (interruptSQLiteFailure) Error() string { return "private session content" }
func (interruptSQLiteFailure) Code() int     { return 5 }

func TestStopFailureLogClassifiesSQLiteWithoutItsMessage(t *testing.T) {
	var logs bytes.Buffer
	m := New()
	m.log = slog.New(slog.NewJSONHandler(&logs, nil))
	response := httptest.NewRecorder()
	response.Header().Set("X-Request-ID", "stop-storage-request")
	m.writeInterruptError(t.Context(), response, stayingRequest(), "run-storage", &interruptOperation{stage: "transition"}, interruptSQLiteFailure{})
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "interrupt_failed") {
		t.Fatalf("storage failure answer: %d %s", response.Code, response.Body.String())
	}
	for _, want := range []string{`"sqlite_code":5`, `"error_class":"sqlite_error"`, `"stage":"transition"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("missing %s: %s", want, logs.String())
		}
	}
	if strings.Contains(logs.String()+response.Body.String(), "private session content") {
		t.Fatal("interrupt diagnostics exposed session content")
	}
}
