// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestIsKnownEventAndKnownEvents_Coverage(t *testing.T) {
	allDeclared := []string{
		EventSessionStart,
		EventSessionEnd,
		EventUserPromptSubmit,
		EventPreToolUse,
		EventPostToolUse,
		EventPermissionReq,
		EventPreCompact,
		EventPostCompact,
		EventSubagentStart,
		EventSubagentStop,
		EventStop,
	}

	for _, ev := range allDeclared {
		if !IsKnownEvent(ev) {
			t.Errorf("IsKnownEvent(%q) = false, want true", ev)
		}
	}

	for _, unknown := range []string{"", "pre_tool_use", "UnknownEvent", "ToolUse"} {
		if IsKnownEvent(unknown) {
			t.Errorf("IsKnownEvent(%q) = true, want false", unknown)
		}
	}

	listed := KnownEvents()
	if len(listed) != len(allDeclared) {
		t.Fatalf("len(KnownEvents()) = %d, want %d", len(listed), len(allDeclared))
	}
	seen := make(map[string]bool, len(listed))
	for _, ev := range listed {
		seen[ev] = true
	}
	for _, ev := range allDeclared {
		if !seen[ev] {
			t.Errorf("KnownEvents() missing %q", ev)
		}
	}
}

func TestParseHookPayloadAndEventNameOf_Coverage(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantOK    bool
		wantEvent string
		wantSID   string
		wantUseID string
	}{
		{
			name:      "valid_payload_trimmed",
			body:      `{"hook_event_name":" PreToolUse ","session_id":" sess-1 ","tool_use_id":" exec-1 ","tool_name":"Bash"}`,
			wantOK:    true,
			wantEvent: EventPreToolUse,
			wantSID:   "sess-1",
			wantUseID: "exec-1",
		},
		{
			name:      "missing_session_id_rejected",
			body:      `{"hook_event_name":"PreToolUse"}`,
			wantOK:    false,
			wantEvent: EventPreToolUse,
		},
		{
			name:      "missing_event_name_rejected",
			body:      `{"session_id":"sess-1"}`,
			wantOK:    false,
			wantEvent: "",
			wantSID:   "sess-1",
		},
		{
			name:      "malformed_json_rejected",
			body:      `{"hook_event_name":"Stop",`,
			wantOK:    false,
			wantEvent: "",
		},
		{
			name:      "wrong_field_type_still_recovers_event_name",
			body:      `{"hook_event_name":"PostToolUse","session_id":12345}`,
			wantOK:    false,
			wantEvent: EventPostToolUse,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseHookPayload([]byte(tc.body))
			if ok != tc.wantOK {
				t.Fatalf("ParseHookPayload() ok = %v, want %v", ok, tc.wantOK)
			}
			if got.HookEventName != tc.wantEvent {
				t.Errorf("HookEventName = %q, want %q", got.HookEventName, tc.wantEvent)
			}
			if tc.wantSID != "" && got.SessionID != tc.wantSID {
				t.Errorf("SessionID = %q, want %q", got.SessionID, tc.wantSID)
			}
			if tc.wantUseID != "" && got.ToolUseID != tc.wantUseID {
				t.Errorf("ToolUseID = %q, want %q", got.ToolUseID, tc.wantUseID)
			}
		})
	}

	if got := EventNameOf([]byte(`{"hook_event_name":" SessionStart "}`)); got != EventSessionStart {
		t.Fatalf("EventNameOf() = %q, want %q", got, EventSessionStart)
	}
	if got := EventNameOf([]byte(`not-json`)); got != "" {
		t.Fatalf("EventNameOf(invalid) = %q, want empty", got)
	}
}

func TestPostureFor_Coverage(t *testing.T) {
	tests := []struct {
		name     string
		event    string
		enforced bool
		want     string
	}{
		{name: "pre_tool_use_enforced", event: EventPreToolUse, enforced: true, want: PostureEnforced},
		{name: "permission_req_enforced", event: EventPermissionReq, enforced: true, want: PostureEnforced},
		{name: "pre_tool_use_not_enforced", event: EventPreToolUse, enforced: false, want: PostureObserved},
		{name: "post_tool_use_always_observed", event: EventPostToolUse, enforced: true, want: PostureObserved},
		{name: "session_start_always_observed", event: EventSessionStart, enforced: true, want: PostureObserved},
		{name: "session_end_always_observed", event: EventSessionEnd, enforced: true, want: PostureObserved},
		{name: "unknown_event_observed", event: "FutureEvent", enforced: true, want: PostureObserved},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := PostureFor(tc.event, Decision{Enforced: tc.enforced}); got != tc.want {
				t.Fatalf("PostureFor(%q, enforced=%v) = %q, want %q", tc.event, tc.enforced, got, tc.want)
			}
		})
	}
}

func TestEdgeFor_Coverage(t *testing.T) {
	at := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name        string
		req         Request
		dec         Decision
		wantOK      bool
		wantPosture string
	}{
		{
			name:   "missing_session_sid_skipped",
			req:    Request{Event: EventPreToolUse, Tool: "Bash", ResourceKind: "shell", ResourceRef: "ls", Mode: "read", At: at},
			dec:    Decision{Verdict: VerdictAllow, Enforced: true},
			wantOK: false,
		},
		{
			name:   "missing_tool_skipped",
			req:    Request{Event: EventSessionStart, ResourceKind: "shell", At: at},
			dec:    Decision{SessionSID: "osn_123", Verdict: VerdictAllow},
			wantOK: false,
		},
		{
			name:   "missing_resource_kind_skipped",
			req:    Request{Event: EventPreToolUse, Tool: "Bash", At: at},
			dec:    Decision{SessionSID: "osn_123", Verdict: VerdictAllow},
			wantOK: false,
		},
		{
			name:        "denied_enforced_tool_call_emits_edge",
			req:         Request{Event: EventPreToolUse, Tool: "Bash", ResourceKind: "shell", ResourceRef: "rm", Mode: "write", At: at},
			dec:         Decision{SessionSID: "osn_123", Verdict: VerdictDeny, Enforced: true},
			wantOK:      true,
			wantPosture: PostureEnforced,
		},
		{
			name:        "post_tool_use_emits_observed_edge",
			req:         Request{Event: EventPostToolUse, Tool: "Read", ResourceKind: "file", ResourceRef: "README.md", Mode: "read", At: at},
			dec:         Decision{SessionSID: "osn_456", Verdict: VerdictAllow, Enforced: true},
			wantOK:      true,
			wantPosture: PostureObserved,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			edge, ok := EdgeFor(tc.req, tc.dec)
			if ok != tc.wantOK {
				t.Fatalf("EdgeFor() ok = %v, want %v", ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if edge.OriginKind != originSession || edge.OriginRef != tc.dec.SessionSID {
				t.Errorf("origin = (%q, %q), want (%q, %q)", edge.OriginKind, edge.OriginRef, originSession, tc.dec.SessionSID)
			}
			if edge.Source != signalCodexHook || edge.Confidence != model.ConfidenceAttributed {
				t.Errorf("source/confidence = (%q, %q)", edge.Source, edge.Confidence)
			}
			if edge.Labels[LabelEngine] != EngineCodex || edge.Labels[LabelPosture] != tc.wantPosture {
				t.Errorf("labels = %v, want engine=%q posture=%q", edge.Labels, EngineCodex, tc.wantPosture)
			}
			if !edge.ObservedAt.Equal(at) {
				t.Errorf("ObservedAt = %v, want %v", edge.ObservedAt, at)
			}
		})
	}
}

func TestLifecycleAndDenyFindings_Coverage(t *testing.T) {
	at := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)

	if _, ok := LifecycleFinding(Request{Event: EventSessionStart}, Decision{}); ok {
		t.Fatalf("LifecycleFinding with empty SessionSID should return false")
	}
	if _, ok := LifecycleFinding(Request{Event: EventPreToolUse}, Decision{SessionSID: "osn_1"}); ok {
		t.Fatalf("LifecycleFinding for non-lifecycle event should return false")
	}

	startF, ok := LifecycleFinding(Request{Event: EventSessionStart, ExternalSessionID: "ext-1", At: at}, Decision{SessionSID: "osn_1"})
	if !ok || startF.Kind != "session.lifecycle" || !strings.Contains(startF.Title, "unknown") || startF.DetailHash == "" {
		t.Fatalf("unexpected SessionStart finding: ok=%v %+v", ok, startF)
	}

	endF, ok := LifecycleFinding(Request{Event: EventSessionEnd, ExternalSessionID: "ext-1", At: at}, Decision{SessionSID: "osn_1"})
	if !ok || endF.Title != "codex session ended" || endF.Severity != model.SeverityInfo {
		t.Fatalf("unexpected SessionEnd finding: ok=%v %+v", ok, endF)
	}

	if _, ok := DenyFinding(Request{Event: EventPreToolUse}, Decision{SessionSID: "osn_1", Verdict: VerdictAllow}); ok {
		t.Fatalf("DenyFinding for VerdictAllow should return false")
	}
	if _, ok := DenyFinding(Request{Event: EventPreToolUse}, Decision{Verdict: VerdictDeny}); ok {
		t.Fatalf("DenyFinding with empty SessionSID should return false")
	}

	enfDeny, ok := DenyFinding(Request{Event: EventPreToolUse, Tool: "Bash", At: at}, Decision{SessionSID: "osn_1", Verdict: VerdictDeny, Enforced: true, Reason: "policy"})
	if !ok || enfDeny.Severity != model.SeverityHigh || enfDeny.Kind != "session.policy.deny" || !strings.Contains(enfDeny.Title, "Bash") {
		t.Fatalf("unexpected enforced DenyFinding: ok=%v %+v", ok, enfDeny)
	}

	obsDeny, ok := DenyFinding(Request{Event: EventPostToolUse, At: at}, Decision{SessionSID: "osn_1", Verdict: VerdictDeny, Enforced: true})
	if !ok || obsDeny.Severity != model.SeverityMedium || !strings.Contains(obsDeny.Title, "unknown") {
		t.Fatalf("unexpected observed DenyFinding: ok=%v %+v", ok, obsDeny)
	}

	if detailHash("ab", "c") == detailHash("a", "bc") {
		t.Fatalf("detailHash must be length-prefixed to avoid concatenation collisions")
	}
}
