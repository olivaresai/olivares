// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"os"
	"slices"
	"testing"
)

// A result frame ends the turn and settles its row. A malformed is_error flag must not
// make the whole frame unreadable, or the turn never ends.
func TestResultFrameWithMalformedIsErrorStillEndsTheTurn(t *testing.T) {
	for line, wantErr := range map[string]bool{
		`{"type":"result","subtype":"success","is_error":true}`:  true,
		`{"type":"result","subtype":"success","is_error":false}`: false,
		`{"type":"result","subtype":"success","is_error":"yes"}`: false,
		`{"type":"result","subtype":"success","is_error":1}`:     false,
	} {
		frame, ok := parseStreamJSON([]byte(line))
		if !ok || !frame.isResult() {
			t.Fatalf("%s: frame not read as a result (ok=%v)", line, ok)
		}
		if bool(frame.IsError) != wantErr {
			t.Fatalf("%s: is_error=%v, want %v", line, frame.IsError, wantErr)
		}
	}
}

// A replay counts as an input the session's tool read only when it is one: a user frame the
// tool marks as replayed, outside any subagent's conversation. An unexpected shape in either
// field never counts, and never costs a result frame, which ends the turn.
func TestOnlyAWellFormedReplayOfTheSessionsOwnInputIsAnInput(t *testing.T) {
	for line, want := range map[string]bool{
		`{"type":"user","isReplay":true,"parent_tool_use_id":null}`:      true,
		`{"type":"user","isReplay":true}`:                                true,
		`{"type":"user","isReplay":true,"parent_tool_use_id":"toolu_1"}`: false,
		`{"type":"user","isReplay":true,"parent_tool_use_id":{"id":1}}`:  false,
		`{"type":"user","isReplay":"true","parent_tool_use_id":null}`:    false,
		`{"type":"user","isReplay":false,"parent_tool_use_id":null}`:     false,
		`{"type":"assistant","isReplay":true,"parent_tool_use_id":null}`: false,
		// A message the tool wrote itself: a background task's or a subagent's notice.
		`{"type":"user","isReplay":true,"parent_tool_use_id":null,"origin":{"kind":"task-notification"}}`: false,
		`{"type":"user","isReplay":true,"parent_tool_use_id":null,"origin":"session-task"}`:               false,
		`{"type":"user","isReplay":true,"parent_tool_use_id":null,"origin":null}`:                         true,
		`{"type":"user","isReplay":true,"parent_tool_use_id":null,"isSynthetic":true}`:                    false,
		`{"type":"user","isReplay":true,"parent_tool_use_id":null,"isSynthetic":false}`:                   true,
	} {
		frame, ok := parseStreamJSON([]byte(line))
		if !ok {
			t.Fatalf("%s: frame not read", line)
		}
		if got := frame.inputReplay(); got != want {
			t.Fatalf("%s: an input read = %v, want %v", line, got, want)
		}
	}
	for _, line := range []string{
		`{"type":"result","subtype":"success","isReplay":"yes","parent_tool_use_id":{"id":1}}`,
		`{"type":"result","subtype":"success","isReplay":1,"parent_tool_use_id":42}`,
		`{"type":"result","subtype":"success","origin":[1],"isSynthetic":"yes"}`,
	} {
		if frame, ok := parseStreamJSON([]byte(line)); !ok || !frame.isResult() {
			t.Fatalf("%s: frame not read as a result (ok=%v)", line, ok)
		}
	}
}

// claudeSubagentsFixture is Claude Code 2.1.309's own output for a turn that ran a
// background command and a subagent (the console's fixture of the same recording).
const claudeSubagentsFixture = "../../web/src/features/sessions/fixtures/claude-2.1.309-subagents.jsonl"

// Of every frame Claude Code wrote in a recorded turn, only the replay of the person's
// input is an input: the two notices it wrote when its background command and its
// subagent finished (top-level user frames, isReplay true, origin task-notification) are
// not, nor is anything else. Counted, a notice ended a steered input's turn before the
// tool ran it.
func TestOnlyThePersonsInputInARecordedClaudeTurnIsAnInput(t *testing.T) {
	data, err := os.ReadFile(claudeSubagentsFixture)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, notices []int
	for i, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		frame, ok := parseStreamJSON(line)
		if !ok {
			continue
		}
		if frame.inputReplay() {
			inputs = append(inputs, i+1)
		}
		if frame.Type == "user" && bool(frame.IsReplay) && bytes.Contains(line, []byte(`"origin":{"kind":"task-notification"`)) {
			notices = append(notices, i+1)
		}
	}
	if !slices.Equal(inputs, []int{5}) || !slices.Equal(notices, []int{30, 57}) {
		t.Fatalf("inputs at lines %v and the tool's notices at %v, want the person's input at 5 and notices at 30 and 57", inputs, notices)
	}
}
