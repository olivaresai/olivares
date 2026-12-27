// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The evals monitor and the sandbox replay read a session's observed operation through
// the sessions module (evals_sessions_enterprise.go, sandbox_enterprise.go): its state, tokens and cost, and the ordered
// tools and resources it touched. Those are the rows GET /v1/m/sessions/live and its
// timeline answer under the session owner rule, so these two doors ask the same rule of
// the person who calls them: who launched the session, or an administrator for a row no
// person's session is recorded on. A colleague who may run evals and replays gets another
// person's session as one that is not there.
func TestColleagueCannotReplayOrSampleAnotherPersonsSession(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	tenant := model.TenantID(h.tenantA)
	ana := h.newUser("ana-readers@e2e.test", "ana-readers-pass-1", h.tenantA, "editor")
	luis := h.newUser("luis-readers@e2e.test", "luis-readers-pass-1", h.tenantA, "editor")
	anaP, err := h.authr.Authenticate(ctx, ana)
	if err != nil || anaP.UserID.IsZero() {
		t.Fatalf("Ana = account %q, %v", anaP.UserID, err)
	}

	// Ana's session as the plane stores it: her run, its observed row and what it touched.
	const sessionRef, resource = "ana-readers-session", "/home/ana/quarterly-close.xlsx"
	now := model.NewTimestamp(time.Now().UTC()).String()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext("sessions.run")
		if err != nil {
			return err
		}
		if _, err := runs.Create(ctx, model.Record{
			"run_ref": "run-ana-readers", "transport": "stream-json", "permission_mode": "default", "isolation": "native",
			"state": "stopped", "last_event_seq": int64(0), "launcher_user_id": anaP.UserID.String(),
		}); err != nil {
			return err
		}
		lives, err := sc.Ext("sessions.live")
		if err != nil {
			return err
		}
		if _, err := lives.Create(ctx, model.Record{
			"session_ref": sessionRef, "run_ref": "run-ana-readers", "agent_ref": "agent-ana", "model_ref": "claude-opus-4-8",
			"input_tokens": int64(100), "output_tokens": int64(50), "cost_micro_usd": int64(42),
			"event_count": int64(1), "tool_call_count": int64(1), "first_event_at": now, "last_event_at": now,
		}); err != nil {
			return err
		}
		timeline, err := sc.Ext("sessions.timeline")
		if err != nil {
			return err
		}
		_, err = timeline.Create(ctx, model.Record{
			"session_ref": sessionRef, "at": now, "kind": "tool", "tool_ref": "Read", "resource_ref": resource, "mode": "read", "source": "test",
		})
		return err
	}); err != nil {
		t.Fatalf("seed Ana's session: %v", err)
	}

	type replayed struct {
		ID         string `json:"id"`
		Status     string `json:"status"`
		StepsTotal int    `json:"steps_total"`
	}
	replay := func(token string) (replayed, string) {
		t.Helper()
		var run replayed
		if code := h.reqInto("POST", "/v1/m/sandbox/replay", token, h.tenantA, map[string]any{"session_ref": sessionRef}, &run); code != http.StatusCreated {
			t.Fatalf("replay = %d", code)
		}
		_, outputs := h.req("GET", "/v1/m/sandbox/runs/"+run.ID+"/outputs", token, h.tenantA, nil)
		return run, string(outputs)
	}
	// Someone the session is not for is told it is not there, in the words of a session that
	// never existed.
	notThere := func(who, token string) {
		t.Helper()
		code, raw := h.req("POST", "/v1/m/sandbox/replay", token, h.tenantA, map[string]any{"session_ref": sessionRef})
		absent, missing := h.req("POST", "/v1/m/sandbox/replay", token, h.tenantA, map[string]any{"session_ref": "no-such-session"})
		if code != http.StatusNotFound || absent != http.StatusNotFound || string(raw) != string(missing) {
			t.Errorf("%s replays Ana's session = %d %s; want the 404 of a session that is not there (%d %s)", who, code, raw, absent, missing)
		}
	}
	sampled := func(token string) string {
		t.Helper()
		code, raw := h.req("POST", "/v1/m/evals/monitor", token, h.tenantA, map[string]any{"suite": "readers-owner"})
		if code != http.StatusOK {
			t.Fatalf("monitor = %d %s", code, raw)
		}
		return string(raw)
	}

	// A Community binary carries neither door: no request to
	// either reads Ana's session, the administrator's included. The licensed build asks the
	// owner rule below.
	if !carriesWithheldModules() {
		for _, token := range []string{luis, h.adminToken} {
			for _, door := range []string{"/v1/m/sandbox/replay", "/v1/m/evals/monitor"} {
				code, raw := h.req("POST", door, token, h.tenantA, map[string]any{"session_ref": sessionRef, "suite": "readers-owner"})
				if code < http.StatusBadRequest || strings.Contains(string(raw), sessionRef) {
					t.Errorf("POST %s in Community = %d %s; want no door into Ana's session", door, code, raw)
				}
			}
		}
		return
	}

	// Luis, an Editor, replays Ana's session and samples the sessions: hers is not there.
	replays := carriesWithheldModules()
	if replays {
		notThere("Luis", luis)
	}
	if raw := sampled(luis); strings.Contains(raw, sessionRef) {
		t.Errorf("Luis's monitor sampled Ana's session: %s", raw)
	}
	// So does the administrator in Community: a session is its launcher's.
	if replays {
		notThere("the administrator", h.adminToken)
	}
	if raw := sampled(h.adminToken); strings.Contains(raw, sessionRef) {
		t.Errorf("the administrator's monitor sampled Ana's session: %s", raw)
	}

	// Ana replays and samples her own session.
	if replays {
		if run, outputs := replay(ana); run.Status != "completed" || run.StepsTotal != 1 || !strings.Contains(outputs, "Read") {
			t.Errorf("Ana replays her session = %s with %d steps, outputs %s; want completed with its one action", run.Status, run.StepsTotal, outputs)
		}
	}
	if raw := sampled(ana); !strings.Contains(raw, sessionRef) {
		t.Errorf("Ana's monitor did not sample her session: %s", raw)
	}
}
