// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestEventAliasesExhaustiveNormalizationP42(t *testing.T) {
	t.Parallel()

	aliases := map[string]string{
		"sessionStart":        EventSessionStart,
		"SessionEnd":          EventSessionEnd,
		"sessionEnd":          EventSessionEnd,
		"UserPromptSubmit":    EventUserPromptSubmit,
		"PostToolUse":         EventPostToolUse,
		"postToolUse":         EventPostToolUse,
		"afterShellExecution": EventPostToolUse,
		"PostToolUseFailure":  EventPostToolUseFailure,
		"postToolUseFailure":  EventPostToolUseFailure,
		"PermissionDenied":    EventPermissionDenied,
		"permissionDenied":    EventPermissionDenied,
		"Stop":                EventStop,
		"StopFailure":         EventStopFailure,
		"stopFailure":         EventStopFailure,
		"StopCancelled":       EventStopCanceled,
		"stopCancelled":       EventStopCanceled,
		"Notification":        EventNotification,
		"SubagentStart":       EventSubagentStart,
		"subagentStart":       EventSubagentStart,
		"SubagentStop":        EventSubagentStop,
		"subagentStop":        EventSubagentStop,
		"PreCompact":          EventPreCompact,
		"preCompact":          EventPreCompact,
		"PostCompact":         EventPostCompact,
		"postCompact":         EventPostCompact,
	}

	for alias, want := range aliases {
		if got := CanonicalEvent(alias); got != want {
			t.Errorf("CanonicalEvent(%q) = %q, want %q", alias, got, want)
		}
		if !IsKnownEvent(alias) {
			t.Errorf("IsKnownEvent(%q) = false, want true", alias)
		}
	}
}

func TestParseHookPayloadTrimmingAndMissingEventRecoveryP42(t *testing.T) {
	t.Parallel()

	// Valid payload with surrounding whitespace in hookEventName, sessionId, and toolName.
	raw := []byte(`{"hookEventName":"  PostToolUse  ","sessionId":"  sess-42  ","toolName":"  Read  "}`)
	p, ok := ParseHookPayload(raw, nil)
	if !ok {
		t.Fatalf("ParseHookPayload valid padded payload failed: %+v", p)
	}
	if p.HookEventName != EventPostToolUse || p.SessionID != "sess-42" || p.ToolName != "Read" {
		t.Fatalf("trimmed fields mismatch: %+v", p)
	}

	// Missing hookEventName with valid sessionId: returns ok=false, but recovers event from env.
	env := func(k string) string {
		if k == EnvHookEvent {
			return "  PreToolUse  "
		}
		return ""
	}
	missingEvent := []byte(`{"sessionId":"sess-42","toolName":"Bash"}`)
	p2, ok := ParseHookPayload(missingEvent, env)
	if ok {
		t.Fatalf("payload without hookEventName must return ok=false: %+v", p2)
	}
	if p2.HookEventName != EventPreToolUse {
		t.Errorf("recovered HookEventName = %q, want %q", p2.HookEventName, EventPreToolUse)
	}
	if p2.SessionID != "sess-42" {
		t.Errorf("SessionID = %q, want sess-42", p2.SessionID)
	}
}

func TestRecoverEventPriorityAndAliasP42(t *testing.T) {
	t.Parallel()

	env := func(k string) string {
		if k == EnvHookEvent {
			return "beforeShellExecution"
		}
		return ""
	}

	// Body takes precedence over env when body has a hookEventName.
	body := []byte(`{"hookEventName":"StopFailure"}`)
	if got := RecoverEvent(body, env); got != EventStopFailure {
		t.Errorf("body precedence = %q, want %q", got, EventStopFailure)
	}

	// Broken body falls back to env and normalizes the alias.
	if got := RecoverEvent([]byte(`{"hookEventName":`), env); got != EventPreToolUse {
		t.Errorf("env alias fallback = %q, want %q", got, EventPreToolUse)
	}

	// Empty body with nil env returns empty string.
	if got := RecoverEvent(nil, nil); got != "" {
		t.Errorf("nil body & nil env = %q, want empty", got)
	}
}

func TestRenderDenyOmitEmptyReasonAndNonCanonicalEventP42(t *testing.T) {
	t.Parallel()

	// Empty reason is omitted from JSON output (omitempty) while exit code remains 2.
	out, code, expressed := Render(EventPreToolUse, VerdictDeny, "")
	if !expressed || code != ExitDeny {
		t.Fatalf("Render empty reason = (code=%d, expressed=%v), want (2, true)", code, expressed)
	}
	if strings.Contains(string(out), `"reason"`) {
		t.Errorf("empty reason should be omitted from JSON, got %s", out)
	}
	var decoded map[string]string
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("unmarshal deny body: %v", err)
	}
	if decoded["decision"] != "deny" {
		t.Errorf("decision = %q, want deny", decoded["decision"])
	}

	// Render, CanVeto, and Posture require canonical wire names; PascalCase alias is not vetoable.
	out2, code2, expressed2 := Render("PreToolUse", VerdictDeny, "blocked")
	if expressed2 || code2 != ExitAllow || len(out2) != 0 {
		t.Errorf("non-canonical PreToolUse render = (%q, %d, %v), want (empty, 0, false)", out2, code2, expressed2)
	}
	if CanVeto("PreToolUse") {
		t.Error("CanVeto must require canonical wire name pre_tool_use")
	}
	if got := Posture("PreToolUse"); got != model.PostureObserved {
		t.Errorf("Posture(PreToolUse) = %q, want %q", got, model.PostureObserved)
	}
}
