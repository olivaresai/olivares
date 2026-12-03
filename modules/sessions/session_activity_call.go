// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// WHAT A CONVERSATION ROW OPENS TO. The attach stream carries every frame of a
// session whole, but not everything a person opens is in a frame: Claude Code keeps an
// output over about 30 KB beside its transcript and sends the model, and the stream, a 2 KB
// preview of it; a subagent's own work is in its own transcript, which the stream of a
// reloaded page does not replay. Two reads serve them, from the tool's own records under
// the activity's rules (activitySource): the session's owner and tenant checks (the run
// routes' gate), the session's redactor over every byte, nothing stored. They are Claude
// Code's: Codex and the ACP tools send each call whole on their stream.

const (
	// A page of a result is what a row shows before «Show all» reads the next.
	activityCallPageDefault   = 64 << 10
	activityCallPageMax       = 1 << 20
	activityAgentLinesDefault = 200
	activityAgentLinesMax     = 1000
)

var (
	errActivityNoCall     = &runErr{http.StatusNotFound, "this session has no tool call by that id"}
	errActivityCallTool   = &runErr{http.StatusUnprocessableEntity, "one call is read from Claude Code native records; this session's tool sends each call whole on its stream"}
	activityCallIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,255}$`)
	// The output Claude Code keeps for a call is named in its result's preview (measured on
	// 2.1.325: «Full output saved to: <path>») and in toolUseResult.persistedOutputPath.
	persistedOutputSaved = regexp.MustCompile(`Full output saved to: (\S+)`)
)

// activityCallDTO is GET /runs/{ref}/activity/calls/{call}: one tool call whole.
type activityCallDTO struct {
	ToolUseID   string           `json:"tool_use_id"`
	AgentID     string           `json:"agent_id,omitempty"`
	Name        string           `json:"name"`
	Input       json.RawMessage  `json:"input"`
	CalledAt    string           `json:"called_at,omitempty"`
	EndedAt     string           `json:"ended_at,omitempty"`
	DurationMs  int64            `json:"duration_ms,omitempty"`
	State       string           `json:"state"`
	ExitCode    *int             `json:"exit_code,omitempty"`
	Interrupted bool             `json:"interrupted,omitempty"`
	Result      activityCallPage `json:"result"`
}

// activityCallPage is one page of a result's text, in UTF-8 bytes, never cut inside a
// rune: Next is the offset of the following page, absent at the end.
type activityCallPage struct {
	Text   string `json:"text"`
	Offset int    `json:"offset"`
	Total  int    `json:"total"`
	Next   *int   `json:"next,omitempty"`
}

// activityAgentLinesDTO is GET /runs/{ref}/activity/agents/{agent}/lines: a subagent's
// records as conversation lines. Next is the record to read from for the following page.
type activityAgentLinesDTO struct {
	AgentID    string   `json:"agent_id"`
	Lines      []string `json:"lines"`
	Next       int      `json:"next"`
	More       bool     `json:"more"`
	Unreadable int      `json:"unreadable,omitempty"`
}

// callRecord is what the call read takes of one transcript record.
type callRecord struct {
	Timestamp string `json:"timestamp"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
}

// callResultMeta is what Claude Code's toolUseResult says beside a command's result.
type callResultMeta struct {
	Interrupted         bool   `json:"interrupted"`
	PersistedOutputPath string `json:"persistedOutputPath"`
}

// callFound is one call as its transcript holds it.
type callFound struct {
	dto       activityCallDTO
	result    string
	persisted string // the name of the output Claude Code kept for it, when it kept one
	answered  bool
}

// handleRunActivityCall returns one tool call of a Claude Code session whole, read from
// its transcript or, with ?agent=, from that subagent's: the input as the tool sent it and
// one page of what came back (?offset= and ?limit= in bytes), with its times, its state and
// a command's exit code; read-only.
func (m *Module) handleRunActivityCall(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	q := r.URL.Query()
	offset, err := queryBound(q, "offset", 0, 0)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	limit, err := queryBound(q, "limit", 1, activityCallPageDefault)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	dto, err := m.runActivityCall(r.Context(), mc.Tenant, ref, q.Get("agent"), chi.URLParam(r, "call"), offset, min(limit, activityCallPageMax))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// Opening a call is reading the session's conversation, recorded as its activity is.
	m.auditActivityRead(r.Context(), mc, ref, "sessions.run.activity")
	writeJSON(w, http.StatusOK, dto)
}

// handleRunAgentLines returns the records of one subagent of a Claude Code session as
// conversation lines, in the form the attach history sends, a page at a time (?after= the
// record to start from, ?limit= lines), so its view folds them into the same rows as the
// session's own; read-only.
func (m *Module) handleRunAgentLines(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	q := r.URL.Query()
	after, err := queryBound(q, "after", 0, 0)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	limit, err := queryBound(q, "limit", 1, activityAgentLinesDefault)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	dto, err := m.runAgentLines(r.Context(), mc.Tenant, ref, chi.URLParam(r, "agent"), after, min(limit, activityAgentLinesMax))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	m.auditActivityRead(r.Context(), mc, ref, "sessions.run.activity_agent")
	writeJSON(w, http.StatusOK, dto)
}

// queryBound reads one whole-number query value of at least least, def when absent.
func queryBound(q url.Values, name string, least, def int) (int, error) {
	s := q.Get(name)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < least {
		return 0, badRequest(name + " must be a whole number of at least " + strconv.Itoa(least))
	}
	return n, nil
}

// runActivityCall reads one call of a session (agentID empty) or of one of its subagents.
func (m *Module) runActivityCall(ctx context.Context, tenant model.TenantID, runRef, agentID, callID string, offset, limit int) (activityCallDTO, error) {
	if !activityCallIDPattern.MatchString(callID) || strings.Contains(callID, "..") {
		return activityCallDTO{}, errActivityNoCall
	}
	if agentID != "" && !claudeSessionIDPattern.MatchString(agentID) {
		return activityCallDTO{}, errActivityNoAgent
	}
	rec, tr, redact, live, err := m.activitySource(ctx, tenant, runRef, true)
	switch {
	case errors.Is(err, errActivityAgentTool):
		return activityCallDTO{}, errActivityCallTool
	case errors.Is(err, errNoClaudeSessionID), errors.Is(err, errClaudeTranscriptMissing):
		return activityCallDTO{}, errActivityNoCall
	case err != nil:
		return activityCallDTO{}, err
	}
	defer tr.Close()
	if rec.String(colRunProfileDriver) != providerDriverClaude {
		return activityCallDTO{}, errActivityCallTool
	}
	var found callFound
	read := func(ctx context.Context, r io.Reader) error {
		var err error
		found, err = findActivityCall(ctx, r, redact, callID)
		return err
	}
	if agentID == "" {
		err = read(ctx, io.LimitReader(tr.f, tr.info.Size()))
	} else {
		if tr.agents == nil {
			return activityCallDTO{}, errActivityNoAgent
		}
		_, err = readActivityState(ctx, tr.agents, "agent-"+agentID+".jsonl", read)
		if errors.Is(err, fs.ErrNotExist) {
			return activityCallDTO{}, errActivityNoAgent
		}
	}
	if err != nil {
		return activityCallDTO{}, err
	}
	if found.dto.ToolUseID == "" {
		return activityCallDTO{}, errActivityNoCall
	}
	found.dto.AgentID = agentID
	if !found.answered {
		found.dto.State = activityStopped
		if live && activityRunState(rec.String(colState)) {
			found.dto.State = activityRunning
		}
	}
	text := found.result
	if found.persisted != "" {
		if whole, ok := readPersistedOutput(ctx, tr, found.persisted, redact); ok {
			text = whole
		}
	}
	found.dto.Result = callPage(text, offset, limit)
	return found.dto, nil
}

// findActivityCall reads records until it has the call and its result. Every record passes
// the session's redactor first; one it withholds is skipped, as the activity skips it.
func findActivityCall(ctx context.Context, r io.Reader, redact *secretRedactor, callID string) (callFound, error) {
	var found callFound
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return found, err
		}
		line, err := readBoundedLine(br, activityLineMax)
		if line = redact.apply(line); len(line) > 0 && json.Valid(line) {
			if done := found.add(line, callID); done {
				return found, nil
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return found, nil
		case errors.Is(err, ErrOutputLineTooLong):
			if err := discardLine(br); errors.Is(err, io.EOF) {
				return found, nil
			} else if err != nil {
				return found, err
			}
		case err != nil:
			return found, err
		}
	}
}

// add takes the call or its result from one record, and says when the call is answered.
func (c *callFound) add(line []byte, callID string) (answered bool) {
	if !bytes.Contains(line, []byte(callID)) {
		return false
	}
	var rec callRecord
	if json.Unmarshal(line, &rec) != nil {
		return false
	}
	var blocks []activityBlock
	if json.Unmarshal(rec.Message.Content, &blocks) != nil {
		return false
	}
	for _, b := range blocks {
		switch {
		case b.Type == "tool_use" && b.ID == callID && c.dto.ToolUseID == "":
			input := b.Input
			if len(input) == 0 {
				input = json.RawMessage("null")
			}
			c.dto = activityCallDTO{ToolUseID: callID, Name: b.Name, Input: input, CalledAt: rec.Timestamp, State: activityRunning}
		case b.Type == "tool_result" && b.ToolUseID == callID && c.dto.ToolUseID != "":
			c.answered = true
			c.result = blockText(b.Content)
			c.dto.EndedAt = rec.Timestamp
			c.dto.State = activityCompleted
			if b.IsError {
				c.dto.State = activityFailed
				c.dto.ExitCode = resultExitCode(c.result)
			}
			if d, ok := callDuration(c.dto.CalledAt, c.dto.EndedAt); ok {
				c.dto.DurationMs = d
			}
			var meta callResultMeta
			if json.Unmarshal(rec.ToolUseResult, &meta) == nil {
				c.dto.Interrupted = meta.Interrupted
			}
			c.persisted = persistedName(meta.PersistedOutputPath, c.result)
			return true
		}
	}
	return false
}

// resultExitCode reads the exit code Claude Code puts first in a failed command's result.
func resultExitCode(result string) *int {
	rest, ok := strings.CutPrefix(result, "Exit code ")
	if !ok {
		return nil
	}
	digits, _, _ := strings.Cut(rest, "\n")
	n, err := strconv.Atoi(strings.TrimSpace(digits))
	if err != nil {
		return nil
	}
	return &n
}

func callDuration(from, to string) (int64, bool) {
	a, errA := time.Parse(time.RFC3339Nano, from)
	b, errB := time.Parse(time.RFC3339Nano, to)
	if errA != nil || errB != nil || b.Before(a) {
		return 0, false
	}
	return b.Sub(a).Milliseconds(), true
}

// persistedName is the name of the output Claude Code kept for a result: only its last
// element, which is looked up in the session's own tool-results directory. The path the
// record names is never followed: it is the tool's, and a record could name any file.
func persistedName(recorded, result string) string {
	if recorded == "" && strings.HasPrefix(result, "<persisted-output>") {
		if m := persistedOutputSaved.FindStringSubmatch(result); m != nil {
			recorded = m[1]
		}
	}
	name := path.Base(strings.ReplaceAll(recorded, `\`, "/"))
	if recorded == "" || !claudeStateNamePattern.MatchString(name) {
		return ""
	}
	return name
}

// claudeStateNamePattern is a file name of the session's state: no separator, no leading dot.
var claudeStateNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// readPersistedOutput reads the whole output Claude Code kept for a call, from the
// session's tool-results directory under the transcript's rules, through the session's
// redactor. ok is false when there is none to read, it is larger than one read holds, or
// the redactor cannot prove it free of the session's secrets: the result is then what the
// transcript holds.
func readPersistedOutput(ctx context.Context, tr activitySession, name string, redact *secretRedactor) (string, bool) {
	dir, err := openActivityDir(tr.home, tr.rel, "tool-results")
	if err != nil || dir == nil {
		return "", false
	}
	defer dir.Close()
	var data []byte
	_, err = readActivityState(ctx, dir, name, func(_ context.Context, r io.Reader) error {
		var err error
		data, err = io.ReadAll(io.LimitReader(r, activityFileMax+1))
		return err
	})
	if err != nil || len(data) > activityFileMax || !utf8.Valid(data) {
		return "", false
	}
	if data = redact.apply(data); len(data) == 0 {
		return "", false
	}
	return string(data), true
}

// callPage is one page of text from offset, at most limit bytes, on rune boundaries. A
// page past the end is empty.
func callPage(text string, offset, limit int) activityCallPage {
	total := len(text)
	offset = min(offset, total)
	for offset > 0 && offset < total && !utf8.RuneStart(text[offset]) {
		offset--
	}
	end := min(offset+limit, total)
	for end > offset && end < total && !utf8.RuneStart(text[end]) {
		end--
	}
	if end == offset && offset < total {
		_, size := utf8.DecodeRuneInString(text[offset:])
		end = offset + size
	}
	page := activityCallPage{Text: text[offset:end], Offset: offset, Total: total}
	if end < total {
		page.Next = &end
	}
	return page
}

// runAgentLines reads one page of a subagent's records as conversation lines.
func (m *Module) runAgentLines(ctx context.Context, tenant model.TenantID, runRef, agentID string, after, limit int) (activityAgentLinesDTO, error) {
	if !claudeSessionIDPattern.MatchString(agentID) {
		return activityAgentLinesDTO{}, errActivityNoAgent
	}
	rec, tr, redact, _, err := m.activitySource(ctx, tenant, runRef, true)
	switch {
	case errors.Is(err, errNoClaudeSessionID), errors.Is(err, errClaudeTranscriptMissing):
		return activityAgentLinesDTO{}, errActivityNoAgent
	case err != nil:
		return activityAgentLinesDTO{}, err
	}
	defer tr.Close()
	if tr.agents == nil {
		return activityAgentLinesDTO{}, errActivityNoAgent
	}
	out := activityAgentLinesDTO{AgentID: agentID, Lines: []string{}, Next: after}
	if rec.String(colRunProfileDriver) == providerDriverAntigravity {
		_, err = readAntigravityAgentState(ctx, tr.agents, agentID, func(ctx context.Context, r io.Reader) error {
			return readAntigravityAgentLines(ctx, r, redact, after, limit, &out)
		})
	} else {
		_, err = readActivityState(ctx, tr.agents, "agent-"+agentID+".jsonl", func(ctx context.Context, r io.Reader) error {
			return readAgentLines(ctx, r, redact, after, limit, &out)
		})
	}
	if errors.Is(err, fs.ErrNotExist) {
		return activityAgentLinesDTO{}, errActivityNoAgent
	}
	if err != nil {
		return activityAgentLinesDTO{}, err
	}
	return out, nil
}

// readAgentLines counts the records of a subagent's transcript from the first, and from
// record after on turns each message into the line the attach history sends for it
// (claudeConversationLine), until limit lines; More says a record follows them.
func readAgentLines(ctx context.Context, r io.Reader, redact *secretRedactor, after, limit int, out *activityAgentLinesDTO) error {
	br := bufio.NewReaderSize(r, 64<<10)
	for index := 0; ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, tooLong, err := readRecord(br, activityLineMax)
		end := errors.Is(err, io.EOF)
		if err != nil && !end {
			return err
		}
		// A last record without its newline is still being written: the next page has it,
		// at the same index. An empty line is no record.
		if tooLong || len(line) > 0 && (!end || json.Valid(line)) {
			if index >= after {
				if len(out.Lines) == limit {
					out.More = true
					return nil
				}
				out.Next = index + 1
				if redacted := redact.apply(line); len(redacted) == 0 && !tooLong {
					out.Unreadable++
				} else if conv, _ := claudeConversationLine(redacted, tooLong, nil, true); conv != nil {
					out.Lines = append(out.Lines, string(conv))
				}
			}
			index++
		}
		if end {
			return nil
		}
	}
}
