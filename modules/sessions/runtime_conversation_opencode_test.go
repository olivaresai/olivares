// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// attachHistory attaches to the fixture's run as the console does on a fresh view
// and returns the line of each history event, in order.
func attachHistory(t *testing.T, f *moveFixture) []string {
	t.Helper()
	res := f.h.do(http.MethodGet, "/v1/m/sessions/runs/"+f.runRef+"/attach?from=0&history=1", f.admin, f.hdr)
	if res.code != http.StatusOK {
		t.Fatalf("attach status=%d %s", res.code, res.raw)
	}
	var lines []string
	for _, event := range strings.Split(res.raw, "event: history\ndata: ")[1:] {
		data, _, _ := strings.Cut(event, "\n")
		var history struct {
			Line string `json:"line"`
		}
		if err := json.Unmarshal([]byte(data), &history); err != nil || history.Line == "" {
			t.Fatalf("history event %q: %v", data, err)
		}
		lines = append(lines, history.Line)
	}
	return lines
}

// After an engine restart or upgrade the engine holds no output of an OpenCode
// session: the view is rebuilt from OpenCode's own export, as the updates its own
// session/load replay sends, each prompt and answer once and in order.
func TestAttachHTTPOpenCodeSessionShowsItsStoredConversationAfterARestart(t *testing.T) {
	f, runner := openCodeExportFixture(t, 0)
	f.stop(t)
	f.m.rt.dropLive(f.tenant, f.runRef) // what an engine restart leaves of the run

	var updates []string
	for _, line := range attachHistory(t, f) {
		var frame struct {
			Method string `json:"method"`
			Params struct {
				SessionID string          `json:"sessionId"`
				Update    json.RawMessage `json:"update"`
			} `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil || frame.Method != "session/update" || frame.Params.SessionID != openCodeTestSID {
			t.Fatalf("history line %q is not an update of the session (%v)", line, err)
		}
		updates = append(updates, string(frame.Params.Update))
	}
	want := []string{
		`{"sessionUpdate":"user_message_chunk","messageId":"msg_142b13f6e001D2aNwL1kMIzDzy","content":{"type":"text","text":"please list the directory"}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"call_1","title":"ls","status":"completed","rawInput":{"command":"ls","description":"list files"},"content":[{"type":"content","content":{"type":"text","text":"(no output)"}}]}`,
		`{"sessionUpdate":"agent_message_chunk","messageId":"msg_142b14285001EnsirBLXUg933k","content":{"type":"text","text":"ok, done"}}`,
	}
	if !slices.Equal(updates, want) {
		t.Fatalf("the view after a restart shows\n%s\nwant\n%s", strings.Join(updates, "\n"), strings.Join(want, "\n"))
	}
	// Read the way the handoff reads it: OpenCode's own export, without its plugins, offline.
	if len(runner.specs) != 1 {
		t.Fatalf("export launches = %d, want 1", len(runner.specs))
	}
	if spec := runner.specs[0]; !slices.Equal(spec.Args, []string{"--pure", "export", openCodeTestSID}) || spec.NetworkPolicy == nil || !spec.NetworkPolicy.Offline {
		t.Fatalf("export launch = %+v", spec)
	}
}

// OpenCode sends nothing of a conversation it goes on with, so a session that the engine
// resumed, after a restart or on the server that took over, shows what was said before from
// OpenCode's own record, and what its stream sends itself only once.
func TestAttachHTTPAResumedOpenCodeSessionShowsWhatWasSaidBefore(t *testing.T) {
	f, runner := openCodeExportFixture(t, 0)
	lr, ok := f.m.rt.getLive(f.tenant, f.runRef)
	if !ok {
		t.Fatal("the session is not live")
	}
	lr.hasStoredConversation = true // as a resume makes it
	resumed := time.Now()
	for i, line := range []string{
		`{"jsonrpc":"2.0","id":2,"result":{"configOptions":[]}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + openCodeTestSID + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"call_since","title":"since","status":"completed"}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + openCodeTestSID + `","update":{"sessionUpdate":"agent_message_chunk","messageId":"msg_since","content":{"type":"text","text":"answered since"}}}}`,
	} {
		lr.ring.append(streamStdout, []byte(line), resumed.Add(time.Duration(i)*time.Second))
	}
	lr.ring.close()
	// The record holds what was said since, too. The clock of the server before was a little ahead:
	// the frames name their messages whatever the time says.
	var export map[string]any
	if err := json.Unmarshal([]byte(runner.export), &export); err != nil {
		t.Fatal(err)
	}
	message := func(id, role string, at time.Time, part map[string]any) map[string]any {
		return map[string]any{"info": map[string]any{"id": id, "role": role, "time": map[string]any{"created": at.UnixMilli()}}, "parts": []any{part}}
	}
	export["messages"] = append(export["messages"].([]any),
		message("msg_asked", "user", resumed.Add(time.Second), map[string]any{"type": "text", "text": "asked since"}),
		message("msg_tool", "assistant", resumed.Add(-time.Second), map[string]any{"type": "tool", "tool": "bash", "callID": "call_since", "state": map[string]any{"status": "completed", "title": "since"}}),
		message("msg_since", "assistant", resumed.Add(-time.Second), map[string]any{"type": "text", "text": "answered since"}))
	raw, err := json.MarshalIndent(export, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	runner.export = string(raw)

	for _, tail := range []int{0, 1, 500} {
		lines, earlier, raw := attachLines(t, f, fmt.Sprintf("from=0&history=1&tail=%d", tail))
		view := strings.Join(lines, "\n")
		for text, want := range map[string]int{"please list the directory": 1, "call_1": 1, "ok, done": 1, "answered since": 1, "call_since": 1, "asked since": 0} {
			if tail == 1 && text == "asked since" {
				want = 1 // said before the frame that the view opens on
			}
			if got := strings.Count(view, text); got != want {
				t.Errorf("tail=%d: %q is in the view %d times, want %d:\n%s", tail, text, got, want, raw)
			}
		}
		if earlier {
			t.Errorf("tail=%d: the view offers earlier frames that the record already showed", tail)
		}
	}
}
