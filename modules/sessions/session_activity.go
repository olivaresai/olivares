// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// What the session's tool is doing: the agents it spawned, its background
// tasks, the files it changed, its own task list and what its context holds. Each
// item is a record the tool wrote in the transcript it keeps for the session;
// the engine stores nothing of it and infers nothing beyond it, and reads it again
// whenever it is asked. The state therefore lives on the server, survives a reload
// and is the same for the console, the API and the CLI.

const (
	// A transcript is read whole, however long the session: the reads stream it one
	// record at a time, and real Claude Code transcripts reach 172 MB (measured on our
	// own hosts, 2026-11-01). activityFileMax bounds what a read holds in memory at
	// once instead: the workflow records of one read, and a handoff's export.
	activityFileMax = 64 << 20
	// One record is one message of the tool, as long as a provider request
	// (maxOutputLine, procrunner.go), and never longer than what one read holds; a
	// longer one is counted unreadable.
	activityLineMax   = activityFileMax
	activityAgentsMax = 256
	// A subagent's meta is a few names; a longer one is not the tool's.
	activityAgentMetaMax = 64 << 10
	// One summary is a line on a panel, not the agent's report.
	activitySummaryMax = 300
	// A read of one session by one person is recorded once per window: the console
	// reads again whenever the session writes and its stream reconnects, and the ledger
	// records who read what, not how often a panel refreshed.
	activityAuditWindow = 15 * time.Minute
	// activityAuditMaxEntries bounds the in-memory activity-read deduplication cache so
	// long-running engines cannot accumulate unbounded entries across closed sessions.
	activityAuditMaxEntries = 8192
)

// The states of an agent or a background task.
const (
	activityRunning   = "running"
	activityCompleted = "completed"
	activityFailed    = "failed"
	activityStopped   = "stopped"
	activityScheduled = "scheduled"
)

// What the activity was read from. A session that has not reported its conversation
// yet, or whose tool has not written it yet, is pending; a transcript that should be
// there and is not is missing, which the panel says instead of showing nothing.
const (
	activityTranscriptRead    = "read"
	activityTranscriptPending = "pending"
	activityTranscriptMissing = "missing"
)

var (
	errActivityOtherTool = &runErr{http.StatusUnprocessableEntity,
		"activity is read from Claude Code or Codex native records; this session's tool keeps its record another way"}
	errActivityAgentTool = &runErr{http.StatusUnprocessableEntity,
		"subagent transcripts are read from Claude Code native records"}
	errActivityTooLarge = &runErr{http.StatusUnprocessableEntity,
		"the session's transcript is larger than the activity reads"}
	errActivityNoAgent = &runErr{http.StatusNotFound, "this session has no subagent transcript by that id"}
	// The transcript on disk is the tool's own, unredacted. Current vault values cannot
	// redact a value an earlier generation of the session printed, so, as for a handoff
	// and a stored Codex conversation, it is not shown; the attach stream still is.
	errActivitySecretBearing = conflictErr("this session was given secrets that agents use, a repository credential or a managed credential; " +
		"its transcript cannot be proven free of them, so its activity is not shown (its live output is)")
	// A package registry token is withheld by the redactor of a live session, which
	// holds the tokens of its own launch only. One that is not live in this engine
	// (after a restart, or once its handle is released) has no redactor, and a
	// resumed one has not the tokens an earlier launch opened (a secret rotated since).
	errActivityRegistryToken = conflictErr("this session used a package registry token; " +
		"its transcript cannot be proven free of one an earlier launch printed, so its activity is not shown")
)

// activityDTO is what GET /runs/{ref}/activity answers.
type activityDTO struct {
	Driver string `json:"driver"`
	// Transcript is read, pending or missing.
	Transcript string `json:"transcript"`
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
	// ContextTokens is the latest request usage the tool reports: Claude input
	// plus cached input; Codex input plus output, with cached input counted once.
	ContextTokens int64 `json:"context_tokens"`
	// Null means the tool has not reported a matching, unambiguous window.
	ContextWindow  *int64               `json:"context_window"`
	ContextPercent *float64             `json:"context_percent"`
	Compactions    []activityCompaction `json:"compactions"`
	Agents         []activityAgent      `json:"agents"`
	Tasks          []activityTask       `json:"tasks"`
	Files          []activityFile       `json:"files"`
	Todos          []activityTodo       `json:"todos"`
	Skills         []string             `json:"skills"`
	MCPServers     []string             `json:"mcp_servers"`
	// Unreadable counts records the read could not decode, so a panel says what it
	// leaves out instead of silently being shorter.
	backgroundActive bool
	// unmatchedEnds are the stops and notifications that named an agent this fold did
	// not know yet: an id the launch meta gives only once every transcript is read.
	// agentTree applies them again then.
	unmatchedEnds []activityEnd
	// toolCalls is how many calls a subagent's own transcript holds (agentTree).
	toolCalls  int64
	Incomplete bool   `json:"-"` // A changing or partial native transcript cannot authorize idle reclamation.
	Unreadable int    `json:"unreadable,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

type activityCompaction struct {
	At         string `json:"at,omitempty"`
	Trigger    string `json:"trigger,omitempty"`
	PreTokens  int64  `json:"pre_tokens,omitempty"`
	PostTokens int64  `json:"post_tokens,omitempty"`
}

type activityAgent struct {
	ToolUseID   string `json:"tool_use_id"`
	AgentID     string `json:"agent_id,omitempty"`
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
	State       string `json:"state"`
	Background  bool   `json:"background,omitempty"`
	StartedAt   string `json:"started_at,omitempty"`
	EndedAt     string `json:"ended_at,omitempty"`
	DurationMs  int64  `json:"duration_ms,omitempty"`
	Tokens      int64  `json:"tokens,omitempty"`
	ToolUses    int64  `json:"tool_uses,omitempty"`
	Model       string `json:"model,omitempty"`
	Summary     string `json:"summary,omitempty"`
	// ParentID is the agent_id of the subagent that spawned this agent; empty for an
	// agent the session's own conversation spawned. Each id is the tool's own
	// record (agentTree), so the agents form the tool's tree, not one a reader guessed.
	ParentID string `json:"parent_id,omitempty"`
	// Context is what this agent's own context holds, read from its own transcript;
	// absent where the tool keeps none for it (Codex) or has not written it yet.
	Context *activityAgentContext `json:"context,omitempty"`
	// StoppedWith is the agent_id of the agent whose stop ended this one: a subagent
	// still running when the agent that spawned it was stopped is stopped with it, and
	// says by whom, instead of running on under a parent that no longer runs.
	StoppedWith string `json:"stopped_with,omitempty"`
	// AwaitingTranscript is an agent the tool has named (its launch meta is written)
	// whose own transcript is not written yet: it opens to what is known, and its
	// conversation appears once the tool writes it.
	AwaitingTranscript bool `json:"awaiting_transcript,omitempty"`
}

// activityEnd is one stop or notification as the fold read it.
type activityEnd struct {
	taskID, toolUseID, state, summary, at string
	toolUses                              int64 // the calls the notification counts, where it does
}

// activityAgentContext is one agent's context, as the session's own is in activityDTO:
// the latest request it sent, the window the tool reported for its model, its
// compactions and the skills and MCP servers it used.
type activityAgentContext struct {
	Model          string               `json:"model,omitempty"`
	Effort         string               `json:"effort,omitempty"`
	ContextTokens  int64                `json:"context_tokens"`
	ContextWindow  *int64               `json:"context_window"`
	ContextPercent *float64             `json:"context_percent"`
	Compactions    []activityCompaction `json:"compactions"`
	Skills         []string             `json:"skills"`
	MCPServers     []string             `json:"mcp_servers"`
	// UpdatedAt is the time of the agent's latest record: a reader that shows its
	// conversation reads it again when this moves.
	UpdatedAt string `json:"updated_at,omitempty"`
}

// activityAgentMeta is what Claude Code writes beside a subagent's transcript when it
// launches it (agent-<id>.meta.json): the call that spawned it and, for an agent a
// subagent spawned, that subagent's id. It is written at the launch, so it names a
// running agent before the call's result does; a subagent's own transcript keeps the
// results of the calls it made without their structure, so for an agent it spawned
// the meta is the only record of its id.
type activityAgentMeta struct {
	ToolUseID     string `json:"toolUseId"`
	ParentAgentID string `json:"parentAgentId"`
}

// activityAgentRead is one subagent's transcript as the activity read folded it.
type activityAgentRead struct {
	id   string
	meta activityAgentMeta
	dto  activityDTO
	// metaOnly is an agent whose launch meta is written and whose transcript is not yet.
	metaOnly bool
}

// activityTask is work the tool left running beside the conversation: a shell
// command, a monitor, a workflow, or a wakeup it scheduled.
type activityTask struct {
	ToolUseID   string            `json:"tool_use_id"`
	TaskID      string            `json:"task_id,omitempty"`
	Kind        string            `json:"kind"`
	Description string            `json:"description,omitempty"`
	Command     string            `json:"command,omitempty"`
	State       string            `json:"state"`
	StartedAt   string            `json:"started_at,omitempty"`
	EndedAt     string            `json:"ended_at,omitempty"`
	DueAt       string            `json:"due_at,omitempty"`
	Summary     string            `json:"summary,omitempty"`
	Workflow    *activityWorkflow `json:"workflow,omitempty"`
}

// activityFile is a file the tool's own edit tools changed, with the lines the
// tool reported adding and removing. A file changed another way (a shell command)
// is in the session's Changes, which read the folder itself.
type activityFile struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Created bool   `json:"created,omitempty"`
	Edits   int    `json:"edits"`
	LastAt  string `json:"last_at,omitempty"`
}

type activityTodo struct {
	Content    string `json:"content"`
	Status     string `json:"status"`
	ActiveForm string `json:"active_form,omitempty"`
}

// activityAgentDTO is GET /runs/{ref}/activity/agents/{agent}: what one subagent
// was asked, what it did and what it answered, in the handoff's plain form.
type activityAgentDTO struct {
	AgentID    string            `json:"agent_id"`
	Turns      []activityTurnDTO `json:"turns"`
	Unreadable int               `json:"unreadable,omitempty"`
}

type activityTurnDTO struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// activitySource is the transcript of a session the activity may read, and the
// redactor its records pass through: the live session's, which also withholds the
// package registry tokens of its profile. A session given vault secrets, a
// repository credential or a managed credential is refused; so is one that used a registry token and is
// not live, or is live after a launch an earlier one preceded, because only the
// first launch's redactor is known to hold every token the transcript may quote.
func (m *Module) activitySource(ctx context.Context, tenant model.TenantID, runRef string, agent bool) (model.Record, activitySession, *secretRedactor, bool, error) {
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return rec, activitySession{}, nil, false, err
	}
	src := storedProfileSnapshot(rec)
	if src.ProfileID == "" {
		return rec, activitySession{}, nil, false, conflictErr("legacy session has no proven provider home; its activity cannot be read")
	}
	reader, ok := conversationReaders[src.Driver]
	if agent && !reader.agentTranscripts {
		return rec, activitySession{}, nil, false, errActivityAgentTool
	}
	if !ok {
		return rec, activitySession{}, nil, false, errActivityOtherTool
	}
	if refuseGivenSecrets(rec, "shown") != nil {
		return rec, activitySession{}, nil, false, errActivitySecretBearing
	}
	lr, live := m.rt.getLive(tenant, runRef)
	// A session with no conversation id has printed nothing to read yet: it keeps
	// answering that its transcript is pending. The redactor of a live launch holds
	// the registry tokens that launch opened, so it covers the transcript only when
	// no earlier launch could have printed one it does not hold.
	covered := live && lr.redactsEveryEarlierValue
	if !covered && rec.String(colClaudeSessionID) != "" && m.usedRegistryTokens(ctx, tenant, rec) {
		return rec, activitySession{}, nil, false, errActivityRegistryToken
	}
	var redact *secretRedactor
	var ring *outputRing
	if live {
		redact = lr.redact
		ring = lr.ring
	}
	tr, err := reader.open(m, ctx, tenant, rec, src)
	if !reader.agentTranscripts {
		return rec, activitySession{claudeTranscript: tr, ring: ring}, redact, live, err
	}
	if err != nil {
		// Keep the live output ring available when the on-disk Claude transcript has not
		// been written yet (errNoClaudeSessionID / errClaudeTranscriptMissing) so a live
		// session with completed turns can still serve redacted messages and activity.
		// When errNoClaudeSessionID returned before openClaudeTranscript checked the home,
		// verify provenance first so an unproven home never reads the ring.
		if live && ring != nil && src.Driver == providerDriverClaude &&
			(errors.Is(err, errNoClaudeSessionID) || errors.Is(err, errClaudeTranscriptMissing)) {
			if errors.Is(err, errNoClaudeSessionID) {
				if perr := m.provenSourceHome(ctx, tenant, rec, src); perr != nil {
					return rec, activitySession{}, redact, live, perr
				}
			}
			return rec, activitySession{ring: ring}, redact, live, err
		}
		return rec, activitySession{}, redact, live, err
	}
	if src.Driver == providerDriverAntigravity {
		agents, oerr := tr.home.OpenRoot(".")
		if oerr != nil {
			tr.Close()
			return rec, activitySession{}, redact, live, oerr
		}
		return rec, activitySession{claudeTranscript: tr, agents: agents, ring: ring}, redact, live, nil
	}
	agents, err := openAgentsDir(tr.home, tr.rel)
	if err != nil {
		tr.Close()
		return rec, activitySession{}, redact, live, err
	}
	return rec, activitySession{claudeTranscript: tr, agents: agents, ring: ring}, redact, live, nil
}

// activitySession is a session's open transcript and its subagents' directory.
type activitySession struct {
	claudeTranscript
	agents *os.Root    // nil: the session spawned no subagent
	ring   *outputRing // the same live, redacted stream the attach path reads
}

func (s activitySession) Close() {
	if s.agents != nil {
		s.agents.Close()
	}
	s.claudeTranscript.Close()
}

// openAgentsDir opens the directory of the session's subagents once, through the
// session's own directory beside the transcript. Both are opened only as real
// directories: a link there would hand this session another one's records. An
// absent one is not refused: a session that spawned no subagent has none.
func openAgentsDir(home *os.Root, transcript string) (*os.Root, error) {
	return openActivityDir(home, transcript, "subagents")
}

// openActivityDir applies the same opened-once directory rule to each native
// state directory; an absent one is expected before the tool writes it.
func openActivityDir(home *os.Root, transcript, name string) (*os.Root, error) {
	session, err := openRealDir(home, activitySessionDir(transcript))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer session.Close()
	agents, err := openRealDir(session, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return agents, err
}

// openRealDir opens the directory name in root as a root of its own and refuses a
// link. What it opens must be the directory Lstat saw, so a link swapped in between
// is refused too, and every later read goes through the opened directory rather
// than resolving the path again.
func openRealDir(root *os.Root, name string) (*os.Root, error) {
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errClaudeStateSpecial
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err == nil && !os.SameFile(fi, opened) {
		err = errClaudeStateSpecial
	}
	if err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

// runActivity reads the activity of a session.
func (m *Module) runActivity(ctx context.Context, tenant model.TenantID, runRef string) (out activityDTO, err error) {
	rec, tr, redact, live, err := m.activitySource(ctx, tenant, runRef, false)
	fold := newActivityFold(false, redact)
	switch rec.String(colRunProfileDriver) {
	case providerDriverCodex:
		fold.dto.Driver = providerDriverCodex
	case providerDriverAntigravity:
		fold.dto.Driver = providerDriverAntigravity
	}
	switch {
	case errors.Is(err, errNoClaudeSessionID), errors.Is(err, errClaudeTranscriptMissing):
		if live && tr.ring != nil && fold.dto.Driver == providerDriverClaude && activityRunState(rec.String(colState)) {
			if dto, ok, rerr := foldLiveClaudeActivity(ctx, tr.ring, redact); rerr != nil {
				return activityDTO{}, rerr
			} else if ok {
				activityContextWindow(&dto, rec)
				return dto, nil
			}
		}
		if errors.Is(err, errNoClaudeSessionID) {
			fold.dto.Transcript = activityTranscriptPending
			return fold.dto, nil
		}
		// A running tool may not have written it yet; a stopped one should have.
		fold.dto.Transcript = activityTranscriptMissing
		if activityRunState(rec.String(colState)) && live {
			fold.dto.Transcript = activityTranscriptPending
		}
		return fold.dto, nil
	case err != nil:
		return activityDTO{}, err
	}
	defer tr.Close()
	defer func() {
		info, e := tr.f.Stat()
		if e != nil || info.Size() != tr.info.Size() || !info.ModTime().Equal(tr.info.ModTime()) {
			out.Incomplete = true
		}
	}()
	if fold.dto.Driver == providerDriverAntigravity {
		return m.foldAntigravityActivity(ctx, rec, tr, redact, live)
	}
	if fold.dto.Driver == providerDriverCodex {
		codex := newCodexActivityFold(fold)
		if err := codex.read(ctx, io.LimitReader(tr.f, tr.info.Size()), rec.String(colClaudeSessionID)); err != nil {
			return activityDTO{}, err
		}
		// Prefer the latest native plan notification when the rollout does not
		// carry it (Code Mode). It passes the same live redactor as the file.
		if lr, ok := m.rt.getLive(tenant, runRef); ok {
			if session, ok := lr.session.(*codexSession); ok {
				plan, at, seen, unreadable := session.activityPlanSnapshot(rec.String(colClaudeSessionID))
				fold.dto.Unreadable += unreadable
				if seen && !at.Before(codex.planAt) {
					data, err := json.Marshal(plan)
					var safe []activityTodo
					if err != nil || json.Unmarshal(redact.apply(data), &safe) != nil {
						fold.dto.Unreadable++
					} else {
						fold.dto.Todos = safe
					}
				}
			}
		}
		if !live || !activityRunState(rec.String(colState)) {
			if fold.dto.Transcript == activityTranscriptPending {
				fold.dto.Transcript = activityTranscriptMissing
			}
			fold.close()
		}
		return fold.dto, nil
	}
	workflows, err := openActivityDir(tr.home, tr.rel, "workflows")
	if err != nil {
		return activityDTO{}, err
	}
	if workflows != nil {
		defer workflows.Close()
	}
	if err := readActivityFile(ctx, fold, tr.f, tr.info); err != nil {
		return activityDTO{}, err
	}
	// The files its subagents changed are the session's too. One subagent transcript
	// that cannot be read costs its own files, counted, not the whole panel.
	var entries []fs.DirEntry
	if tr.agents != nil {
		if entries, err = fs.ReadDir(tr.agents.FS(), "."); err != nil {
			return activityDTO{}, err
		}
	}
	read := 0
	var agents []activityAgentRead
	transcripts := map[string]bool{}
	for _, e := range entries {
		if id, ok := strings.CutPrefix(e.Name(), "agent-"); ok {
			if id, ok := strings.CutSuffix(id, ".jsonl"); ok {
				transcripts[id] = true
			}
		}
	}
	for _, e := range entries {
		id, agent := strings.CutPrefix(e.Name(), "agent-")
		if metaID, meta := strings.CutSuffix(id, ".meta.json"); agent && meta && !transcripts[metaID] && claudeSessionIDPattern.MatchString(metaID) {
			// The tool wrote the launch and not yet the conversation: the agent exists.
			if read++; read > activityAgentsMax || !e.Type().IsRegular() {
				fold.dto.Unreadable++
				continue
			}
			m, err := readActivityAgentMeta(ctx, tr.agents, metaID, redact)
			if err != nil {
				if ctx.Err() != nil {
					return activityDTO{}, ctx.Err()
				}
				fold.dto.Unreadable++
				continue
			}
			agents = append(agents, activityAgentRead{id: metaID, meta: m, metaOnly: true})
			continue
		}
		id, transcript := strings.CutSuffix(id, ".jsonl")
		if !agent || !transcript {
			continue
		}
		if read++; read > activityAgentsMax || !e.Type().IsRegular() {
			fold.dto.Unreadable++
			continue
		}
		sub := newActivityFold(true, redact)
		changed, err := readActivityState(ctx, tr.agents, e.Name(), sub.read)
		if err != nil {
			if ctx.Err() != nil {
				return activityDTO{}, ctx.Err()
			}
			fold.dto.Unreadable++
			continue
		}
		fold.mergeFiles(sub.dto.Files)
		fold.dto.Unreadable += sub.dto.Unreadable
		fold.dto.Incomplete = fold.dto.Incomplete || sub.dto.Incomplete || changed
		fold.dto.backgroundActive = fold.dto.backgroundActive || activityHasLiveWork(sub.dto)
		meta, err := readActivityAgentMeta(ctx, tr.agents, id, redact)
		if err != nil {
			if ctx.Err() != nil {
				return activityDTO{}, ctx.Err()
			}
			fold.dto.Unreadable++
		}
		if claudeSessionIDPattern.MatchString(id) {
			agents = append(agents, activityAgentRead{id: id, meta: meta, dto: sub.dto})
		}
	}
	fold.agentTree(agents, rec)
	if tr.ring != nil {
		if err := fold.workflowFrames(ctx, tr.ring); err != nil {
			return activityDTO{}, err
		}
	}
	if err := fold.workflowFiles(ctx, workflows); err != nil {
		return activityDTO{}, err
	}
	if !live || !activityRunState(rec.String(colState)) {
		fold.close()
	}
	activityContextWindow(&fold.dto, rec)
	// ponytail: each read folds the whole transcript again (bounded at 64 MiB); keep
	// the fold per run and read only the bytes appended since when sessions that
	// large are common.
	return fold.dto, nil
}

func activityContextWindow(dto *activityDTO, rec model.Record) {
	raw := rec.String(colRunContextWindows)
	if raw == "" || dto.Model == "" {
		return
	}
	var windows map[string]int64
	if json.Unmarshal([]byte(raw), &windows) != nil {
		dto.Unreadable++
		return
	}
	var window int64
	for id, size := range windows {
		// The transcript names the API id; result frames can retain [1m]. If
		// both variants were used, do not guess which sent the latest request.
		if strings.TrimSuffix(id, "[1m]") != dto.Model {
			continue
		}
		if size <= 0 || window > 0 && window != size {
			return
		}
		window = size
	}
	if window > 0 {
		percent := float64(dto.ContextTokens) / float64(window) * 100
		dto.ContextWindow, dto.ContextPercent = &window, &percent
	}
}

// readActivityAgentMeta reads the meta Claude Code wrote beside one subagent's
// transcript, under the transcript's rules. An absent one (an older tool) names nothing
// and is no error.
func readActivityAgentMeta(ctx context.Context, agents *os.Root, id string, redact *secretRedactor) (activityAgentMeta, error) {
	var meta activityAgentMeta
	_, err := readActivityState(ctx, agents, "agent-"+id+".meta.json", func(_ context.Context, r io.Reader) error {
		data, err := io.ReadAll(io.LimitReader(r, activityAgentMetaMax+1))
		if err != nil {
			return err
		}
		if data = redact.apply(data); len(data) == 0 || len(data) > activityAgentMetaMax {
			return errClaudeStateSpecial
		}
		return json.Unmarshal(data, &meta)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return activityAgentMeta{}, nil
	}
	if err != nil {
		return activityAgentMeta{}, err
	}
	return meta, nil
}

// agentTree adds the agents the session's subagents spawned, each under the subagent
// whose transcript holds the call, and gives every agent with a transcript its own
// context. Which transcript is which agent's is the tool's own record: the call's
// result names the agent's id, and the meta written at the launch names the call. An
// agent whose line of parents does not reach the session (a transcript no call names)
// is left out, as before, so every agent shown has its parent shown too.
func (f *activityFold) agentTree(agents []activityAgentRead, rec model.Record) {
	byCall := map[string]string{}
	contexts := map[string]*activityAgentContext{}
	toolCalls := map[string]int64{}
	metaOnly := map[string]bool{}
	for _, a := range agents {
		if a.meta.ToolUseID != "" {
			byCall[a.meta.ToolUseID] = a.id
		}
		if a.metaOnly {
			metaOnly[a.id] = true
			continue
		}
		contexts[a.id] = activityAgentContextOf(a.dto, rec)
		toolCalls[a.id] = a.dto.toolCalls
	}
	for _, a := range agents {
		for _, child := range a.dto.Agents {
			if _, seen := f.agents[child.ToolUseID]; seen {
				continue
			}
			child.ParentID = a.id
			f.agents[child.ToolUseID] = len(f.dto.Agents)
			f.dto.Agents = append(f.dto.Agents, child)
		}
	}
	for i := range f.dto.Agents {
		a := &f.dto.Agents[i]
		if a.AgentID == "" {
			a.AgentID = byCall[a.ToolUseID]
		}
		if a.AgentID != "" {
			f.agentIDs[a.AgentID] = i
		}
		a.Context = contexts[a.AgentID]
		// Its own transcript counts the calls of an agent that runs, or whose result and
		// notification count none (one launched in the background).
		a.ToolUses = max(a.ToolUses, toolCalls[a.AgentID])
		a.AwaitingTranscript = metaOnly[a.AgentID]
	}
	// Keep the agents whose parents reach the session, in the order read. Each pass
	// adds at least one agent or ends, so a loop of parents ends too.
	reached := map[string]bool{"": true}
	kept := make([]bool, len(f.dto.Agents))
	for added := true; added; {
		added = false
		for i, a := range f.dto.Agents {
			if !kept[i] && reached[a.ParentID] {
				kept[i], added = true, true
				if a.AgentID != "" {
					reached[a.AgentID] = true
				}
			}
		}
	}
	out := f.dto.Agents[:0]
	for i, a := range f.dto.Agents {
		if kept[i] {
			out = append(out, a)
		}
	}
	f.dto.Agents = out
	// The indexes moved with what was left out: name each agent where it now is.
	clear(f.agents)
	clear(f.agentIDs)
	for i, a := range f.dto.Agents {
		f.agents[a.ToolUseID] = i
		if a.AgentID != "" {
			f.agentIDs[a.AgentID] = i
		}
	}
	// A stop that named an agent by the id only its launch meta gives was read before
	// that id was known: apply it now, the session's own and each subagent's.
	pending := f.dto.unmatchedEnds
	for _, a := range agents {
		pending = append(pending, a.dto.unmatchedEnds...)
	}
	f.dto.unmatchedEnds = nil
	for _, e := range pending {
		f.endAgent(e)
	}
	f.stopUnderStopped()
}

// stopUnderStopped stops each agent still running under an agent that was stopped:
// a stop ends the agent's own work and every agent it spawned, which the tool records
// only for the agent it names. Each one says whose stop ended it.
func (f *activityFold) stopUnderStopped() {
	for changed := true; changed; {
		changed = false
		for i := range f.dto.Agents {
			a := &f.dto.Agents[i]
			if a.State != activityRunning || a.ParentID == "" {
				continue
			}
			p, ok := f.agentIDs[a.ParentID]
			if !ok || f.dto.Agents[p].State != activityStopped {
				continue
			}
			parent := f.dto.Agents[p]
			a.State, a.EndedAt = activityStopped, parent.EndedAt
			a.StoppedWith = cmpOr(parent.StoppedWith, parent.AgentID)
			changed = true
		}
	}
}

// activityAgentContextOf is one agent's context from its own transcript's fold.
func activityAgentContextOf(d activityDTO, rec model.Record) *activityAgentContext {
	window := activityDTO{Model: d.Model, ContextTokens: d.ContextTokens}
	activityContextWindow(&window, rec)
	return &activityAgentContext{
		Model: d.Model, Effort: d.Effort, ContextTokens: d.ContextTokens,
		ContextWindow: window.ContextWindow, ContextPercent: window.ContextPercent,
		Compactions: d.Compactions, Skills: d.Skills, MCPServers: d.MCPServers, UpdatedAt: d.UpdatedAt,
	}
}

// activityRunState is whether a session in state may still be at work.
func activityRunState(state string) bool {
	switch state {
	case statePending, stateRunning, stateIdle, stateWaitingApproval:
		return true
	}
	return false
}

// runAgentTranscript reads what one subagent of the session was asked and answered.
func (m *Module) runAgentTranscript(ctx context.Context, tenant model.TenantID, runRef, agentID string) (activityAgentDTO, error) {
	// The id becomes a file name: no separator, no dot.
	if !claudeSessionIDPattern.MatchString(agentID) {
		return activityAgentDTO{}, errActivityNoAgent
	}
	rec, tr, redact, _, err := m.activitySource(ctx, tenant, runRef, true)
	switch {
	case errors.Is(err, errNoClaudeSessionID), errors.Is(err, errClaudeTranscriptMissing):
		return activityAgentDTO{}, errActivityNoAgent
	case err != nil:
		return activityAgentDTO{}, err
	}
	defer tr.Close()
	if tr.agents == nil {
		return activityAgentDTO{}, errActivityNoAgent
	}
	var conv handoffConversation
	if rec.String(colRunProfileDriver) == providerDriverAntigravity {
		_, err = readAntigravityAgentState(ctx, tr.agents, agentID,
			func(ctx context.Context, r io.Reader) error {
				var err error
				conv, err = readAntigravityAgentConversation(ctx, r, redact)
				return err
			})
	} else {
		_, err = readActivityState(ctx, tr.agents, "agent-"+agentID+".jsonl",
			func(ctx context.Context, r io.Reader) error {
				var err error
				conv, err = readClaudeAgentConversation(ctx, r, redact)
				return err
			})
	}
	if errors.Is(err, fs.ErrNotExist) {
		return activityAgentDTO{}, errActivityNoAgent
	}
	if err != nil {
		return activityAgentDTO{}, err
	}
	out := activityAgentDTO{AgentID: agentID, Turns: make([]activityTurnDTO, 0, len(conv.turns)), Unreadable: conv.unreadable}
	for _, t := range conv.turns {
		out.Turns = append(out.Turns, activityTurnDTO{Role: t.role, Text: t.text})
	}
	return out, nil
}

// readClaudeAgentConversation reads a subagent's transcript in the handoff's form.
func readClaudeAgentConversation(ctx context.Context, r io.Reader, redact *secretRedactor) (handoffConversation, error) {
	var conv handoffConversation
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return conv, err
		}
		line, err := readBoundedLine(br, activityLineMax)
		if line = redact.apply(line); len(line) > 0 {
			var rec claudeLine
			if json.Unmarshal(line, &rec) == nil {
				conv.addRecord(rec, true)
			} else if err == nil {
				// A last record without its newline is still being written.
				conv.unreadable++
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return conv, nil
		case errors.Is(err, ErrOutputLineTooLong):
			conv.unreadable++
			if err := discardLine(br); errors.Is(err, io.EOF) {
				return conv, nil
			} else if err != nil {
				return conv, err
			}
		case err != nil:
			return conv, err
		}
	}
}

// activitySessionDir is the directory beside a transcript that holds the session's
// other state, its subagents' transcripts among them.
func activitySessionDir(transcript string) string {
	return strings.TrimSuffix(transcript, ".jsonl")
}

// readActivityState reads a file of the session's state under the transcript's
// rules: inside the home, not a link, one name, a regular file.
// It reads up to the size the file had when opened, as a live write may continue,
// and reports whether the file changed meanwhile; that is not an error.
func readActivityState(ctx context.Context, home *os.Root, rel string, read func(context.Context, io.Reader) error) (changed bool, err error) {
	f, err := openStateFile(home, rel)
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || !singleLink(info) {
		return false, errClaudeStateSpecial
	}
	if err := read(ctx, io.LimitReader(f, info.Size())); err != nil {
		return false, err
	}
	after, err := f.Stat()
	if err != nil {
		return true, nil
	}
	return after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()), nil
}

// claudeLiveRingJSONL snapshots the live session's stdout frames as newline-delimited
// JSONL for message and activity reads when Claude Code has not yet flushed its on-disk
// transcript file. Frames in outputRing were already redacted by the bridge, and callers
// still apply the redactor when parsing. gapped reports whether earlier frames of the
// current launch were evicted from the bounded ring.
func claudeLiveRingJSONL(ring *outputRing) (buf *bytes.Buffer, gapped bool, ok bool) {
	if ring == nil {
		return nil, false, false
	}
	rd := ring.readFrom(1)
	if len(rd.frames) == 0 {
		return nil, rd.gap || rd.earlier, false
	}
	var out bytes.Buffer
	wrote := false
	for _, f := range rd.frames {
		if f.Stream != streamStdout || len(f.Data) == 0 {
			continue
		}
		out.Write(f.Data)
		if f.Data[len(f.Data)-1] != '\n' {
			out.WriteByte('\n')
		}
		wrote = true
	}
	return &out, rd.gap || rd.earlier, wrote
}

// foldLiveClaudeActivity folds the live output ring into an activityDTO when the on-disk
// transcript is not yet present. It reports ok=false when the ring holds no conversation
// or activity records yet (e.g., only an init frame), preserving "transcript":"pending".
func foldLiveClaudeActivity(ctx context.Context, ring *outputRing, redact *secretRedactor) (activityDTO, bool, error) {
	buf, gapped, ok := claudeLiveRingJSONL(ring)
	if !ok {
		return activityDTO{}, false, nil
	}
	fold := newActivityFold(false, redact)
	if err := fold.read(ctx, buf); err != nil {
		return activityDTO{}, false, err
	}
	if err := fold.workflowFrames(ctx, ring); err != nil {
		return activityDTO{}, false, err
	}
	hasActivity := fold.dto.Model != "" ||
		fold.dto.ContextTokens > 0 ||
		len(fold.dto.Agents) > 0 ||
		len(fold.dto.Tasks) > 0 ||
		len(fold.dto.Files) > 0 ||
		len(fold.dto.Todos) > 0 ||
		len(fold.dto.Skills) > 0 ||
		len(fold.dto.MCPServers) > 0 ||
		len(fold.dto.Compactions) > 0 ||
		fold.dto.UpdatedAt != ""
	if !hasActivity {
		return activityDTO{}, false, nil
	}
	fold.dto.Transcript = activityTranscriptRead
	if gapped {
		fold.dto.Incomplete = true
	}
	return fold.dto, true, nil
}

// readActivityFile folds an open transcript, up to the size it had when opened: a
// running session keeps writing, and the next read has the rest.
func readActivityFile(ctx context.Context, fold *activityFold, f *os.File, info fs.FileInfo) error {
	return fold.read(ctx, io.LimitReader(f, info.Size()))
}

func (m *Module) handleRunActivity(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	dto, err := m.runActivity(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	m.auditActivityRead(r.Context(), mc, ref, "sessions.run.activity")
	writeJSON(w, http.StatusOK, dto)
}

func (m *Module) handleRunAgentTranscript(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	dto, err := m.runAgentTranscript(r.Context(), mc.Tenant, ref, chi.URLParam(r, "agent"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// A subagent's transcript is conversation, recorded like the activity: once per
	// person, session, agent and window, since an open agent's view reads it again
	// whenever the agent writes.
	agent := chi.URLParam(r, "agent")
	m.auditActivityReadKeyed(r.Context(), mc, ref, "sessions.run.activity_agent", activityAuditKey(mc, ref, "sessions.run.activity_agent")+"\x00"+agent)
	writeJSON(w, http.StatusOK, dto)
}

// auditActivityRead records a read of the session's conversation (its activity,
// messages and attach stream), once per person, session, kind of read and window. The window
// starts only once the record is written, so a failed write is tried again on the next
// read.
func (m *Module) auditActivityRead(ctx context.Context, mc api.ModuleContext, ref, action string) {
	m.auditActivityReadKeyed(ctx, mc, ref, action, activityAuditKey(mc, ref, action))
}

// activityAuditStateKey is the single key stored inside runtimeState.activityAudits
// holding the bounded, thread-safe deduplication cache.
type activityAuditStateKey struct{}

type activityAuditEntry struct {
	key string
	at  time.Time
}

// activityAuditCache bounds activity-read deduplication entries by both TTL
// (window) and maximum entry count (maxEntries), evicting expired and oldest
// entries in O(1) amortized time.
type activityAuditCache struct {
	mu         sync.Mutex
	maxEntries int
	window     time.Duration
	entries    map[string]*list.Element
	order      *list.List
}

func newActivityAuditCache(maxEntries int, window time.Duration) *activityAuditCache {
	return &activityAuditCache{
		maxEntries: maxEntries,
		window:     window,
		entries:    make(map[string]*list.Element),
		order:      list.New(),
	}
}

func (c *activityAuditCache) withinWindow(key string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.entries[key]
	if !ok {
		return false
	}
	ent := elem.Value.(*activityAuditEntry)
	if now.Sub(ent.at) < c.window {
		return true
	}
	c.order.Remove(elem)
	delete(c.entries, key)
	return false
}

func (c *activityAuditCache) record(key string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneExpiredLocked(now)
	if c.maxEntries <= 0 {
		return
	}
	if elem, ok := c.entries[key]; ok {
		elem.Value.(*activityAuditEntry).at = now
		c.order.MoveToFront(elem)
		return
	}
	for len(c.entries) >= c.maxEntries {
		back := c.order.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*activityAuditEntry)
		c.order.Remove(back)
		delete(c.entries, ent.key)
	}
	elem := c.order.PushFront(&activityAuditEntry{key: key, at: now})
	c.entries[key] = elem
}

func (c *activityAuditCache) pruneExpiredLocked(now time.Time) {
	for {
		back := c.order.Back()
		if back == nil {
			return
		}
		ent := back.Value.(*activityAuditEntry)
		if now.Sub(ent.at) < c.window {
			return
		}
		c.order.Remove(back)
		delete(c.entries, ent.key)
	}
}

func (c *activityAuditCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

func (m *Module) activityAuditStore() *activityAuditCache {
	if v, ok := m.rt.activityAudits.Load(activityAuditStateKey{}); ok {
		return v.(*activityAuditCache)
	}
	c := newActivityAuditCache(activityAuditMaxEntries, activityAuditWindow)
	actual, _ := m.rt.activityAudits.LoadOrStore(activityAuditStateKey{}, c)
	return actual.(*activityAuditCache)
}

// auditActivityReadKeyed is auditActivityRead with the window kept under key.
func (m *Module) auditActivityReadKeyed(ctx context.Context, mc api.ModuleContext, ref, action, key string) {
	cache := m.activityAuditStore()
	now := time.Now()
	if cache.withinWindow(key, now) {
		return
	}
	if err := m.appendRunReadAudit(ctx, mc, ref, action); err != nil {
		m.warnf("sessions: activity read audit failed", "run_ref", ref, "err", redactErr(err))
		return
	}
	cache.record(key, now)
}

// activityAuditKey is the key of one person's recorded read of one session: tenant, session,
// person and kind of read. The live reads' oversight record keeps its window by it too
// (live_last_message.go).
func activityAuditKey(mc api.ModuleContext, ref, action string) string {
	return string(mc.Tenant) + "\x00" + ref + "\x00" + mc.Principal.Actor() + "\x00" + action
}
