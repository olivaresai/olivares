// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type p28FailingTransport struct {
	err error
}

func (f p28FailingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, f.err
}

func TestRunClientDenyClosedAndRelayP28(t *testing.T) {
	preToolPayload := `{"hook_event_name":"PreToolUse","session_id":"sess-1","tool_name":"Bash","tool_input":{"command":"ls"}}`
	unknownPayload := `{"hook_event_name":"FutureHookEvent","session_id":"sess-1"}`

	t.Run("empty endpoint denies closed", func(t *testing.T) {
		res := RunClient(context.Background(), strings.NewReader(preToolPayload), ClientConfig{})
		if res.ExitCode != 0 {
			t.Fatalf("known event exit code = %d, want 0", res.ExitCode)
		}
		if !strings.Contains(string(res.Stdout), "deny") {
			t.Fatalf("expected deny in stdout, got %s", string(res.Stdout))
		}
	})

	t.Run("unknown event empty endpoint sets exit 2 and stderr", func(t *testing.T) {
		res := RunClient(context.Background(), strings.NewReader(unknownPayload), ClientConfig{})
		if res.ExitCode != 2 || res.Stderr == "" {
			t.Fatalf("unknown event deny-closed = (exit=%d, stderr=%q), want exit=2 + non-empty stderr", res.ExitCode, res.Stderr)
		}
	})

	t.Run("invalid endpoint url denies closed", func(t *testing.T) {
		res := RunClient(context.Background(), strings.NewReader(preToolPayload), ClientConfig{
			Endpoint: "http://[::1]:badport",
		})
		if !strings.Contains(string(res.Stdout), "deny") {
			t.Fatalf("expected deny in stdout, got %s", string(res.Stdout))
		}
	})

	t.Run("unreachable endpoint denies closed", func(t *testing.T) {
		res := RunClient(context.Background(), strings.NewReader(preToolPayload), ClientConfig{
			Endpoint: "http://127.0.0.1:1/hook",
			Client:   &http.Client{Transport: p28FailingTransport{err: errors.New("dial refused")}},
		})
		if !strings.Contains(string(res.Stdout), "deny") {
			t.Fatalf("expected deny in stdout, got %s", string(res.Stdout))
		}
	})

	var gotAuth, gotTenant, gotAgent, gotOrg, gotAccount string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotTenant = r.Header.Get(hdrTenant)
		gotAgent = r.Header.Get(hdrAgent)
		gotOrg = r.Header.Get(hdrOrg)
		gotAccount = r.Header.Get(hdrAccount)
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"continue":true}`))
		case "/empty":
			w.WriteHeader(http.StatusOK)
		case "/err":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`internal error`))
		}
	}))
	defer srv.Close()

	t.Run("valid relay forwards headers and body", func(t *testing.T) {
		res := RunClient(context.Background(), strings.NewReader(preToolPayload), ClientConfig{
			Endpoint: srv.URL + "/ok",
			Token:    "tok-secret",
			Tenant:   "ten-1",
			Agent:    "agent-1",
			Org:      "org-1",
			Account:  "acct-1",
			Timeout:  2 * time.Second,
			Client:   srv.Client(),
		})
		if res.ExitCode != 0 || string(res.Stdout) != `{"continue":true}` {
			t.Fatalf("unexpected relay result: %+v", res)
		}
		if gotAuth != "Bearer tok-secret" || gotTenant != "ten-1" || gotAgent != "agent-1" || gotOrg != "org-1" || gotAccount != "acct-1" {
			t.Fatalf("headers mismatch: auth=%q tenant=%q agent=%q org=%q account=%q", gotAuth, gotTenant, gotAgent, gotOrg, gotAccount)
		}
	})

	t.Run("empty 200 body denies closed", func(t *testing.T) {
		res := RunClient(context.Background(), strings.NewReader(preToolPayload), ClientConfig{
			Endpoint: srv.URL + "/empty",
			Client:   srv.Client(),
		})
		if !strings.Contains(string(res.Stdout), "deny") {
			t.Fatalf("expected deny on empty 200 body, got %s", string(res.Stdout))
		}
	})

	t.Run("500 response denies closed", func(t *testing.T) {
		res := RunClient(context.Background(), strings.NewReader(preToolPayload), ClientConfig{
			Endpoint: srv.URL + "/err",
			Client:   srv.Client(),
		})
		if !strings.Contains(string(res.Stdout), "deny") {
			t.Fatalf("expected deny on 500, got %s", string(res.Stdout))
		}
	})

	t.Run("unknown event on 200 still sets exit 2", func(t *testing.T) {
		res := RunClient(context.Background(), strings.NewReader(unknownPayload), ClientConfig{
			Endpoint: srv.URL + "/ok",
			Client:   srv.Client(),
		})
		if res.ExitCode != 2 || res.Stderr == "" {
			t.Fatalf("expected exit 2 + stderr for unknown event, got %+v", res)
		}
	})
}

func TestResourceFromToolAndCommandHeadP28(t *testing.T) {
	toolCases := []struct {
		name     string
		tool     string
		input    map[string]any
		wantKind string
		wantRef  string
		wantMode string
	}{
		{
			name:     "bash two-token subcommand",
			tool:     "Bash",
			input:    map[string]any{"command": "git push origin main | tee out.log"},
			wantKind: kindShell,
			wantRef:  "git push",
			wantMode: modeWrite,
		},
		{
			name:     "shell drops flag second token",
			tool:     "shell_exec",
			input:    map[string]any{"cmd": "rm -rf /tmp/foo"},
			wantKind: kindShell,
			wantRef:  "rm",
			wantMode: modeWrite,
		},
		{
			name:     "shell drops value-like second token",
			tool:     "shell",
			input:    map[string]any{"script": "curl https://example.com/secret"},
			wantKind: kindShell,
			wantRef:  "curl",
			wantMode: modeWrite,
		},
		{
			name:     "apply_patch file write",
			tool:     "apply_patch",
			input:    map[string]any{"file_path": "/workspace/app/main.go"},
			wantKind: kindFile,
			wantRef:  "/workspace/app/main.go",
			wantMode: modeWrite,
		},
		{
			name:     "read file",
			tool:     "read_file",
			input:    map[string]any{"filename": "README.md"},
			wantKind: kindFile,
			wantRef:  "README.md",
			wantMode: modeRead,
		},
		{
			name:     "mcp tool preserves tool name only",
			tool:     "mcp__github__create_issue",
			input:    map[string]any{"body": "secret payload"},
			wantKind: kindMCPTool,
			wantRef:  "mcp__github__create_issue",
			wantMode: modeUnknown,
		},
		{
			name:     "empty tool name",
			tool:     "   ",
			input:    map[string]any{"x": "y"},
			wantKind: "",
			wantRef:  "",
			wantMode: modeUnknown,
		},
		{
			name:     "unknown custom tool",
			tool:     "CustomPlanner",
			input:    map[string]any{"arg": "val"},
			wantKind: kindTool,
			wantRef:  "CustomPlanner",
			wantMode: modeUnknown,
		},
	}

	for _, tc := range toolCases {
		t.Run(tc.name, func(t *testing.T) {
			k, r, m := resourceFromTool(tc.tool, tc.input)
			if k != tc.wantKind || r != tc.wantRef || m != tc.wantMode {
				t.Fatalf("resourceFromTool(%q) = (%q, %q, %q), want (%q, %q, %q)",
					tc.tool, k, r, m, tc.wantKind, tc.wantRef, tc.wantMode)
			}
		})
	}

	if !looksLikeValue(strings.Repeat("a", 41)) {
		t.Errorf("expected >40 char token to look like value")
	}
	if !looksLikeValue("KEY=VAL") || !looksLikeValue("user@host") || looksLikeValue("status") {
		t.Errorf("unexpected looksLikeValue behavior")
	}
	if got := commandHead(map[string]any{"command": "   | echo hi"}); got != "" {
		t.Errorf("expected empty commandHead before leading pipe, got %q", got)
	}
	if got := firstString(map[string]any{"a": 123, "b": "  ", "c": " ok "}, "a", "b", "c"); got != "ok" {
		t.Errorf("firstString = %q, want ok", got)
	}

	cjk := strings.Repeat("漢", maxRefLen+20)
	clipped := clip(cjk)
	if !utf8.ValidString(clipped) {
		t.Fatalf("clip produced invalid UTF-8")
	}
	if len([]rune(clipped)) != maxRefLen+1 {
		t.Fatalf("len(runes) = %d, want %d", len([]rune(clipped)), maxRefLen+1)
	}
}

func TestRenderAndCanImpedeP28(t *testing.T) {
	for _, ev := range KnownEvents() {
		wantImpede := ev == EventPreToolUse || ev == EventPermissionReq
		if got := CanImpede(ev); got != wantImpede {
			t.Errorf("CanImpede(%q) = %v, want %v", ev, got, wantImpede)
		}
		out := Render(ev, Decision{})
		var obj map[string]any
		if err := json.Unmarshal(out, &obj); err != nil {
			t.Errorf("Render(%q, zero) invalid JSON: %v (%s)", ev, err, string(out))
		}
	}

	if !(Decision{}).blocking() || !(Decision{Verdict: VerdictAsk}).blocking() || (Decision{Verdict: VerdictAllow}).blocking() {
		t.Fatalf("unexpected Decision.blocking() results")
	}

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/hook", nil)
	setIf(req, "X-Test-Set", "  val  ")
	setIf(req, "X-Test-Empty", "   ")
	if req.Header.Get("X-Test-Set") != "val" || req.Header.Get("X-Test-Empty") != "" {
		t.Fatalf("unexpected setIf headers: %+v", req.Header)
	}
}
