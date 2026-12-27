// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hookpep

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

type toolHookRecord struct {
	payload string
	answers []string
	ended   bool
}

// The session is told the call and the very bytes its command hook is answered, once, and
// only for a session's own credential.
func TestEndpointTellsTheSessionWhatItAnswers(t *testing.T) {
	tenant := model.NewTenantID()
	scope := auth.SessionScope{TenantID: tenant, SessionRef: "s", RunRef: "run-1", Fence: 1}
	rec := &toolHookRecord{}
	d := &Decider{
		Authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
			return auth.Principal{}, scope, nil
		}},
		ToolHook: func(ctx context.Context, gotTenant model.TenantID, run string, payload []byte) (context.Context, func([]byte)) {
			if gotTenant != tenant || run != "run-1" {
				t.Errorf("told %q %q", gotTenant, run)
			}
			rec.payload = string(payload)
			return ctx, func(answer []byte) {
				if !rec.ended {
					rec.answers, rec.ended = append(rec.answers, string(answer)), true
				}
			}
		},
	}
	const payload = `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"toolu_1","tool_input":{"command":"ls"}}`
	serve := func(bearer string, next http.HandlerFunc) *httptest.ResponseRecorder {
		*rec = toolHookRecord{}
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(payload))
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		d.withHookProof(d.withToolHook(next)).ServeHTTP(w, r)
		return w
	}
	answer := func(w http.ResponseWriter, r *http.Request) {
		if got, _ := io.ReadAll(r.Body); string(got) != payload {
			t.Errorf("the decision read %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"decided":`)
		_, _ = io.WriteString(w, `true}`)
	}
	w := serve(SessionTokenPrefix+"live", answer)
	if w.Body.String() != `{"decided":true}` || w.Header().Get("Content-Type") != "application/json" || w.Code != http.StatusOK {
		t.Fatalf("client got %d %q", w.Code, w.Body)
	}
	if rec.payload != payload || len(rec.answers) != 1 || rec.answers[0] != w.Body.String() {
		t.Fatalf("session was told %+v", rec)
	}
	w = serve(SessionTokenPrefix+"live", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusForbidden) })
	if w.Code != http.StatusForbidden || len(rec.answers) != 1 || rec.answers[0] != "" {
		t.Fatalf("an error answer: client %d, session %+v; want no answer", w.Code, rec)
	}
	serve("plain-token", answer)
	if rec.payload != "" {
		t.Fatal("a credential that is no session's told a session")
	}
}

// The decision stops waiting when the session says the call is over.
func TestEndpointStopsDecidingWhenTheCallIsOver(t *testing.T) {
	scope := auth.SessionScope{TenantID: model.NewTenantID(), SessionRef: "s", RunRef: "run-1", Fence: 1}
	d := &Decider{
		Authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
			return auth.Principal{}, scope, nil
		}},
		ToolHook: func(ctx context.Context, _ model.TenantID, _ string, _ []byte) (context.Context, func([]byte)) {
			ctx, cancel := context.WithCancel(ctx)
			time.AfterFunc(20*time.Millisecond, cancel)
			return ctx, func([]byte) {}
		},
	}
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`))
	r.Header.Set("Authorization", "Bearer "+SessionTokenPrefix+"live")
	over := make(chan struct{})
	d.withHookProof(d.withToolHook(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			close(over)
		case <-time.After(10 * time.Second):
		}
	}))).ServeHTTP(httptest.NewRecorder(), r)
	select {
	case <-over:
	default:
		t.Fatal("the decision still waited")
	}
}
