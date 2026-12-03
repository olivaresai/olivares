// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A session that starts another session on its launcher's behalf (the session tools
// olivares_session_delegate and olivares_session_launch) leaves one lineage row: which
// session started it, how deep in agent starts it is, and the root a person started.
//
// The child runs as its launcher's own session, started through the same route a person
// uses, so it holds nothing its launcher could not hold: the same accounts, folders,
// approvals and edition. What the agent adds is bounded here: a start is at most
// MaxDelegationDepth agent starts below the person's own session, and one session holds at
// most MaxDelegatedChildren live sessions it started. The per-person session cap
// (OLIVARES_SESSION_MAX_PER_USER) still bounds them all at launch.
//
// When a child's turn ends, when it waits for a person's approval, and when it stops, its
// parent hears of it without asking: a structured notice goes to the parent's queue, which
// sends it at once when the parent is idle and after its turn when it is busy
// (agentNotify). A parent that is waiting on that child (olivares_session_wait) gets the
// notice there instead, so it is told once.
const runDelegationKind model.Kind = "sessions.run_delegation"

const (
	runDelegationTable = "sessions_run_delegation"

	// MaxDelegationDepth bounds the agent starts between a person's own session and the
	// deepest session started from it.
	MaxDelegationDepth = 3
	// MaxDelegatedChildren bounds the sessions one session started that are still live.
	MaxDelegatedChildren = 8

	// AgentRelationChild is a session delegated by another: it reports back to it.
	AgentRelationChild = "child"
	// AgentRelationSibling is a session launched by another as a peer of its own: it does
	// not report back, and it is still bounded and stopped with its starter's tree.
	AgentRelationSibling = "sibling"

	// agentNoticeMax bounds the summary a notice carries, in bytes.
	agentNoticeMax = 4000
	// maxAgentTree bounds the sessions a cascade walks.
	maxAgentTree = 512
)

// sessions.run_delegation columns. run_ref is the started session and repeats the pin row's
// name, so dropRunRows clears it when the session is deleted.
const (
	colDelegationRun       = "run_ref"
	colDelegationParent    = "parent_run_ref"
	colDelegationParentSID = "parent_sid"
	colDelegationRoot      = "root_run_ref"
	colDelegationDepth     = "depth"
	colDelegationRelation  = "relation"
	// colDelegationNoticed is the last state the parent was told, so a turn end that the
	// bridge reports twice is told once.
	colDelegationNoticed = "noticed"
)

// registerRunDelegationSchema declares the lineage entity: the started run, the run that
// started it, the depth and the root, and the started run's workspace lineage so a
// confined member keeps the same view of it as of the run.
func (m *Module) registerRunDelegationSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  runDelegationKind,
		Table: runDelegationTable,
		Fields: []model.FieldSpec{
			{Name: colDelegationRun, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRunRef},
			{Name: colDelegationParent, Kind: model.KindText, Indexed: true, Principal: model.None("the run_ref of the session that started this one, a reference and never an account: session_delegation.go:324, session_delegation.go:162")},
			{Name: colDelegationParentSID, Kind: model.KindText, Principal: pdeclNoneSID},
			{Name: colDelegationRoot, Kind: model.KindText, Principal: model.None("the run_ref of the person's own session at the root of the agent starts, a reference and never an account: session_delegation.go:325")},
			{Name: colDelegationDepth, Kind: model.KindInt},
			{Name: colDelegationRelation, Kind: model.KindText, Principal: model.None("child or sibling, a closed set: session_delegation.go:51, session_delegation.go:54")},
			{Name: colDelegationNoticed, Kind: model.KindText, Nullable: true, Principal: model.None("the last event told to the parent: its name, the run's lifecycle sequence and, for a turn, its turn identity; never content or an account: session_delegation.go:722, session_delegation.go:746")},
			{Name: colRunAuthzWorkspaceID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the core workspace id of the started run's authorization lineage, never an account: runtime_schema.go:363, runtime_schema.go:403-401")},
		},
		Indexes: []model.IndexSpec{{
			Name:    "sessions_run_delegation_run_uniq",
			Columns: []string{model.ColTenantID, colDelegationRun},
			Unique:  true,
		}},
		WorkspaceLineage: model.WorkspaceLineageSpec{
			Column:   colRunAuthzWorkspaceID,
			Encoding: model.WorkspaceLineageID,
			Unset:    model.WorkspaceUnsetHidden,
		},
	})
}

// agentLineage is one lineage row as the code reads it.
type agentLineage struct {
	run, parent, parentSID, root, relation, noticed string
	depth                                           int
	id                                              string
}

func lineageOf(rec model.Record) agentLineage {
	return agentLineage{
		id: rec.String(model.ColID), run: rec.String(colDelegationRun), parent: rec.String(colDelegationParent),
		parentSID: rec.String(colDelegationParentSID), root: rec.String(colDelegationRoot),
		relation: rec.String(colDelegationRelation), noticed: rec.String(colDelegationNoticed),
		depth: int(rec.Int(colDelegationDepth)),
	}
}

// lineageFor reads the lineage row of runRef: ok false when no session started it.
func lineageFor(ctx context.Context, sc store.Scope, runRef string) (agentLineage, bool, error) {
	repo, err := sc.Ext(runDelegationKind)
	if err != nil {
		return agentLineage{}, false, err
	}
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colDelegationRun, runRef)}, Limit: 1})
	if err != nil || len(recs) == 0 {
		return agentLineage{}, false, err
	}
	return lineageOf(recs[0]), true, nil
}

// lineagesOf reads the lineage rows of several runs at once, by run_ref.
func lineagesOf(ctx context.Context, sc store.Scope, runRefs []string) (map[string]agentLineage, error) {
	out := make(map[string]agentLineage, len(runRefs))
	if len(runRefs) == 0 {
		return out, nil
	}
	repo, err := sc.Ext(runDelegationKind)
	if err != nil {
		return nil, err
	}
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: colDelegationRun, Op: model.OpIn, Value: runRefs}}, Limit: len(runRefs)})
	if err != nil {
		return nil, err
	}
	for _, rec := range recs {
		l := lineageOf(rec)
		out[l.run] = l
	}
	return out, nil
}

// childrenOf reads the lineage rows of the sessions parentRef started.
func childrenOf(ctx context.Context, sc store.Scope, parentRef string) ([]agentLineage, error) {
	repo, err := sc.Ext(runDelegationKind)
	if err != nil {
		return nil, err
	}
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colDelegationParent, parentRef)}, Limit: maxAgentTree})
	if err != nil {
		return nil, err
	}
	out := make([]agentLineage, 0, len(recs))
	for _, rec := range recs {
		out = append(out, lineageOf(rec))
	}
	return out, nil
}

// errAgentNotLauncher refuses an agent act of a session that runs for a person other than
// the one who started it (a resume by another person): its own sessions are its launcher's,
// and the person running it now is not who it acts for.
var errAgentNotLauncher = &runErr{http.StatusForbidden, "this session runs for a person other than its launcher, so it acts on no other session; ask its launcher"}

// agentSender reads the calling session's own run: the run its credential names, in the
// exact generation the credential was minted for, run by the person who launched it.
func (m *Module) agentSender(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal) (model.Record, error) {
	if m.Data == nil || m.WorkAuthorizer == nil {
		return nil, &runErr{http.StatusServiceUnavailable, "runtime not available"}
	}
	if session.SessionRunRef == "" || session.SessionIdentity == "" || session.SessionScope() != tenant {
		return nil, auth.ErrUnauthenticated
	}
	rec, err := m.loadRun(ctx, tenant, session.SessionRunRef)
	if err != nil {
		return nil, auth.ErrUnauthenticated
	}
	if rec.String(colRunClaimSID) != session.SessionIdentity || rec.Int(colClaimFence) != session.SessionFence {
		return nil, auth.ErrUnauthenticated
	}
	if rec.String(colRunLauncherUserID) == "" || !launches(rec, launcher) {
		return nil, errAgentNotLauncher
	}
	return rec, nil
}

// AgentStartGrant is what an admitted agent start carries to the launch and back: the depth
// the started session will have, the root it descends from, and the starting session's own
// folder, tool account and branch, the defaults of a start that names none. Release ends
// the admission once the start is recorded (RecordAgentStart) or abandoned: two starts of
// one session are admitted one at a time, so the bound on live children holds.
type AgentStartGrant struct {
	Depth          int
	Root           string
	ParentRunRef   string
	ParentSID      string
	WorkspaceRef   string
	ProfileRef     string
	PermissionMode string
	Isolation      string
	Transport      string
	Branch         string
	RunOn          string
	Release        func()
}

// AdmitAgentStart admits one session start by the calling session, before anything is
// launched: the depth stays within MaxDelegationDepth and the caller's live children within
// MaxDelegatedChildren. The caller launches as its launcher and then records the start, or
// releases the grant when the launch was refused.
func (m *Module) AdmitAgentStart(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal) (AgentStartGrant, error) {
	sender, err := m.agentSender(ctx, tenant, session, launcher)
	if err != nil {
		return AgentStartGrant{}, err
	}
	if !m.runPeerLive(tenant, sender) {
		return AgentStartGrant{}, auth.ErrUnauthenticated
	}
	release, err := m.rt.lockRunContext(ctx, agentStartKey(tenant, sender.String(colRunRef)))
	if err != nil {
		return AgentStartGrant{}, err
	}
	grant := AgentStartGrant{
		ParentRunRef: sender.String(colRunRef), ParentSID: sender.String(colRunClaimSID), Root: sender.String(colRunRef),
		WorkspaceRef: sender.String(colWorkspaceRef), ProfileRef: sender.String(colRunProfileID),
		PermissionMode: sender.String(colPermissionMode), Isolation: sender.String(colIsolation),
		Transport: sender.String(colTransport), Branch: sender.String(colRunWorktreeBranch), RunOn: sender.String(colRunOn),
		Depth: 1, Release: release,
	}
	var live int
	err = m.Data.View(ctx, tenant, func(sc store.Scope) error {
		own, found, err := lineageFor(ctx, sc, sender.String(colRunRef))
		if err != nil {
			return err
		}
		if found {
			grant.Depth, grant.Root = own.depth+1, own.root
		}
		children, err := childrenOf(ctx, sc, sender.String(colRunRef))
		if err != nil {
			return err
		}
		refs := make([]string, 0, len(children))
		for _, child := range children {
			refs = append(refs, child.run)
		}
		runs, err := runsByRef(ctx, sc, refs)
		if err != nil {
			return err
		}
		for _, run := range runs {
			if activityRunState(run.String(colState)) {
				live++
			}
		}
		return nil
	})
	switch {
	case err != nil:
		release()
		return AgentStartGrant{}, err
	case grant.Depth > MaxDelegationDepth:
		release()
		return AgentStartGrant{}, &runErr{http.StatusConflict, "a session started by agents " + strconv.Itoa(MaxDelegationDepth) + " levels below its person cannot start another; finish the work here or ask the person"}
	case live >= MaxDelegatedChildren:
		release()
		return AgentStartGrant{}, &runErr{http.StatusTooManyRequests, "this session already runs " + strconv.Itoa(MaxDelegatedChildren) + " sessions it started; wait for one to end or cancel one"}
	}
	return grant, nil
}

func agentStartKey(tenant model.TenantID, runRef string) string {
	return "agent-start|" + liveKey(tenant, runRef)
}

// runsByRef reads the run rows of refs.
func runsByRef(ctx context.Context, sc store.Scope, refs []string) ([]model.Record, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	repo, err := sc.Ext(runKind)
	if err != nil {
		return nil, err
	}
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: colRunRef, Op: model.OpIn, Value: refs}}, Limit: len(refs)})
	return recs, err
}

// RecordAgentStart records that the calling session started childRef under grant, and
// seals it in the audit ledger as the session's act on its launcher's behalf. relation is
// AgentRelationChild or AgentRelationSibling.
func (m *Module) RecordAgentStart(ctx context.Context, tenant model.TenantID, session auth.Principal, grant AgentStartGrant, childRef, relation string) error {
	if relation != AgentRelationChild && relation != AgentRelationSibling {
		return badRequest("relation must be child or sibling")
	}
	ctx = context.WithoutCancel(ctx)
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		child, err := findRunRec(ctx, runs, childRef)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(runDelegationKind)
		if err != nil {
			return err
		}
		row := model.Record{
			colDelegationRun: childRef, colDelegationParent: grant.ParentRunRef, colDelegationParentSID: grant.ParentSID,
			colDelegationRoot: grant.Root, colDelegationDepth: int64(grant.Depth), colDelegationRelation: relation,
		}
		if ws := child.String(colRunAuthzWorkspaceID); ws != "" {
			row[colRunAuthzWorkspaceID] = ws
		}
		if _, err := repo.Create(ctx, row); err != nil {
			return err
		}
		target, err := runAuditTarget(ctx, sc, childRef)
		if err != nil {
			return err
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: agentActor(session), ActorKind: model.ActorAgent,
			Action: "sessions.run.agent_start", TargetKind: runKind, TargetID: target,
			Meta: map[string]any{
				"run_ref": childRef, "parent_run_ref": grant.ParentRunRef, "root_run_ref": grant.Root,
				"delegation_depth": grant.Depth, "relation": relation,
				"launcher_user_id": child.String(colRunLauncherUserID), "target_run_ref": childRef,
			},
		})
		return err
	})
}

// agentActor names a session as the actor of what it does on its launcher's behalf.
func agentActor(session auth.Principal) string { return "session:" + session.SessionIdentity }

// AuditAgentAct seals one act of a session on another session (a read, a send, an interrupt,
// a cancel, a queue change) in the audit ledger: who acted (the session), for whom (its
// launcher) and on what (the target run). One it could not record is logged and returned.
func (m *Module) AuditAgentAct(ctx context.Context, tenant model.TenantID, session auth.Principal, action, targetRef string, meta map[string]any) error {
	if m.Data == nil {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		target, err := runAuditTarget(ctx, sc, targetRef)
		if err != nil {
			return err
		}
		sender, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		own, err := findRunRec(ctx, sender, session.SessionRunRef)
		if err != nil {
			return err
		}
		full := map[string]any{"run_ref": session.SessionRunRef, "target_run_ref": targetRef, "launcher_user_id": own.String(colRunLauncherUserID)}
		for k, v := range meta {
			full[k] = v
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: agentActor(session), ActorKind: model.ActorAgent,
			Action: "sessions.run.agent_" + action, TargetKind: runKind, TargetID: target, Meta: full,
		})
		return err
	})
	if err != nil {
		m.warnf("sessions: a session's act was not recorded", "action", action, "run_ref", targetRef, "err", redactErr(err))
	}
	return err
}

// AgentTree lists the sessions agents started below rootRef, every level, nearest first,
// bounded by maxAgentTree.
func (m *Module) AgentTree(ctx context.Context, tenant model.TenantID, rootRef string) ([]string, error) {
	if m.Data == nil {
		return nil, nil
	}
	var out []string
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		frontier, seen := []string{rootRef}, map[string]bool{rootRef: true}
		for depth := 0; depth <= MaxDelegationDepth && len(frontier) > 0 && len(out) < maxAgentTree; depth++ {
			var next []string
			for _, parent := range frontier {
				children, err := childrenOf(ctx, sc, parent)
				if err != nil {
					return err
				}
				for _, child := range children {
					if seen[child.run] || len(out) >= maxAgentTree {
						continue
					}
					seen[child.run] = true
					out = append(out, child.run)
					next = append(next, child.run)
				}
			}
			frontier = next
		}
		return nil
	})
	return out, err
}

// CancelAgentTree stops every live session agents started below rootRef, deepest first, as
// actor: the cascade of a cancel and of an emergency stop. A session that already ended, or
// that is not the root's own launcher's, is skipped; the first failure is returned after the
// others were tried.
func (m *Module) CancelAgentTree(ctx context.Context, tenant model.TenantID, rootRef, actor, actorKind string) ([]string, error) {
	tree, err := m.AgentTree(ctx, tenant, rootRef)
	if err != nil {
		return nil, err
	}
	root, err := m.loadRun(ctx, tenant, rootRef)
	if err != nil {
		return nil, err
	}
	var stopped []string
	var first error
	for i := len(tree) - 1; i >= 0; i-- {
		rec, err := m.loadRun(ctx, tenant, tree[i])
		// Only the root's own launcher's sessions: an agent starts no one else's.
		if err != nil || !activityRunState(rec.String(colState)) || !sameLauncher(root, rec) {
			continue
		}
		if _, err := m.stopRun(ctx, tenant, tree[i], actor, actorKind); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		stopped = append(stopped, tree[i])
	}
	return stopped, first
}

// agentKeepsOpen tells the idle policy that a session whose agent-started children are
// still at work is not idle: it waits for them, and their notices wake it.
func (m *Module) agentKeepsOpen(ctx context.Context, tenant model.TenantID, rec model.Record) (bool, error) {
	if m.Data == nil {
		return false, nil
	}
	var refs []string
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		children, err := childrenOf(ctx, sc, rec.String(colRunRef))
		for _, child := range children {
			if child.relation == AgentRelationChild {
				refs = append(refs, child.run)
			}
		}
		if err != nil || len(refs) == 0 {
			return err
		}
		runs, err := runsByRef(ctx, sc, refs)
		refs = refs[:0]
		for _, run := range runs {
			if activityRunState(run.String(colState)) && m.idlePeerActive(run) {
				refs = append(refs, run.String(colRunRef))
			}
		}
		return err
	})
	return len(refs) > 0, err
}

// AgentEvent is what a session's parent, or a session waiting on it, is told when the
// session's turn ends, when it waits for a person, and when it stops.
type AgentEvent struct {
	Event        string `json:"event"`
	ChildRunRef  string `json:"child_run_ref"`
	SID          string `json:"sid,omitempty"`
	Status       string `json:"status"`
	Summary      string `json:"summary,omitempty"`
	Branch       string `json:"branch,omitempty"`
	HeadSHA      string `json:"head_sha,omitempty"`
	ParentRunRef string `json:"parent_run_ref,omitempty"`
	Reason       string `json:"reason,omitempty"`
	At           string `json:"at"`
	// seq is the run's lifecycle position when the event was read: one transition is told
	// once, and the next one (a resumed session that stops again) is news.
	seq int64
	// turnKey is the stable identity of the settled turn for agentEventTurn (durable turn
	// id, driver turn id, or turn ordinal/activity stamp), so duplicate turn-end deliveries
	// deduplicate without keying on wall-clock time.
	turnKey string
}

// The events a session reports.
const (
	agentEventTurn      = "session.turn_completed"
	agentEventApproval  = "session.waiting_approval"
	agentEventCompleted = "session.completed"
	agentEventFailed    = "session.failed"
	agentEventCancelled = "session.cancelled"
)

// Terminal reports whether the event ends the session's work: a waiter on it stops waiting
// for anything but this.
func (e AgentEvent) Terminal() bool {
	return e.Event == agentEventCompleted || e.Event == agentEventFailed || e.Event == agentEventCancelled
}

// agentWaiters holds the calls waiting on a session (olivares_session_wait and a delegate
// that waits): an event goes to them instead of to the parent's queue.
var agentWaiters = struct {
	sync.Mutex
	by map[string][]chan AgentEvent
}{by: map[string][]chan AgentEvent{}}

// WatchAgentSession registers a waiter on runRef until the returned stop: its events arrive
// on the channel, newest last, and are not queued to the parent meanwhile.
func WatchAgentSession(tenant model.TenantID, runRef string) (<-chan AgentEvent, func()) {
	key := liveKey(tenant, runRef)
	ch := make(chan AgentEvent, 8)
	agentWaiters.Lock()
	agentWaiters.by[key] = append(agentWaiters.by[key], ch)
	agentWaiters.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			agentWaiters.Lock()
			defer agentWaiters.Unlock()
			list := agentWaiters.by[key]
			for i, c := range list {
				if c == ch {
					list = append(list[:i], list[i+1:]...)
					break
				}
			}
			if len(list) == 0 {
				delete(agentWaiters.by, key)
			} else {
				agentWaiters.by[key] = list
			}
		})
	}
}

// tellWaiters gives ev to the waiters on its session and reports whether any took it.
func tellWaiters(tenant model.TenantID, ev AgentEvent) bool {
	agentWaiters.Lock()
	defer agentWaiters.Unlock()
	list := agentWaiters.by[liveKey(tenant, ev.ChildRunRef)]
	for _, ch := range list {
		select {
		case ch <- ev:
		default:
		}
	}
	return len(list) > 0
}

// agentTurnEnded is the bridge's word that a turn of lr ended. It runs off the bridge.
func (m *Module) agentTurnEnded(lr *liveRun, turnKey string) {
	if lr == nil || lr.context == nil || m.Data == nil {
		return
	}
	tenant, runRef := lr.tenant, lr.runRef
	go m.agentReportWithTurn(context.WithoutCancel(lr.context), tenant, runRef, agentEventTurn, "", turnKey)
}

// agentAwaitsApproval is the approval wait's word that rec waits for a person.
func (m *Module) agentAwaitsApproval(tenant model.TenantID, rec model.Record) {
	if m.Data == nil || rec == nil {
		return
	}
	go m.agentReport(context.Background(), tenant, rec.String(colRunRef), agentEventApproval, "")
}

// agentRunSettled is finalize's word that rec ended: requested says a stop was asked for,
// reason why. A clean end is completed, a death failed, a requested stop canceled;
// the engine's own shutdown and the idle policy tell nobody (the session is resumable and
// its last turn was already told). A requested stop also stops the sessions agents started
// below it, whoever asked (its launcher, an administrator, a policy, an emergency stop): they
// acted for a session that no longer runs.
func (m *Module) agentRunSettled(tenant model.TenantID, rec model.Record, requested bool, reason string) {
	if m.Data == nil || rec == nil || reason == engineStoppedReason || reason == idlePolicyReason {
		return
	}
	event := agentEventCompleted
	switch {
	case rec.String(colState) == stateFailed:
		event = agentEventFailed
	case requested:
		event = agentEventCancelled
	}
	runRef := rec.String(colRunRef)
	m.startRunFollowUp(func() {
		ctx := context.Background()
		m.agentReport(ctx, tenant, runRef, event, rec.String(colReason))
		if !requested {
			return
		}
		if _, err := m.CancelAgentTree(ctx, tenant, runRef, model.ActorSystem, model.ActorSystem); err != nil {
			m.warnf("sessions: a session's agent-started sessions were not all stopped", "run_ref", runRef, "err", redactErr(err))
		}
	})
}

// agentReport builds runRef's event and tells it: to the calls waiting on it, else to its
// parent's queue when the parent delegated it.
func (m *Module) agentReport(ctx context.Context, tenant model.TenantID, runRef, event, reason string) {
	m.agentReportWithTurn(ctx, tenant, runRef, event, reason, "")
}

func (m *Module) agentReportWithTurn(ctx context.Context, tenant model.TenantID, runRef, event, reason, turnKey string) {
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return
	}
	ev := AgentEvent{
		Event: event, ChildRunRef: runRef, SID: rec.String(colRunClaimSID), Status: m.deriveRunState(rec),
		Branch: rec.String(colRunWorktreeBranch), Reason: reason, At: m.now().UTC().Format(time.RFC3339Nano),
		seq: rec.Int(colLastEventSeq), turnKey: strings.TrimSpace(turnKey),
	}
	var lineage agentLineage
	var found bool
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) (err error) {
		lineage, found, err = lineageFor(ctx, sc, runRef)
		if err != nil {
			return err
		}
		if event == agentEventTurn && ev.turnKey == "" {
			if last, lerr := lastRunTurn(ctx, sc, runRef); lerr == nil && last != nil && last.Ordinal > 0 {
				ev.turnKey = "ordinal:" + strconv.FormatInt(last.Ordinal, 10)
			} else if act := strings.TrimSpace(rec.String(colLastActivityAt)); act != "" {
				ev.turnKey = "activity:" + act
			}
		}
		return nil
	}); err != nil {
		m.warnf("sessions: the lineage of a session could not be read", "run_ref", runRef, "err", redactErr(err))
		return
	}
	waited := agentWaitersOn(tenant, runRef)
	if !waited && (!found || lineage.relation != AgentRelationChild) {
		return
	}
	ev.ParentRunRef = lineage.parent
	ev.Summary = m.agentSummary(ctx, tenant, rec)
	ev.HeadSHA = m.agentHead(ctx, tenant, rec)
	if tellWaiters(tenant, ev) || !found || lineage.relation != AgentRelationChild {
		return
	}
	m.agentNotify(ctx, tenant, lineage, ev)
}

func agentWaitersOn(tenant model.TenantID, runRef string) bool {
	agentWaiters.Lock()
	defer agentWaiters.Unlock()
	return len(agentWaiters.by[liveKey(tenant, runRef)]) > 0
}

// agentSummary is the last answer of the session's tool, redacted as its transcript is,
// cut to agentNoticeMax: what the parent reads first.
func (m *Module) agentSummary(ctx context.Context, tenant model.TenantID, rec model.Record) string {
	out, err := m.runMessages(ctx, tenant, rec.String(colRunRef), messageQuery{assistant: true, desc: true, limit: 1, text: true})
	if err != nil || len(out.Items) == 0 {
		return ""
	}
	text := out.Items[len(out.Items)-1].Text
	if text == "" {
		text = out.Items[len(out.Items)-1].FirstLine
	}
	return clipUTF8(text, agentNoticeMax)
}

// clipUTF8 cuts s to at most n bytes at a rune boundary, marked when cut.
func clipUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := s[:n]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + "…"
}

// agentHead is the commit the session's work stands at: its own worktree branch, else the
// HEAD of its folder's own repository, read without running anything in the folder. Empty
// when it cannot be read.
func (m *Module) agentHead(ctx context.Context, tenant model.TenantID, rec model.Record) string {
	if rec.String(colRunWorktreeBranch) != "" {
		cmp, err := m.worktreeDiffRange(ctx, tenant, rec.String(colRunRef))
		if err != nil {
			return ""
		}
		defer cmp.ws.close()
		return cmp.head
	}
	dir := rec.String(colRunWorkspacePath)
	if dir == "" || !filepath.IsAbs(dir) {
		return ""
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".git"))
	if err != nil {
		return ""
	}
	defer root.Close()
	head, err := headCommit(root)
	if err != nil {
		return ""
	}
	return head
}

// agentNotify puts ev in the parent's queue, once per state, and lets the queue send it at
// once when the parent is idle. A parent that stopped keeps it queued: it goes when the
// parent resumes. A parent that cannot take messages (released, or bound to a work lease)
// is told nothing; the ledger keeps the event.
func (m *Module) agentNotify(ctx context.Context, tenant model.TenantID, lineage agentLineage, ev AgentEvent) {
	mark := ev.Event + ":" + strconv.FormatInt(ev.seq, 10)
	if ev.Event == agentEventTurn && ev.turnKey != "" {
		// Each turn carries its own stable turn identity (durable turn ID or ordinal),
		// never wall-clock ev.At, so duplicate turn-end deliveries deduplicate cleanly.
		mark += ":" + ev.turnKey
	}
	text, err := agentNoticeText(ev)
	if err != nil {
		return
	}
	queued := false
	err = m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runDelegationKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colDelegationRun, ev.ChildRunRef)}, Limit: 1})
		if err != nil || len(recs) == 0 {
			return err
		}
		row := recs[0]
		if row.String(colDelegationNoticed) == mark {
			return nil
		}
		row[colDelegationNoticed] = mark
		if _, err := repo.Update(ctx, row); err != nil {
			return err
		}
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		parent, err := findRunRec(ctx, runs, lineage.parent)
		if err != nil {
			return err
		}
		if parent.String(colState) == stateCleaned || runHasWorkBinding(parent) {
			return nil
		}
		if _, err := insertAgentQueued(ctx, sc, parent, "session:"+ev.SID, text, false); err != nil {
			return err
		}
		queued = true
		target, err := runAuditTarget(ctx, sc, lineage.parent)
		if err != nil {
			return err
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: "session:" + ev.SID, ActorKind: model.ActorAgent,
			Action: "sessions.run.agent_notice", TargetKind: runKind, TargetID: target,
			Meta: map[string]any{
				"run_ref": ev.ChildRunRef, "target_run_ref": lineage.parent, "event": ev.Event, "status": ev.Status,
				"launcher_user_id": parent.String(colRunLauncherUserID),
			},
		})
		return err
	})
	if err != nil {
		m.warnf("sessions: a session's parent could not be told of it", "run_ref", ev.ChildRunRef, "parent_run_ref", lineage.parent, "err", redactErr(err))
		return
	}
	if queued {
		m.drainRunQueue(ctx, tenant, lineage.parent)
	}
}

// agentNoticeText is the message a parent session receives: one line it can read and the
// event as JSON it can parse.
func agentNoticeText(ev AgentEvent) (string, error) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return "", err
	}
	what := map[string]string{
		agentEventTurn: "finished its turn", agentEventApproval: "waits for a person's approval",
		agentEventCompleted: "completed", agentEventFailed: "failed", agentEventCancelled: "was canceled",
	}[ev.Event]
	return "Olivares AI: the session " + ev.ChildRunRef + " that you delegated " + what +
		". Read it with olivares_session_read, answer it with olivares_session_send.\n<olivares_session_event>\n" +
		string(raw) + "\n</olivares_session_event>", nil
}

// insertAgentQueued puts text at the end of run's queue, or at its front, as queuedBy, within
// the queue's own bound.
func insertAgentQueued(ctx context.Context, sc store.Scope, run model.Record, queuedBy, text string, front bool) (model.Record, error) {
	if !queueText(text) {
		return nil, badRequest("a message needs some text, at most the size a direct send takes")
	}
	rows, err := queueRows(ctx, sc, run.String(colRunRef))
	if err != nil {
		return nil, err
	}
	if len(rows) >= maxQueuedMessages {
		return nil, conflictErr("the session's queue is full; it holds " + strconv.Itoa(maxQueuedMessages) + " messages")
	}
	pos := int64(1)
	switch {
	case front && len(rows) > 0:
		pos = rows[0].Int(colRunQueuePos) - 1
	case len(rows) > 0:
		pos = rows[len(rows)-1].Int(colRunQueuePos) + 1
	}
	row := model.Record{
		colRunQueueRun: run.String(colRunRef), colRunQueueBy: queuedBy,
		colRunQueueText: text, colRunQueuePos: pos,
	}
	if ws := run.String(colRunAuthzWorkspaceID); ws != "" {
		row[colRunAuthzWorkspaceID] = ws
	}
	repo, err := sc.Ext(runQueueKind)
	if err != nil {
		return nil, err
	}
	return repo.Create(ctx, row)
}

// agentLineageRefs is the lineage of the runs in recs, by run_ref, for a list.
func (m *Module) agentLineageRefs(ctx context.Context, tenant model.TenantID, recs []model.Record) map[string]agentLineage {
	refs := make([]string, 0, len(recs))
	for _, rec := range recs {
		refs = append(refs, rec.String(colRunRef))
	}
	var out map[string]agentLineage
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) (err error) {
		out, err = lineagesOf(ctx, sc, refs)
		return err
	}); err != nil {
		return map[string]agentLineage{}
	}
	return out
}

// AgentStartLimits is where the calling session stands against the start bounds: the depth
// a session it starts would have, and how many sessions it started are still live.
func (m *Module) AgentStartLimits(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal) (depth, live int, err error) {
	sender, err := m.agentSender(ctx, tenant, session, launcher)
	if err != nil {
		return 0, 0, err
	}
	depth = 1
	err = m.Data.View(ctx, tenant, func(sc store.Scope) error {
		own, found, err := lineageFor(ctx, sc, sender.String(colRunRef))
		if err != nil {
			return err
		}
		if found {
			depth = own.depth + 1
		}
		children, err := childrenOf(ctx, sc, sender.String(colRunRef))
		if err != nil {
			return err
		}
		refs := make([]string, 0, len(children))
		for _, child := range children {
			refs = append(refs, child.run)
		}
		runs, err := runsByRef(ctx, sc, refs)
		for _, run := range runs {
			if activityRunState(run.String(colState)) {
				live++
			}
		}
		return err
	})
	return depth, live, err
}

// AgentOriginCommit is the commit the calling session's folder repository last fetched for
// origin's branch (origin's default branch when branch is empty), for a worktree that starts
// from origin. Nothing is fetched and nothing in the folder runs: git reads the ref in the
// held folder, confined as every engine git is.
func (m *Module) AgentOriginCommit(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal, branch string) (string, error) {
	sender, err := m.agentSender(ctx, tenant, session, launcher)
	if err != nil {
		return "", err
	}
	if sender.String(colWorkspaceRef) == "" {
		return "", conflictErr("this session runs in no registered folder, so it has no repository to start from origin; name base_ref instead")
	}
	ws, err := m.resolveWorkspace(ctx, tenant, sender.String(colWorkspaceRef))
	if err != nil {
		return "", err
	}
	defer ws.close()
	git, err := ws.heldGit(false)
	if err != nil {
		return "", err
	}
	ctx = git.in(ctx)
	ref := "refs/remotes/origin/HEAD"
	if branch != "" {
		if _, code, _, err := gitRun(ctx, ws.rootReal, "check-ref-format", "refs/remotes/origin/"+branch); err != nil {
			return "", err
		} else if code != 0 {
			return "", badRequest("git does not accept " + strconv.Quote(branch) + " as a branch name")
		}
		ref = "refs/remotes/origin/" + branch
	}
	out, code, stderr, err := gitRun(ctx, ws.rootReal, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	switch {
	case err != nil:
		return "", err
	case code == 1:
		return "", conflictErr("the folder's repository has no " + strings.TrimPrefix(ref, "refs/remotes/") + "; fetch it there first, or name base_ref")
	case code != 0:
		return "", conflictErr("git could not read " + strings.TrimPrefix(ref, "refs/remotes/") + ": " + gitMessage(stderr))
	}
	id := strings.TrimSpace(out)
	if !validGitObjectID(id) {
		return "", conflictErr("git did not name a commit for " + strings.TrimPrefix(ref, "refs/remotes/"))
	}
	return id, nil
}

// showLineage sets on what a reader of the run sees the session that started it, their
// relation and its depth (runDTO.ParentRunRef), read in the reader's own scope. A lineage
// that cannot be read shows none: the run itself still answers.
func (m *Module) showLineage(ctx context.Context, mc api.ModuleContext, rec model.Record, dto *runDTO) {
	if mc.Data == nil || dto == nil {
		return
	}
	_ = mc.Data.View(ctx, func(sc store.Scope) error {
		lineage, found, err := lineageFor(ctx, sc, rec.String(colRunRef))
		if err == nil && found {
			dto.ParentRunRef, dto.DelegationRelation, dto.DelegationDepth = lineage.parent, lineage.relation, lineage.depth
		}
		return nil
	})
}
