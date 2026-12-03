// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// : the agents of a session as the tool's own tree. The records are the shapes
// Claude Code 2.1.325 writes (read on our own hosts, 2026-11-16): a subagent's
// transcript in subagents/agent-<id>.jsonl, and beside it agent-<id>.meta.json, written
// at the launch, naming the call that spawned it and, for an agent a subagent spawned,
// that subagent ("parentAgentId", "spawnDepth"). A subagent's own transcript keeps the
// result of a call it made without its structure, so the meta is the only record of a
// nested agent's id; a running agent's call has no result yet, so the meta is also how
// a running agent is named.
const (
	treeMain = `{"type":"assistant","isSidechain":false,"timestamp":"2026-11-16T10:00:00.000Z","message":{"model":"claude-opus-5-5","content":[{"type":"tool_use","id":"toolu_done","name":"Agent","input":{"description":"Check the docs","subagent_type":"Explore"}}]}}
{"type":"user","isSidechain":false,"timestamp":"2026-11-16T10:01:00.000Z","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_done","content":[{"type":"text","text":"the docs are current"}]}]},"toolUseResult":{"status":"completed","agentId":"aDone","content":[{"type":"text","text":"the docs are current"}],"resolvedModel":"claude-sonnet-5-5","totalTokens":5000}}
{"type":"assistant","isSidechain":false,"timestamp":"2026-11-16T10:02:00.000Z","message":{"model":"claude-opus-5-5","content":[{"type":"tool_use","id":"toolu_A","name":"Agent","input":{"description":"Plan the work","subagent_type":"general-purpose"}}],"usage":{"input_tokens":10,"cache_read_input_tokens":90000}}}
`
	treeDone = `{"type":"user","isSidechain":true,"agentId":"aDone","timestamp":"2026-11-16T10:00:01.000Z","message":{"role":"user","content":"Check the docs"}}
{"type":"assistant","isSidechain":true,"agentId":"aDone","timestamp":"2026-11-16T10:00:30.000Z","message":{"model":"claude-sonnet-5-5","content":[{"type":"text","text":"the docs are current"}],"usage":{"input_tokens":7000}}}
`
	treeA = `{"type":"user","isSidechain":true,"agentId":"aA","timestamp":"2026-11-16T10:02:01.000Z","message":{"role":"user","content":"Plan the work"}}
{"type":"assistant","isSidechain":true,"agentId":"aA","timestamp":"2026-11-16T10:02:10.000Z","message":{"model":"claude-sonnet-5-5","content":[{"type":"tool_use","id":"toolu_B","name":"Agent","input":{"description":"Read the code","subagent_type":"Explore"}},{"type":"tool_use","id":"toolu_skill","name":"Skill","input":{"skill":"tdd-workflow"}}],"usage":{"input_tokens":40000}}}
`
	treeB = `{"type":"user","isSidechain":true,"agentId":"aB","timestamp":"2026-11-16T10:02:11.000Z","message":{"role":"user","content":"Read the code"}}
{"type":"assistant","isSidechain":true,"agentId":"aB","timestamp":"2026-11-16T10:02:20.000Z","message":{"model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_C","name":"Agent","input":{"description":"Count the files"}}],"usage":{"input_tokens":20000}}}
`
	treeC = `{"type":"user","isSidechain":true,"agentId":"aC","timestamp":"2026-11-16T10:02:21.000Z","message":{"role":"user","content":"Count the files"}}
{"type":"assistant","isSidechain":true,"agentId":"aC","timestamp":"2026-11-16T10:02:30.000Z","message":{"model":"claude-haiku-5-5","content":[{"type":"text","text":"counting"}],"usage":{"input_tokens":3000}}}
`
)

func treeHome(t *testing.T, f *moveFixture) (agents string) {
	t.Helper()
	proj := filepath.Join(f.homeA, "projects", moveTestProject)
	writeFile(t, filepath.Join(proj, moveTestSID+".jsonl"), treeMain)
	agents = filepath.Join(proj, moveTestSID, "subagents")
	writeFile(t, filepath.Join(agents, "agent-aDone.jsonl"), treeDone) // an older tool: no meta
	writeFile(t, filepath.Join(agents, "agent-aA.jsonl"), treeA)
	writeFile(t, filepath.Join(agents, "agent-aA.meta.json"), `{"agentType":"general-purpose","description":"Plan the work","toolUseId":"toolu_A","spawnDepth":1,"requestShape":"foreground"}`)
	writeFile(t, filepath.Join(agents, "agent-aB.jsonl"), treeB)
	writeFile(t, filepath.Join(agents, "agent-aB.meta.json"), `{"agentType":"Explore","description":"Read the code","toolUseId":"toolu_B","parentAgentId":"aA","spawnDepth":2}`)
	writeFile(t, filepath.Join(agents, "agent-aC.jsonl"), treeC)
	writeFile(t, filepath.Join(agents, "agent-aC.meta.json"), `{"agentType":"general-purpose","description":"Count the files","toolUseId":"toolu_C","parentAgentId":"aB","spawnDepth":3}`)
	// A transcript no call of the session names is no agent of its tree.
	writeFile(t, filepath.Join(agents, "agent-aOrphan.jsonl"), strings.ReplaceAll(treeC, `"aC"`, `"aOrphan"`))
	writeFile(t, filepath.Join(agents, "agent-aOrphan.meta.json"), `{"toolUseId":"toolu_nobody","parentAgentId":"aGone","spawnDepth":2}`)
	setRunColumn(t, f, colRunContextWindows, `{"claude-sonnet-5-5":200000,"claude-haiku-5-5":200000}`)
	return agents
}

func treeByCall(t *testing.T, dto activityDTO) map[string]activityAgent {
	t.Helper()
	out := map[string]activityAgent{}
	for _, a := range dto.Agents {
		out[a.ToolUseID] = a
	}
	return out
}

func appendTo(t *testing.T, path, line string) {
	t.Helper()
	fh, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	if _, err := fh.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

// Rows 1, 3, 4 and 7: the activity read returns every agent to any depth with the id of
// the agent that spawned it and its own context; a running agent is named from its launch,
// so its conversation opens and follows it while it runs.
func TestActivity_AgentsFormTheToolsTree(t *testing.T) {
	f := newMoveFixture(t)
	agents := treeHome(t, f)

	got, r := f.activity(t)
	if r.code != http.StatusOK {
		t.Fatalf("activity = %d %s", r.code, r.raw)
	}
	if len(got.Agents) != 4 {
		t.Fatalf("agents = %s", r.raw)
	}
	by := treeByCall(t, got)
	for call, want := range map[string]struct{ id, parent, state string }{
		"toolu_done": {"aDone", "", activityCompleted},
		"toolu_A":    {"aA", "", activityRunning},
		"toolu_B":    {"aB", "aA", activityRunning},
		"toolu_C":    {"aC", "aB", activityRunning},
	} {
		a := by[call]
		if a.AgentID != want.id || a.ParentID != want.parent || a.State != want.state {
			t.Errorf("%s = id %q parent %q state %q, want %+v", call, a.AgentID, a.ParentID, a.State, want)
		}
	}
	if strings.Contains(r.raw, "aOrphan") || strings.Contains(r.raw, "toolu_nobody") {
		t.Fatalf("a transcript no call names is in the tree: %s", r.raw)
	}

	// Each agent's figures are its own, not the session's.
	if got.ContextTokens != 90010 {
		t.Fatalf("session context = %d", got.ContextTokens)
	}
	for call, want := range map[string]struct {
		model   string
		tokens  int64
		percent float64
	}{
		"toolu_done": {"claude-sonnet-5-5", 7000, 3.5},
		"toolu_A":    {"claude-sonnet-5-5", 40000, 20},
		"toolu_B":    {"claude-haiku-5-5", 20000, 10},
		"toolu_C":    {"claude-haiku-5-5", 3000, 1.5},
	} {
		c := by[call].Context
		if c == nil || c.Model != want.model || c.ContextTokens != want.tokens || c.ContextWindow == nil || *c.ContextWindow != 200000 ||
			c.ContextPercent == nil || math.Abs(*c.ContextPercent-want.percent) > 1e-9 {
			t.Errorf("%s context = %+v, want %+v", call, c, want)
		}
	}
	if c := by["toolu_A"].Context; c == nil || len(c.Skills) != 1 || c.Skills[0] != "tdd-workflow" || c.Compactions == nil || c.MCPServers == nil {
		t.Errorf("what A's context holds = %+v", c)
	}
	if len(got.Skills) != 0 {
		t.Errorf("a subagent's skill is not the session's: %v", got.Skills)
	}

	// The deepest agent's own conversation opens from its id while it runs.
	transcript := func() string {
		r := f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+"/activity/agents/aC", f.admin, nil, f.hdr)
		if r.code != http.StatusOK {
			t.Fatalf("aC transcript = %d %s", r.code, r.raw)
		}
		return r.raw
	}
	if raw := transcript(); !strings.Contains(raw, "Count the files") || !strings.Contains(raw, "counting") {
		t.Fatalf("aC transcript = %s", raw)
	}
	before := by["toolu_C"].Context.UpdatedAt

	// It writes: the next read has it, and its context's time moved for a view to read again.
	appendTo(t, filepath.Join(agents, "agent-aC.jsonl"),
		`{"type":"assistant","isSidechain":true,"agentId":"aC","timestamp":"2026-11-16T10:03:00.000Z","message":{"model":"claude-haiku-5-5","content":[{"type":"text","text":"found 12 files"}],"usage":{"input_tokens":3500}}}`)
	got, _ = f.activity(t)
	c := treeByCall(t, got)["toolu_C"].Context
	if c == nil || c.UpdatedAt == before || c.ContextTokens != 3500 {
		t.Fatalf("after aC wrote: %+v (before %s)", c, before)
	}
	if raw := transcript(); !strings.Contains(raw, "found 12 files") {
		t.Fatalf("aC transcript after it wrote = %s", raw)
	}
	// Reading an open agent again is one record per person, session, agent and window.
	if n := countAudit(t, f, "sessions.run.activity_agent"); n != 1 {
		t.Fatalf("agent transcript reads recorded %d times, want 1", n)
	}
	f.h.doJSON("GET", "/v1/m/sessions/runs/"+f.runRef+"/activity/agents/aB", f.admin, nil, f.hdr)
	if n := countAudit(t, f, "sessions.run.activity_agent"); n != 2 {
		t.Fatalf("another agent's read recorded %d times in all, want 2", n)
	}

	// Its parent's transcript keeps the result without structure: the text is the answer.
	appendTo(t, filepath.Join(agents, "agent-aB.jsonl"),
		`{"type":"user","isSidechain":true,"agentId":"aB","timestamp":"2026-11-16T10:03:10.000Z","message":{"content":[{"tool_use_id":"toolu_C","type":"tool_result","content":[{"type":"text","text":"12 files"}]}]}}`)
	got, _ = f.activity(t)
	if a := treeByCall(t, got)["toolu_C"]; a.State != activityCompleted || a.Summary != "12 files" || a.ParentID != "aB" {
		t.Fatalf("aC after its parent read its answer = %+v", a)
	}

	// Once the session stops, nothing under it runs, at any depth.
	f.stop(t)
	got, _ = f.activity(t)
	for _, call := range []string{"toolu_A", "toolu_B"} {
		if a := treeByCall(t, got)[call]; a.State != activityStopped {
			t.Errorf("%s of a stopped session = %s", call, a.State)
		}
	}
}

// Row 1, every agent as what it is (review of 247fdc9): the session stops an agent it
// knows only by the id its launch meta gives, while the session itself goes on. That stop
// is read before the meta, and still ends the agent; the agents it spawned stop with it
// and say by whose stop; and an agent whose launch is written and whose conversation is
// not yet is shown as such, with its parent and its call, not left out.
func TestActivity_AStoppedAgentStopsWhatItSpawnedAndAMetaOnlyAgentIsShown(t *testing.T) {
	f := newMoveFixture(t)
	agents := treeHome(t, f)
	proj := filepath.Join(f.homeA, "projects", moveTestProject)
	// The session launches D in the background (no transcript yet) and stops A by the
	// id only A's launch meta gives; it is still running afterwards.
	appendTo(t, filepath.Join(proj, moveTestSID+".jsonl"),
		`{"type":"assistant","isSidechain":false,"timestamp":"2026-11-16T10:04:00.000Z","message":{"model":"claude-opus-5-5","content":[{"type":"tool_use","id":"toolu_D","name":"Agent","input":{"description":"Watch the build","subagent_type":"general-purpose","run_in_background":true}},{"type":"tool_use","id":"toolu_stop","name":"TaskStop","input":{"task_id":"aA"}}]}}`)
	appendTo(t, filepath.Join(proj, moveTestSID+".jsonl"),
		`{"type":"user","isSidechain":false,"timestamp":"2026-11-16T10:04:05.000Z","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_stop","content":"Stopped aA"}]}}`)
	writeFile(t, filepath.Join(agents, "agent-aD.meta.json"), `{"agentType":"general-purpose","description":"Watch the build","toolUseId":"toolu_D","spawnDepth":1,"requestShape":"background"}`)

	got, r := f.activity(t)
	if r.code != http.StatusOK {
		t.Fatalf("activity = %d %s", r.code, r.raw)
	}
	by := treeByCall(t, got)
	if a := by["toolu_A"]; a.State != activityStopped || a.StoppedWith != "" {
		t.Errorf("A, stopped by the session by its meta id = state %q stopped_with %q", a.State, a.StoppedWith)
	}
	for _, call := range []string{"toolu_B", "toolu_C"} {
		if a := by[call]; a.State != activityStopped || a.StoppedWith != "aA" || a.EndedAt != "2026-11-16T10:04:05.000Z" {
			t.Errorf("%s under stopped A = state %q stopped_with %q ended %q", call, a.State, a.StoppedWith, a.EndedAt)
		}
	}
	if a := by["toolu_done"]; a.State != activityCompleted || a.StoppedWith != "" {
		t.Errorf("an agent that had ended keeps how it ended: %+v", a)
	}
	d, ok := by["toolu_D"]
	if !ok || d.AgentID != "aD" || d.ParentID != "" || d.State != activityRunning || !d.AwaitingTranscript || d.Context != nil {
		t.Fatalf("D, launched and not yet written = %+v (present %v)", d, ok)
	}
	for _, call := range []string{"toolu_A", "toolu_B", "toolu_C", "toolu_done"} {
		if by[call].AwaitingTranscript {
			t.Errorf("%s has its transcript, yet says it waits for one", call)
		}
	}
	if !strings.Contains(r.raw, `"stopped_with":"aA"`) || !strings.Contains(r.raw, `"awaiting_transcript":true`) {
		t.Fatalf("the read does not say it: %s", r.raw)
	}

	// Once D's conversation is written, it is a transcript like any other.
	writeFile(t, filepath.Join(agents, "agent-aD.jsonl"), strings.ReplaceAll(treeC, `"aC"`, `"aD"`))
	got, _ = f.activity(t)
	if d := treeByCall(t, got)["toolu_D"]; d.AwaitingTranscript || d.Context == nil {
		t.Fatalf("D once written = %+v", d)
	}
}

// A loop of parents, or a parent that is not there, never reaches the session: those
// agents are left out and the read ends.
func TestActivity_AgentTreeLeavesOutWhatDoesNotReachTheSession(t *testing.T) {
	f := newActivityFold(false, nil)
	child := func(call string) activityDTO {
		return activityDTO{Agents: []activityAgent{{ToolUseID: call, State: activityRunning}}}
	}
	f.agentTree([]activityAgentRead{
		{id: "x", meta: activityAgentMeta{ToolUseID: "toolu_x"}, dto: child("toolu_y")},
		{id: "y", meta: activityAgentMeta{ToolUseID: "toolu_y"}, dto: child("toolu_x")},
	}, model.Record{})
	if len(f.dto.Agents) != 0 {
		t.Fatalf("a loop of parents = %+v", f.dto.Agents)
	}
}

// Row 7, isolation: an agent's tree, transcript and context are read only by whoever may
// read the session. Another person of the same organization and a person of another one
// are answered as the session's own read answers them, and never with what it holds.
func TestActivity_AnotherPersonIsRefusedAsTheSessionIs(t *testing.T) {
	f := newMoveFixture(t)
	treeHome(t, f)
	if _, r := f.activity(t); r.code != http.StatusOK {
		t.Fatalf("the session's own person = %d %s", r.code, r.raw)
	}
	other := f.h.createOrg(f.admin, "globex")
	people := []struct {
		name, token string
		hdr         map[string]string
	}{
		{"a colleague", f.h.userToken(f.admin, f.tenant, "colleague@acme.test", auth.RoleEditor), f.hdr},
		{"a viewer", f.h.viewerToken(f.admin, f.tenant, "viewer@acme.test"), f.hdr},
		{"another organization's administrator", f.h.userToken(f.admin, other, "admin@globex.test", auth.RoleAdmin), tenantHdr(other)},
	}
	base := "/v1/m/sessions/runs/" + f.runRef
	for _, p := range people {
		session := f.h.do("GET", base, p.token, p.hdr)
		t.Logf("%s: the session itself answers %d", p.name, session.code)
		for _, path := range []string{"/activity", "/activity/agents/aA", "/activity/agents/aC"} {
			r := f.h.do("GET", base+path, p.token, p.hdr)
			if r.code == http.StatusOK || strings.Contains(r.raw, "Count the files") || strings.Contains(r.raw, "parent_id") {
				t.Errorf("%s %s = %d %s", p.name, path, r.code, r.raw)
			}
			// Answered as the session is, or forbidden before its row is looked at: never
			// a different answer that says the session exists.
			if r.code != session.code && r.code != http.StatusForbidden {
				t.Errorf("%s %s = %d, the session itself %d", p.name, path, r.code, session.code)
			}
		}
	}
	var dto activityDTO
	_, r := f.activity(t)
	if err := json.Unmarshal([]byte(r.raw), &dto); err != nil || len(dto.Agents) != 4 {
		t.Fatalf("the session's own person after the refusals = %s", r.raw)
	}
}

// A background agent's launch answers before it works, so it counts nothing (Claude Code
// 2.1.333, measured: "async_launched" without totalToolUseCount). Its calls are counted from
// its own transcript while it runs, and the end's own count is kept where that transcript
// is not read.
func TestActivity_ABackgroundAgentCountsItsToolCalls(t *testing.T) {
	const launched = `{"type":"assistant","isSidechain":false,"timestamp":"2026-12-02T16:28:24.600Z","message":{"model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"description":"Run ls and pwd","subagent_type":"general-purpose"}}]}}
{"type":"user","isSidechain":false,"timestamp":"2026-12-02T16:28:24.620Z","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_bg","content":[{"type":"text","text":"Async agent launched successfully."}]}]},"toolUseResult":{"isAsync":true,"status":"async_launched","agentId":"aBg","resolvedModel":"claude-haiku-5-5"}}
`
	const own = `{"type":"user","isSidechain":true,"agentId":"aBg","timestamp":"2026-12-02T16:28:24.640Z","message":{"role":"user","content":"run ls and pwd"}}
{"type":"assistant","isSidechain":true,"agentId":"aBg","timestamp":"2026-12-02T16:28:24.660Z","message":{"model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_ls","name":"Bash","input":{"command":"ls -altrh"}}]}}
{"type":"assistant","isSidechain":true,"agentId":"aBg","timestamp":"2026-12-02T16:28:24.661Z","message":{"model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_pwd","name":"Bash","input":{"command":"pwd"}}]}}
{"type":"user","isSidechain":true,"agentId":"aBg","timestamp":"2026-12-02T16:28:24.690Z","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_ls","content":"total 0"}]}}
{"type":"assistant","isSidechain":true,"agentId":"aBg","timestamp":"2026-12-02T16:28:24.660Z","message":{"model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_ls","name":"Bash","input":{"command":"ls -altrh"}}]}}
`
	const ended = `{"type":"user","isSidechain":false,"timestamp":"2026-12-02T16:28:24.820Z","message":{"role":"user","content":"<task-notification>\n<task-id>aBg</task-id>\n<tool-use-id>toolu_bg</tool-use-id>\n<status>completed</status>\n<summary>Agent finished</summary>\n<result>it says <usage><tool_uses>99</tool_uses></usage></result>\n<usage><subagent_tokens>34</subagent_tokens><tool_uses>2</tool_uses><duration_ms>179</duration_ms></usage>\n</task-notification>"}}
`
	f := newMoveFixture(t)
	proj := filepath.Join(f.homeA, "projects", moveTestProject)
	main := filepath.Join(proj, moveTestSID+".jsonl")
	writeFile(t, main, launched)
	writeFile(t, filepath.Join(proj, moveTestSID, "subagents", "agent-aBg.jsonl"), own)
	writeFile(t, filepath.Join(proj, moveTestSID, "subagents", "agent-aBg.meta.json"), `{"agentType":"general-purpose","toolUseId":"toolu_bg","spawnDepth":1}`)

	running, r := f.activity(t)
	if a := treeByCall(t, running)["toolu_bg"]; a.State != activityRunning || a.ToolUses != 2 {
		t.Fatalf("while it runs = %+v: %s", a, r.raw)
	}
	appendTo(t, main, strings.TrimSuffix(ended, "\n"))
	done, r := f.activity(t)
	if a := treeByCall(t, done)["toolu_bg"]; a.State != activityCompleted || a.ToolUses != 2 {
		t.Fatalf("once it ended = %+v: %s", a, r.raw)
	}
	// Without its own transcript, the end's own count.
	if a := foldActivity(t, launched+ended, nil).dto.Agents; len(a) != 1 || a[0].ToolUses != 2 {
		t.Fatalf("from the notification alone = %+v", a)
	}
}
