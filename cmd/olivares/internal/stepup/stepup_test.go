// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package stepup

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// recorder is a test the helper fails or logs into, so a failure of the helper is this test's observation.
type recorder struct {
	testing.TB
	mu     sync.Mutex
	fatal  string
	logged []string
}

func (r *recorder) Helper() {}

func (r *recorder) Logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logged = append(r.logged, fmt.Sprintf(format, args...))
}

func (r *recorder) Fatalf(format string, args ...any) {
	r.mu.Lock()
	r.fatal = fmt.Sprintf(format, args...)
	r.mu.Unlock()
	runtime.Goexit()
}

// A stepped-up write is sent again only while the gate answers 503 policy_unavailable, after the Retry-After it
// gives and three times in all; every other answer is the test's at once, and a policy that never reads fails it.
func TestSendAsksAgainOnlyWhileTheStepUpPolicyCannotBeRead(t *testing.T) {
	const unavailable = `{"error":{"code":"policy_unavailable","message":"The step-up policy could not be read; nothing was changed."}}`
	for _, c := range []struct {
		name      string
		answers   []string // status, then the Retry-After or "-" for none, then the body
		wantCode  int
		wantSent  int
		wantAsked int
		wantFatal string // a part of the failure, or empty for none
	}{
		{name: "two refusals, then the write", wantCode: 200, wantSent: 3, wantAsked: 2,
			answers: []string{"503 0 " + unavailable, "503 0 " + unavailable, `200 - {"restarting":true}`}},
		{name: "a policy that never reads", wantSent: 3, wantAsked: 2,
			wantFatal: "= 503 " + unavailable + ", 3 times: the step-up policy was never read",
			answers:   []string{"503 0 " + unavailable, "503 0 " + unavailable, "503 0 " + unavailable, "200 - {}"}},
		{name: "another 503", wantCode: 503, wantSent: 1,
			answers: []string{`503 5 {"error":{"code":"engine_unavailable"}}`, "200 - {}"}},
		{name: "a refusal of the second factor", wantCode: 401, wantSent: 1,
			answers: []string{`401 - {"error":{"code":"step_up_required"}}`, "200 - {}"}},
		{name: "a 503 policy_unavailable without a Retry-After", wantSent: 1,
			wantFatal: `with Retry-After "", want whole seconds up to 60`,
			answers:   []string{"503 - " + unavailable, "200 - {}"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var mu sync.Mutex
			var bodies []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				in, _ := io.ReadAll(r.Body)
				mu.Lock()
				answer := strings.SplitN(c.answers[len(bodies)], " ", 3)
				bodies = append(bodies, string(in))
				mu.Unlock()
				if answer[1] != "-" {
					w.Header().Set("Retry-After", answer[1])
				}
				code, _ := strconv.Atoi(answer[0])
				w.WriteHeader(code)
				_, _ = io.WriteString(w, answer[2])
			}))
			defer server.Close()
			req, err := http.NewRequest("PUT", server.URL+"/v1/server/address", strings.NewReader(`{"public_url":"https://olivares.example"}`))
			if err != nil {
				t.Fatal(err)
			}
			r := &recorder{TB: t}
			code := 0
			done := make(chan struct{})
			go func() { defer close(done); code, _ = Send(r, server.Client(), req) }()
			<-done
			if !strings.Contains(r.fatal, c.wantFatal) || (c.wantFatal == "") != (r.fatal == "") {
				t.Errorf("the failure is %q, want one with %q", r.fatal, c.wantFatal)
			}
			if c.wantFatal == "" && code != c.wantCode {
				t.Errorf("Send = %d, want %d", code, c.wantCode)
			}
			if len(bodies) != c.wantSent {
				t.Errorf("the write was sent %d times, want %d", len(bodies), c.wantSent)
			}
			for i, body := range bodies {
				if body != `{"public_url":"https://olivares.example"}` {
					t.Errorf("sending %d carried %q, want the write's body each time", i+1, body)
				}
			}
			asked := 0
			for _, line := range r.logged {
				if strings.HasPrefix(line, AskedAgain+" PUT /v1/server/address = 503 policy_unavailable") {
					asked++
				}
			}
			if asked != c.wantAsked || len(r.logged) != c.wantAsked {
				t.Errorf("logged %q, want %d lines that begin %q", r.logged, c.wantAsked, AskedAgain)
			}
		})
	}
}
