// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The messages a person lines up while a session's tool is still working.
//
// The queue lives on the server, one row per message, so it survives a reload and shows
// on every device. When the turn ends the first message goes to the tool by itself, by
// the same input route a direct send uses; a session that stopped, hit a limit or waits
// for an approval keeps the queue and says which (queueHold). Steer sends one message at
// once into the running turn through the tool's own input: Olivares adds no steer of its
// own, and a tool that takes no input into a running turn offers none (queueCanSteer).
//
// Who may queue is who may message the session: the write permission on the run and the
// edition rule on steering a colleague's session (edition_steering.go). The row keeps who
// queued the message; the send itself is the engine's, after the turn.
const (
	// runQueueKind is one message waiting for a session's turn to end.
	runQueueKind model.Kind = "sessions.run_queue"
	// runQueueTable is the queue row's physical table.
	runQueueTable = "sessions_run_queue"
	// maxQueuedMessages bounds one session's queue.
	//
	// ponytail: a fixed 50, enough for a person's follow-ups and a hard stop for a script
	// that never stops queueing. Make it a setting if a real session needs more.
	maxQueuedMessages = 50
)

// sessions.run_queue columns. run_ref repeats the pin row's name, so dropRunRows clears
// the queue with the pins when a session is released or deleted.
const (
	colRunQueueRun  = "run_ref"
	colRunQueueBy   = "queued_by"
	colRunQueueText = "body"
	colRunQueuePos  = "position"
	// colRunQueueCommand and colRunQueueDigest are the command a message was queued
	// under (run_command.go), as a turn row keeps them; the turn the message becomes
	// carries them. colRunQueueLeft marks such a message once it left the queue, sent or
	// removed: the row stays as that command's receipt, so a retried queue post answers
	// it instead of queueing the message again.
	colRunQueueCommand     = "command_id"
	colRunQueueDigest      = "input_digest"
	colRunQueueLeft        = "left_at"
	colRunQueueAttachments = "attachment_ids"
)

// What keeps the first queued message from going (runQueueDTO.Hold). Empty means nothing
// does: it goes at once.
const (
	queueHoldTurn     = "turn"     // the tool is answering; the message goes when it stops
	queueHoldApproval = "approval" // the session waits for the person to approve something
	queueHoldStarting = "starting" // the launch is still starting (its worktree's setup); the message goes once it runs
	queueHoldLimit    = "limit"    // the account's limit ended the last turn
	queueHoldStopped  = "stopped"  // stopped, interrupted, failed or released
)

// registerRunQueueSchema declares the queue entity: the run it waits on, who queued it,
// the text, its place in the line, and the run's workspace lineage so a confined member
// keeps the same view of the run as of its queue.
func (m *Module) registerRunQueueSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  runQueueKind,
		Table: runQueueTable,
		Fields: []model.FieldSpec{
			{Name: colRunQueueRun, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRunRef},
			{Name: colRunQueueBy, Kind: model.KindText, Principal: pdeclActorRef},
			{Name: colRunQueueText, Kind: model.KindText, Principal: model.None("a message the person typed for the session's tool, sent as written and never resolved to an account: run_queue.go:104, run_queue.go:304")},
			{Name: colRunQueuePos, Kind: model.KindInt},
			{Name: colRunAuthzWorkspaceID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the core workspace id of the run's authorization lineage, never an account: runtime_schema.go:363, runtime_schema.go:403-401")},
			{Name: colRunQueueCommand, Kind: model.KindText, Nullable: true, Principal: model.None("opaque queue command identity: a one-way digest of the sender and the caller's command id, never an account: run_command.go:53, run_queue.go:598")},
			{Name: colRunQueueDigest, Kind: model.KindText, Nullable: true, Principal: model.None("a one-way digest of the command and its text, compared for equality only, never an account or content: run_command.go:58, run_queue.go:504")},
			{Name: colRunQueueLeft, Kind: model.KindTimestamp, Nullable: true},
			{Name: colRunQueueAttachments, Kind: model.KindText, Nullable: true, Principal: model.None("JSON list of run-scoped attachment references stored with this session, never an account: run_queue.go:108, run_attachment.go:365")},
		},
		Indexes: []model.IndexSpec{
			{Name: "sessions_run_queue_command_uniq", Columns: []string{model.ColTenantID, colRunQueueRun, colRunQueueCommand}, Unique: true},
		},
		WorkspaceLineage: model.WorkspaceLineageSpec{
			Column:   colRunAuthzWorkspaceID,
			Encoding: model.WorkspaceLineageID,
			Unset:    model.WorkspaceUnsetHidden,
		},
	})
}

// queuedMessageDTO is one message in the line. The list is in sending order.
type queuedMessageDTO struct {
	ID          string          `json:"id"`
	Text        string          `json:"text"`
	Attachments []attachmentRef `json:"attachments,omitempty"`
	QueuedBy    string          `json:"queued_by"`
	QueuedAt    string          `json:"queued_at"`
}

// runQueueDTO is a session's queue and what it waits for. CanSteer says whether this
// session's tool takes a message into a running turn; CanInterruptAndSend says whether
// a tool without mid-turn steer can interrupt its active turn and dispatch a queued
// message immediately; Hold is absent when the first message goes at once.
type runQueueDTO struct {
	RunRef              string                          `json:"run_ref"`
	Items               api.JSONArray[queuedMessageDTO] `json:"items"`
	Hold                string                          `json:"hold,omitempty"`
	CanSteer            bool                            `json:"can_steer"`
	CanInterruptAndSend bool                            `json:"can_interrupt_and_send,omitempty"`
	// Error says why the engine could not hand the first message to the session the last
	// time it tried; the message stays first, and steer sends it again. Absent otherwise.
	Error string `json:"error,omitempty"`
}

func encodeQueuedAttachments(refs []attachmentRef) string {
	if len(refs) == 0 {
		return ""
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodeQueuedAttachments(raw string) []attachmentRef {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var refs []attachmentRef
	if err := json.Unmarshal([]byte(raw), &refs); err == nil && len(refs) > 0 {
		out := make([]attachmentRef, 0, len(refs))
		for _, r := range refs {
			if r.ID != "" {
				out = append(out, r)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err == nil && len(ids) > 0 {
		out := make([]attachmentRef, 0, len(ids))
		for _, id := range ids {
			if id != "" {
				out = append(out, attachmentRef{ID: id, MediaType: "application/octet-stream"})
			}
		}
		return out
	}
	return nil
}

func queuedDTO(rec model.Record) queuedMessageDTO {
	return queuedMessageDTO{
		ID: rec.String(model.ColID), Text: rec.String(colRunQueueText),
		Attachments: decodeQueuedAttachments(rec.String(colRunQueueAttachments)),
		QueuedBy:    rec.String(colRunQueueBy), QueuedAt: rec.String(model.ColCreatedAt),
	}
}

func queuedDTOs(recs []model.Record) api.JSONArray[queuedMessageDTO] {
	out := make(api.JSONArray[queuedMessageDTO], 0, len(recs))
	for _, rec := range recs {
		out = append(out, queuedDTO(rec))
	}
	return out
}

// queueRows reads one session's queue in sending order: the messages that have not
// left it.
func queueRows(ctx context.Context, sc store.Scope, runRef string) ([]model.Record, error) {
	repo, err := sc.Ext(runQueueKind)
	if err != nil {
		return nil, err
	}
	recs, _, err := repo.List(ctx, model.Query{
		Filters: []model.Filter{eq(colRunQueueRun, runRef), {Column: colRunQueueLeft, Op: model.OpIsNull}},
		Sort:    []model.Sort{{Column: colRunQueuePos}},
		Limit:   maxQueuedMessages + 1,
	})
	return recs, err
}

// queueItem finds one message of the run's queue by id; absent is the concealed 404.
func queueItem(rows []model.Record, id string) (model.Record, error) {
	for _, rec := range rows {
		if rec.String(model.ColID) == id {
			return rec, nil
		}
	}
	return nil, &runErr{http.StatusNotFound, "that message is not in the queue"}
}

// queueCanSteer says whether the run's tool takes a message while its turn runs: Claude
// Code reads its stdin at any time, and the Codex app-server has turn/steer. ACP tools
// have no mid-turn steer and refuse a second turn (driver_grok.go), so they offer
// interrupt-and-send instead (queueCanInterruptAndSend).
func queueCanSteer(rec model.Record) bool {
	switch rec.String(colRunProfileDriver) {
	case "", providerDriverClaude:
		return Transport(rec.String(colTransport)) == TransportStreamJSON
	case providerDriverCodex:
		return true
	}
	return false
}

// queueCanInterruptAndSend reports whether a run whose tool has no native mid-turn steer
// can cleanly interrupt its active turn and immediately dispatch a queued message (all
// ACP drivers: Antigravity, OpenCode, Grok, Gemini, Cursor, and ACP Registry agents).
func queueCanInterruptAndSend(rec model.Record) bool {
	if queueCanSteer(rec) {
		return false
	}
	if Transport(rec.String(colTransport)) == TransportRemoteControl {
		return false
	}
	driver := rec.String(colRunProfileDriver)
	return driver != "" && driver != providerDriverClaude && driver != providerDriverCodex
}

func (lr *liveRun) signalTurnSettled() {
	lr.mu.Lock()
	if lr.turnSettledCh != nil {
		close(lr.turnSettledCh)
		lr.turnSettledCh = nil
	}
	lr.mu.Unlock()
}

func (lr *liveRun) waitDriverTurnSettled(ctx context.Context) error {
	for {
		lr.mu.Lock()
		if lr.stopRequested || lr.finalized || lr.launchFailed {
			lr.mu.Unlock()
			return conflictErr("session stopped before the interrupted turn finished")
		}
		if lr.session == nil || lr.session.ActiveTurn() == "" {
			lr.mu.Unlock()
			return nil
		}
		ch := lr.turnSettledCh
		if ch == nil {
			ch = make(chan struct{})
			lr.turnSettledCh = ch
		}
		lr.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// queueHold says why the first queued message has not gone, from the run row and its
// live handle: the same facts the run's own state reads. A limit whose reset has passed
// holds nothing.
func (m *Module) queueHold(rec model.Record) string {
	switch rec.String(colState) {
	case stateRunning:
	case stateWaitingApproval:
		return queueHoldApproval
	case statePending:
		return queueHoldStarting
	default:
		return queueHoldStopped
	}
	lr, ok := m.rt.getLive(model.TenantID(rec.String(model.ColTenantID)), rec.String(colRunRef))
	if !ok || lr.launchID.String() != rec.String(colRuntimeLaunchID) {
		return queueHoldStopped
	}
	if limit := storedRunLimit(rec); limit != nil && !m.limitLifted(limit) {
		return queueHoldLimit
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	switch {
	case lr.stopRequested || lr.finalized || lr.launchFailed || lr.turnInterrupted:
		return queueHoldStopped
	case len(lr.pendingApprovals) > 0:
		return queueHoldApproval
	case lr.workInFlightLocked(m.now(), m.rt.idleWindow):
		return queueHoldTurn
	}
	return ""
}

// limitLifted reports a limit whose own reset time is behind us.
//
// ponytail: nothing wakes the queue when a limit lifts; it goes on the next turn end, a
// resume, or the person's Send now. A timer that resumes at the reset belongs to the
// resume-at-reset work.
func (m *Module) limitLifted(l *runLimit) bool {
	at, err := time.Parse(time.RFC3339, l.ResetsAt)
	return err == nil && !at.After(m.now())
}

// queueState is what GET and the reorder answer: the queue and what it waits for.
func (m *Module) queueState(ctx context.Context, sc store.Scope, run model.Record) (runQueueDTO, error) {
	rows, err := queueRows(ctx, sc, run.String(colRunRef))
	if err != nil {
		return runQueueDTO{}, err
	}
	out := runQueueDTO{
		RunRef: run.String(colRunRef), Items: queuedDTOs(rows),
		Hold: m.queueHold(run), CanSteer: queueCanSteer(run),
		CanInterruptAndSend: queueCanInterruptAndSend(run),
	}
	if lr, ok := m.rt.getLive(model.TenantID(run.String(model.ColTenantID)), run.String(colRunRef)); ok {
		lr.mu.Lock()
		if len(rows) > 0 || lr.queueSendErr != "" {
			out.Error = lr.queueSendErr
		}
		lr.mu.Unlock()
	}
	return out, nil
}

// queuedDispatchDeniedError marks a permanent authorization revocation on a queued
// follow-up so dispatch cancels the item instead of restoring it to the queue.
type queuedDispatchDeniedError struct {
	msg string
}

func (e *queuedDispatchDeniedError) Error() string { return e.msg }

func (m *Module) rememberQueuedPrincipal(id string, ref auth.PrincipalRef) {
	if id == "" {
		return
	}
	m.rt.queuedAuthMu.Lock()
	if m.rt.queuedRefs == nil {
		m.rt.queuedRefs = make(map[string]auth.PrincipalRef)
	}
	m.rt.queuedRefs[id] = ref
	m.rt.queuedAuthMu.Unlock()
}

func (m *Module) lookupQueuedPrincipal(id string) (auth.PrincipalRef, bool) {
	if id == "" {
		return auth.PrincipalRef{}, false
	}
	m.rt.queuedAuthMu.Lock()
	ref, ok := m.rt.queuedRefs[id]
	m.rt.queuedAuthMu.Unlock()
	return ref, ok
}

func (m *Module) forgetQueuedPrincipal(id string) {
	if id == "" {
		return
	}
	m.rt.queuedAuthMu.Lock()
	delete(m.rt.queuedRefs, id)
	m.rt.queuedAuthMu.Unlock()
}

// errQueuedBeforeRestart is why a message whose person cannot be checked stays in the queue. Who
// queued a message is held in memory only (queuedRefs), so a restart of the server forgets it: that
// says nothing against the person, and the message is what they wrote.
var errQueuedBeforeRestart = conflictErr("the server restarted after this message was queued: it goes when the person who queued it resumes the session or writes to it")

// queuedPersonKnown says whether authorizeQueuedDispatch can ask for the person who queued row, or
// needs none.
func (m *Module) queuedPersonKnown(row model.Record) bool {
	if queuedByEngine(row.String(colRunQueueBy)) || !m.CommunicationAuthority.bound() {
		return true
	}
	_, known := m.lookupQueuedPrincipal(row.String(model.ColID))
	return known
}

// queuedByEngine reports a channel's wake pointer or a delegated session's notice: the engine wrote
// it, no person did.
func queuedByEngine(queuedBy string) bool {
	return strings.HasPrefix(queuedBy, "channel:") || strings.HasPrefix(queuedBy, "session:")
}

// adoptQueued lets the messages that p queued on the run before a restart of the server go again:
// p acts on the session now, so its credential is the one to check. authorizeQueuedDispatch still
// asks it before each send. Another person's messages wait for that person.
func (m *Module) adoptQueued(ctx context.Context, tenant model.TenantID, runRef string, p auth.Principal) {
	ref, ok := p.Ref()
	if !ok || m.Data == nil {
		return
	}
	var rows []model.Record
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) (err error) {
		rows, err = queueRows(ctx, sc, runRef)
		return err
	}); err != nil {
		m.warnf("sessions: the messages queued before a restart could not be read; they stay queued", "run_ref", runRef, "error", err)
		return
	}
	for _, row := range rows {
		id := row.String(model.ColID)
		if _, known := m.lookupQueuedPrincipal(id); !known && row.String(colRunQueueBy) == p.Actor() {
			m.rememberQueuedPrincipal(id, ref)
		}
	}
}

// cancelQueuedOfWhoLeft cancels, among rows, the messages that a restart left with nobody to check
// (errQueuedBeforeRestart) and whose person left the organization since: that person does not come
// back to let them go. A message of a person who still works there stays. The caller holds the queue
// lock and no transaction.
func (m *Module) cancelQueuedOfWhoLeft(ctx context.Context, tenant model.TenantID, rec model.Record, rows []model.Record) {
	if m.peopleWhoLeft == nil {
		return
	}
	waiting := map[model.ID][]model.Record{}
	for _, row := range rows {
		user, person := strings.CutPrefix(row.String(colRunQueueBy), "user:")
		if id, err := model.ParseID(user); person && err == nil && !m.queuedPersonKnown(row) {
			waiting[id] = append(waiting[id], row)
		}
	}
	if len(waiting) == 0 {
		return
	}
	runRef := rec.String(colRunRef)
	left, err := m.peopleWhoLeft(ctx, tenant, slices.Collect(maps.Keys(waiting)))
	if err != nil {
		m.warnf("sessions: who queued messages before a restart could not be read; they stay queued", "run_ref", runRef, "error", err)
		return
	}
	for id := range left {
		for _, row := range waiting[id] {
			if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
				_, err := claimQueued(ctx, sc, runRef, row.String(model.ColID), nil, m.now())
				return err
			}); err != nil {
				m.warnf("sessions: a queued message of a person who left could not be canceled", "run_ref", runRef, "error", err)
				continue
			}
			denied := &queuedDispatchDeniedError{msg: "queued message canceled: the person who queued it is no longer in this organization"}
			m.auditQueuedDispatchDenied(ctx, tenant, rec, row, denied)
			m.noteQueueSend(tenant, runRef, denied)
		}
	}
}

// authorizeQueuedDispatch re-verifies that the person who queued claimed still holds
// write permission on the session and its workspace immediately before engine-initiated
// dispatch. A proven revocation returns *queuedDispatchDeniedError so the item is
// canceled and audited instead of executed; a transient store/evidence error returns a
// regular error so the item stays queued for retry.
func (m *Module) authorizeQueuedDispatch(ctx context.Context, tenant model.TenantID, rec, claimed model.Record) error {
	if queuedByEngine(claimed.String(colRunQueueBy)) {
		return nil
	}
	if !m.CommunicationAuthority.bound() {
		return nil
	}
	ref, hasRef := m.lookupQueuedPrincipal(claimed.String(model.ColID))
	if !hasRef {
		return errQueuedBeforeRestart
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	current, err := m.CommunicationAuthority.resolver.ResolvePrincipalScope(resolveCtx, ref, tenant)
	if err != nil {
		if accessLost(err) || errors.Is(err, auth.ErrUnauthenticated) {
			return &queuedDispatchDeniedError{msg: "queued message canceled: queuing user no longer has write permission on this session"}
		}
		return err
	}
	resource := runResource(rec)
	admits := func(q auth.Request) bool {
		return m.WorkAuthorizer != nil && m.WorkAuthorizer.Authorize(ctx, q).Allow
	}
	if !admits(auth.Request{Principal: current, Tenant: tenant, Permission: permRunWrite, Resource: resource}) {
		return &queuedDispatchDeniedError{msg: "queued message canceled: write permission on this session was revoked"}
	}
	admin := func() bool {
		return admits(auth.Request{Principal: current, Tenant: tenant, Permission: permRunAdmin, Resource: resource})
	}
	if !m.reachesRun(rec, current, admin) {
		return &queuedDispatchDeniedError{msg: "queued message canceled: access to this session was revoked"}
	}
	if err := m.refuseAnotherPersonsRun(ctx, tenant, rec, current); err != nil {
		return &queuedDispatchDeniedError{msg: "queued message canceled: session runs on another person's login"}
	}
	if foreignSteering(runLauncher(rec), current) {
		if m.rt.SteerOthers == nil || m.rt.SteerOthers() != nil {
			return &queuedDispatchDeniedError{msg: "queued message canceled: steering another person's session is no longer permitted"}
		}
	}
	if wsRef := rec.String(colWorkspaceRef); wsRef != "" {
		wsRec, err := m.seenFolder(ctx, tenant, current, wsRef)
		if err != nil {
			if accessLost(err) || errors.Is(err, errFolderRefUnknown) {
				return &queuedDispatchDeniedError{msg: "queued message canceled: write permission on the session's workspace was revoked"}
			}
			return err
		}
		if wsRec.String(colWsState) == wsDisabled {
			return &queuedDispatchDeniedError{msg: "queued message canceled: the session's workspace is disabled"}
		}
		readOnly := storedPreset(rec) == PresetReadOnly
		node := auth.ResourceAttrs{Kind: "resource", ID: wsRec.String(model.ColID)}
		if err := m.folderLaunchRefusal(ctx, tenant, current, node, wsRec.String(colWsMountMode), readOnly, admits); err != nil {
			if accessLost(err) || errors.Is(err, errFolderReadOnly) {
				return &queuedDispatchDeniedError{msg: "queued message canceled: write permission on the session's workspace was revoked"}
			}
			return err
		}
	}
	return nil
}

func (m *Module) auditQueuedDispatchDenied(ctx context.Context, tenant model.TenantID, rec, claimed model.Record, denied *queuedDispatchDeniedError) {
	if m.Data == nil {
		return
	}
	auditCtx := context.WithoutCancel(ctx)
	targetID := model.ID(rec.String(model.ColID))
	if err := m.Data.Mutate(auditCtx, tenant, func(sc store.Scope) error {
		_, err := sc.Audit().Append(auditCtx, model.AuditDraft{
			Actor:      model.ActorSystem,
			ActorKind:  model.ActorSystem,
			Action:     "sessions.run.queue_dispatch_denied",
			TargetKind: runKind,
			TargetID:   targetID,
			Meta: map[string]any{
				"run_ref":   rec.String(colRunRef),
				"queue_id":  claimed.String(model.ColID),
				"queued_by": claimed.String(colRunQueueBy),
				"reason":    denied.msg,
			},
		})
		return err
	}); err != nil {
		m.warnf("sessions: queued message authorization denial could not be audited", "run_ref", rec.String(colRunRef), "error", err)
	}
}

// noteQueueSend keeps on the session's live handle why its queue's first message could not
// go (err), or clears that once one went (nil), so the queue says it (runQueueDTO.Error)
// instead of the message waiting in silence. The words are the engine's own sentence for a
// refusal it explains, and a plain one for anything else: a store's error text is not
// shown to the person.
func (m *Module) noteQueueSend(tenant model.TenantID, runRef string, err error) {
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return
	}
	reason := ""
	if err != nil {
		reason = "the server could not hand it to the session; send it again"
		var denied *queuedDispatchDeniedError
		var refusal *runErr
		switch {
		case errors.As(err, &denied):
			reason = denied.msg
		case errors.As(err, &refusal) && refusal.status < http.StatusInternalServerError:
			reason = refusal.msg
		}
	}
	lr.mu.Lock()
	lr.queueSendErr = reason
	lr.mu.Unlock()
}

// queueSnapshot is what a session's queue holds now, for the answer of a release that is
// about to discard it. A read that fails says so in the log and answers
// nothing: the release itself must not hang on it.
func (m *Module) queueSnapshot(ctx context.Context, tenant model.TenantID, runRef string) []queuedMessageDTO {
	if m.Data == nil {
		return nil
	}
	var out []queuedMessageDTO
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		rows, err := queueRows(ctx, sc, runRef)
		out = queuedDTOs(rows)
		return err
	})
	if err != nil {
		m.warnf("sessions: the queue of a session being released could not be read", "run_ref", runRef, "error", err)
		return nil
	}
	return out
}

// queueLockKey serializes the sends of one session's queue. It is taken before the run's
// own operation lock and never the other way round.
func queueLockKey(tenant model.TenantID, runRef string) string {
	return "queue|" + liveKey(tenant, runRef)
}

// claimQueued takes a message out of the queue before it is sent, so that no second send
// can pick it: the one with this id, or the first that is ready when id is empty (nil when
// the queue is empty, errQueuedBeforeRestart when none is ready; one that is not keeps its
// place). A message queued under a command stays as its receipt, marked as left.
func claimQueued(ctx context.Context, sc store.Scope, runRef, id string, ready func(model.Record) bool, now time.Time) (model.Record, error) {
	rows, err := queueRows(ctx, sc, runRef)
	if err != nil {
		return nil, err
	}
	var pick model.Record
	switch {
	case id != "":
		if pick, err = queueItem(rows, id); err != nil {
			return nil, err
		}
	case len(rows) == 0:
		return nil, nil
	default:
		first := slices.IndexFunc(rows, ready)
		if first < 0 {
			return nil, errQueuedBeforeRestart
		}
		pick = rows[first]
	}
	repo, err := sc.Ext(runQueueKind)
	if err != nil {
		return nil, err
	}
	if pick.String(colRunQueueCommand) != "" {
		pick[colRunQueueLeft] = model.NewTimestamp(now).String()
		if pick, err = repo.Update(ctx, pick); err != nil {
			return nil, err
		}
		return pick, pruneQueueReceipts(ctx, repo, runRef)
	}
	rowID, err := model.ParseID(pick.String(model.ColID))
	if err != nil {
		return nil, err
	}
	return pick, repo.Delete(ctx, rowID)
}

// maxQueueReceipts bounds the receipts one session keeps of messages that left its
// queue: a retry comes within the next few messages, not fifty sends later.
const maxQueueReceipts = maxQueuedMessages

// pruneQueueReceipts deletes a session's oldest receipts beyond maxQueueReceipts. A
// retry of a pruned one is refused by the turn row that still carries its command.
func pruneQueueReceipts(ctx context.Context, repo store.GenericRepo, runRef string) error {
	rows, _, err := repo.List(ctx, model.Query{
		Filters: []model.Filter{eq(colRunQueueRun, runRef), {Column: colRunQueueLeft, Op: model.OpNotNull}},
		Sort:    []model.Sort{{Column: colRunQueueLeft, Desc: true}},
		Limit:   maxQueueReceipts + 10,
	})
	if err != nil || len(rows) <= maxQueueReceipts {
		return err
	}
	for _, row := range rows[maxQueueReceipts:] {
		id, err := model.ParseID(row.String(model.ColID))
		if err != nil {
			return err
		}
		if err := repo.Delete(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// restoreQueued puts a claimed message back where it was, under its own id, when the send
// refused before any byte reached the tool.
func restoreQueued(ctx context.Context, sc store.Scope, claimed model.Record) error {
	repo, err := sc.Ext(runQueueKind)
	if err != nil {
		return err
	}
	if claimed.String(colRunQueueCommand) != "" {
		claimed[colRunQueueLeft] = nil
		_, err = repo.Update(ctx, claimed)
		return err
	}
	id, err := model.ParseID(claimed.String(model.ColID))
	if err != nil {
		return err
	}
	row := model.Record{
		colRunQueueRun: claimed.String(colRunQueueRun), colRunQueueBy: claimed.String(colRunQueueBy),
		colRunQueueText: claimed.String(colRunQueueText), colRunQueuePos: claimed.Int(colRunQueuePos),
	}
	if ws := claimed.String(colRunAuthzWorkspaceID); ws != "" {
		row[colRunAuthzWorkspaceID] = ws
	}
	if att := claimed.String(colRunQueueAttachments); att != "" {
		row[colRunQueueAttachments] = att
	}
	_, err = repo.CreateWithID(ctx, id, row)
	return err
}

func (m *Module) validateQueuedAttachments(tenant model.TenantID, runRef string, run model.Record, ids []string) ([]attachmentRef, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > maxTurnAttachments {
		return nil, badRequest(fmt.Sprintf("attach at most %d images to one message", maxTurnAttachments))
	}
	seen := make(map[string]bool, len(ids))
	refs := make([]attachmentRef, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			return nil, badRequest("an image is attached twice")
		}
		seen[id] = true
		ref, err := m.inspectAttachment(tenant, runRef, id)
		if err != nil {
			return nil, err
		}
		if ext, ok := attachmentExt[ref.MediaType]; ok && !m.supportsDocument("document."+ext) {
			if why := imageRefusal(run); why != "" {
				return nil, &runErr{http.StatusUnprocessableEntity, why}
			}
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

// sendQueued sends one queued message (the first when id is empty) to the session's tool
// through the same input a direct send uses, and reports whether the queue had one. The
// message leaves the queue before the send, so it goes once; a refusal before any byte
// crossed puts it back. A send whose outcome is unknown is not put back: it may have
// arrived, and a second copy would be worse than a missing one the error already names.
// The caller holds the queue lock.
//
// ponytail: the message is deleted before the write, so an engine crash between the two
// loses it (at most once); the child dies with the engine, so a copy kept for the dead
// session would only be sent again after a resume. Keep a sent mark if a queued message
// must survive an engine crash.
func (m *Module) sendQueued(ctx context.Context, tenant model.TenantID, runRef, id string, recheckAuthz bool) (bool, error) {
	var claimed model.Record
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) (err error) {
		claimed, err = claimQueued(ctx, sc, runRef, id, m.queuedPersonKnown, m.now())
		return err
	}); err != nil || claimed == nil {
		if err != nil {
			m.noteQueueSend(tenant, runRef, err)
		}
		return false, err
	}
	itemID := claimed.String(model.ColID)
	if recheckAuthz {
		rec, err := m.loadRun(ctx, tenant, runRef)
		if err == nil {
			err = m.authorizeQueuedDispatch(ctx, tenant, rec, claimed)
		}
		if err != nil {
			var denied *queuedDispatchDeniedError
			if errors.As(err, &denied) {
				m.forgetQueuedPrincipal(itemID)
				if rec != nil {
					m.auditQueuedDispatchDenied(ctx, tenant, rec, claimed, denied)
				}
				m.noteQueueSend(tenant, runRef, err)
				return true, err
			}
			restoreCtx := context.WithoutCancel(ctx)
			if rerr := m.Data.Mutate(restoreCtx, tenant, func(sc store.Scope) error { return restoreQueued(restoreCtx, sc, claimed) }); rerr != nil {
				m.warnf("sessions: a queued message refused by its session could not be put back", "run_ref", runRef, "error", rerr)
			}
			m.noteQueueSend(tenant, runRef, err)
			return true, err
		}
	}
	sendCtx := ctx
	if key := claimed.String(colRunQueueCommand); key != "" {
		// The turn this message becomes carries its command (insertRunTurn).
		sendCtx = withRunCommand(ctx, runCommand{key: key, digest: claimed.String(colRunQueueDigest)})
	}
	var (
		attempted bool
		err       error
	)
	refs := decodeQueuedAttachments(claimed.String(colRunQueueAttachments))
	if len(refs) == 0 {
		attempted, err = m.sendTextInputAttempt(sendCtx, tenant, runRef, claimed.String(colRunQueueText), true)
	} else {
		attIDs := make([]string, len(refs))
		for i, r := range refs {
			attIDs[i] = r.ID
		}
		var rec model.Record
		rec, err = m.loadRun(sendCtx, tenant, runRef)
		var text string
		if err == nil {
			text, err = m.expandDocumentMentions(sendCtx, tenant, rec, claimed.String(colRunQueueText))
		}
		var imageIDs []string
		if err == nil {
			imageIDs, text, err = m.documentAttachments(sendCtx, tenant, runRef, attIDs, text)
		}
		var images []turnImage
		if err == nil {
			images, err = m.loadTurnImages(tenant, runRef, imageIDs, len(text))
		}
		if err == nil {
			if len(images) == 0 {
				attempted, err = m.sendTextInputAttempt(sendCtx, tenant, runRef, text, false)
			} else {
				attempted, err = m.sendImageInputAttempt(sendCtx, tenant, runRef, text, images)
			}
		}
	}
	if err != nil && !attempted {
		restoreCtx := context.WithoutCancel(ctx)
		if rerr := m.Data.Mutate(restoreCtx, tenant, func(sc store.Scope) error { return restoreQueued(restoreCtx, sc, claimed) }); rerr != nil {
			m.warnf("sessions: a queued message refused by its session could not be put back", "run_ref", runRef, "error", rerr)
		}
	} else {
		m.forgetQueuedPrincipal(itemID)
	}
	m.noteQueueSend(tenant, runRef, err)
	return true, err
}

// drainRunQueue sends the first queued message when nothing holds it. It runs when a turn
// ends and when a message is queued, so a message queued just after the turn ended does
// not wait for a turn that will not come. Before dispatching any user-queued follow-up,
// sendQueued re-verifies that the queuing user still holds write permission on the
// session and its workspace; if revoked, the item is canceled and audited rather than
// executed.
func (m *Module) drainRunQueue(ctx context.Context, tenant model.TenantID, runRef string) {
	if ctx == nil || m.Data == nil {
		return
	}
	var rows []model.Record
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) (err error) {
		rows, err = queueRows(ctx, sc, runRef)
		return err
	}); err != nil || len(rows) == 0 {
		if err != nil {
			m.noteQueueSend(tenant, runRef, err)
		}
		return
	}
	release, err := m.rt.lockRunContext(ctx, queueLockKey(tenant, runRef))
	if err != nil {
		return
	}
	defer release()
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		m.noteQueueSend(tenant, runRef, err)
		return
	}
	if runHasWorkBinding(rec) || m.queueHold(rec) != "" {
		return
	}
	m.cancelQueuedOfWhoLeft(ctx, tenant, rec, rows)
	for i := 0; i <= maxQueuedMessages; i++ {
		found, err := m.sendQueued(ctx, tenant, runRef, "", true)
		if err == nil {
			return
		}
		m.warnf("sessions: a queued message was not sent", "run_ref", runRef, "error", err)
		var denied *queuedDispatchDeniedError
		if !found || !errors.As(err, &denied) {
			return
		}
	}
}

// queueLaunched is the launch's word that the session runs and takes input: the moment a
// message queued while the launch waited for its approval (the approved resume) or for its
// worktree's setup (the create) goes. No turn has ended to send it, and the page that
// queued it may be gone. The send runs off the launch, which may still hold the session's
// lock.
func (m *Module) queueLaunched(lr *liveRun) {
	if lr.context == nil || m.Data == nil {
		return
	}
	m.startRunFollowUp(func() {
		m.drainRunQueue(lr.context, lr.tenant, lr.runRef)
	})
}

// queueTurnEnded is the bridge's word that a turn ended. The send runs off the bridge:
// it writes to the child's stdin, and the answer to that arrives through the same loop.
// The folder as the turn left it is kept first (keepTurnLeft), before a queued message
// starts the next turn: that is what tells this session's changes from those made while
// it waited (run_ship_own.go). A queued message's own snapshot then reads only what
// changed since. The checkpoint's background pass starts after the send, so that
// snapshot does not wait behind the pass.
func (m *Module) queueTurnEnded(lr *liveRun) {
	if lr.context == nil {
		return
	}
	seq := lr.checkpoints.ended()
	// Take the turn's Left snapshot at the turn-end frame itself (not in a later
	// goroutine), closing the lag between the turn ending and the folder being read.
	m.keepTurnLeft(lr, seq)
	m.startRunFollowUp(func() {
		if m.Data != nil {
			m.drainRunQueue(lr.context, lr.tenant, lr.runRef)
		}
		m.warmCheckpoint(lr)
	})
}

// queueMutate runs fn in one transaction on the run the path names, after the checks
// every write to the queue shares: the edition rule on steering a colleague's session,
// a session that still takes messages, and one that the queue can serve.
func (m *Module) queueMutate(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, fn func(sc store.Scope, run model.Record) error) bool {
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("runtime not available"))
		return false
	}
	if m.refuseForeignSteering(w, r, mc) {
		return false
	}
	ref := chi.URLParam(r, "ref")
	err := mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		run, err := findRunRec(r.Context(), repo, ref)
		if err != nil {
			return err
		}
		switch {
		case run.String(colState) == stateCleaned:
			return conflictErr("a released session takes no messages")
		case runHasWorkBinding(run):
			return conflictErr("a session started by a work item takes messages through its work lease")
		}
		return fn(sc, run)
	})
	if err != nil {
		writeRunErr(w, r, err)
		return false
	}
	return true
}

// queueText is a message the queue may hold: some text, valid and within the bound a
// direct send has.
func queueText(text string) bool {
	return strings.TrimSpace(text) != "" && boundedText(text, 1, maxWorkTextInputBytes)
}

type queueAddRequest struct {
	Text        string   `json:"text"`
	Attachments []string `json:"attachments,omitempty"`
	// CommandID names this queue post, so a retry queues and sends the message once
	// and answers the first receipt (run_command.go). Absent, every post is a new message.
	CommandID string `json:"command_id,omitempty"`
}

type queueEditRequest struct {
	Text        string    `json:"text"`
	Attachments *[]string `json:"attachments,omitempty"`
}

// queueCommandInput is what a queue command's digest covers: its text and any attached
// file ids, apart from any input of the session's own input route.
func queueCommandInput(text string, attachments []string) []byte {
	if len(attachments) == 0 {
		return []byte("queue\x00" + text)
	}
	return []byte("queue\x00" + text + "\x00" + strings.Join(attachments, "\x00"))
}

// errQueueCommandSent: a queue command whose receipt was pruned (maxQueueReceipts) is
// still on its turn; the retry is refused, never queued again.
var errQueueCommandSent = &runErr{http.StatusConflict, "command_id was already sent to this session"}

// queuedCommand finds the message this person queued on this session under the command,
// in the queue or left: the same text is that message (the retry's receipt), another
// text is errCommandReused, and so is an id this person already used for a direct input.
//
// The receipt is the message as it was first queued, not as it stands: an edit changes
// the text the message will send, never the answer to the post that queued it. The row
// keeps that first text as its digest, so the receipt's text is the retry's own, which
// the digest proves the first post had; its id, sender and time never change.
func queuedCommand(ctx context.Context, sc store.Scope, runRef string, c runCommand, text string) (model.Record, error) {
	repo, err := sc.Ext(runQueueKind)
	if err != nil {
		return nil, err
	}
	rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colRunQueueRun, runRef), eq(colRunQueueCommand, c.key)}, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		if rows[0].String(colRunQueueDigest) == c.digest {
			receipt := rows[0]
			receipt[colRunQueueText] = text
			return receipt, nil
		}
		return nil, errCommandReused
	}
	if err := c.unseen(ctx, sc, runRef); errors.Is(err, errCommandDuplicate) {
		return nil, errQueueCommandSent
	} else if err != nil {
		return nil, err
	}
	return nil, nil
}

type queueOrderRequest struct {
	IDs []string `json:"ids"`
}

// handleRunQueueGet answers the session's queue and what holds it.
func (m *Module) handleRunQueueGet(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("runtime not available"))
		return
	}
	var out runQueueDTO
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		run, err := findRunRec(r.Context(), repo, chi.URLParam(r, "ref"))
		if err != nil {
			return err
		}
		out, err = m.queueState(r.Context(), sc, run)
		return err
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRunQueueAdd puts a message at the end of the queue, then lets it go at once when
// the session is not busy.
func (m *Module) handleRunQueueAdd(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body queueAddRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if !queueText(body.Text) {
		writeJSON(w, http.StatusBadRequest, errorBody("a queued message needs some text"))
		return
	}
	commandID, ok := parseCommandID(body.CommandID)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorBody("command_id must be a UUID in its canonical lower-case form"))
		return
	}
	var command runCommand
	if commandID != "" {
		command = newRunCommand(mc.Principal.Actor(), commandID, queueCommandInput(body.Text, body.Attachments))
	}
	m.adoptQueued(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), mc.Principal) // before this one, so that they keep their order
	var created model.Record
	retried := false
	rememberedID := ""
	if !m.queueMutate(w, r, mc, func(sc store.Scope, run model.Record) error {
		if commandID != "" {
			prior, err := queuedCommand(r.Context(), sc, run.String(colRunRef), command, body.Text)
			if err != nil || prior != nil {
				created, retried = prior, prior != nil
				return err
			}
		}
		attRefs, err := m.validateQueuedAttachments(mc.Tenant, run.String(colRunRef), run, body.Attachments)
		if err != nil {
			return err
		}
		rows, err := queueRows(r.Context(), sc, run.String(colRunRef))
		if err != nil {
			return err
		}
		if len(rows) >= maxQueuedMessages {
			return conflictErr("the queue is full; send or remove a message first")
		}
		pos := int64(1)
		if len(rows) > 0 {
			pos = rows[len(rows)-1].Int(colRunQueuePos) + 1
		}
		row := model.Record{
			colRunQueueRun: run.String(colRunRef), colRunQueueBy: mc.Principal.Actor(),
			colRunQueueText: body.Text, colRunQueuePos: pos,
		}
		if ws := run.String(colRunAuthzWorkspaceID); ws != "" {
			row[colRunAuthzWorkspaceID] = ws
		}
		if encoded := encodeQueuedAttachments(attRefs); encoded != "" {
			row[colRunQueueAttachments] = encoded
		}
		if commandID != "" {
			row[colRunQueueCommand], row[colRunQueueDigest] = command.key, command.digest
		}
		repo, err := sc.Ext(runQueueKind)
		if err != nil {
			return err
		}
		created, err = repo.Create(r.Context(), row)
		if err == nil {
			if ref, ok := mc.Principal.Ref(); ok {
				id := created.String(model.ColID)
				m.rememberQueuedPrincipal(id, ref)
				rememberedID = id
			}
		}
		return err
	}) {
		if rememberedID != "" {
			m.forgetQueuedPrincipal(rememberedID)
		}
		return
	}
	// A retry answers the first receipt and does nothing else.
	writeJSON(w, http.StatusCreated, queuedDTO(created))
	if retried {
		return
	}
	// After the answer's data is fixed: a send that goes now is not part of the answer.
	m.drainRunQueue(context.WithoutCancel(r.Context()), mc.Tenant, chi.URLParam(r, "ref"))
}

// handleRunQueueEdit changes the text of one queued message.
func (m *Module) handleRunQueueEdit(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body queueEditRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if !queueText(body.Text) {
		writeJSON(w, http.StatusBadRequest, errorBody("a queued message needs some text"))
		return
	}
	var updated model.Record
	rememberedID := ""
	var prevRef auth.PrincipalRef
	hadPrev := false
	if !m.queueMutate(w, r, mc, func(sc store.Scope, run model.Record) error {
		rows, err := queueRows(r.Context(), sc, run.String(colRunRef))
		if err != nil {
			return err
		}
		row, err := queueItem(rows, chi.URLParam(r, "id"))
		if err != nil {
			return err
		}
		if body.Attachments != nil {
			attRefs, err := m.validateQueuedAttachments(mc.Tenant, run.String(colRunRef), run, *body.Attachments)
			if err != nil {
				return err
			}
			if encoded := encodeQueuedAttachments(attRefs); encoded != "" {
				row[colRunQueueAttachments] = encoded
			} else {
				row[colRunQueueAttachments] = nil
			}
		}
		repo, err := sc.Ext(runQueueKind)
		if err != nil {
			return err
		}
		row[colRunQueueText] = body.Text
		updated, err = repo.Update(r.Context(), row)
		if err == nil {
			if ref, ok := mc.Principal.Ref(); ok {
				id := updated.String(model.ColID)
				prevRef, hadPrev = m.lookupQueuedPrincipal(id)
				m.rememberQueuedPrincipal(id, ref)
				rememberedID = id
			}
		}
		return err
	}) {
		if rememberedID != "" {
			if hadPrev {
				m.rememberQueuedPrincipal(rememberedID, prevRef)
			} else {
				m.forgetQueuedPrincipal(rememberedID)
			}
		}
		return
	}
	writeJSON(w, http.StatusOK, queuedDTO(updated))
}

// handleRunQueueOrder sets the sending order: the ids must be exactly the queue's own.
func (m *Module) handleRunQueueOrder(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body queueOrderRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	// Asked before the transaction: admission reads the store.
	canReadOutput := mc.Admits(r.Context(), permRunOutput, mc.Resource)
	var out runQueueDTO
	if !m.queueMutate(w, r, mc, func(sc store.Scope, run model.Record) error {
		rows, err := queueRows(r.Context(), sc, run.String(colRunRef))
		if err != nil {
			return err
		}
		if len(body.IDs) != len(rows) {
			return badRequest("the order must name every queued message once")
		}
		byID := make(map[string]model.Record, len(rows))
		for _, row := range rows {
			byID[row.String(model.ColID)] = row
		}
		repo, err := sc.Ext(runQueueKind)
		if err != nil {
			return err
		}
		ordered := make([]model.Record, 0, len(rows))
		for i, id := range body.IDs {
			row, ok := byID[id]
			if !ok {
				return badRequest("the order must name every queued message once")
			}
			delete(byID, id)
			if row.Int(colRunQueuePos) != int64(i+1) {
				row[colRunQueuePos] = int64(i + 1)
				if row, err = repo.Update(r.Context(), row); err != nil {
					return err
				}
			}
			ordered = append(ordered, row)
		}
		items := api.JSONArray[queuedMessageDTO]{}
		if canReadOutput && readsContent(run, mc.Principal) {
			items = queuedDTOs(ordered)
		}
		out = runQueueDTO{
			RunRef: run.String(colRunRef), Items: items,
			Hold: m.queueHold(run), CanSteer: queueCanSteer(run),
			CanInterruptAndSend: queueCanInterruptAndSend(run),
		}
		return nil
	}) {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRunQueueRemove takes one message out of the queue without sending it.
func (m *Module) handleRunQueueRemove(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	// Asked before the transaction: admission reads the store.
	canReadOutput := mc.Admits(r.Context(), permRunOutput, mc.Resource)
	var out runQueueDTO
	if !m.queueMutate(w, r, mc, func(sc store.Scope, run model.Record) error {
		if _, err := claimQueued(r.Context(), sc, run.String(colRunRef), chi.URLParam(r, "id"), nil, m.now()); err != nil {
			return err
		}
		m.forgetQueuedPrincipal(chi.URLParam(r, "id"))
		var err error
		out, err = m.queueState(r.Context(), sc, run)
		if err == nil && len(out.Items) == 0 {
			m.noteQueueSend(mc.Tenant, run.String(colRunRef), nil)
			out.Error = ""
		}
		if err == nil && (!canReadOutput || !readsContent(run, mc.Principal)) {
			out.Items = api.JSONArray[queuedMessageDTO]{}
		}
		return err
	}) {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRunQueueSteer sends one queued message now: into the running turn through the
// tool's own input when a turn runs, or as the next message when the session waits.
// When ?interrupt=1 is passed for a tool without native mid-turn steer (ACP drivers),
// it atomically interrupts the active turn, waits for it to settle, and dispatches the
// chosen queued message (with its attachments) immediately.
func (m *Module) handleRunQueueSteer(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	interruptParam := r.URL.Query().Get("interrupt")
	var interruptNow bool
	switch interruptParam {
	case "", "0", "false":
	case "1", "true":
		interruptNow = true
	default:
		writeJSON(w, http.StatusBadRequest, errorBody("interrupt must be 1 or true"))
		return
	}
	var run model.Record
	if !m.queueMutate(w, r, mc, func(_ store.Scope, rec model.Record) error {
		run = rec
		return nil
	}) {
		return
	}
	ref := chi.URLParam(r, "ref")
	msgID := chi.URLParam(r, "id")
	release, err := m.rt.lockRunContext(r.Context(), queueLockKey(mc.Tenant, ref))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	defer release()
	if fresh, lerr := m.loadRun(r.Context(), mc.Tenant, ref); lerr == nil {
		run = fresh
	}
	sendCtx := r.Context()
	if m.queueHold(run) == queueHoldTurn && !queueCanSteer(run) {
		if !interruptNow {
			writeJSON(w, http.StatusConflict, errorBody(toolDisplayName(run.String(colRunProfileDriver))+
				" cannot take a message into a running turn; it goes when the turn ends"))
			return
		}
		if !queueCanInterruptAndSend(run) {
			writeJSON(w, http.StatusConflict, errorBody(toolDisplayName(run.String(colRunProfileDriver))+
				" cannot interrupt and send a queued message"))
			return
		}
		// Verify the queued item exists before canceling the active turn.
		var existsErr error
		if err := m.Data.View(r.Context(), mc.Tenant, func(sc store.Scope) error {
			rows, err := queueRows(r.Context(), sc, ref)
			if err != nil {
				return err
			}
			_, err = queueItem(rows, msgID)
			return err
		}); err != nil {
			existsErr = err
		}
		if existsErr != nil {
			writeRunErr(w, r, existsErr)
			return
		}
		interruptCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), interruptTimeout)
		defer cancel()
		op := &interruptOperation{stage: "authorization"}
		interruptCtx = context.WithValue(interruptCtx, interruptOperationKey{}, op)
		if _, ierr := m.interruptRun(interruptCtx, mc.Tenant, ref, mc.Principal.Actor(), mc.Principal.ActorKind()); ierr != nil {
			var refusal *runErr
			// If the active turn ended between queueHold and interruptRun, continue straight to dispatch.
			if !errors.As(ierr, &refusal) || refusal.status != http.StatusConflict || !strings.Contains(refusal.msg, "no active provider turn") {
				m.writeInterruptError(interruptCtx, w, r, ref, op, ierr)
				return
			}
		}
		if lr, ok := m.rt.getLive(mc.Tenant, ref); ok {
			if werr := lr.waitDriverTurnSettled(interruptCtx); werr != nil {
				m.writeInterruptError(interruptCtx, w, r, ref, op, werr)
				return
			}
		}
		sendCtx = interruptCtx
	}
	found, err := m.sendQueued(sendCtx, mc.Tenant, ref, msgID, false)
	if err != nil {
		if !found {
			writeRunErr(w, r, err)
			return
		}
		writeRuntimeControlErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
}
