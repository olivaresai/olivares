// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/model"
)

// Antigravity stores each session's transcript at
// <GEMINI_HOME>/antigravity-acp/brain/<sid>/.system_generated/logs/transcript.jsonl
// (or <GEMINI_HOME>/antigravity/brain/<sid>/... / <GEMINI_HOME>/brain/<sid>/...),
// and every subagent spawned via invoke_subagent writes its own transcript at
// <brain>/<agentID>/.system_generated/logs/transcript.jsonl.
//
// Every directory on the path is opened with openRealDir (refusing symlinks) inside
// the proven profile home, and every record passes through the session's secretRedactor.

var (
	antigravityUUIDPattern           = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	antigravitySubagentLaunchPattern = regexp.MustCompile(`(?i)(?:conversation[_\s-]?id|subagent)[^0-9a-f]{0,32}([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)
)

func (m *Module) openAntigravityTranscript(ctx context.Context, tenant model.TenantID, rec model.Record, src ProviderHomeSnapshot) (claudeTranscript, error) {
	if err := m.provenSourceHome(ctx, tenant, rec, src); err != nil {
		return claudeTranscript{}, err
	}
	sid := rec.String(colClaudeSessionID)
	if sid == "" {
		return claudeTranscript{}, errNoClaudeSessionID
	}
	if !claudeSessionIDPattern.MatchString(sid) {
		return claudeTranscript{}, badRequest("the session's provider id is not a plain identifier")
	}
	home, err := os.OpenRoot(src.ConfigHome)
	if err != nil {
		return claudeTranscript{}, err
	}
	defer home.Close()

	brain, err := openAntigravityBrainRoot(home)
	if errors.Is(err, fs.ErrNotExist) {
		return claudeTranscript{}, errClaudeTranscriptMissing
	}
	if err != nil {
		return claudeTranscript{}, err
	}
	f, info, err := openAntigravitySessionFile(brain, sid)
	if err != nil {
		brain.Close()
		if errors.Is(err, fs.ErrNotExist) {
			return claudeTranscript{}, errClaudeTranscriptMissing
		}
		return claudeTranscript{}, err
	}
	rel := sid + "/.system_generated/logs/transcript.jsonl"
	return claudeTranscript{home: brain, rel: rel, f: f, info: info}, nil
}

func openAntigravityBrainRoot(home *os.Root) (*os.Root, error) {
	for _, prefix := range []string{"antigravity-acp", "antigravity", ""} {
		if prefix == "" {
			dir, err := openRealDir(home, "brain")
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return dir, err
		}
		sub, err := openRealDir(home, prefix)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		dir, err := openRealDir(sub, "brain")
		sub.Close()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return dir, err
	}
	return nil, fs.ErrNotExist
}

func openAntigravitySessionFile(brain *os.Root, id string) (*os.File, fs.FileInfo, error) {
	if !claudeSessionIDPattern.MatchString(id) {
		return nil, nil, fs.ErrNotExist
	}
	cur, err := openRealDir(brain, id)
	if err != nil {
		return nil, nil, err
	}
	for _, seg := range []string{".system_generated", "logs"} {
		next, err := openRealDir(cur, seg)
		cur.Close()
		if err != nil {
			return nil, nil, err
		}
		cur = next
	}
	defer cur.Close()
	f, err := openStateFile(cur, "transcript.jsonl")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fs.ErrNotExist
		}
		return nil, nil, errClaudeStateSpecial
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || !singleLink(info)) {
		err = errClaudeStateSpecial
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func readAntigravityAgentState(ctx context.Context, brain *os.Root, id string, read func(context.Context, io.Reader) error) (changed bool, err error) {
	f, info, err := openAntigravitySessionFile(brain, id)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if err := read(ctx, io.LimitReader(f, info.Size())); err != nil {
		return false, err
	}
	after, err := f.Stat()
	if err != nil {
		return true, nil
	}
	return after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()), nil
}

type antigravityRecord struct {
	StepIndex       int                   `json:"step_index"`
	Source          string                `json:"source"`
	Type            string                `json:"type"`
	Status          string                `json:"status"`
	CreatedAt       string                `json:"created_at"`
	Model           string                `json:"model"`
	InputTokens     int64                 `json:"input_tokens"`
	CacheReadTokens int64                 `json:"cache_read_tokens"`
	OutputTokens    int64                 `json:"output_tokens"`
	Content         string                `json:"content"`
	ToolCallID      string                `json:"tool_call_id"`
	CallID          string                `json:"call_id"`
	ToolName        string                `json:"tool_name"`
	TaskID          string                `json:"task_id"`
	ToolCalls       []antigravityToolCall `json:"tool_calls"`
}

type antigravityToolCall struct {
	ID   string         `json:"id"`
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

// cleanAntigravityUserText unwraps Antigravity's <USER_REQUEST>...</USER_REQUEST>
// envelope when present and ignores pure <CONTEXT_SUMMARY> / injected system frames.
func cleanAntigravityUserText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if start := strings.Index(s, "<USER_REQUEST>"); start >= 0 {
		body := s[start+len("<USER_REQUEST>"):]
		if end := strings.LastIndex(body, "</USER_REQUEST>"); end >= 0 {
			body = body[:end]
		}
		return strings.TrimSpace(body)
	}
	if strings.HasPrefix(s, "<CONTEXT_SUMMARY>") || injectedMessage(s) {
		return ""
	}
	return s
}

func antigravityMessage(line []byte) (role, text, at string, unreadable int) {
	var rec antigravityRecord
	if json.Unmarshal(line, &rec) != nil {
		return "", "", "", 1
	}
	switch rec.Type {
	case "USER_INPUT":
		text = cleanAntigravityUserText(rec.Content)
		if text == "" {
			return "", "", "", 0
		}
		return messageRoleUser, text, rec.CreatedAt, 0
	case "PLANNER_RESPONSE":
		text = strings.TrimSpace(rec.Content)
		if text == "" {
			return "", "", "", 0
		}
		return messageRoleAssistant, text, rec.CreatedAt, 0
	default:
		return "", "", "", 0
	}
}

type antigravityFold struct {
	fold              *activityFold
	filesByPath       map[string]int
	pendingAgents     []int
	pendingTasks      []int
	pendingAgentCalls map[string]int
	pendingTaskCalls  map[string]int
	totalTokens       int64
	toolUses          int64
	lastAssistant     string
	lastStepTools     int
}

func newAntigravityFold(fold *activityFold) *antigravityFold {
	fold.dto.Driver = providerDriverAntigravity
	return &antigravityFold{
		fold:              fold,
		filesByPath:       map[string]int{},
		pendingAgentCalls: map[string]int{},
		pendingTaskCalls:  map[string]int{},
	}
}

func (af *antigravityFold) read(ctx context.Context, r io.Reader) error {
	br := bufio.NewReaderSize(r, 64<<10)
	sawRecord := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, tooLong, err := readRecord(br, activityLineMax)
		if tooLong {
			af.fold.dto.Unreadable++
		}
		switch {
		case errors.Is(err, io.EOF):
			if len(line) > 0 && json.Valid(line) {
				sawRecord = true
				af.applyLine(line)
			}
			if sawRecord {
				af.fold.dto.Transcript = activityTranscriptRead
			} else {
				af.fold.dto.Transcript = activityTranscriptPending
			}
			return nil
		case err != nil:
			return err
		case len(line) > 0:
			sawRecord = true
			af.applyLine(line)
		}
	}
}

func (af *antigravityFold) applyLine(raw []byte) {
	line := af.fold.redact.apply(raw)
	if len(line) == 0 {
		af.fold.dto.Unreadable++
		return
	}
	var rec antigravityRecord
	if json.Unmarshal(line, &rec) != nil {
		af.fold.dto.Unreadable++
		return
	}
	if rec.CreatedAt != "" {
		af.fold.dto.UpdatedAt = rec.CreatedAt
	}
	switch rec.Type {
	case "CHECKPOINT":
		post := rec.InputTokens + rec.CacheReadTokens
		af.fold.dto.Compactions = append(af.fold.dto.Compactions, activityCompaction{
			At:         rec.CreatedAt,
			Trigger:    "checkpoint",
			PostTokens: post,
		})
	case "PLANNER_RESPONSE":
		if rec.Model != "" {
			af.fold.dto.Model = rec.Model
		}
		ctxTokens := rec.InputTokens + rec.CacheReadTokens
		if ctxTokens > 0 {
			af.fold.dto.ContextTokens = ctxTokens
		}
		af.totalTokens += ctxTokens + rec.OutputTokens
		if txt := strings.TrimSpace(rec.Content); txt != "" {
			af.lastAssistant = txt
		}
		af.lastStepTools = len(rec.ToolCalls)
		for callIdx, tc := range rec.ToolCalls {
			af.toolUses++
			callID := strings.TrimSpace(tc.ID)
			if callID == "" {
				callID = fmt.Sprintf("step-%d-%d", rec.StepIndex, callIdx)
			}
			af.applyToolCall(callID, rec.CreatedAt, tc)
		}
	case "GENERIC":
		af.applyToolOutput(rec)
	case "USER_INPUT":
		af.matchSubagentWakeup(rec.CreatedAt, rec.Content)
	}
}

func (af *antigravityFold) applyToolCall(callID, at string, tc antigravityToolCall) {
	switch tc.Name {
	case "invoke_subagent":
		role, _ := tc.Args["Role"].(string)
		typeName, _ := tc.Args["TypeName"].(string)
		modelName, _ := tc.Args["Model"].(string)
		if modelName == "inherit" {
			modelName = af.fold.dto.Model
		}
		idx := len(af.fold.dto.Agents)
		af.fold.dto.Agents = append(af.fold.dto.Agents, activityAgent{
			ToolUseID:   callID,
			Type:        cmpOr(typeName, "subagent"),
			Description: role,
			State:       activityRunning,
			Background:  true,
			StartedAt:   at,
			Model:       modelName,
		})
		af.pendingAgents = append(af.pendingAgents, idx)
		af.pendingAgentCalls[callID] = idx
	case "update_steps":
		rawSteps, _ := tc.Args["steps"].([]any)
		var todos []activityTodo
		for _, item := range rawSteps {
			m, _ := item.(map[string]any)
			title, _ := m["title"].(string)
			st, _ := m["status"].(string)
			if title == "" {
				continue
			}
			switch st {
			case "done":
				st = "completed"
			case "in_progress", "pending", "skipped", "failed":
			default:
				st = "pending"
			}
			todos = append(todos, activityTodo{Content: title, Status: st})
		}
		af.fold.dto.Todos = todos
	case "write_file":
		p, _ := tc.Args["Path"].(string)
		content, _ := tc.Args["Content"].(string)
		if p != "" {
			af.recordFileEdit(p, countLines(content), 0, true, at)
		}
	case "edit_file":
		p, _ := tc.Args["Path"].(string)
		target, _ := tc.Args["Target"].(string)
		repl, _ := tc.Args["Replacement"].(string)
		if p != "" {
			af.recordFileEdit(p, countLines(repl), countLines(target), false, at)
		}
	case "run_command":
		cmd, _ := tc.Args["CommandLine"].(string)
		desc, _ := tc.Args["toolSummary"].(string)
		idx := len(af.fold.dto.Tasks)
		af.fold.dto.Tasks = append(af.fold.dto.Tasks, activityTask{
			ToolUseID:   callID,
			Kind:        "shell",
			Description: desc,
			Command:     cmd,
			State:       activityRunning,
			StartedAt:   at,
		})
		af.pendingTasks = append(af.pendingTasks, idx)
		af.pendingTaskCalls[callID] = idx
	case "run_workflow":
		desc, _ := tc.Args["Description"].(string)
		idx := len(af.fold.dto.Tasks)
		af.fold.dto.Tasks = append(af.fold.dto.Tasks, activityTask{
			ToolUseID:   callID,
			Kind:        "workflow",
			Description: desc,
			State:       activityRunning,
			StartedAt:   at,
		})
		af.pendingTasks = append(af.pendingTasks, idx)
		af.pendingTaskCalls[callID] = idx
	case "schedule":
		prompt, _ := tc.Args["Prompt"].(string)
		af.fold.dto.Tasks = append(af.fold.dto.Tasks, activityTask{
			ToolUseID:   callID,
			Kind:        "schedule",
			Description: clipSummary(prompt),
			State:       activityScheduled,
			StartedAt:   at,
		})
	case "read_file":
		p, _ := tc.Args["Path"].(string)
		if strings.HasSuffix(p, "/SKILL.md") {
			skill := path.Base(path.Dir(p))
			if skill != "" && skill != "." && !slices.Contains(af.fold.dto.Skills, skill) {
				af.fold.dto.Skills = append(af.fold.dto.Skills, skill)
			}
		}
	default:
		if rest, ok := strings.CutPrefix(tc.Name, "mcp_"); ok {
			if srv, _, ok := strings.Cut(rest, "_"); ok && srv != "" && !slices.Contains(af.fold.dto.MCPServers, srv) {
				af.fold.dto.MCPServers = append(af.fold.dto.MCPServers, srv)
			}
		}
	}
}

func (af *antigravityFold) applyToolOutput(rec antigravityRecord) {
	at := rec.CreatedAt
	content := rec.Content
	toolCallID := strings.TrimSpace(rec.ToolCallID)
	if toolCallID == "" {
		toolCallID = strings.TrimSpace(rec.CallID)
	}
	toolName := strings.TrimSpace(rec.ToolName)

	// 1. Prefer exact tool-call correlation when the transcript carries a call ID.
	if toolCallID != "" {
		if idx, ok := af.pendingAgentCalls[toolCallID]; ok {
			if id := extractSubagentID(content, true); id != "" {
				af.bindPendingAgent(idx, id)
			}
			return
		}
		if idx, ok := af.pendingTaskCalls[toolCallID]; ok {
			af.completePendingTask(idx, at, content)
			return
		}
		// Known call ID belonging to another tool (for example read_file or edit_file):
		// never consume unrelated pending subagent or task slots.
		af.matchSubagentWakeup(at, content)
		return
	}

	// 2. When no call ID is present, honor an explicit tool name if supplied.
	if toolName != "" {
		switch toolName {
		case "invoke_subagent":
			if len(af.pendingAgents) > 0 {
				if id := extractSubagentID(content, true); id != "" {
					af.bindPendingAgent(af.pendingAgents[0], id)
					return
				}
			}
		case "run_command":
			if idx, ok := af.firstPendingTaskOfKind("shell"); ok {
				af.completePendingTask(idx, at, content)
				return
			}
		case "run_workflow":
			if idx, ok := af.firstPendingTaskOfKind("workflow"); ok {
				af.completePendingTask(idx, at, content)
				return
			}
		default:
			af.matchSubagentWakeup(at, content)
			return
		}
	}

	// 3. Heuristic fallback when transcripts omit both call ID and tool name:
	// require explicit launch/command markers so parallel tool outputs (such as
	// read_file returning a document containing a UUID) do not corrupt pending
	// subagents or prematurely complete running commands.
	if len(af.pendingAgents) > 0 {
		if id := extractSubagentID(content, false); id != "" {
			af.bindPendingAgent(af.pendingAgents[0], id)
			return
		}
	}
	if len(af.pendingTasks) > 0 && (looksLikeShellOutput(content) || looksLikeWorkflowOutput(content)) {
		kind := "shell"
		if looksLikeWorkflowOutput(content) && !looksLikeShellOutput(content) {
			kind = "workflow"
		}
		if idx, ok := af.firstPendingTaskOfKind(kind); ok {
			af.completePendingTask(idx, at, content)
		} else {
			af.completePendingTask(af.pendingTasks[0], at, content)
		}
	}
	af.matchSubagentWakeup(at, content)
}

func extractSubagentID(content string, allowBareUUID bool) string {
	if sub := antigravitySubagentLaunchPattern.FindStringSubmatch(content); len(sub) >= 2 && sub[1] != "" {
		return strings.ToLower(sub[1])
	}
	if allowBareUUID {
		if m := antigravityUUIDPattern.FindString(content); m != "" {
			return strings.ToLower(m)
		}
	}
	return ""
}

func looksLikeShellOutput(content string) bool {
	return strings.Contains(content, "Command exited with code ") ||
		strings.Contains(content, "Command output:") ||
		strings.Contains(content, "continue running in the background") ||
		strings.Contains(content, "background task") ||
		strings.Contains(content, "Command timed out") ||
		strings.Contains(content, "Command failed")
}

func looksLikeWorkflowOutput(content string) bool {
	lower := strings.ToLower(content)
	return strings.Contains(lower, "workflow completed") ||
		strings.Contains(lower, "workflow failed") ||
		strings.Contains(lower, "workflow finished") ||
		strings.Contains(lower, "workflow started") ||
		strings.Contains(lower, "workflow running")
}

func (af *antigravityFold) bindPendingAgent(idx int, agentID string) {
	af.fold.dto.Agents[idx].AgentID = agentID
	af.pendingAgents = removeInt(af.pendingAgents, idx)
	deleteIndexFromCallMap(af.pendingAgentCalls, idx)
}

func (af *antigravityFold) firstPendingTaskOfKind(kind string) (int, bool) {
	for _, idx := range af.pendingTasks {
		if idx >= 0 && idx < len(af.fold.dto.Tasks) && af.fold.dto.Tasks[idx].Kind == kind {
			return idx, true
		}
	}
	return -1, false
}

func (af *antigravityFold) completePendingTask(idx int, at, content string) {
	af.pendingTasks = removeInt(af.pendingTasks, idx)
	deleteIndexFromCallMap(af.pendingTaskCalls, idx)
	if !strings.Contains(content, "continue running in the background") && !strings.Contains(content, "background task") {
		af.fold.dto.Tasks[idx].State = activityCompleted
		af.fold.dto.Tasks[idx].EndedAt = at
		lower := strings.ToLower(content)
		if (strings.Contains(content, "Command exited with code ") && !strings.Contains(content, "Command exited with code 0")) ||
			strings.Contains(content, "Command timed out") ||
			strings.Contains(content, "Command failed") ||
			strings.Contains(lower, "workflow failed") {
			af.fold.dto.Tasks[idx].State = activityFailed
		}
	}
}

func removeInt(items []int, target int) []int {
	for i, v := range items {
		if v == target {
			return append(items[:i], items[i+1:]...)
		}
	}
	return items
}

func deleteIndexFromCallMap(m map[string]int, target int) {
	for k, v := range m {
		if v == target {
			delete(m, k)
		}
	}
}

func (af *antigravityFold) matchSubagentWakeup(at, content string) {
	if content == "" {
		return
	}
	lower := strings.ToLower(content)
	for i := range af.fold.dto.Agents {
		a := &af.fold.dto.Agents[i]
		if a.AgentID == "" || a.State != activityRunning {
			continue
		}
		if strings.Contains(lower, a.AgentID) {
			a.State = activityCompleted
			a.EndedAt = at
			a.DurationMs = antigravityDurationMs(a.StartedAt, at)
		}
	}
}

func (af *antigravityFold) recordFileEdit(p string, added, removed int, created bool, at string) {
	if idx, ok := af.filesByPath[p]; ok {
		f := &af.fold.dto.Files[idx]
		f.Added += added
		f.Removed += removed
		f.Edits++
		if at != "" {
			f.LastAt = at
		}
		return
	}
	af.filesByPath[p] = len(af.fold.dto.Files)
	af.fold.dto.Files = append(af.fold.dto.Files, activityFile{
		Path:    p,
		Added:   added,
		Removed: removed,
		Created: created,
		Edits:   1,
		LastAt:  at,
	})
}

func (m *Module) foldAntigravityActivity(ctx context.Context, rec model.Record, tr activitySession, redact *secretRedactor, live bool) (activityDTO, error) {
	rootFold := newActivityFold(false, redact)
	af := newAntigravityFold(rootFold)
	if err := af.read(ctx, io.LimitReader(tr.f, tr.info.Size())); err != nil {
		return activityDTO{}, err
	}
	if tr.agents != nil {
		visited := map[string]bool{rec.String(colClaudeSessionID): true}
		readCount := 0
		for idx := 0; idx < len(rootFold.dto.Agents) && readCount < activityAgentsMax; idx++ {
			agentID := rootFold.dto.Agents[idx].AgentID
			if agentID == "" || visited[agentID] {
				continue
			}
			visited[agentID] = true
			readCount++
			subBase := newActivityFold(true, redact)
			subAF := newAntigravityFold(subBase)
			changed, err := readAntigravityAgentState(ctx, tr.agents, agentID, subAF.read)
			if errors.Is(err, fs.ErrNotExist) {
				rootFold.dto.Agents[idx].AwaitingTranscript = true
				continue
			}
			if err != nil {
				if ctx.Err() != nil {
					return activityDTO{}, ctx.Err()
				}
				rootFold.dto.Unreadable++
				continue
			}
			a := &rootFold.dto.Agents[idx]
			a.Tokens = subAF.totalTokens
			a.ToolUses = subAF.toolUses
			if subBase.dto.Model != "" {
				a.Model = subBase.dto.Model
			}
			if a.Summary == "" && subAF.lastAssistant != "" {
				a.Summary = clipSummary(subAF.lastAssistant)
			}
			if a.State == activityRunning && subAF.lastStepTools == 0 && subAF.lastAssistant != "" && subBase.dto.UpdatedAt != "" {
				a.State = activityCompleted
				a.EndedAt = subBase.dto.UpdatedAt
				a.DurationMs = antigravityDurationMs(a.StartedAt, a.EndedAt)
			}
			a.Context = activityAgentContextOf(subBase.dto, rec)
			rootFold.mergeFiles(subBase.dto.Files)
			rootFold.dto.Unreadable += subBase.dto.Unreadable
			rootFold.dto.Incomplete = rootFold.dto.Incomplete || subBase.dto.Incomplete || changed
			for _, child := range subBase.dto.Agents {
				child.ParentID = agentID
				child.ToolUseID = agentID + ":" + child.ToolUseID
				rootFold.dto.Agents = append(rootFold.dto.Agents, child)
			}
		}
	}
	if !live || !activityRunState(rec.String(colState)) {
		if rootFold.dto.Transcript == activityTranscriptPending {
			rootFold.dto.Transcript = activityTranscriptMissing
		}
		rootFold.close()
	}
	activityContextWindow(&rootFold.dto, rec)
	return rootFold.dto, nil
}

func readAntigravityAgentConversation(ctx context.Context, r io.Reader, redact *secretRedactor) (handoffConversation, error) {
	var conv handoffConversation
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return conv, err
		}
		line, tooLong, err := readRecord(br, activityLineMax)
		if tooLong {
			conv.unreadable++
		}
		process := func(raw []byte) {
			if raw = redact.apply(raw); len(raw) == 0 {
				conv.unreadable++
				return
			}
			role, text, _, bad := antigravityMessage(raw)
			conv.unreadable += bad
			if role != "" && text != "" {
				conv.turns = append(conv.turns, handoffTurn{role: role, text: text})
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			if len(line) > 0 && json.Valid(line) {
				process(line)
			}
			return conv, nil
		case err != nil:
			return conv, err
		case len(line) > 0:
			process(line)
		}
	}
}

// antigravityAgentLine converts one raw Antigravity subagent transcript record into a
// redacted attach-format JSONL line. unreadable is true on redaction or JSON failure;
// ok is true when the record produces a display line.
func antigravityAgentLine(raw []byte, redact *secretRedactor) (string, bool, bool) {
	if raw = redact.apply(raw); len(raw) == 0 {
		return "", true, false
	}
	var rec antigravityRecord
	if json.Unmarshal(raw, &rec) != nil {
		return "", true, false
	}
	var frame any
	switch rec.Type {
	case "USER_INPUT":
		txt := cleanAntigravityUserText(rec.Content)
		if txt == "" {
			return "", false, false
		}
		frame = map[string]any{
			"type":      messageRoleUser,
			"timestamp": rec.CreatedAt,
			"message": map[string]any{
				"role":    messageRoleUser,
				"content": []any{map[string]any{"type": "text", "text": txt}},
			},
		}
	case "PLANNER_RESPONSE":
		var blocks []any
		if txt := strings.TrimSpace(rec.Content); txt != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": txt})
		}
		for i, tc := range rec.ToolCalls {
			blocks = append(blocks, map[string]any{
				"type":  "tool_use",
				"id":    fmt.Sprintf("step-%d-%d", rec.StepIndex, i),
				"name":  tc.Name,
				"input": tc.Args,
			})
		}
		if len(blocks) == 0 {
			return "", false, false
		}
		frame = map[string]any{
			"type":      messageRoleAssistant,
			"timestamp": rec.CreatedAt,
			"message": map[string]any{
				"role":    messageRoleAssistant,
				"content": blocks,
			},
		}
	default:
		return "", false, false
	}
	b, err := json.Marshal(frame)
	if err != nil {
		return "", true, false
	}
	return string(b), false, true
}

func readAntigravityAgentLines(ctx context.Context, r io.Reader, redact *secretRedactor, after, limit int, out *activityAgentLinesDTO) error {
	br := bufio.NewReaderSize(r, 64<<10)
	seen := 0
	emit := func(raw []byte) {
		seen++
		if seen <= after {
			return
		}
		if len(out.Lines) >= limit {
			out.More = true
			return
		}
		line, unreadable, ok := antigravityAgentLine(raw, redact)
		if unreadable {
			out.Unreadable++
			return
		}
		if !ok {
			return
		}
		out.Lines = append(out.Lines, line)
		out.Next = seen
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, tooLong, err := readRecord(br, activityLineMax)
		if tooLong {
			out.Unreadable++
		}
		switch {
		case errors.Is(err, io.EOF):
			if len(line) > 0 && json.Valid(line) {
				emit(line)
			}
			if len(out.Lines) == 0 && !out.More && seen > after {
				out.Next = seen
			}
			return nil
		case err != nil:
			return err
		case len(line) > 0:
			emit(line)
		}
	}
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func clipSummary(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > activitySummaryMax {
		return string([]rune(s)[:activitySummaryMax-1]) + "…"
	}
	return s
}

func antigravityDurationMs(startedAt, endedAt string) int64 {
	start, err1 := time.Parse(time.RFC3339Nano, startedAt)
	end, err2 := time.Parse(time.RFC3339Nano, endedAt)
	if err1 != nil || err2 != nil || end.Before(start) {
		return 0
	}
	return end.Sub(start).Milliseconds()
}
