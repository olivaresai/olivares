// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/json"
)

// Kimi Code 2.7.3 (read from the published package, @moonshot-ai/kimi-code dist/main.mjs)
// names a call's kind and input in a tool_call update only once the call runs, after its
// approval. Its permission request names the call's id and the tool's name and nothing to
// review (buildPermissionToolCallUpdate), so every request was refused. Before the
// request it streams the call: a tool_call with status pending, the tool's name as title
// and its kind (toolCallLazyCreateToSessionUpdate), then tool_call_update frames whose one
// text content is the call's arguments so far (toolCallDeltaToSessionUpdate). The call it
// runs takes its input from JSON.parse of that same text, whole (parseToolCallArguments).
// kimiStreamedCall gives the facts reader the whole text as the call's input, joined to
// the name and kind of its first frame; text that is not yet one JSON object is no input.

// kimiCall is the first frame of a call Kimi Code is streaming.
type kimiCall struct {
	title, kind string
}

// maxKimiCalls bounds kimiCalls as maxACPToolFacts bounds toolFacts.
const maxKimiCalls = maxACPToolFacts

// kimiStreamedCall returns the frame observeToolCall reads: for a frame of a call's
// stream, that frame with the streamed text as its rawInput; any other frame unchanged,
// and that call's stream forgotten. Called with s.mu held.
func (s *acpSession) kimiStreamedCall(raw json.RawMessage) json.RawMessage {
	var frame struct {
		SessionUpdate string          `json:"sessionUpdate"`
		ToolCallID    string          `json:"toolCallId"`
		Status        string          `json:"status"`
		Title         *string         `json:"title"`
		Kind          *string         `json:"kind"`
		RawInput      json.RawMessage `json:"rawInput"`
		Locations     json.RawMessage `json:"locations"`
		Content       []struct {
			Type    string `json:"type"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &frame) != nil || frame.ToolCallID == "" ||
		(frame.SessionUpdate != "tool_call" && frame.SessionUpdate != "tool_call_update") {
		return raw
	}
	text, oneText := "", len(frame.Content) == 1 && frame.Content[0].Type == "content" && frame.Content[0].Content.Type == "text"
	if oneText {
		text = frame.Content[0].Content.Text
	}
	plain := oneText && len(frame.RawInput) == 0 && len(frame.Locations) == 0 && !jsonKeysRepeat(raw)
	call, streaming := s.kimiCalls[frame.ToolCallID]
	switch {
	case plain && frame.SessionUpdate == "tool_call" && frame.Status == "pending" &&
		frame.Title != nil && *frame.Title != "" && frame.Kind != nil && *frame.Kind != "":
		call = kimiCall{title: *frame.Title, kind: *frame.Kind}
		if s.kimiCalls == nil || len(s.kimiCalls) >= maxKimiCalls {
			s.kimiCalls = map[string]kimiCall{}
		}
		s.kimiCalls[frame.ToolCallID] = call
	case plain && streaming && frame.SessionUpdate == "tool_call_update" && frame.Status == "in_progress" &&
		frame.Title == nil && frame.Kind == nil:
	default:
		delete(s.kimiCalls, frame.ToolCallID)
		return raw
	}
	input := bytes.TrimSpace([]byte(text))
	if len(input) == 0 || input[0] != '{' || !json.Valid(input) {
		input = nil
	}
	joined, err := json.Marshal(struct {
		SessionUpdate string          `json:"sessionUpdate"`
		ToolCallID    string          `json:"toolCallId"`
		Title         string          `json:"title"`
		Kind          string          `json:"kind"`
		RawInput      json.RawMessage `json:"rawInput,omitempty"`
	}{frame.SessionUpdate, frame.ToolCallID, call.title, call.kind, input})
	if err != nil {
		return raw
	}
	return joined
}
