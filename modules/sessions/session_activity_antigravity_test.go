// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func writeAntigravityBrainTranscript(t *testing.T, configHome, sid, content string) {
	t.Helper()
	dir := filepath.Join(configHome, "antigravity-acp", "brain", sid, ".system_generated", "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "transcript.jsonl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityActivityLineageMessagesAndTitle(t *testing.T) {
	f := messagesFixture(t, titleTranscript)
	declareDriver(t, f, providerDriverAntigravity)

	rootSID := "11111111-2222-3333-4444-555555555555"
	childSID := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	setRunColumn(t, f, colClaudeSessionID, rootSID)

	rootJSONL := `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-01T14:00:00Z","content":"<USER_REQUEST>\nAudit authentication middleware and trace subagents.\n</USER_REQUEST>"}` + "\n" +
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-01T14:00:02Z","model":"gemini-4-carbon","input_tokens":1200,"cache_read_tokens":300,"output_tokens":95,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"Delegate auth audit","status":"in_progress"}]}},{"name":"invoke_subagent","args":{"TypeName":"research","Role":"Auth Middleware Auditor","Prompt":"Check auth middleware"}},{"name":"edit_file","args":{"Path":"/workspace/auth.go","Target":"old","Replacement":"new1\nnew2"}}]}` + "\n" +
		`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-01T14:00:03Z","content":"Launched subagent with conversationId: aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}` + "\n" +
		`{"step_index":3,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-01T14:00:10Z","content":"<CONTEXT_SUMMARY>internal</CONTEXT_SUMMARY>"}` + "\n" +
		`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-01T14:00:12Z","model":"gemini-4-carbon","input_tokens":1600,"cache_read_tokens":400,"output_tokens":60,"content":"Authentication audit completed cleanly."}` + "\n"

	childJSONL := `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-01T14:00:03Z","content":"Check auth middleware"}` + "\n" +
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-01T14:00:08Z","model":"gemini-3.8-flash","input_tokens":500,"cache_read_tokens":100,"output_tokens":80,"content":"Verified token signature and tenant check in auth.go."}` + "\n"

	prof, err := f.m.GetProfile(t.Context(), f.tenant, f.a)
	if err != nil {
		t.Fatal(err)
	}
	writeAntigravityBrainTranscript(t, prof.ConfigHome, rootSID, rootJSONL)
	writeAntigravityBrainTranscript(t, prof.ConfigHome, childSID, childJSONL)

	runPath := "/v1/m/sessions/runs/" + f.runRef

	// 1. Run metadata advertises reads_conversation and reads_agent_transcripts.
	runResp := f.h.do("GET", runPath, f.admin, f.hdr)
	if runResp.code != http.StatusOK || runResp.body["reads_conversation"] != true || runResp.body["reads_agent_transcripts"] != true {
		t.Fatalf("GET run = %d %s", runResp.code, runResp.raw)
	}

	// 2. Activity folds model, tokens, todos, files, and subagent lineage with child context.
	actResp := f.h.do("GET", runPath+"/activity", f.admin, f.hdr)
	if actResp.code != http.StatusOK {
		t.Fatalf("GET activity = %d %s", actResp.code, actResp.raw)
	}
	var act activityDTO
	if err := json.Unmarshal([]byte(actResp.raw), &act); err != nil {
		t.Fatal(err)
	}
	if act.Driver != providerDriverAntigravity || act.Transcript != activityTranscriptRead || act.Model != "gemini-4-carbon" || act.ContextTokens != 2000 {
		t.Fatalf("activity header = %+v", act)
	}
	if len(act.Agents) != 1 || act.Agents[0].AgentID != childSID || act.Agents[0].Description != "Auth Middleware Auditor" || act.Agents[0].State != activityCompleted || act.Agents[0].Tokens != 680 || act.Agents[0].Context == nil {
		t.Fatalf("activity agents = %+v", act.Agents)
	}
	if len(act.Todos) != 1 || act.Todos[0].Content != "Delegate auth audit" {
		t.Fatalf("activity todos = %+v", act.Todos)
	}
	if len(act.Files) != 1 || act.Files[0].Path != "/workspace/auth.go" || act.Files[0].Added != 2 || act.Files[0].Removed != 1 {
		t.Fatalf("activity files = %+v", act.Files)
	}

	// 3. Subagent transcript and subagent lines endpoints return the child conversation.
	subResp := f.h.do("GET", runPath+"/activity/agents/"+childSID, f.admin, f.hdr)
	if subResp.code != http.StatusOK {
		t.Fatalf("GET subagent transcript = %d %s", subResp.code, subResp.raw)
	}
	var subDTO activityAgentDTO
	if err := json.Unmarshal([]byte(subResp.raw), &subDTO); err != nil || len(subDTO.Turns) != 2 {
		t.Fatalf("subagent turns = %+v (err=%v)", subDTO, err)
	}

	linesResp := f.h.do("GET", runPath+"/activity/agents/"+childSID+"/lines", f.admin, f.hdr)
	if linesResp.code != http.StatusOK {
		t.Fatalf("GET subagent lines = %d %s", linesResp.code, linesResp.raw)
	}
	var linesDTO activityAgentLinesDTO
	if err := json.Unmarshal([]byte(linesResp.raw), &linesDTO); err != nil || len(linesDTO.Lines) != 2 {
		t.Fatalf("subagent lines = %+v (err=%v)", linesDTO, err)
	}

	// 4. Messages and title endpoints read unwrapped user and assistant turns cleanly.
	msgResp := f.h.do("GET", runPath+"/messages?role=all&text=1", f.admin, f.hdr)
	if msgResp.code != http.StatusOK {
		t.Fatalf("GET messages = %d %s", msgResp.code, msgResp.raw)
	}
	var msgDTO messagesDTO
	if err := json.Unmarshal([]byte(msgResp.raw), &msgDTO); err != nil || msgDTO.Total != 2 {
		t.Fatalf("messages = %+v (err=%v)", msgDTO, err)
	}
	if msgDTO.Items[0].Text != "Audit authentication middleware and trace subagents." {
		t.Fatalf("unwrapped user message = %q", msgDTO.Items[0].Text)
	}

	titleResp := f.h.doJSON("POST", runPath+"/title", f.admin, map[string]any{}, f.hdr)
	if titleResp.code != http.StatusOK || titleResp.body["title"] == "" {
		t.Fatalf("POST title = %d %s", titleResp.code, titleResp.raw)
	}
}

func TestAntigravityParallelToolOutputsDoNotCorruptSubagentsOrTasks(t *testing.T) {
	f := messagesFixture(t, titleTranscript)
	declareDriver(t, f, providerDriverAntigravity)

	rootSID := "11111111-2222-3333-4444-555555555555"
	realChildSID := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	decoyUUID := "99999999-8888-7777-6666-555555555555"
	setRunColumn(t, f, colClaudeSessionID, rootSID)

	rootJSONL := `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-01T14:00:00Z","content":"Run checks in parallel."}` + "\n" +
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-01T14:00:01Z","model":"gemini-4-carbon","tool_calls":[{"id":"call_read","name":"read_file","args":{"Path":"/workspace/config.json"}},{"id":"call_sub","name":"invoke_subagent","args":{"TypeName":"research","Role":"Parallel Reviewer","Prompt":"Inspect files"}},{"id":"call_cmd","name":"run_command","args":{"CommandLine":"go test ./...","toolSummary":"Run tests"}}]}` + "\n" +
		// Unrelated read_file output arrives first and carries a decoy UUID (no tool_call_id or tool_name).
		`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-01T14:00:02Z","content":"{\"tenant_id\": \"` + decoyUUID + `\", \"mode\": \"strict\"}"}` + "\n" +
		// Another unrelated output with an explicit foreign call ID must not pop pending tasks.
		`{"step_index":3,"source":"MODEL","type":"GENERIC","created_at":"2026-12-01T14:00:03Z","tool_call_id":"call_read","content":"Command exited with code 1 (from file text)"}` + "\n" +
		// Real subagent launch arrives after the read_file outputs.
		`{"step_index":4,"source":"MODEL","type":"GENERIC","created_at":"2026-12-01T14:00:04Z","content":"Launched subagent with conversationId: ` + realChildSID + `"}` + "\n" +
		// Real shell command finishes cleanly.
		`{"step_index":5,"source":"MODEL","type":"GENERIC","created_at":"2026-12-01T14:00:06Z","content":"Command exited with code 0\nCommand output:\nok"}` + "\n"

	prof, err := f.m.GetProfile(t.Context(), f.tenant, f.a)
	if err != nil {
		t.Fatal(err)
	}
	writeAntigravityBrainTranscript(t, prof.ConfigHome, rootSID, rootJSONL)

	actResp := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef+"/activity", f.admin, f.hdr)
	if actResp.code != http.StatusOK {
		t.Fatalf("GET activity = %d %s", actResp.code, actResp.raw)
	}
	var act activityDTO
	if err := json.Unmarshal([]byte(actResp.raw), &act); err != nil {
		t.Fatal(err)
	}
	if len(act.Agents) != 1 || act.Agents[0].AgentID != realChildSID {
		t.Fatalf("agents = %+v, want AgentID=%q (must not bind decoy UUID %q)", act.Agents, realChildSID, decoyUUID)
	}
	if len(act.Tasks) != 1 || act.Tasks[0].State != activityCompleted || act.Tasks[0].EndedAt != "2026-12-01T14:00:06Z" {
		t.Fatalf("tasks = %+v, want completed at 2026-12-01T14:00:06Z", act.Tasks)
	}
}
