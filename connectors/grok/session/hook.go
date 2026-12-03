// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"encoding/json"
	"strings"
)

// hook.go is the INBOUND half of the Grok Build hook wire: the event names and the payload
// Grok hands a hook command on stdin.
//
// ⛔ PROVENANCE, AND ITS TWO HALVES ARE DIFFERENT — do not mix them up when reading this.
//
// The names, fields and exit codes are taken LITERALLY from
// `docs.x.ai/build/features/hooks`, read on 2026-08-18. The official repository is pinned at
// `xai-org/grok-build @ d71f6e0c1f5acc5469e503e192fe14824e6f8c90` (2026-08-17T18:48:25Z),
// which is the ONLY immutable anchor available: the release feed is EMPTY and the
// root `Cargo.toml` is a workspace manifest with no version of its own.
//
// ⛔⛔ CORRECTED ON 2026-08-19 AGAINST THE SOURCE, AND THE DOCUMENTATION WAS WRONG. The above
// was written by reading `docs.x.ai/build/features/hooks`, which shows the events in PascalCase
// (`SessionStart`, `PreToolUse`). **The wire does not carry that.** The repository is public and in the
// commit already pinned it says, in `crates/codegen/xai-grok-hooks/src/event.rs`:
//
//	#[serde(rename_all = "camelCase")]        // ← the envelope's KEYS
//	pub struct HookEventEnvelope {
//	    pub hook_event_name: HookEventName,   // ← whose VALUE is something else
//
// and `HookEventName` derives `Serialize` with `#[serde(rename_all = "snake_case")]`, with the
// author's own comment beside it: *«`Serialize` stays derived snake_case (wire
// unchanged)»*. ⇒ **camelCase keys, snake_case event value.** `session_start`, not
// `SessionStart`.
//
// The cost of leaving it as it was was not a rename: the fourteen PascalCase constants
// matched NO real event, and `IsKnownEvent` is the deny-closed door. Every incoming event
// would have fallen into «unknown». That does not open a hole —deny-closed denies— but
// it turns the connector into a universal denier: it governs by breaking everything, which is the
// other way of governing nothing.
//
// And the table brings two more things the page does not say: there are **SIXTEEN** variants, not fourteen
// —`StopCancelled` and `SubagentEnd` were missing—, and **`SubagentStop` and `SubagentEnd` share the
// same wire value** (`subagent_stop`), so there are 15 distinct values and not 16.
//
// ⚠ What is STILL not measured, and this fix does not hide it: we have not seen a REAL payload from a
// running Grok Build binary. The source is primary source and is much better than the
// page, but installing a third party's binary is not an action this session should take
// on its own. It remains as the last mile, and now it is the only one missing.
//
// ⛔⛔ AND THE DIFFERENCE WITH CODEX THAT WOULD COST THE MOST TO ASSUME: **Grok uses camelCase**
// (`hookEventName`, `sessionId`, `workspaceRoot`) where Codex uses snake_case
// (`hook_event_name`, `session_id`). A struct copied from the sibling parses to ZERO fields and does not
// fail: `encoding/json` leaves the fields empty and goes on. The result would be a PEP that receives
// every event and recognizes none.

// The fourteen events that Grok Build's documentation declares. Grok has FOUR that Codex
// does not —`PostToolUseFailure`, `PermissionDenied`, `StopFailure`, `Notification`— and it
// lacks Codex's `PermissionRequest`. They are not equivalent lists.
// The FIFTEEN wire values, taken from the source's `hook_events!` table. The Go name
// keeps the Rust variant; the value is what travels.
const (
	EventSessionStart       = "session_start"
	EventSessionEnd         = "session_end"
	EventUserPromptSubmit   = "user_prompt_submit"
	EventPreToolUse         = "pre_tool_use"
	EventPostToolUse        = "post_tool_use"
	EventPostToolUseFailure = "post_tool_use_failure"
	EventPermissionDenied   = "permission_denied"
	EventStop               = "stop"
	EventStopFailure        = "stop_failure"
	EventStopCanceled       = "stop_cancelled" //nolint:misspell // wire value, kept for compatibility
	EventNotification       = "notification"
	EventSubagentStart      = "subagent_start"
	// EventSubagentStop covers TWO Rust variants: `SubagentStop` and `SubagentEnd` declare the
	// same `display`, so on the wire they are indistinguishable. Modeling them separately here
	// would invent a distinction that the protocol does not carry.
	EventSubagentStop = "subagent_stop"
	EventPreCompact   = "pre_compact"
	EventPostCompact  = "post_compact"
)

// knownEvents is the CLOSED set. An event outside it is deny-closed (see render.go).
// It is a map and not a chain of comparisons on purpose: a `||` chain widens by
// oversight with one `||` too many, and a map does not.
var knownEvents = map[string]struct{}{
	EventSessionStart:       {},
	EventSessionEnd:         {},
	EventUserPromptSubmit:   {},
	EventPreToolUse:         {},
	EventPostToolUse:        {},
	EventPostToolUseFailure: {},
	EventPermissionDenied:   {},
	EventStop:               {},
	EventStopFailure:        {},
	EventStopCanceled:       {},
	EventNotification:       {},
	EventSubagentStart:      {},
	EventSubagentStop:       {},
	EventPreCompact:         {},
	EventPostCompact:        {},
}

// eventAliases maps the spellings that Grok ITSELF accepts when reading (its `from_key_str`, same
// table) onto the wire value. It does not widen the known set: it maps synonyms of members
// already inside it, and whatever it does not recognize remains unknown.
//
// ⛔ Why it exists and it is not decoration: the wire only carries snake_case, but `GROK_HOOK_EVENT` —the
// second route, the one that saves a truncated stdin— is set by the agent and we have not measured its spelling; and
// Grok's public page teaches PascalCase, so a hook written following it sends that.
// Normalizing is what upstream does; denying over the spelling would be denying over a detail that
// they themselves consider equivalent.
var eventAliases = map[string]string{
	"SessionStart": EventSessionStart, "sessionStart": EventSessionStart,
	"SessionEnd": EventSessionEnd, "sessionEnd": EventSessionEnd,
	"UserPromptSubmit": EventUserPromptSubmit, "beforeSubmitPrompt": EventUserPromptSubmit,
	"PreToolUse": EventPreToolUse, "preToolUse": EventPreToolUse,
	"beforeShellExecution": EventPreToolUse,
	"PostToolUse":          EventPostToolUse, "postToolUse": EventPostToolUse,
	"afterShellExecution": EventPostToolUse,
	"PostToolUseFailure":  EventPostToolUseFailure, "postToolUseFailure": EventPostToolUseFailure,
	"PermissionDenied": EventPermissionDenied, "permissionDenied": EventPermissionDenied,
	"Stop":        EventStop,
	"StopFailure": EventStopFailure, "stopFailure": EventStopFailure,
	"StopCancelled": EventStopCanceled, "stopCancelled": EventStopCanceled,
	"Notification":  EventNotification,
	"SubagentStart": EventSubagentStart, "subagentStart": EventSubagentStart,
	"SubagentStop": EventSubagentStop, "subagentStop": EventSubagentStop,
	// The three spellings of `SubagentEnd` collapse to the SAME value, as above.
	"SubagentEnd": EventSubagentStop, "subagent_end": EventSubagentStop,
	"subagentEnd": EventSubagentStop,
	"PreCompact":  EventPreCompact, "preCompact": EventPreCompact,
	"PostCompact": EventPostCompact, "postCompact": EventPostCompact,
}

// CanonicalEvent returns the wire value of a known spelling, or the input as is if it does not
// recognize it — letting the original through is right: the one who decides is `IsKnownEvent`, and an
// unknown has to remain unknown.
// ⛔ It does NOT trim whitespace on purpose: an extra space is NOT an alternative spelling, it is a
// malformed body, and `IsKnownEvent("pre_tool_use ")` has to remain false. The
// trimming is done by whoever parses, before calling here — mixing them would widen the
// closed set through a path nobody reviewed.
func CanonicalEvent(event string) string {
	if _, ok := knownEvents[event]; ok {
		return event
	}
	if c, ok := eventAliases[event]; ok {
		return c
	}
	return event
}

// IsKnownEvent says whether the event has a contract in this connector. An unknown event is not
// an error: it is a DENY, because a Grok version that adds an event must not silently
// acquire an ungoverned path.
func IsKnownEvent(event string) bool {
	_, ok := knownEvents[CanonicalEvent(event)]
	return ok
}

// KnownEvents returns the closed set, so that the composition root can check
// coverage without importing the map.
func KnownEvents() []string {
	out := make([]string, 0, len(knownEvents))
	for e := range knownEvents {
		out = append(out, e)
	}
	return out
}

// HookPayload is the union of the documented fields. Grok sends one object per event with only
// the fields of that event; modeling the union keeps the PEP's dispatch in one place, and each
// consumer checks what it needs instead of assuming presence.
type HookPayload struct {
	HookEventName string `json:"hookEventName"`
	SessionID     string `json:"sessionId"`
	Cwd           string `json:"cwd,omitempty"`
	WorkspaceRoot string `json:"workspaceRoot,omitempty"`
	// Timestamp, TranscriptPath, ClientIdentifier and PromptID are declared by the source's envelope
	// (`HookEventEnvelope`) and were missing here. The last three are `Option`, so they go
	// `omitempty`; `timestamp` is NOT and always arrives.
	Timestamp        string `json:"timestamp,omitempty"`
	TranscriptPath   string `json:"transcriptPath,omitempty"`
	ClientIdentifier string `json:"clientIdentifier,omitempty"`
	PromptID         string `json:"promptId,omitempty"`
	// ⭐ PermissionMode is the envelope's GOVERNANCE field, and the one that cost the most to omit:
	// the source documents its four values literally —`default`, `auto`, `plan`,
	// `bypassPermissions`— so the agent itself tells us when it is running WITHOUT asking
	// permissions. A session observation that does not carry it cannot tell a governed
	// session from one that skipped the gate.
	PermissionMode string          `json:"permissionMode,omitempty"`
	ToolName       string          `json:"toolName,omitempty"`
	ToolInput      json.RawMessage `json:"toolInput,omitempty"`
}

// The environment variables that Grok sets in addition to stdin. They are declared because they are the ONLY route
// when the body does not parse: a deny has to be emitted all the same, and for that at least
// the event has to be known.
const (
	EnvHookEvent     = "GROK_HOOK_EVENT"
	EnvHookName      = "GROK_HOOK_NAME"
	EnvSessionID     = "GROK_SESSION_ID"
	EnvWorkspaceRoot = "GROK_WORKSPACE_ROOT"
)

// maxHookBody bounds an incoming payload. Only `toolInput` is unbounded in principle.
const maxHookBody = 1 << 20 // 1 MiB

// ParseHookPayload decodes a payload. One that does not parse still returns the event
// name when it can be recovered, because the deny-closed response has to be emitted anyway
// and the event decides how.
//
// ⛔ `env` IS NOT A CONVENIENCE PARAMETER FOR TESTS, and I write this because the first
//
//	version did not have it and its two recovery cells came out RED: recovering the event
//	by reading the JSON **only works if the JSON is well-formed**, and a truncated body —the
//	most likely malformation of all, and the one a cut-off stdin produces— does not parse, so it
//	returned "" and the deny would have been emitted in the strictest form for not knowing the event.
//
//	A recovery that requires the body to be healthy is not a recovery. The second route
//	is given by the agent itself and is documented: Grok sets `GROK_HOOK_EVENT` in the environment
//	IN ADDITION to sending the body on stdin. One channel is not corrupted by the other.
//
//	It is passed explicitly instead of calling `os.Getenv` inside: a package that reads the environment on
//	its own cannot be tested without polluting the process, and here the environment is an INPUT of the
//	contract, not ambient. `nil` is valid and means «there is no second route».
func ParseHookPayload(body []byte, env func(string) string) (HookPayload, bool) {
	if len(body) > maxHookBody {
		return HookPayload{HookEventName: RecoverEvent(body[:maxHookBody], env)}, false
	}
	var p HookPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return HookPayload{HookEventName: RecoverEvent(body, env)}, false
	}
	p.HookEventName = CanonicalEvent(strings.TrimSpace(p.HookEventName))
	p.SessionID = strings.TrimSpace(p.SessionID)
	p.ToolName = strings.TrimSpace(p.ToolName)
	if p.HookEventName == "" || p.SessionID == "" {
		// It parsed, but what is mandatory is missing. The environment can complete the event; NOT the
		// sessionId, because an invented identifier would tie observations to the wrong
		// session. Lack of identity is lack of identity.
		if p.HookEventName == "" {
			p.HookEventName = RecoverEvent(body, env)
		}
		return p, false
	}
	return p, true
}

// RecoverEvent recovers the event name through the two routes Grok offers, in order: the
// body, and failing that, the environment. It returns "" when neither answers, and "" routes to the strictest
// deny-closed — never to a convenient default event.
func RecoverEvent(body []byte, env func(string) string) string {
	if e := EventNameOf(body); e != "" {
		return e
	}
	if env == nil {
		return ""
	}
	// It is validated against the closed set: the environment can be set by anyone who launches the
	// process, so an arbitrary value here cannot become a recognized event.
	if e := CanonicalEvent(strings.TrimSpace(env(EnvHookEvent))); IsKnownEvent(e) {
		return e
	}
	return ""
}

// EventNameOf recovers `hookEventName` from a body that may not parse in full. It returns ""
// when it cannot, and "" routes to the strictest deny-closed — NEVER to a convenient default
// event. Guessing `PreToolUse` here would emit a verdict that a `Stop` does not honor.
func EventNameOf(body []byte) string {
	var probe struct {
		HookEventName string `json:"hookEventName"`
	}
	if json.Unmarshal(body, &probe) == nil {
		return CanonicalEvent(strings.TrimSpace(probe.HookEventName))
	}
	return ""
}
