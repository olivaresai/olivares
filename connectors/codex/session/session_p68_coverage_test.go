// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/sdk/model"
)

type p68RoundTripper func(*http.Request) (*http.Response, error)

func (f p68RoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestParseHookPayloadAndKnownEventsP68(t *testing.T) {
	events := KnownEvents()
	if len(events) != 11 {
		t.Fatalf("KnownEvents count = %d, want 11", len(events))
	}
	for _, ev := range events {
		if !IsKnownEvent(ev) {
			t.Fatalf("IsKnownEvent(%q) = false, want true", ev)
		}
	}
	if IsKnownEvent("") || IsKnownEvent("FutureCodexEvent") {
		t.Fatal("unknown/empty event must not be known")
	}

	p, ok := ParseHookPayload([]byte(`{"hook_event_name":"  PreToolUse  ","session_id":"  sid-1  ","tool_use_id":"  tu-1 "}`))
	if !ok || p.HookEventName != EventPreToolUse || p.SessionID != "sid-1" || p.ToolUseID != "tu-1" {
		t.Fatalf("ParseHookPayload valid = (%+v, %v)", p, ok)
	}

	if _, ok := ParseHookPayload([]byte(`{"hook_event_name":"PreToolUse","session_id":"   "}`)); ok {
		t.Fatal("missing session_id must fail ParseHookPayload")
	}

	// Partial parse failure (session_id wrong JSON type) still recovers hook_event_name via EventNameOf.
	badType, ok := ParseHookPayload([]byte(`{"hook_event_name":"PostToolUse","session_id":12345}`))
	if ok || badType.HookEventName != EventPostToolUse {
		t.Fatalf("partial parse = (%+v, %v), want HookEventName=%q ok=false", badType, ok, EventPostToolUse)
	}
	if got := EventNameOf([]byte(`{broken json`)); got != "" {
		t.Fatalf("EventNameOf broken JSON = %q, want empty", got)
	}
}

func TestResourceFromToolAndCommandHeadSanitizationP68(t *testing.T) {
	cases := []struct {
		name     string
		tool     string
		input    map[string]any
		wantKind string
		wantRef  string
		wantMode string
	}{
		{
			name:     "shell_two_token_subcommand_pipe_cut",
			tool:     "Bash",
			input:    map[string]any{"command": "git push origin main | tee /tmp/out"},
			wantKind: kindShell,
			wantRef:  "git push",
			wantMode: modeWrite,
		},
		{
			name:     "shell_strips_flag_and_value",
			tool:     "exec_command",
			input:    map[string]any{"cmd": "curl https://secret.example.com/token"},
			wantKind: kindShell,
			wantRef:  "curl",
			wantMode: modeWrite,
		},
		{
			name:     "shell_long_second_token_stripped",
			tool:     "shell",
			input:    map[string]any{"script": "run " + strings.Repeat("a", 45)},
			wantKind: kindShell,
			wantRef:  "run",
			wantMode: modeWrite,
		},
		{
			name:     "write_file_uses_file_path",
			tool:     "apply_patch",
			input:    map[string]any{"file_path": "/repo/main.go"},
			wantKind: kindFile,
			wantRef:  "/repo/main.go",
			wantMode: modeWrite,
		},
		{
			name:     "read_file_uses_path",
			tool:     "read_file",
			input:    map[string]any{"path": "/repo/README.md"},
			wantKind: kindFile,
			wantRef:  "/repo/README.md",
			wantMode: modeRead,
		},
		{
			name:     "mcp_tool_drops_args",
			tool:     "mcp__github__list_issues",
			input:    map[string]any{"secret": "do-not-" + "surface"},
			wantKind: kindMCPTool,
			wantRef:  "mcp__github__list_issues",
			wantMode: modeUnknown,
		},
		{
			name:     "empty_tool_no_resource",
			tool:     "   ",
			input:    nil,
			wantKind: "",
			wantRef:  "",
			wantMode: modeUnknown,
		},
		{
			name:     "generic_tool_fallback",
			tool:     "custom_inspector",
			input:    nil,
			wantKind: kindTool,
			wantRef:  "custom_inspector",
			wantMode: modeUnknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k, r, m := resourceFromTool(tc.tool, tc.input)
			if k != tc.wantKind || r != tc.wantRef || m != tc.wantMode {
				t.Fatalf("resourceFromTool(%q) = (%q, %q, %q), want (%q, %q, %q)", tc.tool, k, r, m, tc.wantKind, tc.wantRef, tc.wantMode)
			}
		})
	}

	// Verify UTF-8 rune clipping on multi-byte strings > maxRefLen runes.
	cjk := strings.Repeat("日", maxRefLen+15)
	clipped := clip(cjk)
	if !utf8.ValidString(clipped) {
		t.Fatal("clipped multi-byte string is not valid UTF-8")
	}
	if !strings.HasSuffix(clipped, "…") || utf8.RuneCountInString(clipped) != maxRefLen+1 {
		t.Fatalf("clipped rune count = %d, want %d with ellipsis", utf8.RuneCountInString(clipped), maxRefLen+1)
	}
}

func TestRunClientDenyClosedAndUnknownEventExitCodeP68(t *testing.T) {
	prePayload := `{"hook_event_name":"PreToolUse","session_id":"s1"}`

	// Empty endpoint -> deny-closed.
	resEmpty := RunClient(context.Background(), strings.NewReader(prePayload), ClientConfig{})
	if resEmpty.ExitCode != 0 || !strings.Contains(string(resEmpty.Stdout), `"permissionDecision":"deny"`) {
		t.Fatalf("empty endpoint result = %+v (stdout=%s)", resEmpty, string(resEmpty.Stdout))
	}

	// Transport error -> deny-closed.
	errClient := &http.Client{Transport: p68RoundTripper(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial refused")
	})}
	resErr := RunClient(context.Background(), strings.NewReader(prePayload), ClientConfig{
		Endpoint: "http://127.0.0.1:9999/hook",
		Client:   errClient,
	})
	if !strings.Contains(string(resErr.Stdout), "unreachable") {
		t.Fatalf("transport error stdout = %s", string(resErr.Stdout))
	}

	// Empty 200 body -> treated as fault, not allow.
	emptyBodyClient := &http.Client{Transport: p68RoundTripper(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("   ")), Header: make(http.Header)}, nil
	})}
	resBlank := RunClient(context.Background(), strings.NewReader(prePayload), ClientConfig{
		Endpoint: "http://127.0.0.1:9999/hook",
		Client:   emptyBodyClient,
	})
	if !strings.Contains(string(resBlank.Stdout), "empty decision") {
		t.Fatalf("empty 200 body stdout = %s", string(resBlank.Stdout))
	}

	// Valid 200 response for known event stamps identity headers and exits 0.
	var gotAuth, gotTenant, gotAgent, gotOrg, gotAccount string
	okClient := &http.Client{Transport: p68RoundTripper(func(req *http.Request) (*http.Response, error) {
		gotAuth = req.Header.Get("Authorization")
		gotTenant = req.Header.Get(hdrTenant)
		gotAgent = req.Header.Get(hdrAgent)
		gotOrg = req.Header.Get(hdrOrg)
		gotAccount = req.Header.Get(hdrAccount)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{}`)), Header: make(http.Header)}, nil
	})}
	resOK := RunClient(context.Background(), strings.NewReader(prePayload), ClientConfig{
		Endpoint: "http://127.0.0.1:9999/hook",
		Token:    "tok-p68",
		Tenant:   "t1",
		Agent:    "a1",
		Org:      "o1",
		Account:  "acc1",
		Client:   okClient,
	})
	if resOK.ExitCode != 0 || gotAuth != "Bearer tok-p68" || gotTenant != "t1" || gotAgent != "a1" || gotOrg != "o1" || gotAccount != "acc1" {
		t.Fatalf("ok result/headers mismatch: exit=%d auth=%q headers=(%q,%q,%q,%q)", resOK.ExitCode, gotAuth, gotTenant, gotAgent, gotOrg, gotAccount)
	}

	// Unknown event gets exit 2 + stderr even when server returns 200.
	unkPayload := `{"hook_event_name":"BrandNewEvent","session_id":"s1"}`
	resUnk := RunClient(context.Background(), strings.NewReader(unkPayload), ClientConfig{
		Endpoint: "http://127.0.0.1:9999/hook",
		Client:   okClient,
	})
	if resUnk.ExitCode != 2 || resUnk.Stderr == "" {
		t.Fatalf("unknown event result = %+v, want exit 2 and stderr", resUnk)
	}
}

func TestObservationsEdgeLifecycleAndDenyFindingsP68(t *testing.T) {
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	if PostureFor(EventPreToolUse, Decision{Enforced: true}) != PostureEnforced {
		t.Fatal("enforced PreToolUse should be PostureEnforced")
	}
	if PostureFor(EventPostToolUse, Decision{Enforced: true}) != PostureObserved {
		t.Fatal("PostToolUse cannot impede, should be PostureObserved")
	}

	if _, ok := EdgeFor(Request{Event: EventPreToolUse, Tool: "Bash", ResourceKind: kindShell}, Decision{}); ok {
		t.Fatal("empty SessionSID must not emit edge")
	}
	edge, ok := EdgeFor(Request{
		Event:        EventPreToolUse,
		Tool:         "Bash",
		ResourceKind: kindShell,
		ResourceRef:  "git status",
		Mode:         modeWrite,
		At:           now,
	}, Decision{SessionSID: "osn_123", Enforced: true, Verdict: VerdictDeny})
	if !ok || edge.OriginKind != originSession || edge.Labels[LabelEngine] != EngineCodex || edge.Labels[LabelPosture] != PostureEnforced {
		t.Fatalf("EdgeFor = (%+v, %v)", edge, ok)
	}

	lfStart, ok := LifecycleFinding(Request{Event: EventSessionStart, At: now}, Decision{SessionSID: "osn_123"})
	if !ok || !strings.Contains(lfStart.Title, "unknown") {
		t.Fatalf("LifecycleFinding start = (%+v, %v)", lfStart, ok)
	}
	lfEnd, ok := LifecycleFinding(Request{Event: EventSessionEnd, At: now}, Decision{SessionSID: "osn_123"})
	if !ok || lfEnd.Title != "codex session ended" {
		t.Fatalf("LifecycleFinding end = (%+v, %v)", lfEnd, ok)
	}
	if _, ok := LifecycleFinding(Request{Event: EventPreToolUse}, Decision{SessionSID: "osn_123"}); ok {
		t.Fatal("PreToolUse should not produce LifecycleFinding")
	}

	if _, ok := DenyFinding(Request{Event: EventPreToolUse}, Decision{SessionSID: "osn_123", Verdict: VerdictAllow}); ok {
		t.Fatal("Allow verdict must not produce DenyFinding")
	}
	dfEnf, ok := DenyFinding(Request{Event: EventPreToolUse, Tool: "Bash", At: now}, Decision{SessionSID: "osn_123", Verdict: VerdictDeny, Enforced: true})
	if !ok || dfEnf.Severity != model.SeverityHigh {
		t.Fatalf("enforced DenyFinding = (%+v, %v), want High", dfEnf, ok)
	}
	dfObs, ok := DenyFinding(Request{Event: EventPostToolUse, Tool: "Bash", At: now}, Decision{SessionSID: "osn_123", Verdict: VerdictDeny, Enforced: true})
	if !ok || dfObs.Severity != model.SeverityMedium {
		t.Fatalf("observed DenyFinding = (%+v, %v), want Medium", dfObs, ok)
	}
	if detailHash("ab", "c") == detailHash("a", "bc") {
		t.Fatal("detailHash must length-prefix inputs to avoid boundary collisions")
	}
}

func TestRenderAndExitCodeMatrixP68(t *testing.T) {
	if !CanImpede(EventPreToolUse) || !CanImpede(EventPermissionReq) || CanImpede(EventPostToolUse) || CanImpede(EventStop) {
		t.Fatal("CanImpede mismatch")
	}
	if ExitCodeFor(EventPreToolUse, Decision{Verdict: VerdictDeny}) != 0 {
		t.Fatal("known event ExitCodeFor should be 0")
	}
	if ExitCodeFor("UnknownEvent", Decision{Verdict: VerdictDeny}) != 2 {
		t.Fatal("unknown blocking event ExitCodeFor should be 2")
	}
	if ExitCodeFor("UnknownEvent", Decision{Verdict: VerdictAllow}) != 0 {
		t.Fatal("unknown allow event ExitCodeFor should be 0")
	}

	// PermissionRequest ASK resolves to deny.
	var permOut map[string]any
	if err := json.Unmarshal(Render(EventPermissionReq, Decision{Verdict: VerdictAsk}), &permOut); err != nil {
		t.Fatalf("unmarshal PermissionRequest: %v", err)
	}
	hso, _ := permOut["hookSpecificOutput"].(map[string]any)
	decMap, _ := hso["decision"].(map[string]any)
	if decMap["behavior"] != "deny" {
		t.Fatalf("PermissionRequest ask rendered %v, want behavior=deny", permOut)
	}

	// Stop event uses continue:false (never decision:block).
	stopBytes := Render(EventStop, Decision{Verdict: VerdictDeny, Reason: "halt"})
	if strings.Contains(string(stopBytes), `"decision":"block"`) || !strings.Contains(string(stopBytes), `"continue":false`) {
		t.Fatalf("Stop deny rendered %s, want continue:false without decision:block", string(stopBytes))
	}

	// SessionEnd has no output schema (empty object).
	if got := string(DenyClosed(EventSessionEnd, "closed")); got != "{}" {
		t.Fatalf("SessionEnd DenyClosed = %s, want {}", got)
	}

	// Allow drops AdditionalContext on unsupported events, preserves on PreToolUse.
	if got := string(Render(EventStop, Decision{Verdict: VerdictAllow, AdditionalContext: "note"})); got != "{}" {
		t.Fatalf("Stop allow with AdditionalContext = %s, want {}", got)
	}
	preAllow := string(Render(EventPreToolUse, Decision{Verdict: VerdictAllow, AdditionalContext: "note"}))
	if !strings.Contains(preAllow, `"additionalContext":"note"`) {
		t.Fatalf("PreToolUse allow dropped AdditionalContext: %s", preAllow)
	}
}
