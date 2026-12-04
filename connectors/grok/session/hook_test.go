// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
)

// ⛔ THE CELL THAT JUSTIFIES THE PACKAGE. Grok uses camelCase and Codex snake_case, and a struct
// copied from the sibling **does not fail at parsing**: `encoding/json` leaves the fields empty and
// returns nil. The PEP would receive every event and recognize none, allowing everything.
//
// `encoding/json` matching ignores CASE but not PUNCTUATION, so
// `hook_event_name` does not match `hookEventName` — which is exactly what makes the
// error dangerous and what this cell pins.
//
// THE MUTATION: put the tags in snake_case and this goes red in both directions.
func TestPayloadEsCamelCaseNoSnakeCase(t *testing.T) {
	t.Parallel()

	enGrok := []byte(`{"hookEventName":"PreToolUse","sessionId":"s-1","cwd":"/w","workspaceRoot":"/w","toolName":"bash"}`)
	p, ok := ParseHookPayload(enGrok, nil)
	if !ok {
		t.Fatalf("a legitimate Grok payload did not parse: %+v", p)
	}
	if p.HookEventName != EventPreToolUse || p.SessionID != "s-1" || p.ToolName != "bash" {
		t.Fatalf("fields misread from a camelCase payload: %+v", p)
	}
	if p.WorkspaceRoot != "/w" {
		t.Fatalf("workspaceRoot was not read: %+v", p)
	}

	// The other direction, and without it the one above is satisfied by a struct that accepts BOTH:
	// a payload with Codex's shape must NOT parse as if it were Grok's.
	enCodex := []byte(`{"hook_event_name":"PreToolUse","session_id":"s-1","tool_name":"bash"}`)
	q, ok := ParseHookPayload(enCodex, nil)
	if ok {
		t.Fatalf("a payload with CODEX's shape parsed as Grok — the wire would be open: %+v", q)
	}
	if q.HookEventName != "" || q.SessionID != "" {
		t.Fatalf("se leyeron campos de un payload snake_case: %+v", q)
	}
}

// The closed set, with its count. A number here is not ceremony: if a Grok version
// adds an event and someone puts it in the list without looking at the rest of the wire, this forces it to
// come through here and decide its mechanism in render.go.
func TestConjuntoDeEventosEsCerradoYCompleto(t *testing.T) {
	t.Parallel()

	// ⛔ WIRE VALUES, not page names. They come from the `hook_events!` table of
	//    `crates/codegen/xai-grok-hooks/src/event.rs` at the pinned commit of xAI's public
	//    repository: the enum derives `Serialize` with `rename_all = "snake_case"` and its author
	//    notes it beside it — «Serialize stays derived snake_case (wire unchanged)».
	//
	//    There are FIFTEEN and not sixteen because `SubagentStop` and `SubagentEnd` declare the same
	//    `display`; on the wire they are the same value.
	quiere := []string{
		"notification", "permission_denied", "post_compact", "post_tool_use",
		"post_tool_use_failure", "pre_compact", "pre_tool_use", "session_end",
		"session_start", "stop", "stop_cancelled", "stop_failure", "subagent_start", //nolint:misspell // wire value, kept for compatibility
		"subagent_stop", "user_prompt_submit",
	}
	got := KnownEvents()
	sort.Strings(got)
	if len(got) != len(quiere) {
		t.Fatalf("the documentation declares %d events and the connector knows %d: %v", len(quiere), len(got), got)
	}
	for i := range quiere {
		if got[i] != quiere[i] {
			t.Fatalf("event %d: want %q, got %q", i, quiere[i], got[i])
		}
	}

	// ⛔ THE FOUR THAT CODEX DOES NOT HAVE. They are named because the real risk is copying the sibling's
	//    list: the four would fall outside the closed set and therefore deny-closed —
	//    safe, but useless, and nobody would know why the agent complains.
	for _, e := range []string{"post_tool_use_failure", "permission_denied", "stop_failure", "notification"} {
		if !IsKnownEvent(e) {
			t.Fatalf("%s is Grok's and not Codex's: missing from the set", e)
		}
	}
	// And Codex's that Grok does NOT have, in the opposite direction.
	if IsKnownEvent("permission_request") || IsKnownEvent("PermissionRequest") {
		t.Fatal("PermissionRequest is Codex's; Grok does not declare it and it must not be here")
	}
	if IsKnownEvent("") || IsKnownEvent("pre_tool_use ") || IsKnownEvent("pretooluse") {
		t.Fatal("the closed set admitted a variant that the documentation does not declare")
	}
}

// A body that does not parse must still deliver the event when it can be recovered: the
// deny has to be emitted anyway and the event decides whether it can.
func TestPayloadRotoRecuperaElEvento(t *testing.T) {
	t.Parallel()

	entorno := func(k string) string {
		if k == EnvHookEvent {
			return EventPreToolUse
		}
		return ""
	}
	roto := []byte(`{"hookEventName":"PreToolUse","sessionId":`)
	p, ok := ParseHookPayload(roto, entorno)
	if ok {
		t.Fatal("a truncated JSON cannot be taken as good")
	}
	if p.HookEventName != EventPreToolUse {
		t.Fatalf("the event was not recovered from a broken body: %q", p.HookEventName)
	}
	// WITHOUT the second route, the same body cannot recover anything — and that proves that the cell
	// above measures the ENVIRONMENT and not a partial parse that does not exist.
	if q, _ := ParseHookPayload(roto, nil); q.HookEventName != "" {
		t.Fatalf("without the environment there is nowhere to recover from, and it came out %q", q.HookEventName)
	}
	// And the environment is not an open door: a value outside the closed set does not pass.
	hostil := func(k string) string {
		if k == EnvHookEvent {
			return "EventoInventado"
		}
		return ""
	}
	if q, _ := ParseHookPayload(roto, hostil); q.HookEventName != "" {
		t.Fatalf("the environment let through an event that the documentation does not declare: %q", q.HookEventName)
	}

	// And when it CANNOT be recovered, "" — never a convenient default event.
	if e := EventNameOf([]byte("no es json")); e != "" {
		t.Fatalf("EventNameOf invented an event: %q", e)
	}
	if p2, ok := ParseHookPayload([]byte(`{"hookEventName":"PreToolUse"}`), nil); ok {
		t.Fatalf("a payload WITHOUT sessionId cannot be valid: %+v", p2)
	}
}

// The size cap, with its positive control: below it goes in, above it is rejected and the event
// is still recovered.
func TestPayloadEnormeSeRechazaSinPerderElEvento(t *testing.T) {
	t.Parallel()

	entorno := func(k string) string {
		if k == EnvHookEvent {
			return EventPreToolUse
		}
		return ""
	}
	relleno := strings.Repeat("a", maxHookBody)
	grande, err := json.Marshal(HookPayload{
		HookEventName: EventPreToolUse,
		SessionID:     "s-1",
		ToolInput:     json.RawMessage(`"` + relleno + `"`),
	})
	if err != nil {
		t.Fatalf("could not build the large payload: %v", err)
	}
	if len(grande) <= maxHookBody {
		t.Fatalf("the test payload does not exceed the cap (%d <= %d)", len(grande), maxHookBody)
	}
	p, ok := ParseHookPayload(grande, entorno)
	if ok {
		t.Fatal("a body above the cap cannot be taken as good")
	}
	if p.HookEventName != EventPreToolUse {
		t.Fatalf("the event was lost when rejecting for size: %q", p.HookEventName)
	}
}

// TestTodoEventoEsSnakeCase pins the FAMILY, not a member. A cell that checks one specific event
// is satisfied by a connector with fourteen PascalCase and one right; this one fails with the first
// that is written with the spelling of the public page, which is the mistake we already made.
func TestTodoEventoEsSnakeCase(t *testing.T) {
	t.Parallel()

	for _, e := range KnownEvents() {
		if e == "" {
			t.Fatal("an empty event is not an event")
		}
		if e != strings.ToLower(e) {
			t.Fatalf("%q has uppercase: Grok's wire is snake_case, the page is not", e)
		}
		for _, r := range e {
			if (r < 'a' || r > 'z') && r != '_' {
				t.Fatalf("%q has %q, and wire values are [a-z_]", e, r)
			}
		}
	}
	// Positive control: if `KnownEvents` returned empty, the loop above would pass without
	// checking anything. It is the exact shape of a probe that answers the same for every input.
	if len(KnownEvents()) != 15 {
		t.Fatalf("want 15 wire events, got %d", len(KnownEvents()))
	}
}

// TestGrafiasAlternativasNormalizan covers the two routes by which a spelling that
// is not the wire's can arrive: the public page teaches PascalCase, and `GROK_HOOK_EVENT` is set by the
// agent. Normalizing is what Grok itself does in `from_key_str`.
func TestGrafiasAlternativasNormalizan(t *testing.T) {
	t.Parallel()

	casos := map[string]string{
		"PreToolUse":           EventPreToolUse,
		"preToolUse":           EventPreToolUse,
		"beforeShellExecution": EventPreToolUse,
		"SessionStart":         EventSessionStart,
		"beforeSubmitPrompt":   EventUserPromptSubmit,
		// The three spellings of SubagentEnd collapse to the value of SubagentStop: the `display` is the
		// same in the source, so the wire does not tell them apart.
		"SubagentEnd":  EventSubagentStop,
		"subagent_end": EventSubagentStop,
		"subagentEnd":  EventSubagentStop,
	}
	for grafia, quiere := range casos {
		if got := CanonicalEvent(grafia); got != quiere {
			t.Fatalf("CanonicalEvent(%q) = %q, want %q", grafia, got, quiere)
		}
		if !IsKnownEvent(grafia) {
			t.Fatalf("%q is a spelling that Grok itself accepts and here it comes out unknown", grafia)
		}
	}
	// And the direction that matters most: normalizing does NOT widen the set. An event that does not
	// exist still does not exist, and a space is not a spelling.
	for _, e := range []string{"PermissionRequest", "preToolUseX", "pre_tool_use ", "PRE_TOOL_USE"} {
		if IsKnownEvent(e) {
			t.Fatalf("%q is not a Grok event and the connector takes it as known", e)
		}
	}
}

// TestSobreCompletoDelFuente pins the fields the envelope declares and that were missing. The one that
// rules is `permissionMode`: its four values are literally in the source, and without it an
// observation cannot tell a governed session from one launched with permissions skipped.
func TestSobreCompletoDelFuente(t *testing.T) {
	t.Parallel()

	cuerpo := []byte(`{"hookEventName":"pre_tool_use","sessionId":"s-1","cwd":"/w",` +
		`"workspaceRoot":"/w","timestamp":"2026-08-19T06:00:00Z","transcriptPath":"/t.jsonl",` +
		`"clientIdentifier":"grok-cli","promptId":"p-9","permissionMode":"bypassPermissions",` +
		`"toolName":"Bash"}`)
	p, ok := ParseHookPayload(cuerpo, nil)
	if !ok {
		t.Fatal("a complete and well-formed envelope has to parse")
	}
	for campo, tiene := range map[string]string{
		"timestamp":        p.Timestamp,
		"transcriptPath":   p.TranscriptPath,
		"clientIdentifier": p.ClientIdentifier,
		"promptId":         p.PromptID,
		"permissionMode":   p.PermissionMode,
	} {
		if tiene == "" {
			t.Fatalf("%s arrived in the body and the connector lost it", campo)
		}
	}
	if p.PermissionMode != "bypassPermissions" {
		t.Fatalf("permissionMode = %q, want bypassPermissions", p.PermissionMode)
	}
}
