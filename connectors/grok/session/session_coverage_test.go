// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/sdk/model"
)

type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func (errReadCloser) Close() error             { return nil }

type errBodyRoundTripper struct{}

func (errBodyRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       errReadCloser{},
		Header:     make(http.Header),
	}, nil
}

func TestObservationHelpersCoverage(t *testing.T) {
	t.Parallel()

	if got := oDesconocido(""); got != "unknown" {
		t.Fatalf("oDesconocido(\"\") = %q, want unknown", got)
	}
	if got := oDesconocido("plan"); got != "plan" {
		t.Fatalf("oDesconocido(\"plan\") = %q, want plan", got)
	}

	at := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	dec := Decision{Verdict: VerdictAllow, Enforced: true, SessionSID: "sid-1"}

	startReq := Request{Event: EventSessionStart, ExternalSessionID: "ext-1", At: at}
	fStart, ok := LifecycleFinding(startReq, dec)
	if !ok {
		t.Fatal("LifecycleFinding(session_start) = false, want true")
	}
	if fStart.Severity != model.SeverityInfo || !strings.Contains(fStart.Title, "permission mode: unknown") {
		t.Fatalf("unexpected start finding: %+v", fStart)
	}

	endReq := Request{Event: EventSessionEnd, ExternalSessionID: "ext-1", At: at}
	fEnd, ok := LifecycleFinding(endReq, dec)
	if !ok {
		t.Fatal("LifecycleFinding(session_end) = false, want true")
	}
	if fEnd.Title != "grok session ended" || fEnd.Kind != "session.lifecycle" {
		t.Fatalf("unexpected end finding: %+v", fEnd)
	}

	denyReq := Request{Event: EventPreToolUse, ExternalSessionID: "ext-1", At: at}
	denyDec := Decision{Verdict: VerdictDeny, Enforced: true, SessionSID: "sid-1", Reason: "blocked"}
	fDeny, ok := DenyFinding(denyReq, denyDec)
	if !ok {
		t.Fatal("DenyFinding() = false, want true")
	}
	if fDeny.Severity != model.SeverityHigh || !strings.Contains(fDeny.Title, "unknown") {
		t.Fatalf("unexpected deny finding: %+v", fDeny)
	}
}

func TestHookClientHelpersAndEdgePathsCoverage(t *testing.T) {
	t.Parallel()

	if got := eventoDe(Response{Event: EventStop}, EventPreToolUse); got != EventStop {
		t.Fatalf("eventoDe(env set) = %q, want %q", got, EventStop)
	}
	if got := eventoDe(Response{}, EventPreToolUse); got != EventPreToolUse {
		t.Fatalf("eventoDe(env empty) = %q, want %q", got, EventPreToolUse)
	}

	emptyReasonDeny := render(EventPreToolUse, VerdictDeny, "")
	if emptyReasonDeny.ExitCode != ExitDeny || emptyReasonDeny.Stderr != "" {
		t.Fatalf("render(deny, empty reason) = %+v, want exit 2 and empty stderr", emptyReasonDeny)
	}
	if !strings.Contains(string(emptyReasonDeny.Stdout), `"decision":"deny"`) {
		t.Fatalf("render(deny, empty reason) stdout = %q", emptyReasonDeny.Stdout)
	}

	badURLRes := RunClient(context.Background(), strings.NewReader(toolBody), ClientConfig{
		Endpoint: "://invalid-url",
	})
	if badURLRes.ExitCode != ExitDeny || !strings.Contains(badURLRes.Stderr, "could not build") {
		t.Fatalf("RunClient(invalid URL) = %+v, want deny-closed build error", badURLRes)
	}

	readErrRes := RunClient(context.Background(), strings.NewReader(toolBody), ClientConfig{
		Endpoint: "http://example.invalid/hook",
		Client:   &http.Client{Transport: errBodyRoundTripper{}},
	})
	if readErrRes.ExitCode != ExitDeny || !strings.Contains(readErrRes.Stderr, "could not read") {
		t.Fatalf("RunClient(body read err) = %+v, want deny-closed read error", readErrRes)
	}

	var seen http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"verdict":"deny","reason":"policy denied"}`))
	}))
	t.Cleanup(srv.Close)

	res := RunClient(context.Background(), strings.NewReader(toolBody), ClientConfig{
		Endpoint: srv.URL,
		Timeout:  2 * time.Second,
		Org:      "org-1",
		Account:  "acct-1",
	})
	if res.ExitCode != ExitDeny || res.Stderr != "policy denied" {
		t.Fatalf("RunClient(deny with fallback event) = %+v", res)
	}
	if seen.Get(hdrOrg) != "org-1" || seen.Get(hdrAccount) != "acct-1" {
		t.Fatalf("org/account headers not forwarded: %v", seen)
	}
}

func TestPEPHelpersAndBodyReadErrorCoverage(t *testing.T) {
	t.Parallel()

	if got := verdictName(VerdictAllow); got != "allow" {
		t.Fatalf("verdictName(VerdictAllow) = %q, want allow", got)
	}
	if got := verdictName(VerdictDeny); got != "deny" {
		t.Fatalf("verdictName(VerdictDeny) = %q, want deny", got)
	}

	for _, tc := range []struct {
		header string
		want   string
	}{
		{"Bearer tok-123", "tok-123"},
		{"bearer   tok-lower  ", "tok-lower"},
		{"Basic dXNlcjpwYXNz", ""},
		{"Bearer ", ""},
		{"", ""},
	} {
		req := httptest.NewRequest(http.MethodPost, "/hook", nil)
		if tc.header != "" {
			req.Header.Set("Authorization", tc.header)
		}
		if got := bearerOf(req); got != tc.want {
			t.Errorf("bearerOf(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}

	if got := refFrom(HookPayload{ToolName: "Bash", WorkspaceRoot: "/ws", Cwd: "/cwd"}); got != "Bash" {
		t.Fatalf("refFrom(tool) = %q, want Bash", got)
	}
	if got := refFrom(HookPayload{WorkspaceRoot: "/ws", Cwd: "/cwd"}); got != "/ws" {
		t.Fatalf("refFrom(workspace) = %q, want /ws", got)
	}
	if got := refFrom(HookPayload{Cwd: "/cwd"}); got != "/cwd" {
		t.Fatalf("refFrom(cwd) = %q, want /cwd", got)
	}

	shortUTF8 := strings.Repeat("日", 100) // 300 bytes (> maxRefLen), 100 runes (<= maxRefLen)
	if got := clipRef(shortUTF8); got != shortUTF8 {
		t.Fatalf("clipRef(100 multibyte runes) modified string: len=%d", len(got))
	}
	longUTF8 := strings.Repeat("日", maxRefLen+5)
	clipped := clipRef(longUTF8)
	if !utf8.ValidString(clipped) || !strings.HasSuffix(clipped, "…") {
		t.Fatalf("clipRef(long multibyte) invalid UTF-8 or missing ellipsis: %q", clipped)
	}

	pep := NewPEP(nil, nil, nil, nil)
	req := httptest.NewRequest(http.MethodPost, "/hook", errReadCloser{})
	rec := httptest.NewRecorder()
	pep.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ServeHTTP(body read err) status = %d, want 200", rec.Code)
	}
	var env Response
	if err := json.Unmarshal(bytes.TrimSpace(rec.Body.Bytes()), &env); err != nil {
		t.Fatalf("decode PEP response: %v", err)
	}
	if env.Verdict != "deny" || !strings.Contains(env.Reason, "could not read") {
		t.Fatalf("unexpected PEP response for unreadable body: %+v", env)
	}
}

func TestRecoverEventAndCanonicalCoverage(t *testing.T) {
	t.Parallel()

	if got := CanonicalEvent("UnknownEvent"); got != "UnknownEvent" {
		t.Fatalf("CanonicalEvent(unknown) = %q, want UnknownEvent", got)
	}
	if got := RecoverEvent([]byte(`not json`), func(string) string { return "UnknownFromEnv" }); got != "" {
		t.Fatalf("RecoverEvent(unknown env) = %q, want empty", got)
	}
	if got := RecoverEvent([]byte(`not json`), func(k string) string {
		if k == EnvHookEvent {
			return "SubagentEnd"
		}
		return ""
	}); got != EventSubagentStop {
		t.Fatalf("RecoverEvent(SubagentEnd env) = %q, want %q", got, EventSubagentStop)
	}
	if got := EventNameOf([]byte(`{"hookEventName":"beforeShellExecution"}`)); got != EventPreToolUse {
		t.Fatalf("EventNameOf(alias) = %q, want %q", got, EventPreToolUse)
	}
}
