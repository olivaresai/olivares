// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/json"
	"slices"
	"unicode"

	"github.com/olivaresai/olivares/core/model"
)

// stream-json is Claude Code's headless protocol (`--output-format stream-json`):
// newline-delimited JSON, one message object per line. We parse only the MINIMAL
// envelope needed to drive the lifecycle — the session id (to enable --resume),
// the message type (activity), and a refusal/stop hint. The frame BODY (prompts,
// completions, tool args) is NEVER decoded or persisted (minimal-data, docs/SECURITY-HARDENING.md
// §3): a frame that does not parse, or carries fields we do not read, is bridged
// to attach clients verbatim but contributes nothing to stored state.

// streamJSONFrame is the minimal envelope of one stream-json line.
type streamJSONFrame struct {
	// Type is the message type ("system","assistant","user","result","stream_event",…).
	Type string `json:"type"`
	// Subtype qualifies a system message ("init", "api_retry", …).
	Subtype string `json:"subtype"`
	// SessionID is present on the init message (and echoed on others); it is the
	// UUID `claude --resume <id>` reattaches to.
	SessionID string `json:"session_id"`
	// Error and ErrorStatus are an api_retry's cause ("authentication_failed") and
	// the provider's HTTP status: metadata about the call, never its content.
	Error       string `json:"error"`
	ErrorStatus int    `json:"error_status"`
	// IsError marks a result the provider ended in an error (an API failure, a usage
	// limit) under the subtype "success": a flag about the turn, never its content.
	// Read leniently: a malformed flag must not cost the frame that ends the turn.
	IsError lenientBool `json:"is_error"`
	// PermissionMode is the tool's own mode, on the init frame and on the
	// system/status frame Claude Code sends when the mode changes: a word about the
	// session, not its content.
	PermissionMode string `json:"permissionMode"`
	// IsReplay marks Claude Code's echo of an input it read (--replay-user-messages);
	// ParentToolUseID is set when the frame belongs to a subagent's conversation. Origin
	// and IsSynthetic mark a message the tool wrote itself, such as the notice that a
	// background task or a subagent finished (origin.kind "task-notification", recorded
	// from Claude Code 2.1.309). They are kept raw and read leniently: an unexpected shape
	// there must not cost the frame (a result ends a turn). Only the envelope is read.
	IsReplay        lenientBool     `json:"isReplay"`
	ParentToolUseID json.RawMessage `json:"parent_tool_use_id"`
	Origin          json.RawMessage `json:"origin"`
	IsSynthetic     lenientBool     `json:"isSynthetic"`
}

// inputReplay reports Claude Code's echo of one input of the session itself: the tool
// read it, into a new turn or into the turn that is running. A subagent's message and a
// message the tool wrote itself are not inputs.
func (f streamJSONFrame) inputReplay() bool {
	return f.Type == "user" && bool(f.IsReplay) && !bool(f.IsSynthetic) && absentJSON(f.ParentToolUseID) && absentJSON(f.Origin)
}

// absentJSON reports a field that is missing or null.
func absentJSON(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) == 0 || bytes.Equal(raw, []byte("null"))
}

// refusedCredential reports an api_retry for a credential the provider refused:
// retrying cannot change the answer.
func (f streamJSONFrame) refusedCredential() bool {
	return f.Type == "system" && f.Subtype == "api_retry" &&
		(f.Error == "authentication_failed" || f.ErrorStatus == 401 || f.ErrorStatus == 403)
}

// parseStreamJSON decodes the minimal envelope of one NDJSON output line. ok is
// false for a non-JSON line (a stray log line on stdout) — such a line is still
// bridged to attach clients, it just yields no state signal.
func parseStreamJSON(line []byte) (streamJSONFrame, bool) {
	var f streamJSONFrame
	if err := json.Unmarshal(line, &f); err != nil {
		return streamJSONFrame{}, false
	}
	return f, true
}

// controlFrame reports whether a raw input line would act on the session rather
// than be a turn in it. Claude Code's stdin takes more than turns: control
// requests (set_permission_mode, set_model, ...), environment updates, a
// bash_command it runs with no permission check, transcript and workflow frames,
// and each release may add one. So a JSON object passes only as a user message;
// the engine alone sends the rest (interrupt, stop task) and never through here.
// The type is read as the tool reads it, the exact key with the last duplicate
// winning, not through a struct, whose decoder folds case, and after the
// whitespace and byte order mark a JavaScript trim removes. An object this
// decoder cannot read (nested past its depth limit) cannot be ruled out, so it
// counts as one; plain text does not.
func controlFrame(line []byte) bool {
	line = bytes.TrimFunc(line, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' })
	var f map[string]json.RawMessage
	if err := json.Unmarshal(line, &f); err != nil {
		return bytes.HasPrefix(line, []byte("{"))
	}
	var typ string
	return json.Unmarshal(f["type"], &typ) != nil || typ != "user"
}

// isInit reports whether the frame is the session-establishing init message that
// carries the resumable session id.
func (f streamJSONFrame) isInit() bool {
	return f.Type == "system" && f.Subtype == "init" && f.SessionID != ""
}

// isResult reports whether the frame is a turn's result message — the one that
// carries the METERING of what the turn cost (runtime_usage.go decodes it).
//
// Metering is not the frame BODY this file refuses to decode: a token count and a
// price are numbers about a turn, not the prompt, the completion or a tool
// argument. Nothing else in the result frame is read.
func (f streamJSONFrame) isResult() bool { return f.Type == "result" }

// isCommandsChanged reports Claude Code's own notice that the commands, skills or agents
// it offers changed (a file appeared in a folder it watches, a plugin was reloaded).
// The frame carries the new list; the engine only notes that its copy is out of date
// and asks the tool again (tool_commands.go).
func (f streamJSONFrame) isCommandsChanged() bool {
	return f.Type == "system" && f.Subtype == "commands_changed"
}

// toolMode is the mode the tool reports on this frame, "" when it reports none.
func (f streamJSONFrame) toolMode() string {
	if f.Type != "system" || (f.Subtype != "init" && f.Subtype != "status") {
		return ""
	}
	return toolModeValue(f.PermissionMode)
}

// inputEnvelope is what names the input of a stream-json user message: the uuid of the
// message, and on Claude Code's replay of it the input_id the engine stamped.
type inputEnvelope struct {
	Type     string  `json:"type"`
	UUID     string  `json:"uuid"`
	IsReplay bool    `json:"isReplay"`
	InputID  *string `json:"input_id"`
}

// inputID is the uuid of a user message, when it is one.
func (f inputEnvelope) inputID() string {
	if f.Type != "user" {
		return ""
	}
	id, err := model.ParseID(f.UUID)
	if err != nil {
		return ""
	}
	return id.String()
}

// lineInputID is the input id of a stream-json user line: its uuid (claudeTextTurn
// writes one on every message the engine encodes).
func lineInputID(line []byte) string {
	var f inputEnvelope
	if json.Unmarshal(line, &f) != nil {
		return ""
	}
	return f.inputID()
}

// stampReplayInput names, on Claude Code's replay of a message it read
// (--replay-user-messages), the input it is: the replay keeps the message's uuid, the id
// the message's turn is kept under (run_checkpoints.go). Every other frame passes as is.
func stampReplayInput(frame []byte) []byte {
	if !bytes.HasPrefix(frame, []byte("{")) || !bytes.Contains(frame, []byte(`"isReplay":true`)) {
		return frame
	}
	var f inputEnvelope
	if json.Unmarshal(frame, &f) != nil || !f.IsReplay || f.InputID != nil {
		return frame
	}
	id := f.inputID()
	if id == "" {
		return frame
	}
	return slices.Concat([]byte(`{"input_id":"`+id+`",`), frame[1:])
}

// lenientBool reads a JSON boolean and ignores any other value, as the limit reader
// does (runtime_limit.go), so one malformed field does not reject its whole frame.
type lenientBool bool

func (b *lenientBool) UnmarshalJSON(data []byte) error {
	var v bool
	if json.Unmarshal(data, &v) == nil {
		*b = lenientBool(v)
	}
	return nil
}
