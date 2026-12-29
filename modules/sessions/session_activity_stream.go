// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// LIVE 1:1 SUBAGENT & LINEAGE SSE STREAM (GET /v1/m/sessions/runs/{ref}/activity/agents/{agent}/stream).
//
// Streams redacted attach-format JSONL records of one subagent as it works, resuming cleanly
// from ?after=<lineIdx>. Uses fsnotify on the subagent directory when available, with a
// bounded poll fallback while the parent session is live so writes are never missed across
// filesystems or before the subagent file appears.
//
// Privacy: strictly owner-only (readsContent). Any non-owner, including an administrator under
// Business oversight, receives the concealed 404 matching GET /runs/{ref}/activity.

// agentStreamPollInterval is the bounded fallback cadence while watching an active subagent.
// A variable so unit tests stay fast and deterministic.
var agentStreamPollInterval = 400 * time.Millisecond

const agentStreamBatchLimit = 256

// A pass of the stream reads the subagent's transcript, its session's and those of the other
// subagents from their start. After it the stream rests agentStreamRestShare times what it cost,
// at most agentStreamRestMax. Following an agent takes about a tenth of one CPU, whatever the tool
// writes, while a pass costs up to about half a second; a pass that costs more takes a larger share,
// as the rest grows no further, so that the end of the agent is still shown within seconds. An agent
// of a short session is followed as quickly as its poll.
const (
	agentStreamRestShare = 9
	agentStreamRestMax   = 5 * time.Second
)

func agentStreamRest(cost time.Duration) time.Duration {
	return min(agentStreamRestShare*cost, agentStreamRestMax)
}

// agentStreamMetaDTO is emitted first on event: meta so clients immediately know whether the
// session's tool keeps per-subagent transcripts (false for Codex and similar tools).
type agentStreamMetaDTO struct {
	RunRef              string `json:"run_ref"`
	AgentID             string `json:"agent_id"`
	Driver              string `json:"driver"`
	TranscriptSupported bool   `json:"transcript_supported"`
	Reason              string `json:"reason,omitempty"`
}

// agentStreamLineDTO is emitted on event: line with the exact 0-based transcript record index
// and the redacted attach-format JSONL line, so reconnects with ?after=<index+1> never drop
// or duplicate a line.
type agentStreamLineDTO struct {
	Index int    `json:"index"`
	Next  int    `json:"next"`
	Line  string `json:"line"`
}

// agentStreamEndDTO is emitted on event: end when the subagent or its parent session ends,
// or when the tool does not keep subagent transcripts.
type agentStreamEndDTO struct {
	Type   string `json:"type"`
	Next   int    `json:"next"`
	State  string `json:"state,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type agentStreamChunk struct {
	lines    []agentStreamLineDTO
	next     int
	more     bool
	context  *activityAgentContext
	watchDir string
}

// handleRunAgentStream streams the transcript of one subagent of a session as server-sent events, from the line after gives, and sends each new line while the session runs. Only the person whose session it is reads it.
func (m *Module) handleRunAgentStream(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	agentID := chi.URLParam(r, "agent")
	after, err := queryBound(r.URL.Query(), "after", 0, 0)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	rec, err := m.loadRun(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// Defense-in-depth owner-only content gate: never expose subagent transcripts to another
	// person, an administrator under Business oversight included.
	if !readsContent(rec, mc.Principal) {
		status, body, _ := api.StoreErrorBodyForRequest(r.Context(), store.ErrNotFound)
		writeJSON(w, status, body)
		return
	}
	if !claudeSessionIDPattern.MatchString(agentID) {
		writeRunErr(w, r, errActivityNoAgent)
		return
	}
	src := storedProfileSnapshot(rec)
	if src.ProfileID == "" {
		writeRunErr(w, r, conflictErr("legacy session has no proven provider home; its activity cannot be read"))
		return
	}
	if refuseGivenSecrets(rec, "shown") != nil {
		writeRunErr(w, r, errActivitySecretBearing)
		return
	}
	lr, live := m.rt.getLive(mc.Tenant, ref)
	covered := live && lr.redactsEveryEarlierValue
	if !covered && rec.String(colClaudeSessionID) != "" && m.usedRegistryTokens(r.Context(), mc.Tenant, rec) {
		writeRunErr(w, r, errActivityRegistryToken)
		return
	}

	reader, hasReader := conversationReaders[src.Driver]
	supported := hasReader && reader.agentTranscripts
	if supported {
		if err := m.provenSourceHome(r.Context(), mc.Tenant, rec, src); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}

	m.auditActivityReadKeyed(r.Context(), mc, ref, "sessions.run.activity_agent",
		activityAuditKey(mc, ref, "sessions.run.activity_agent")+"\x00"+agentID)

	// Pin the live run open while the user watches its subagent so idle hibernation does not
	// stop it mid-view.
	held, releaseView := m.holdRunOpen(mc.Tenant, ref)
	defer func() { releaseView() }()

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	if writeFrame(rc, w, ": connected\n\n") != nil {
		return
	}

	if !supported {
		_ = writeSSE(rc, w, "meta", agentStreamMetaDTO{
			RunRef:              ref,
			AgentID:             agentID,
			Driver:              src.Driver,
			TranscriptSupported: false,
			Reason:              "this tool does not record per-subagent transcripts",
		})
		_ = writeSSE(rc, w, "end", agentStreamEndDTO{
			Type:   "end",
			Next:   after,
			State:  m.deriveRunState(rec),
			Reason: "transcript_unsupported",
		})
		return
	}

	if writeSSE(rc, w, "meta", agentStreamMetaDTO{
		RunRef:              ref,
		AgentID:             agentID,
		Driver:              src.Driver,
		TranscriptSupported: true,
	}) != nil {
		return
	}

	var watcher *fsnotify.Watcher
	if wch, werr := fsnotify.NewWatcher(); werr == nil {
		watcher = wch
		defer watcher.Close()
	}
	watchedDir := ""
	ensureWatch := func(dir string) {
		if watcher == nil || dir == "" || dir == watchedDir {
			return
		}
		if watcher.Add(dir) == nil {
			watchedDir = dir
		}
	}

	var watchEvents <-chan fsnotify.Event
	var watchErrors <-chan error
	if watcher != nil {
		watchEvents = watcher.Events
		watchErrors = watcher.Errors
	}

	pollTicker := time.NewTicker(agentStreamPollInterval)
	defer pollTicker.Stop()
	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	ctx := r.Context()
	cursor := after
	lastContextSig := ""

	// finish sends what the agent wrote after the last read, then the end. The agent and its
	// session both write until they end, and a client reads nothing after the end.
	finish := func(state string) {
		for {
			chunk, err := m.readAgentStreamChunk(ctx, mc.Tenant, ref, agentID, cursor)
			if err != nil {
				break
			}
			for _, item := range chunk.lines {
				if writeSSE(rc, w, "line", item) != nil {
					return
				}
			}
			cursor = max(cursor, chunk.next)
			if chunk.context != nil {
				if sig := agentContextSignature(chunk.context); sig != lastContextSig {
					if writeSSE(rc, w, "context", chunk.context) != nil {
						return
					}
					lastContextSig = sig
				}
			}
			if !chunk.more {
				break
			}
		}
		_ = writeSSE(rc, w, "end", agentStreamEndDTO{Type: "end", Next: cursor, State: state})
	}

	for {
		held, releaseView = m.repinLive(mc.Tenant, ref, held, releaseView)

		var cost time.Duration // of this pass's reads; the waits for the client do not count

		// Drain all currently available batches before waiting.
		for {
			began := time.Now()
			chunk, readErr := m.readAgentStreamChunk(ctx, mc.Tenant, ref, agentID, cursor)
			cost += time.Since(began)
			if readErr != nil {
				if ctx.Err() != nil {
					return
				}
				// A stopped session whose agent transcript never existed ends cleanly.
				curRec, lerr := m.loadRun(ctx, mc.Tenant, ref)
				if lerr != nil || held == nil || !activityRunState(curRec.String(colState)) {
					_ = writeSSE(rc, w, "end", agentStreamEndDTO{
						Type:   "end",
						Next:   cursor,
						State:  stateFromRecordOrEmpty(m, curRec, lerr),
						Reason: "transcript_unavailable",
					})
					return
				}
				break
			}
			ensureWatch(chunk.watchDir)
			for _, item := range chunk.lines {
				if writeSSE(rc, w, "line", item) != nil {
					return
				}
			}
			if chunk.next > cursor {
				cursor = chunk.next
			}
			if chunk.context != nil {
				sig := agentContextSignature(chunk.context)
				if sig != lastContextSig {
					if writeSSE(rc, w, "context", chunk.context) != nil {
						return
					}
					lastContextSig = sig
				}
			}
			if !chunk.more {
				break
			}
		}

		// Determine whether the parent run (or subagent itself) has finished.
		curRec, lerr := m.loadRun(ctx, mc.Tenant, ref)
		if lerr != nil || held == nil || !activityRunState(curRec.String(colState)) {
			finish(stateFromRecordOrEmpty(m, curRec, lerr))
			return
		}
		began := time.Now()
		termState, done := m.subagentTerminalState(ctx, mc.Tenant, ref, agentID)
		cost += time.Since(began)
		if done {
			finish(termState)
			return
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(agentStreamRest(cost)):
		}

		select {
		case <-ctx.Done():
			return
		case _, ok := <-watchEvents:
			if !ok {
				watchEvents = nil
				continue
			}
			// Coalesce burst writes before re-reading.
			drainWatcherEvents(watchEvents)
		case _, ok := <-watchErrors:
			if !ok {
				watchErrors = nil
			}
		case <-pollTicker.C:
		case <-heartbeat.C:
			if writeFrame(rc, w, ": ping\n\n") != nil {
				return
			}
		}
	}
}

func drainWatcherEvents(ch <-chan fsnotify.Event) {
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		default:
			return
		}
	}
}

func stateFromRecordOrEmpty(m *Module, rec model.Record, err error) string {
	if err != nil || rec == nil {
		return stateStopped
	}
	return m.deriveRunState(rec)
}

func agentContextSignature(c *activityAgentContext) string {
	if c == nil {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}

func (m *Module) subagentTerminalState(ctx context.Context, tenant model.TenantID, runRef, agentID string) (string, bool) {
	act, err := m.runActivity(ctx, tenant, runRef)
	if err != nil {
		return "", false
	}
	for _, a := range act.Agents {
		if a.AgentID != agentID {
			continue
		}
		switch a.State {
		case activityCompleted, activityFailed, activityStopped:
			return a.State, true
		default:
			return "", false
		}
	}
	return "", false
}

// readAgentStreamChunk reads up to agentStreamBatchLimit redacted attach-format lines from
// record index `after`, plus the subagent's folded context and the directory to watch.
func (m *Module) readAgentStreamChunk(ctx context.Context, tenant model.TenantID, runRef, agentID string, after int) (agentStreamChunk, error) {
	rec, tr, redact, _, err := m.activitySource(ctx, tenant, runRef, true)
	switch {
	case errors.Is(err, errNoClaudeSessionID), errors.Is(err, errClaudeTranscriptMissing):
		return agentStreamChunk{next: after}, nil
	case err != nil:
		return agentStreamChunk{}, err
	}
	defer tr.Close()

	src := storedProfileSnapshot(rec)
	out := agentStreamChunk{next: after}
	if tr.agents == nil {
		// Parent session directory exists or is pending; wait for subagents directory to appear.
		if src.Driver == providerDriverClaude && tr.rel != "" {
			out.watchDir = filepath.Join(src.ConfigHome, filepath.FromSlash(activitySessionDir(tr.rel)))
		}
		return out, nil
	}

	if src.Driver == providerDriverAntigravity {
		out.watchDir = filepath.Join(src.ConfigHome, "antigravity-acp", "brain", agentID, ".system_generated", "logs")
		_, err = readAntigravityAgentState(ctx, tr.agents, agentID, func(ctx context.Context, r io.Reader) error {
			return readAntigravityAgentStreamRecords(ctx, r, redact, after, agentStreamBatchLimit, &out)
		})
		if errors.Is(err, fs.ErrNotExist) {
			return out, nil
		}
		if err != nil {
			return agentStreamChunk{}, err
		}
		return out, nil
	}

	// Claude Code subagent transcript: <configHome>/<activitySessionDir(tr.rel)>/subagents/agent-<id>.jsonl
	if tr.rel != "" {
		out.watchDir = filepath.Join(src.ConfigHome, filepath.FromSlash(activitySessionDir(tr.rel)), "subagents")
	}
	subFold := newActivityFold(true, redact)
	_, err = readActivityState(ctx, tr.agents, "agent-"+agentID+".jsonl", func(ctx context.Context, r io.Reader) error {
		return readClaudeAgentStreamRecords(ctx, r, redact, after, agentStreamBatchLimit, subFold, &out)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return agentStreamChunk{}, err
	}
	if subFold.dto.Model != "" || subFold.dto.ContextTokens > 0 || subFold.dto.UpdatedAt != "" ||
		len(subFold.dto.Skills) > 0 || len(subFold.dto.MCPServers) > 0 || len(subFold.dto.Compactions) > 0 {
		out.context = activityAgentContextOf(subFold.dto, rec)
	}
	return out, nil
}

// readAntigravityAgentStreamRecords scans an Antigravity subagent JSONL transcript and emits
// redacted attach-format lines tagged with their exact 0-based raw record index so reconnects
// with ?after=<next> never replay lines when non-display records are skipped.
func readAntigravityAgentStreamRecords(
	ctx context.Context,
	r io.Reader,
	redact *secretRedactor,
	after, limit int,
	out *agentStreamChunk,
) error {
	br := bufio.NewReaderSize(r, 64<<10)
	index := 0
	process := func(raw []byte) bool {
		idx := index
		index++
		if idx < after {
			return true
		}
		if len(out.lines) >= limit {
			out.more = true
			return false
		}
		out.next = idx + 1
		if line, _, ok := antigravityAgentLine(raw, redact); ok {
			out.lines = append(out.lines, agentStreamLineDTO{
				Index: idx,
				Next:  idx + 1,
				Line:  line,
			})
		}
		return true
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, _, err := readRecord(br, activityLineMax)
		switch {
		case errors.Is(err, io.EOF):
			if len(line) > 0 && json.Valid(line) {
				process(line)
			}
			return nil
		case err != nil:
			return err
		case len(line) > 0:
			if !process(line) {
				return nil
			}
		}
	}
}

// readClaudeAgentStreamRecords streams a subagent's JSONL transcript once, folding its context
// over every record and emitting redacted attach-format lines from record `after` onwards with
// their exact 0-based record index.
func readClaudeAgentStreamRecords(
	ctx context.Context,
	r io.Reader,
	redact *secretRedactor,
	after, limit int,
	fold *activityFold,
	out *agentStreamChunk,
) error {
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
		if tooLong || len(line) > 0 && (!end || json.Valid(line)) {
			var redacted []byte
			if !tooLong {
				redacted = redact.apply(line)
				if len(redacted) > 0 && fold != nil {
					fold.add(redacted)
				}
			}
			if index >= after {
				if len(out.lines) >= limit {
					out.more = true
					return nil
				}
				out.next = index + 1
				if tooLong || len(redacted) > 0 {
					if conv, _ := claudeConversationLine(redacted, tooLong, nil, true); conv != nil {
						out.lines = append(out.lines, agentStreamLineDTO{
							Index: index,
							Next:  index + 1,
							Line:  string(conv),
						})
					}
				}
			}
			index++
		}
		if end {
			return nil
		}
	}
}
