// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// What one session reaches of its person's other sessions through the session tools
// (cmd/olivares/sessionmcp_autonomy.go): it finds them, reads them and messages them, as
// its launcher would in the console, and nothing of anyone else's.
//
// The rule is the run owner rule asked of two stored runs (sameLauncher): a session reaches
// the sessions whose recorded launcher is its own recorded launcher, and only while the
// person running it is that launcher (agentSender). Each session is then asked the
// launcher's own permission on it, as its route asks: a folder the launcher lost leaves its
// sessions out. Another person's session is reached only to message it, only when the
// sending session's launcher named it as a peer, and only under Business oversight by an
// administrator of it who is not acting on that person's own login (peerAdministeredBy).
// Absent and unreached sessions answer the same concealed 404.
//
// Of its person's sessions, a session has itself and those it started, at any depth, as the
// server recorded them (startedBelow). Any other one is refused as an AgentReachApproval
// until a person approves the call: a session reads text nobody vetted, and that text must not
// have it carry the person's other work out, or stop it. A message asks nobody, except one that
// interrupts the turn it is sent into.
const (
	agentListDefault = 25
	agentListMax     = 100
	// agentScanMax bounds the run rows one list reads to fill its page.
	agentScanMax = 1000
	// agentMessageScanMax bounds the transcripts one search reads.
	agentMessageScanMax = 20
)

// AgentSession is one session as another session of its person sees it.
type AgentSession struct {
	RunRef         string `json:"run_ref"`
	SID            string `json:"sid,omitempty"`
	Title          string `json:"title,omitempty"`
	Tool           string `json:"tool"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	Status         string `json:"status"`
	QueueHold      string `json:"queue_hold,omitempty"`
	CanSteer       bool   `json:"can_steer"`
	Branch         string `json:"branch,omitempty"`
	WorktreePath   string `json:"worktree_path,omitempty"`
	WorkspaceRef   string `json:"workspace,omitempty"`
	RunOn          string `json:"run_on,omitempty"`
	ParentRunRef   string `json:"parent_run_ref,omitempty"`
	Relation       string `json:"relation,omitempty"`
	Depth          int    `json:"delegation_depth"`
	Self           bool   `json:"self,omitempty"`
	CreatedAt      string `json:"created_at,omitempty"`
	LastActivityAt string `json:"last_activity_at,omitempty"`
	ConsolePath    string `json:"console_path"`
}

// AgentSessionFilter narrows a list. Status is a displayed state, or active (still at work)
// or ended. Query matches the title, branch, folder, tool, model, run_ref and sid, and with
// InMessages the text of the newest transcripts too. All lists every session of the person,
// which they approve, and IncludeDelegated then adds those other sessions delegated; without
// it the list is the calling session and all it started.
type AgentSessionFilter struct {
	Workspace, Status, Branch, TitleContains, Query string
	All, InMessages, IncludeDelegated               bool
	Limit                                           int
	Cursor                                          string
}

// AgentSessionPage is one page of a list, newest first; Next continues it.
type AgentSessionPage struct {
	Items api.JSONArray[AgentSession] `json:"items"`
	Next  string                      `json:"next,omitempty"`
}

var agentStatuses = map[string][]string{
	"active":             {statePending, stateRunning, stateWaitingApproval},
	"ended":              {stateStopped, stateFailed, stateCleaned, stateDeclined, stateExpired},
	statePending:         {statePending},
	stateRunning:         {stateRunning},
	stateIdle:            {stateRunning},
	stateWaitingApproval: {stateWaitingApproval},
	stateStopped:         {stateStopped},
	stateFailed:          {stateFailed},
	stateCleaned:         {stateCleaned},
	stateDeclined:        {stateDeclined},
	stateExpired:         {stateExpired},
}

// ValidAgentStatus reports whether status is one a list filters by.
func ValidAgentStatus(status string) bool {
	_, ok := agentStatuses[status]
	return status == "" || ok
}

func (m *Module) agentSessionOf(rec model.Record, lineage agentLineage, delegated bool, self string) AgentSession {
	title := rec.String(colRunName)
	if title == "" {
		title = rec.String(colRunTitle)
	}
	tool := rec.String(colRunProfileDriver)
	if tool == "" {
		tool = providerDriverClaude
	}
	out := AgentSession{
		RunRef: rec.String(colRunRef), SID: rec.String(colRunClaimSID), Title: title, Tool: tool,
		Model: rec.String(colRunModelRef), Effort: rec.String(colEffort), PermissionMode: rec.String(colPermissionMode), Status: m.deriveRunState(rec),
		CanSteer: queueCanSteer(rec), Branch: rec.String(colRunWorktreeBranch),
		WorktreePath: rec.String(colRunWorkspacePath), WorkspaceRef: rec.String(colWorkspaceRef), RunOn: rec.String(colRunOn),
		CreatedAt: rec.String(model.ColCreatedAt), LastActivityAt: rec.String(colLastActivityAt),
		ConsolePath: noticePath(rec), Self: rec.String(colRunRef) == self,
	}
	if out.Model == "" {
		out.Model = rec.String(colRunUsageModelRef)
	}
	if activityRunState(rec.String(colState)) || rec.String(colState) == stateStopped {
		out.QueueHold = m.queueHold(rec)
	}
	if delegated {
		out.ParentRunRef, out.Relation, out.Depth = lineage.parent, lineage.relation, lineage.depth
	}
	return out
}

// agentMatches is the metadata half of a list's filter.
func (s AgentSession) agentMatches(f AgentSessionFilter) bool {
	if f.Status != "" {
		switch f.Status {
		case "active":
			if !activityRunState(s.Status) {
				return false
			}
		case "ended":
			if activityRunState(s.Status) {
				return false
			}
		default:
			if s.Status != f.Status {
				return false
			}
		}
	}
	if f.TitleContains != "" && !strings.Contains(strings.ToLower(s.Title), strings.ToLower(f.TitleContains)) {
		return false
	}
	if f.All && !f.IncludeDelegated && s.Relation == AgentRelationChild && !s.Self {
		return false
	}
	return true
}

func (s AgentSession) queryMatches(needle string) bool {
	if needle == "" {
		return true
	}
	for _, field := range []string{s.Title, s.Branch, s.WorkspaceRef, s.Tool, s.Model, s.RunRef, s.SID, s.Status} {
		if strings.Contains(strings.ToLower(field), needle) {
			return true
		}
	}
	return false
}

// AgentSessions lists the calling session and the sessions it started, or with f.All its
// person's own sessions, newest first, that its launcher may read.
func (m *Module) AgentSessions(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal, f AgentSessionFilter) (AgentSessionPage, error) {
	sender, err := m.agentSender(ctx, tenant, session, launcher)
	if err != nil {
		return AgentSessionPage{}, err
	}
	limit := f.Limit
	switch {
	case limit < 0 || limit > agentListMax:
		return AgentSessionPage{}, badRequest("limit must be 1..100")
	case limit == 0:
		limit = agentListDefault
	}
	if !ValidAgentStatus(f.Status) {
		return AgentSessionPage{}, badRequest("status must be active, ended or one session state")
	}
	filters := []model.Filter{eq(colRunLauncherUserID, sender.String(colRunLauncherUserID))}
	if f.Workspace != "" {
		filters = append(filters, eq(colWorkspaceRef, f.Workspace))
	}
	if f.Branch != "" {
		filters = append(filters, eq(colRunWorktreeBranch, f.Branch))
	}
	if states := agentStatuses[f.Status]; len(states) > 0 {
		filters = append(filters, model.Filter{Column: colState, Op: model.OpIn, Value: states})
	}
	after := ""
	if f.Cursor != "" {
		if _, err := model.ParseID(f.Cursor); err != nil {
			return AgentSessionPage{}, badRequest("cursor must be the next value of the previous page")
		}
		after = f.Cursor
	}
	switch {
	case !f.All:
		self := sender.String(colRunRef)
		tree, err := m.AgentTree(ctx, tenant, self)
		if err != nil {
			return AgentSessionPage{}, err
		}
		filters = append(filters, model.Filter{Column: colRunRef, Op: model.OpIn, Value: append(tree, self)})
	case !agentReachApproved(ctx, ""):
		return AgentSessionPage{}, &AgentReachApproval{}
	}
	needle := strings.ToLower(strings.TrimSpace(f.Query))
	page := AgentSessionPage{Items: []AgentSession{}}
	scanned, transcripts := 0, 0
	for scanned < agentScanMax {
		q := model.Query{Filters: slices.Clone(filters), Sort: []model.Sort{{Column: model.ColID, Desc: true}}, Limit: 200}
		if after != "" {
			q.Filters = append(q.Filters, model.Filter{Column: model.ColID, Op: model.OpLt, Value: after})
		}
		var recs []model.Record
		var more bool
		err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			var p model.Page
			recs, p, err = repo.List(ctx, q)
			more = p.HasMore
			return err
		})
		if err != nil {
			return AgentSessionPage{}, err
		}
		lineages := m.agentLineageRefs(ctx, tenant, recs)
		for _, rec := range recs {
			scanned++
			after = rec.String(model.ColID)
			if !m.sessionPeerReadable(ctx, tenant, launcher, rec) {
				continue
			}
			lineage, delegated := lineages[rec.String(colRunRef)]
			s := m.agentSessionOf(rec, lineage, delegated, sender.String(colRunRef))
			if !s.agentMatches(f) {
				continue
			}
			if !s.queryMatches(needle) {
				if !f.InMessages || transcripts >= agentMessageScanMax || !m.agentOutputReadable(ctx, tenant, launcher, rec) {
					continue
				}
				transcripts++
				found, err := m.agentRunMessages(ctx, tenant, rec, messageQuery{all: true, needle: needle, limit: 1})
				if err != nil || found.Total == 0 {
					continue
				}
			}
			page.Items = append(page.Items, s)
			if len(page.Items) == limit {
				page.Next = after
				return page, nil
			}
		}
		if !more || len(recs) == 0 {
			return page, nil
		}
	}
	// The scan bound ended the page early: the next page starts where the scan stopped.
	page.Next = after
	return page, nil
}

func (m *Module) agentOutputReadable(ctx context.Context, tenant model.TenantID, launcher auth.Principal, rec model.Record) bool {
	resource := runResource(rec)
	return m.WorkAuthorizer.Authorize(ctx, auth.Request{Principal: launcher, Tenant: tenant, Permission: permRunOutput, Resource: resource}).Allow
}

// resolveAgentTarget reads, in one transaction, the two runs ref may name for the sending
// session's run sender: named, the run whose run_ref it is or the newest run of an osn_
// session id, whoever's it is; and conversation, the newest run of the sender's own launcher
// that recorded ref as its tool's conversation id (the console's Copy reference). Both
// lookups run whatever the first finds, so another person's run_ref costs what a missing one
// costs. Whose named is, the caller asks next (agentReach).
func (m *Module) resolveAgentTarget(ctx context.Context, tenant model.TenantID, sender model.Record, ref string) (named, conversation model.Record, err error) {
	sid := strings.HasPrefix(ref, "osn_")
	if ref == "" || len(ref) > 128 || (sid && !validCanonicalSID(ref)) {
		return nil, nil, notFoundErr()
	}
	err = m.runtimeData(ctx).View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		by := eq(colRunRef, ref)
		if sid {
			by = eq(colRunClaimSID, ref)
		}
		if named, err = newestRun(ctx, repo, by); err != nil || !conversationRef(ref) {
			return err
		}
		conversation, err = newestOwnRunOfConversation(ctx, repo, sender, ref)
		return err
	})
	return named, conversation, err
}

// newestRun is the newest run the filters name, or nil.
func newestRun(ctx context.Context, repo store.GenericRepo, filters ...model.Filter) (model.Record, error) {
	recs, _, err := repo.List(ctx, model.Query{Filters: filters, Sort: []model.Sort{{Column: model.ColID, Desc: true}}, Limit: 1})
	if err != nil || len(recs) == 0 {
		return nil, err
	}
	return recs[0], nil
}

// newestOwnRunOfConversation is the newest run of the sender's launcher that recorded the
// tool conversation id ref, or nil. A conversation id is the tool's, not the engine's:
// another person's run may record the same one. It is looked up among the launcher's own
// runs only (the index sessions_run_launcher_conversation_idx), so another person's run
// neither hides the launcher's session nor is read on its behalf. A run that records no
// launcher is nobody's own (sameLauncher; agentSender admits no such sender).
func newestOwnRunOfConversation(ctx context.Context, repo store.GenericRepo, sender model.Record, ref string) (model.Record, error) {
	launcher := sender.String(colRunLauncherUserID)
	if launcher == "" {
		return nil, nil
	}
	return newestRun(ctx, repo, eq(colRunLauncherUserID, launcher), eq(colClaudeSessionID, ref))
}

// conversationRef reports the shape of a tool's own conversation id as Copy reference gives
// it, for every tool: a UUID for Claude Code and Codex, ses_ and a word for OpenCode. One
// word of printable ASCII, at most 128 bytes, and never an osn_ session id, which is
// resolved as one.
func conversationRef(ref string) bool {
	if ref == "" || len(ref) > 128 || strings.HasPrefix(ref, "osn_") {
		return false
	}
	for i := 0; i < len(ref); i++ {
		if ref[i] <= ' ' || ref[i] > '~' {
			return false
		}
	}
	return true
}

// AgentReachApproval refuses a call on a session of the launcher's that the calling session
// did not start, until a person approves it. Target is that session; a call that lists them
// all names none.
type AgentReachApproval struct {
	Target AgentSession
	// ToolMode is the mode the tool of Target last reported, which it may have changed since
	// the session started; empty when it reported none. Only AgentSchedule fills it.
	ToolMode string
}

func (e *AgentReachApproval) Error() string {
	return "a person approves first what a session reaches of their sessions besides itself and those it started, and nobody could be asked"
}

func (e *AgentReachApproval) HTTPStatusCode() int { return http.StatusForbidden }

type agentReachKey struct{}

// WithAgentReachApproved lets the call in ctx reach what ask refused. Only the server sets it,
// once a person approved that call; no request on the wire can.
func WithAgentReachApproved(ctx context.Context, ask *AgentReachApproval) context.Context {
	return context.WithValue(ctx, agentReachKey{}, ask.Target.RunRef)
}

// agentReachApproved reports whether a person approved ctx's call on runRef, or with "" on
// all their sessions.
func agentReachApproved(ctx context.Context, runRef string) bool {
	approved, ok := ctx.Value(agentReachKey{}).(string)
	return ok && approved == runRef
}

// refuseUnstarted refuses a call on target until a person approves it, unless target is the
// sending session or one it started.
func (m *Module) refuseUnstarted(ctx context.Context, tenant model.TenantID, sender, target model.Record) error {
	self, ref := sender.String(colRunRef), target.String(colRunRef)
	if ref == self || agentReachApproved(ctx, ref) {
		return nil
	}
	started, err := m.startedBelow(ctx, tenant, self, ref)
	if err != nil || started {
		return err
	}
	return &AgentReachApproval{Target: m.agentSessionAs(ctx, tenant, sender, target)}
}

// startedBelow reports whether the session rootRef started runRef, itself or through the
// sessions it started.
func (m *Module) startedBelow(ctx context.Context, tenant model.TenantID, rootRef, runRef string) (started bool, err error) {
	err = m.Data.View(ctx, tenant, func(sc store.Scope) error {
		for level := 0; level < MaxDelegationDepth && !started; level++ {
			lineage, found, err := lineageFor(ctx, sc, runRef)
			if err != nil || !found {
				return err
			}
			started, runRef = lineage.parent == rootRef, lineage.parent
		}
		return nil
	})
	return started, err
}

// agentSessionAs is target as the sending session sees it.
func (m *Module) agentSessionAs(ctx context.Context, tenant model.TenantID, sender, target model.Record) AgentSession {
	lineage, delegated := m.agentLineageRefs(ctx, tenant, []model.Record{target})[target.String(colRunRef)]
	return m.agentSessionOf(target, lineage, delegated, sender.String(colRunRef))
}

// AgentRecipient names the session a message in the inbox goes to, by run_ref and sid: it
// reads nothing else of it, so it asks nobody.
func (m *Module) AgentRecipient(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal, ref string) (runRef, sid string, err error) {
	_, target, err := m.agentReach(ctx, tenant, session, launcher, ref, false)
	if err != nil {
		return "", "", err
	}
	return target.String(colRunRef), target.String(colRunClaimSID), nil
}

// AgentSession reads the calling session, one it started or, once a person approved it,
// another of its person's own sessions, by run_ref or sid. act asks for what an act on it
// needs: the launcher's write permission on it, a session still able to take messages, and
// not another person's login.
func (m *Module) AgentSession(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal, ref string, act bool) (AgentSession, error) {
	sender, target, err := m.agentReach(ctx, tenant, session, launcher, ref, false)
	if err != nil {
		return AgentSession{}, err
	}
	if act {
		if err := m.agentMayAct(ctx, tenant, launcher, target); err != nil {
			return AgentSession{}, err
		}
	}
	if err := m.refuseUnstarted(ctx, tenant, sender, target); err != nil {
		return AgentSession{}, err
	}
	return m.agentSessionAs(ctx, tenant, sender, target), nil
}

// AgentSchedule answers whether the calling session changes or runs a schedule that the
// session makerRef made. What a schedule says runs as the session that made it, or in a new
// one with the same rights, whoever wrote it: so a session has its own schedules, and those of
// a session it started that holds no more than it does (agentBound). Any other waits for a
// person (AgentReachApproval). A maker that can no longer be read runs nothing, so nobody is
// asked. The caller has read the schedule as the launcher's own in workspace.
func (m *Module) AgentSchedule(ctx context.Context, tenant model.TenantID, workspace model.ID, session, launcher auth.Principal, makerRef string) error {
	if makerRef == session.SessionRunRef {
		return nil
	}
	sender, err := m.agentSender(ctx, tenant, session, launcher)
	if err != nil {
		return err
	}
	maker, err := m.readConfinedRun(ctx, tenant, workspace, makerRef)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	bound, err := agentBoundOf(sender)
	if err != nil {
		return err
	}
	if _, wider := bound.admitsResumeOf(maker); wider == nil {
		started, err := m.startedBelow(ctx, tenant, session.SessionRunRef, makerRef)
		if err != nil || started {
			return err
		}
	}
	ask := &AgentReachApproval{Target: AgentSession{RunRef: makerRef}}
	if sameLauncher(sender, maker) && m.sessionPeerReadable(ctx, tenant, launcher, maker) {
		ask.Target, ask.ToolMode = m.agentSessionAs(ctx, tenant, sender, maker), maker.String(colRunToolMode)
	}
	return ask
}

// agentReach is the reach rule of the file comment: the sender's own run and the target it
// reaches, or the concealed 404. peer admits another person's session the sender's launcher
// named as a peer, under Business oversight (a send only).
func (m *Module) agentReach(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal, ref string, peer bool) (model.Record, model.Record, error) {
	sender, err := m.agentSender(ctx, tenant, session, launcher)
	if err != nil {
		return nil, nil, err
	}
	target, conversation, err := m.resolveAgentTarget(ctx, tenant, sender, strings.TrimSpace(ref))
	if err != nil {
		return nil, nil, notFoundErr()
	}
	ownRun := func(r model.Record) bool {
		return r.String(colRunRef) == sender.String(colRunRef) || sameLauncher(sender, r)
	}
	// The launcher's own session comes first: another person's run_ref never hides the
	// launcher's session that recorded the same id as its conversation.
	if conversation != nil && (target == nil || !ownRun(target)) {
		target = conversation
	}
	if target == nil {
		return nil, nil, notFoundErr()
	}
	// Whose the session is comes first: the launcher's read permission is asked of its own
	// sessions only, never of another person's (a named peer is admitted by its own rule).
	own := ownRun(target)
	switch {
	case own && m.sessionPeerReadable(ctx, tenant, launcher, target):
	case peer && m.agentPeerAdmitted(ctx, tenant, launcher, sender, target):
	default:
		return nil, nil, notFoundErr()
	}
	return sender, target, nil
}

// agentPeerAdmitted is the one way to another person's session: named by the sender's
// launcher in its peers, under Business oversight, and administered by the launcher by the
// owner rule, never on that person's own login.
func (m *Module) agentPeerAdmitted(ctx context.Context, tenant model.TenantID, launcher auth.Principal, sender, target model.Record) bool {
	sid := target.String(colRunClaimSID)
	peers, valid := readRunPeers(sender)
	if !valid || sid == "" || !m.overseesOthers() {
		return false
	}
	listed := false
	for _, p := range peers {
		listed = listed || p == sid
	}
	return listed && m.peerAdministeredBy(ctx, tenant, launcher, target)
}

// agentMayAct asks what every act on a session asks: the launcher's write permission on it,
// no other person's own login, and a session that still takes messages.
func (m *Module) agentMayAct(ctx context.Context, tenant model.TenantID, launcher auth.Principal, target model.Record) error {
	resource := runResource(target)
	if !m.WorkAuthorizer.Authorize(ctx, auth.Request{Principal: launcher, Tenant: tenant, Permission: permRunWrite, Resource: resource}).Allow {
		return forbiddenErr("your launcher may not message or steer that session")
	}
	if err := m.refuseAnotherPersonsRun(ctx, tenant, target, launcher); err != nil {
		return forbiddenErr("that session runs on another person's own login; only that person acts on it")
	}
	switch {
	case target.String(colState) == stateCleaned:
		return conflictErr("a released session takes no messages")
	case runHasWorkBinding(target):
		return conflictErr("a session started by a work item takes messages through its work lease")
	}
	return nil
}

// The delivery modes of a session send.
const (
	AgentSendAuto    = "auto"
	AgentSendQueue   = "queue"
	AgentSendSteer   = "steer"
	AgentSendRestart = "restart"
	AgentSendInbox   = "inbox"
	// agentSendResume is what auto and restart do with a stopped session: the message waits
	// first in its queue, and the resume sends it.
	agentSendResume = "resume"
)

// ValidAgentSendMode reports whether mode is a delivery a send names.
func ValidAgentSendMode(mode string) bool {
	switch mode {
	case AgentSendAuto, AgentSendQueue, AgentSendSteer, AgentSendRestart, AgentSendInbox:
		return true
	}
	return false
}

// AgentDelivery says what a send did: Mode is input, steer, queue, restart or resume.
// Resume asks the caller to resume the session as its launcher: that needs the launcher's
// own credential, which the session tools hold and this module does not; the resume sends
// the message waiting first in its queue.
type AgentDelivery struct {
	RunRef    string `json:"run_ref"`
	SID       string `json:"sid,omitempty"`
	Mode      string `json:"delivered_as"`
	QueueID   string `json:"queue_id,omitempty"`
	QueueHold string `json:"queue_hold,omitempty"`
	Resume    bool   `json:"resume_required,omitempty"`
	// Unstarted marks a resume of a session the sending one did not start, whose answer then
	// says no more of it than a delivery does.
	Unstarted bool `json:"-"`
	// bound is what the resume of a stopped session holds it to (WithAgentResume).
	bound agentBound
}

// claudeClearCommand is Claude Code's own command that starts a fresh conversation.
const claudeClearCommand = "/clear"

// AgentDeliver sends text from the calling session into another session's conversation: at
// once when it is idle, into its running turn (steer), after its turn (queue), after
// interrupting it (restart), or by resuming it when it stopped (auto). The message names the
// sender, so the receiver can answer it. Interrupting one the sender did not start waits for a
// person (AgentReachApproval). fresh asks the tool to start a fresh conversation first, where
// the tool has a command for it.
func (m *Module) AgentDeliver(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal, ref, text, mode string, fresh bool) (AgentDelivery, error) {
	if mode == "" {
		mode = AgentSendAuto
	}
	if !ValidAgentSendMode(mode) || mode == AgentSendInbox {
		return AgentDelivery{}, badRequest("mode must be auto, queue, steer or restart")
	}
	if strings.TrimSpace(text) == "" {
		return AgentDelivery{}, badRequest("text must hold the message")
	}
	sender, target, err := m.agentReach(ctx, tenant, session, launcher, ref, true)
	if err != nil {
		return AgentDelivery{}, err
	}
	if target.String(colRunRef) == sender.String(colRunRef) {
		return AgentDelivery{}, badRequest("a session does not message itself")
	}
	if err := m.agentMayAct(ctx, tenant, launcher, target); err != nil {
		return AgentDelivery{}, err
	}
	if fresh && (target.String(colRunProfileDriver) != "" && target.String(colRunProfileDriver) != providerDriverClaude || Transport(target.String(colTransport)) != TransportStreamJSON) {
		return AgentDelivery{}, conflictErr(toolDisplayName(target.String(colRunProfileDriver)) + " has no command for a fresh conversation in a running session; start one with olivares_session_launch instead")
	}
	body := "Message from the Olivares AI session " + session.SessionIdentity + " (run_ref " + sender.String(colRunRef) +
		"); answer it with olivares_session_send to that run_ref.\n\n" + text
	if !queueText(body) {
		return AgentDelivery{}, badRequest("text must hold some words, within the size a direct send takes")
	}
	runRef := target.String(colRunRef)
	hold, steer := m.queueHold(target), queueCanSteer(target)
	effective := mode
	switch {
	case mode == AgentSendAuto && hold == queueHoldStopped, mode == AgentSendRestart && hold == queueHoldStopped:
		effective = agentSendResume
	case mode == AgentSendAuto && hold == queueHoldTurn && steer:
		effective = AgentSendSteer
	case mode == AgentSendAuto:
		effective = AgentSendQueue
	case mode == AgentSendSteer && hold == queueHoldStopped:
		return AgentDelivery{}, conflictErr("that session is not running; send with mode auto to resume it")
	case mode == AgentSendSteer && !steer:
		return AgentDelivery{}, conflictErr(toolDisplayName(target.String(colRunProfileDriver)) + " cannot take a message into a running turn; send with mode queue, or restart to interrupt it")
	case mode == AgentSendRestart && hold != queueHoldTurn:
		effective = AgentSendQueue
	}
	out := AgentDelivery{RunRef: runRef, SID: target.String(colRunClaimSID), Mode: effective}
	switch effective {
	case AgentSendRestart:
		// It cuts the turn that runs, as an interrupt does.
		if err := m.refuseUnstarted(ctx, tenant, sender, target); err != nil {
			return AgentDelivery{}, err
		}
	case agentSendResume:
		// A message that resumes a stopped session starts it again: within the sender's own
		// permission mode and secrets and the session's own mode, asked before the message is
		// queued, and held there by the resume itself (WithAgentResume).
		bound, err := agentBoundOf(sender)
		if err != nil {
			return AgentDelivery{}, err
		}
		if out.bound, err = bound.admitsResumeOf(target); err != nil {
			return AgentDelivery{}, err
		}
		started, err := m.startedBelow(ctx, tenant, sender.String(colRunRef), runRef)
		if err != nil {
			return AgentDelivery{}, err
		}
		out.Unstarted = !started
	}
	queuedBy := agentActor(session)
	switch effective {
	case AgentSendRestart:
		if _, err := m.interruptRun(ctx, tenant, runRef, queuedBy, model.ActorAgent); err != nil {
			return AgentDelivery{}, err
		}
		if fresh {
			if _, err := m.sendTextInputAttempt(ctx, tenant, runRef, claudeClearCommand, false); err != nil {
				return AgentDelivery{}, err
			}
		}
		if _, err := m.sendTextInputAttempt(ctx, tenant, runRef, body, false); err != nil {
			return AgentDelivery{}, err
		}
	default:
		if fresh && hold == "" {
			if _, err := m.sendTextInputAttempt(ctx, tenant, runRef, claudeClearCommand, false); err != nil {
				return AgentDelivery{}, err
			}
		}
		var created model.Record
		err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			runs, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			run, err := findRunRec(ctx, runs, runRef)
			if err != nil {
				return err
			}
			created, err = insertAgentQueued(ctx, sc, run, queuedBy, body, effective == AgentSendSteer || effective == agentSendResume)
			return err
		})
		if err != nil {
			return AgentDelivery{}, err
		}
		out.QueueID = created.String(model.ColID)
		switch effective {
		case AgentSendSteer:
			release, err := m.rt.lockRunContext(ctx, queueLockKey(tenant, runRef))
			if err != nil {
				return AgentDelivery{}, err
			}
			_, err = m.sendQueued(ctx, tenant, runRef, out.QueueID, false)
			release()
			if err != nil {
				return AgentDelivery{}, err
			}
			out.QueueID = ""
		case agentSendResume:
			out.Resume = true
		default:
			m.drainRunQueue(context.WithoutCancel(ctx), tenant, runRef)
		}
	}
	if rec, err := m.loadRun(ctx, tenant, runRef); err == nil {
		out.QueueHold = m.queueHold(rec)
	}
	if err := m.AuditAgentAct(ctx, tenant, session, "send", runRef, map[string]any{"mode": mode, "delivered_as": effective, "fresh_context": fresh}); err != nil {
		m.warnf("sessions: a session send was not recorded", "run_ref", runRef, "err", redactErr(err))
	}
	return out, nil
}

// AgentStatusCode is the HTTP status of a refusal, for the session tools: a refusal keeps its
// own status and words, an ended turn is 401, anything else is 500 with words of its own (a
// store error's text is not shown).
func AgentStatusCode(err error) (int, string) {
	var re *runErr
	var coded interface{ HTTPStatusCode() int }
	switch {
	case err == nil:
		return http.StatusOK, ""
	case errors.As(err, &re):
		return re.status, re.msg
	case errors.As(err, &coded) && coded.HTTPStatusCode() != http.StatusInternalServerError:
		// A refusal that names its status (an edition's 501, an unavailable 503) is the
		// caller's to read; an internal error is not.
		return coded.HTTPStatusCode(), err.Error()
	case errors.Is(err, auth.ErrUnauthenticated), errors.Is(err, auth.ErrSessionAccessEnded), errors.Is(err, auth.ErrSessionCredentialExpired):
		return http.StatusUnauthorized, "The session turn has ended"
	}
	return http.StatusInternalServerError, "the session could not be reached; try again"
}
