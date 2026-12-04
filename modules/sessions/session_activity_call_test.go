// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// What a conversation row opens to: one tool call whole, its input and its
// result a page at a time, and a subagent's own records as conversation lines. Both are
// read from the transcript the tool keeps, under the activity's rules (session_activity.go):
// the session's owner and tenant checks, its redactor, nothing stored.

// The records are in the shape Claude Code 2.1.325 writes (measured on this host's own
// transcripts, 2026-11-16): a call in an assistant message, its result in the next user
// message with toolUseResult beside it; an output over about 30 KB reaches the transcript as
// a <persisted-output> preview of 2 KB, the whole of it kept in the session's tool-results
// directory and named by toolUseResult.persistedOutputPath.
func callTranscript(home string) string {
	persisted := filepath.Join(home, "projects", moveTestProject, moveTestSID, "tool-results", "bwealuh3d.txt")
	preview := "<persisted-output>\nOutput too large (35.3KB). Full output saved to: " + persisted + "\n\nPreview (first 2KB):\nline 0001\n...\n</persisted-output>"
	return strings.Join([]string{
		`{"type":"user","uuid":"u0","timestamp":"2026-11-16T10:00:00.000Z","message":{"role":"user","content":"Build it and show me the log"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-11-16T10:00:01.000Z","message":{"id":"msg_1","model":"claude-opus-5-5","content":[{"type":"thinking","thinking":"The log is long; read it whole.","signature":"sig"},{"type":"tool_use","id":"toolu_log","name":"Bash","input":{"command":"make build 2>&1","description":"Build"}}]}}`,
		`{"type":"user","uuid":"r1","timestamp":"2026-11-16T10:00:04.250Z","message":{"role":"user","content":[{"tool_use_id":"toolu_log","type":"tool_result","content":` + quote(preview) + `,"is_error":false}]},"toolUseResult":{"stdout":"line 0001","stderr":"","interrupted":false,"isImage":false,"noOutputExpected":false,"persistedOutputPath":` + quote(persisted) + `,"persistedOutputSize":36163}}`,
		`{"type":"assistant","uuid":"a2","timestamp":"2026-11-16T10:00:05.000Z","message":{"id":"msg_2","content":[{"type":"tool_use","id":"toolu_fail","name":"Bash","input":{"command":"go test ./x"}}]}}`,
		`{"type":"user","uuid":"r2","timestamp":"2026-11-16T10:00:06.000Z","message":{"role":"user","content":[{"tool_use_id":"toolu_fail","type":"tool_result","content":"Exit code 2\nFAIL x 0.01s","is_error":true}]},"toolUseResult":"Error: Exit code 2\nFAIL x 0.01s"}`,
		`{"type":"assistant","uuid":"a3","timestamp":"2026-11-16T10:00:07.000Z","message":{"id":"msg_3","content":[{"type":"tool_use","id":"toolu_read","name":"Read","input":{"file_path":"/work/demo/project/README.md"}}]}}`,
		`{"type":"user","uuid":"r3","timestamp":"2026-11-16T10:00:07.100Z","message":{"role":"user","content":[{"tool_use_id":"toolu_read","type":"tool_result","content":[{"type":"text","text":"     1\t# Demo\n     2\tStraße ✓"}]}]}}`,
		`{"type":"assistant","uuid":"a4","timestamp":"2026-11-16T10:00:08.000Z","message":{"id":"msg_4","content":[{"type":"tool_use","id":"toolu_open","name":"Bash","input":{"command":"sleep 600"}}]}}`,
	}, "\n") + "\n"
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// persistedLog is the whole output Claude Code kept beside the transcript: 900 lines with
// a multi-byte rune on each, so a page that ends inside one shows it never cut.
func persistedLog() string {
	var b strings.Builder
	// 2,400 lines, 74,400 bytes: more than one default page (64 KiB), so the first read has a
	// next page, and more than 30 pages of 1,000 bytes.
	for i := 1; i <= 2400; i++ {
		fmt.Fprintf(&b, "line %04d · Straße ✓ built\n", i)
	}
	return b.String()
}

// writeCallTranscript replaces the fixture session's transcript with callTranscript and
// writes the persisted output it names.
func writeCallTranscript(t *testing.T, home string) (transcript, persisted string) {
	t.Helper()
	proj := filepath.Join(home, "projects", moveTestProject)
	transcript = filepath.Join(proj, moveTestSID+".jsonl")
	writeFile(t, transcript, callTranscript(home))
	persisted = persistedLog()
	writeFile(t, filepath.Join(proj, moveTestSID, "tool-results", "bwealuh3d.txt"), persisted)
	return transcript, persisted
}

type callAnswer struct {
	ToolUseID   string         `json:"tool_use_id"`
	AgentID     string         `json:"agent_id"`
	Name        string         `json:"name"`
	Input       map[string]any `json:"input"`
	CalledAt    string         `json:"called_at"`
	EndedAt     string         `json:"ended_at"`
	DurationMs  int64          `json:"duration_ms"`
	State       string         `json:"state"`
	ExitCode    *int           `json:"exit_code"`
	Interrupted bool           `json:"interrupted"`
	Result      struct {
		Text   string `json:"text"`
		Offset int    `json:"offset"`
		Total  int    `json:"total"`
		Next   *int   `json:"next"`
	} `json:"result"`
}

func (f *moveFixture) call(t *testing.T, token, path string) (callAnswer, resp) {
	t.Helper()
	r := f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+"/activity/calls/"+path, token, nil, f.hdr)
	var got callAnswer
	if r.code == http.StatusOK {
		if err := json.Unmarshal([]byte(r.raw), &got); err != nil {
			t.Fatalf("call %s: %v %s", path, err, r.raw)
		}
	}
	return got, r
}

// A call opens to its input whole and its result whole, a page at a time: the output Claude
// Code kept beside the transcript is the result, not the 2 KB preview the transcript holds.
func TestActivityCall_InputAndTheWholeResultInPages(t *testing.T) {
	f := newMoveFixture(t)
	_, whole := writeCallTranscript(t, f.homeA)

	got, r := f.call(t, f.admin, "toolu_log")
	if r.code != http.StatusOK {
		t.Fatalf("call = %d %s", r.code, r.raw)
	}
	if got.Name != "Bash" || got.Input["command"] != "make build 2>&1" || got.Input["description"] != "Build" {
		t.Fatalf("input = %s", r.raw)
	}
	if got.State != "completed" || got.CalledAt != "2026-11-16T10:00:01.000Z" || got.EndedAt != "2026-11-16T10:00:04.250Z" || got.DurationMs != 3250 {
		t.Fatalf("state and times = %s", r.raw)
	}
	if got.Result.Total != len(whole) || got.Result.Offset != 0 || got.Result.Next == nil {
		t.Fatalf("first page = offset %d total %d next %v, want a page of the %d bytes kept", got.Result.Offset, got.Result.Total, got.Result.Next, len(whole))
	}
	// The pages, read in turn with a small limit, are the whole output and never cut a rune.
	var read strings.Builder
	offset, pages := 0, 0
	for {
		page, r := f.call(t, f.admin, fmt.Sprintf("toolu_log?offset=%d&limit=1000", offset))
		if r.code != http.StatusOK {
			t.Fatalf("page at %d = %d %s", offset, r.code, r.raw)
		}
		if !strings.HasPrefix(whole[offset:], page.Result.Text) || len(page.Result.Text) > 1000 || page.Result.Text == "" {
			t.Fatalf("page at %d is not the output there: %q", offset, page.Result.Text)
		}
		read.WriteString(page.Result.Text)
		pages++
		if page.Result.Next == nil {
			break
		}
		offset = *page.Result.Next
	}
	if read.String() != whole || pages < 30 {
		t.Fatalf("read %d bytes in %d pages, want the %d bytes kept", read.Len(), pages, len(whole))
	}

	// A failed command is failed, with its exit code; a read's result is its text blocks.
	if got, r = f.call(t, f.admin, "toolu_fail"); r.code != http.StatusOK || got.State != "failed" || got.ExitCode == nil || *got.ExitCode != 2 ||
		got.Result.Text != "Exit code 2\nFAIL x 0.01s" {
		t.Fatalf("failed call = %d %s", r.code, r.raw)
	}
	if got, r = f.call(t, f.admin, "toolu_read"); r.code != http.StatusOK || got.Result.Text != "     1\t# Demo\n     2\tStraße ✓" || got.ExitCode != nil {
		t.Fatalf("read call = %d %s", r.code, r.raw)
	}
	// A call with no result yet is running while the session runs.
	if got, r = f.call(t, f.admin, "toolu_open"); r.code != http.StatusOK || got.State != "running" || got.Result.Text != "" || got.Result.Next != nil {
		t.Fatalf("open call = %d %s", r.code, r.raw)
	}

	// An unknown call, an id that is no id, and a bound that is no number are refused.
	for _, path := range []string{"toolu_missing", "..%2F..%2Fx", strings.Repeat("x", 300)} {
		if _, r = f.call(t, f.admin, path); r.code != http.StatusNotFound {
			t.Fatalf("call %q = %d %s", path, r.code, r.raw)
		}
	}
	for _, query := range []string{"offset=-1", "offset=x", "limit=0", "limit=y"} {
		if _, r = f.call(t, f.admin, "toolu_log?"+query); r.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s", query, r.code, r.raw)
		}
	}
	// A page past the end is empty; a limit over the most one page holds is that most.
	if got, r = f.call(t, f.admin, fmt.Sprintf("toolu_log?offset=%d", len(whole)+10)); r.code != http.StatusOK || got.Result.Text != "" || got.Result.Next != nil {
		t.Fatalf("past the end = %d %s", r.code, r.raw)
	}
	if got, r = f.call(t, f.admin, "toolu_log?limit=999999999"); r.code != http.StatusOK || got.Result.Text != whole {
		t.Fatalf("large limit = %d (%d bytes)", r.code, len(got.Result.Text))
	}
	// Opening calls is reading the session's conversation: recorded like its activity.
	if n := countAudit(t, f, "sessions.run.activity"); n != 1 {
		t.Fatalf("call reads recorded %d times, want 1", n)
	}
}

// A persisted output is read from the session's own tool-results directory by its name:
// the path the record names is never followed, so a record cannot point the read at
// another session's file or out of the session.
func TestActivityCall_APersistedOutputIsReadFromTheSessionOnly(t *testing.T) {
	f := newMoveFixture(t)
	transcript, _ := writeCallTranscript(t, f.homeA)
	other := filepath.Join(f.homeA, "projects", moveTestProject, "other-session", "tool-results", "secret.txt")
	writeFile(t, other, "ANOTHER SESSION'S OUTPUT")
	for _, name := range []string{other, "../../other-session/tool-results/secret.txt", "/etc/passwd"} {
		writeFile(t, transcript, strings.ReplaceAll(callTranscript(f.homeA),
			filepath.Join(f.homeA, "projects", moveTestProject, moveTestSID, "tool-results", "bwealuh3d.txt"), name))
		got, r := f.call(t, f.admin, "toolu_log")
		if r.code != http.StatusOK || strings.Contains(r.raw, "ANOTHER SESSION") || strings.Contains(r.raw, "root:") {
			t.Fatalf("persisted %q = %d %s", name, r.code, r.raw)
		}
		// What the transcript holds is still shown: the preview.
		if !strings.Contains(got.Result.Text, "<persisted-output>") {
			t.Fatalf("persisted %q: result = %q, want the transcript's preview", name, got.Result.Text)
		}
	}
}

// A subagent's call opens from its own transcript, and its records read as conversation
// lines, a page at a time, in the form the attach history sends.
func TestActivityCall_ASubagentsCallAndItsConversationLines(t *testing.T) {
	f := newMoveFixture(t)
	activityFixtureHome(t, f)
	sub := filepath.Join(f.homeA, "projects", moveTestProject, moveTestSID, "subagents", "agent-a1.jsonl")
	writeFile(t, sub,
		`{"type":"user","isSidechain":true,"agentId":"a1","uuid":"s0","timestamp":"2026-10-12T22:11:44.000Z","message":{"role":"user","content":"Write agent-a.txt containing A"}}`+"\n"+
			`{"type":"assistant","isSidechain":true,"agentId":"a1","uuid":"s1a","timestamp":"2026-10-12T22:11:45.000Z","message":{"content":[{"type":"thinking","thinking":"One file, one line.","signature":"sig"},{"type":"tool_use","id":"s1","name":"Write","input":{"file_path":"/home/dev/demo/agent-a.txt","content":"A"}}]}}`+"\n"+
			`{"type":"user","isSidechain":true,"agentId":"a1","uuid":"s1r","timestamp":"2026-10-12T22:11:45.100Z","message":{"content":[{"type":"tool_result","tool_use_id":"s1","content":"File created"}]},"toolUseResult":{"type":"create","filePath":"/home/dev/demo/agent-a.txt","content":"A","structuredPatch":[]}}`+"\n"+
			`{"type":"system","isSidechain":true,"subtype":"informational","content":"not a message"}`+"\n"+
			`{"type":"assistant","isSidechain":true,"agentId":"a1","uuid":"s2","message":{"content":[{"type":"text","text":"done"}]}}`+"\n")

	got, r := f.call(t, f.admin, "s1?agent=a1")
	if r.code != http.StatusOK || got.AgentID != "a1" || got.Name != "Write" || got.Input["file_path"] != "/home/dev/demo/agent-a.txt" ||
		got.Result.Text != "File created" || got.State != "completed" || got.DurationMs != 100 {
		t.Fatalf("subagent's call = %d %s", r.code, r.raw)
	}
	// The call is the subagent's: the session's own transcript does not hold it.
	if _, r = f.call(t, f.admin, "s1"); r.code != http.StatusNotFound {
		t.Fatalf("subagent's call read from the session = %d %s", r.code, r.raw)
	}
	for _, agent := range []string{"missing", "..", "a1%2F..%2Fx"} {
		if _, r = f.call(t, f.admin, "s1?agent="+agent); r.code != http.StatusNotFound {
			t.Fatalf("agent %q = %d %s", agent, r.code, r.raw)
		}
	}

	type linesAnswer struct {
		AgentID string   `json:"agent_id"`
		Lines   []string `json:"lines"`
		Next    int      `json:"next"`
		More    bool     `json:"more"`
	}
	lines := func(query string) (linesAnswer, resp) {
		r := f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+"/activity/agents/a1/lines"+query, f.admin, nil, f.hdr)
		var got linesAnswer
		if r.code == http.StatusOK {
			if err := json.Unmarshal([]byte(r.raw), &got); err != nil {
				t.Fatal(err)
			}
		}
		return got, r
	}
	all, r := lines("")
	if r.code != http.StatusOK || all.AgentID != "a1" || len(all.Lines) != 4 || all.More {
		t.Fatalf("lines = %d %s", r.code, r.raw)
	}
	var first struct {
		Type    string `json:"type"`
		UUID    string `json:"uuid"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		ToolUseResult json.RawMessage `json:"toolUseResult"`
	}
	if json.Unmarshal([]byte(all.Lines[1]), &first) != nil || first.Type != "assistant" || first.UUID != "s1a" ||
		!strings.Contains(string(first.Message.Content), `"thinking":"One file, one line."`) {
		t.Fatalf("a subagent's line with its thinking = %s", all.Lines[1])
	}
	if json.Unmarshal([]byte(all.Lines[2]), &first) != nil || len(first.ToolUseResult) == 0 {
		t.Fatalf("a subagent's result line = %s", all.Lines[2])
	}
	// A page at a time: the next page starts where the last one ended.
	page, r := lines("?limit=2")
	if r.code != http.StatusOK || len(page.Lines) != 2 || !page.More || page.Lines[0] != all.Lines[0] {
		t.Fatalf("first page = %d %s", r.code, r.raw)
	}
	rest, r := lines(fmt.Sprintf("?after=%d", page.Next))
	if r.code != http.StatusOK || len(rest.Lines) != 2 || rest.More || rest.Lines[1] != all.Lines[3] {
		t.Fatalf("next page = %d %s", r.code, r.raw)
	}
	if tail, r := lines(fmt.Sprintf("?after=%d", rest.Next)); r.code != http.StatusOK || len(tail.Lines) != 0 || tail.More || tail.Next != rest.Next {
		t.Fatalf("after the end = %d %s", r.code, r.raw)
	}
	for _, query := range []string{"?after=-1", "?limit=0", "?limit=x"} {
		if _, r = lines(query); r.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s", query, r.code, r.raw)
		}
	}
	if r := f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+"/activity/agents/..%2Fx/lines", f.admin, nil, f.hdr); r.code != http.StatusNotFound {
		t.Fatalf("lines of no agent = %d %s", r.code, r.raw)
	}
}

// A value the session was given never leaves through what opens: not in a call's input,
// its result (the persisted output included), a thought, nor a subagent's lines.
func TestActivityCall_APlantedSecretIsRedactedInEverythingThatOpens(t *testing.T) {
	const secret = "sk-live-planted-6662-0123456789"
	f := newMoveFixture(t)
	transcript, _ := writeCallTranscript(t, f.homeA)
	plant := func(s string) string {
		s = strings.ReplaceAll(s, "make build 2>&1", "curl -H 'k: "+secret+"' x")
		return strings.ReplaceAll(s, "The log is long; read it whole.", "The key is "+secret+".")
	}
	writeFile(t, transcript, plant(callTranscript(f.homeA)))
	proj := filepath.Join(f.homeA, "projects", moveTestProject)
	writeFile(t, filepath.Join(proj, moveTestSID, "tool-results", "bwealuh3d.txt"), "token="+secret+"\n"+persistedLog())
	writeFile(t, filepath.Join(proj, moveTestSID, "subagents", "agent-a1.jsonl"),
		`{"type":"assistant","isSidechain":true,"agentId":"a1","uuid":"s1a","message":{"content":[{"type":"thinking","thinking":"use `+secret+`","signature":"sig"},{"type":"tool_use","id":"s1","name":"Bash","input":{"command":"echo `+secret+`"}}]}}`+"\n"+
			`{"type":"user","isSidechain":true,"agentId":"a1","uuid":"s1r","message":{"content":[{"type":"tool_result","tool_use_id":"s1","content":"`+secret+`"}]}}`+"\n")
	lr, ok := f.m.rt.getLive(f.tenant, f.runRef)
	if !ok {
		t.Fatal("the fixture session is not live")
	}
	lr.redact = newSecretRedactor([]SecretEnvRef{{Env: "API_KEY", Secret: "deploy-key"}}, []EnvVar{{Name: "API_KEY", Value: secret}})

	const marker = "[secret deploy-key]"
	reads := map[string]string{
		"call":             "/activity/calls/toolu_log",
		"call, one page":   "/activity/calls/toolu_log?offset=0&limit=1048576",
		"subagent's call":  "/activity/calls/s1?agent=a1",
		"subagent's lines": "/activity/agents/a1/lines",
	}
	for what, path := range reads {
		r := f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+path, f.admin, nil, f.hdr)
		if r.code != http.StatusOK || strings.Contains(r.raw, secret) || !strings.Contains(r.raw, marker) {
			t.Fatalf("%s = %d %s", what, r.code, r.raw)
		}
	}
	// The stored conversation the attach sends first carries a thought whole, redacted.
	record := plant(strings.Split(callTranscript(f.homeA), "\n")[1])
	line, _ := claudeHistoryLine(lr.redact.apply([]byte(record)), false, nil)
	if !strings.Contains(string(line), "The key is "+marker+".") || strings.Contains(string(line), secret) {
		t.Fatalf("history line with a thought = %s", line)
	}
}

// The new reads answer every other person exactly as the session's other reads do: another
// tenant, a colleague and a viewer who did not start the session get the concealed 404, a
// session given secrets the activity's 409, and a
// tool whose calls come whole on its stream (Codex) a 422.
func TestActivityCall_RefusedAsTheSessionsOtherReads(t *testing.T) {
	news := []string{"/activity/calls/toolu_log", "/activity/agents/a1/lines"}

	f := newMoveFixture(t)
	writeCallTranscript(t, f.homeA)
	other := f.h.createOrg(f.admin, "globex")
	viewer := f.h.viewerToken(f.admin, f.tenant, "viewer@acme.test")
	for _, path := range news {
		if r := f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+path, f.admin, nil, tenantHdr(other)); r.code != http.StatusNotFound || strings.Contains(r.raw, "make build") {
			t.Fatalf("%s from another tenant = %d %s", path, r.code, r.raw)
		}
		if r := f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+path, viewer, nil, f.hdr); r.code != http.StatusNotFound {
			t.Fatalf("%s by a viewer = %d %s", path, r.code, r.raw)
		}
	}
	setRunColumn(t, f, colRunCredentials, `["prod-db"]`)
	for _, path := range news {
		if r := f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+path, f.admin, nil, f.hdr); r.code != http.StatusConflict || !strings.Contains(r.raw, "managed credential") {
			t.Fatalf("%s of a session given a credential = %d %s", path, r.code, r.raw)
		}
	}
	setRunColumn(t, f, colRunCredentials, "")
	setRunColumn(t, f, colRunProfileDriver, providerDriverCodex)
	for _, path := range news {
		if r := f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+path, f.admin, nil, f.hdr); r.code != http.StatusUnprocessableEntity {
			t.Fatalf("%s of a Codex session = %d %s", path, r.code, r.raw)
		}
	}

	// A colleague in the same folder, holding every permission the reads ask, is answered
	// as the session's own reads answer him: the concealed 404, the same body.
	s := newSharedLoginFixture(t)
	prof, err := s.m.GetProfile(context.Background(), s.tenant, s.org)
	if err != nil {
		t.Fatal(err)
	}
	writeCallTranscript(t, prof.ConfigHome)
	activity := s.do(s.colleague, steeringCall{"activity", "GET", "/activity", nil})
	if activity.code != http.StatusNotFound {
		t.Fatalf("the colleague's activity read = %d %s", activity.code, activity.raw)
	}
	for _, path := range news {
		got := s.do(s.colleague, steeringCall{path, "GET", path, nil})
		if got.code != activity.code || got.raw != activity.raw {
			t.Fatalf("the colleague's %s = %d %s, want what the activity answers him: %d %s", path, got.code, got.raw, activity.code, activity.raw)
		}
		if mine := s.do(s.launcher, steeringCall{path, "GET", path, nil}); mine.code != http.StatusOK {
			t.Fatalf("the launcher's %s = %d %s", path, mine.code, mine.raw)
		}
	}
}
