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
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The session tools reach a person's own sessions and nothing else (session_agent_reach.go),
// start sessions within bounds and tell the starter what they did (session_delegation.go).
// The fixture is peerOwnerFixture: Luis's sending session, Luis's second session and Ana's
// session, all live in one folder, Luis and Ana both Editors.

// people is the fixture's two people as their launcher principals.
func (x *peerOwnerFixture) people(t *testing.T) (luis, ana auth.Principal) {
	t.Helper()
	authr := auth.NewAuthenticator(x.f.h.st, nil)
	luis, err := authr.Authenticate(t.Context(), x.luis)
	if err != nil {
		t.Fatal(err)
	}
	if ana, err = authr.Authenticate(t.Context(), x.ana); err != nil {
		t.Fatal(err)
	}
	return luis, ana
}

func agentStatus(err error) int {
	status, _ := AgentStatusCode(err)
	return status
}

// agentAudit lists the audit events of one action.
func agentAudit(t *testing.T, st store.Store, tenant model.TenantID, action string) []model.AuditEvent {
	t.Helper()
	var out []model.AuditEvent
	ctx := context.Background()
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
			if ev.Action == action {
				out = append(out, ev)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestASessionListsItsLaunchersOwnSessionsAndNoOneElses(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, ana := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	page, err := m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{IncludeDelegated: true})
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, s := range page.Items {
		refs = append(refs, s.RunRef)
		if s.RunRef == x.f.run && !s.Self {
			t.Error("the calling session is not marked self")
		}
		if s.ConsolePath == "" || s.Tool == "" || s.Status == "" {
			t.Errorf("a listed session lacks what the tool promises: %+v", s)
		}
	}
	if !slices.Contains(refs, x.f.run) || !slices.Contains(refs, x.luisPeer) {
		t.Fatalf("Luis's own sessions are not listed: %v", refs)
	}
	if slices.Contains(refs, x.anaRun) {
		t.Fatalf("Ana's session is listed to Luis's session: %v", refs)
	}
	// Business oversight changes nothing for a session's own list: it is its launcher's.
	x.f.h.m.rt.SteerOthers = steerOthersLicensed
	page, err = m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{Query: x.anaRun})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("a search for Ana's run_ref under oversight = %+v, %v; want nothing", page.Items, err)
	}
	// One page at a time: a limit of one answers one session and a cursor to the rest.
	first, err := m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{Limit: 1})
	if err != nil || len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{Limit: 1, Cursor: first.Next})
	if err != nil || len(second.Items) != 1 || second.Items[0].RunRef == first.Items[0].RunRef {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	// The session runs for Luis: Ana's credential in its place reaches nothing.
	if _, err := m.AgentSessions(t.Context(), tenant, x.session, ana, AgentSessionFilter{}); agentStatus(err) != http.StatusForbidden {
		t.Fatalf("Luis's session run as Ana lists = %v, want 403", err)
	}
	// A credential of an older generation of the session reaches nothing either.
	stale := x.session
	stale.SessionFence++
	if _, err := m.AgentSessions(t.Context(), tenant, stale, luis, AgentSessionFilter{}); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("a stale generation lists = %v, want unauthenticated", err)
	}
	if _, err := m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{Status: "sleeping"}); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("an unknown status = %v, want 400", err)
	}
}

func TestASessionReadsAndMessagesItsLaunchersSessionsOnlyAndIsAudited(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, _ := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	for _, ref := range []string{x.luisPeer, x.luisSID} {
		s, err := m.AgentSession(t.Context(), tenant, x.session, luis, ref, false)
		if err != nil || s.RunRef != x.luisPeer {
			t.Fatalf("Luis's session reads his second session by %s = %+v, %v", ref, s, err)
		}
	}
	// Ana's session answers as one that is not there, by run_ref and by sid, with or
	// without oversight, for a read and for a send.
	for _, steer := range []func() error{nil, steerOthersLicensed} {
		x.f.h.m.rt.SteerOthers = steer
		for _, ref := range []string{x.anaRun, x.anaSID, "osn_" + model.NewID().String(), model.NewID().String()} {
			if _, err := m.AgentSession(t.Context(), tenant, x.session, luis, ref, false); agentStatus(err) != http.StatusNotFound {
				t.Errorf("a read of %s = %v, want the concealed 404", ref, err)
			}
			if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, ref, "hello", AgentSendQueue, false); agentStatus(err) != http.StatusNotFound {
				t.Errorf("a send to %s = %v, want the concealed 404", ref, err)
			}
		}
	}
	x.f.h.m.rt.SteerOthers = nil
	if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, x.f.run, "hello", AgentSendQueue, false); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("a session messaging itself = %v, want 400", err)
	}
	if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, x.luisPeer, "hello", AgentSendInbox, false); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("inbox through the direct send = %v, want 400", err)
	}
	if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, x.luisPeer, "   ", AgentSendQueue, false); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("an empty message = %v, want 400", err)
	}
	delivery, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, x.luisPeer, "please review the diff", AgentSendQueue, false)
	if err != nil || delivery.RunRef != x.luisPeer || delivery.Mode != AgentSendQueue {
		t.Fatalf("a send to Luis's second session = %+v, %v", delivery, err)
	}
	events := agentAudit(t, x.f.h.st, tenant, "sessions.run.agent_send")
	if len(events) != 1 {
		t.Fatalf("send audit events = %d, want 1", len(events))
	}
	// The ledger blinds metadata (its commitment holds the launcher and the target run_ref);
	// the actor and the target row are in the clear.
	target, err := m.loadRun(t.Context(), tenant, x.luisPeer)
	if err != nil {
		t.Fatal(err)
	}
	ev := events[0]
	if ev.Actor != "session:"+x.f.sid || ev.ActorKind != model.ActorAgent || ev.TargetID.String() != target.String(model.ColID) ||
		(!ev.MetaBlinded && (ev.Meta["target_run_ref"] != x.luisPeer || ev.Meta["launcher_user_id"] != luis.UserID.String())) {
		t.Fatalf("the send is not sealed as the session's act on its target: %+v", ev)
	}
}

func TestOwnSessionsIsTheDefaultPeerRuleAndNeverReachesAnotherPerson(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	companion, err := m.RuntimeCompanion(t.Context(), tenant, x.session)
	if err != nil {
		t.Fatal(err)
	}
	allowed := func(sid string) bool {
		t.Helper()
		ok, err := m.sessionPeerAllowed(t.Context(), tenant, x.session, companion, sid)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !allowed(x.luisSID) {
		t.Fatal("a session whose peers were never chosen does not reach its launcher's own session")
	}
	if allowed(x.anaSID) {
		t.Fatal("the default rule reaches another person's session")
	}
	// An empty list is a choice of none: it closes the default.
	if got := x.choose(x.luis, map[string]any{"peers": []string{}}); got.code != http.StatusOK {
		t.Fatalf("choose none = %d %s", got.code, got.raw)
	}
	if allowed(x.luisSID) {
		t.Fatal("a session whose launcher chose no peers still reaches his session")
	}
	if got := x.choose(x.luis, map[string]any{"peers_rule": "own-sessions"}); got.code != http.StatusOK {
		t.Fatalf("choose own-sessions = %d %s", got.code, got.raw)
	}
	if !allowed(x.luisSID) || allowed(x.anaSID) {
		t.Fatal("the own-sessions rule does not reach exactly the launcher's own sessions")
	}
	x.f.h.m.rt.SteerOthers = steerOthersLicensed
	if allowed(x.anaSID) {
		t.Fatal("oversight widened the own-sessions rule to another person's session")
	}
	if got := x.choose(x.luis, map[string]any{"peers_rule": "everyone"}); got.code != http.StatusBadRequest {
		t.Fatalf("an unknown rule = %d %s, want 400", got.code, got.raw)
	}
}

func TestAgentStartsAreBoundedInDepthAndLiveChildren(t *testing.T) {
	// The administrator's sessions: the fixture records the administrator as the launcher of
	// the sender and of every peer it starts.
	f, session, _ := newSessionPeersFixture(t, false)
	admin, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	m, tenant := f.h.m, f.tenant
	grant, err := m.AdmitAgentStart(t.Context(), tenant, session, admin)
	if err != nil || grant.Depth != 1 || grant.ParentRunRef != f.run || grant.Root != f.run || grant.Release == nil {
		t.Fatalf("a person's own session admits a start = %+v, %v", grant, err)
	}
	grant.Release()
	// Children up to the bound, each a live session of the same launcher.
	for i := 0; i < MaxDelegatedChildren; i++ {
		_, child := newSessionPeer(t, f, "", "")
		if err := m.RecordAgentStart(t.Context(), tenant, session, AgentStartGrant{ParentRunRef: f.run, ParentSID: f.sid, Root: f.run, Depth: 1}, child, AgentRelationChild); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.AdmitAgentStart(t.Context(), tenant, session, admin); agentStatus(err) != http.StatusTooManyRequests {
		t.Fatalf("a start beyond %d live children = %v, want 429", MaxDelegatedChildren, err)
	}
	if got := agentAudit(t, f.h.st, tenant, "sessions.run.agent_start"); len(got) != MaxDelegatedChildren || got[0].Actor != "session:"+f.sid {
		t.Fatalf("agent starts sealed = %d (%+v), want %d by the session", len(got), got, MaxDelegatedChildren)
	}
	depth, live, err := m.AgentStartLimits(t.Context(), tenant, session, admin)
	if err != nil || depth != 1 || live != MaxDelegatedChildren {
		t.Fatalf("start limits = depth %d, live %d, %v", depth, live, err)
	}

	y := newPeerOwnerFixture(t, false)
	luis, _ := y.people(t)
	// The sender itself was started by agents MaxDelegationDepth levels down.
	if err := y.f.h.m.RecordAgentStart(t.Context(), y.f.tenant, y.session, AgentStartGrant{ParentRunRef: y.luisPeer, Root: y.luisPeer, Depth: MaxDelegationDepth}, y.f.run, AgentRelationChild); err != nil {
		t.Fatal(err)
	}
	if _, err := y.f.h.m.AdmitAgentStart(t.Context(), y.f.tenant, y.session, luis); agentStatus(err) != http.StatusConflict {
		t.Fatalf("a start below depth %d = %v, want 409", MaxDelegationDepth, err)
	}
	if err := y.f.h.m.RecordAgentStart(t.Context(), y.f.tenant, y.session, AgentStartGrant{}, y.luisPeer, "cousin"); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("an unknown relation = %v, want 400", err)
	}
}

func TestADelegatedSessionWakesItsParentOnceAndAWaiterInstead(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	if err := m.RecordAgentStart(t.Context(), tenant, x.session, AgentStartGrant{ParentRunRef: x.f.run, ParentSID: x.f.sid, Root: x.f.run, Depth: 1}, x.luisPeer, AgentRelationChild); err != nil {
		t.Fatal(err)
	}
	// A waiter on the child takes its event; nothing is queued to the parent then.
	events, stop := WatchAgentSession(tenant, x.luisPeer)
	m.agentReport(t.Context(), tenant, x.luisPeer, agentEventTurn, "")
	select {
	case ev := <-events:
		if ev.ChildRunRef != x.luisPeer || ev.ParentRunRef != x.f.run || ev.SID != x.luisSID || ev.Event != agentEventTurn || ev.At == "" {
			t.Fatalf("the waiter's event = %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter heard nothing")
	}
	stop()
	if rows := parentQueue(t, m, tenant, x.f.run); len(rows) != 0 {
		t.Fatalf("an event a waiter took was also queued to the parent: %d rows", len(rows))
	}
	// The parent waits for a person, so its queue holds what it is sent.
	live, ok := m.rt.getLive(tenant, x.f.run)
	if !ok {
		t.Fatal("the parent has no live handle")
	}
	live.mu.Lock()
	live.pendingApprovals = append(live.pendingApprovals, &runApprovalWait{ref: "fixture", expiresAt: time.Now().Add(time.Hour)})
	live.mu.Unlock()
	m.agentReport(t.Context(), tenant, x.luisPeer, agentEventCompleted, "")
	m.agentReport(t.Context(), tenant, x.luisPeer, agentEventCompleted, "")
	rows := parentQueue(t, m, tenant, x.f.run)
	if len(rows) != 1 {
		t.Fatalf("the parent was told %d times, want once", len(rows))
	}
	text := rows[0].String(colRunQueueText)
	if rows[0].String(colRunQueueBy) != "session:"+x.luisSID || !strings.Contains(text, "<olivares_session_event>") ||
		!strings.Contains(text, `"child_run_ref":"`+x.luisPeer+`"`) || !strings.Contains(text, `"event":"`+agentEventCompleted+`"`) {
		t.Fatalf("the parent's notice = by %q: %s", rows[0].String(colRunQueueBy), text)
	}
	if got := agentAudit(t, x.f.h.st, tenant, "sessions.run.agent_notice"); len(got) != 1 || got[0].Actor != "session:"+x.luisSID {
		t.Fatalf("notice audit = %+v", got)
	}
	// The run shows its lineage to its reader, as the console reads it.
	child := x.f.h.do("GET", "/v1/m/sessions/runs/"+x.luisPeer, x.luis, tenantHdr(tenant))
	if child.code != http.StatusOK || child.body["parent_run_ref"] != x.f.run || child.body["delegation_depth"] != float64(1) || child.body["delegation_relation"] != AgentRelationChild {
		t.Fatalf("the child's run = %d %s; want its parent, relation and depth", child.code, child.raw)
	}
	parent := x.f.h.do("GET", "/v1/m/sessions/runs/"+x.f.run, x.luis, tenantHdr(tenant))
	if parent.code != http.StatusOK || parent.body["parent_run_ref"] != nil {
		t.Fatalf("a person's own session shows a parent: %d %s", parent.code, parent.raw)
	}
	// A sibling does not report back.
	y := newPeerOwnerFixture(t, false)
	if err := y.f.h.m.RecordAgentStart(t.Context(), y.f.tenant, y.session, AgentStartGrant{ParentRunRef: y.f.run, ParentSID: y.f.sid, Root: y.f.run, Depth: 1}, y.luisPeer, AgentRelationSibling); err != nil {
		t.Fatal(err)
	}
	y.f.h.m.agentReport(t.Context(), y.f.tenant, y.luisPeer, agentEventCompleted, "")
	if rows := parentQueue(t, y.f.h.m, y.f.tenant, y.f.run); len(rows) != 0 {
		t.Fatalf("a sibling reported back: %d rows", len(rows))
	}
}

func parentQueue(t *testing.T, m *Module, tenant model.TenantID, runRef string) []model.Record {
	t.Helper()
	var rows []model.Record
	if err := m.Data.View(context.Background(), tenant, func(sc store.Scope) (err error) {
		rows, err = queueRows(context.Background(), sc, runRef)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestACancelStopsTheAgentTreeOfTheRootsOwnLauncherOnly(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	for _, child := range []string{x.luisPeer, x.anaRun} {
		if err := m.RecordAgentStart(t.Context(), tenant, x.session, AgentStartGrant{ParentRunRef: x.f.run, ParentSID: x.f.sid, Root: x.f.run, Depth: 1}, child, AgentRelationChild); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := m.AgentTree(t.Context(), tenant, x.f.run)
	if err != nil || len(tree) != 2 {
		t.Fatalf("tree = %v, %v", tree, err)
	}
	stopped, err := m.CancelAgentTree(t.Context(), tenant, x.f.run, model.ActorSystem, model.ActorSystem)
	if err != nil || len(stopped) != 1 || stopped[0] != x.luisPeer {
		t.Fatalf("cascade stopped %v, %v; want Luis's session only", stopped, err)
	}
	if rec, err := m.loadRun(t.Context(), tenant, x.anaRun); err != nil || !activityRunState(rec.String(colState)) {
		t.Fatalf("Ana's session was stopped by Luis's tree: %v %v", rec.String(colState), err)
	}
}

func TestAgentNoticeTextCarriesTheEventAsJSON(t *testing.T) {
	text, err := agentNoticeText(AgentEvent{Event: agentEventFailed, ChildRunRef: "r1", Status: stateFailed, Summary: "boom", At: "2026-12-01T00:00:00Z"})
	if err != nil || !strings.Contains(text, "failed") || !strings.Contains(text, `"summary":"boom"`) || !strings.HasSuffix(text, "</olivares_session_event>") {
		t.Fatalf("notice = %q, %v", text, err)
	}
	if got := clipUTF8(strings.Repeat("€", 3), 5); got != "€…" {
		t.Fatalf("clip = %q", got)
	}
	if !(AgentEvent{Event: agentEventCancelled}).Terminal() || (AgentEvent{Event: agentEventTurn}).Terminal() {
		t.Fatal("terminal events")
	}
}

func TestADeletedSessionTakesItsLineageWithIt(t *testing.T) {
	fr := &fakeRunner{initSID: "sess-lineage-delete"}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	ctx := context.Background()
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, PermissionMode: "default", Isolation: IsolationNative,
		WorkspaceRef: registerTestWorkspace(t, m, tenant, t.TempDir()), Actor: "user:u1", ActorKind: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runDelegationKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			colDelegationRun: dto.RunRef, colDelegationParent: model.NewID().String(), colDelegationParentSID: "osn_" + model.NewID().String(),
			colDelegationRoot: model.NewID().String(), colDelegationDepth: int64(1), colDelegationRelation: AgentRelationChild,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.cleanupRun(ctx, tenant, dto.RunRef, "user:u1", "user"); err != nil {
		t.Fatal(err)
	}
	if err := m.deleteRun(ctx, tenant, dto.RunRef, "test", model.ActorSystem); err != nil {
		t.Fatal(err)
	}
	var found bool
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) (err error) {
		_, found, err = lineageFor(ctx, sc, dto.RunRef)
		return err
	}); err != nil || found {
		t.Fatalf("the deleted session's lineage remains: %v %v", found, err)
	}
}

func TestADelegatedSessionDeduplicatesRepeatedTurnNotifications(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	if err := m.RecordAgentStart(t.Context(), tenant, x.session, AgentStartGrant{ParentRunRef: x.f.run, ParentSID: x.f.sid, Root: x.f.run, Depth: 1}, x.luisPeer, AgentRelationChild); err != nil {
		t.Fatal(err)
	}
	live, ok := m.rt.getLive(tenant, x.f.run)
	if !ok {
		t.Fatal("the parent has no live handle")
	}
	live.mu.Lock()
	live.pendingApprovals = append(live.pendingApprovals, &runApprovalWait{ref: "fixture", expiresAt: time.Now().Add(time.Hour)})
	live.mu.Unlock()

	// Reporting the same turn twice (even at different timestamps) notifies the parent once.
	m.agentReportWithTurn(t.Context(), tenant, x.luisPeer, agentEventTurn, "", "turn-1")
	m.agentReportWithTurn(t.Context(), tenant, x.luisPeer, agentEventTurn, "", "turn-1")
	if rows := parentQueue(t, m, tenant, x.f.run); len(rows) != 1 {
		t.Fatalf("duplicate turn-1 notifications queued %d rows, want 1", len(rows))
	}
	// A distinct turn notifies the parent again.
	m.agentReportWithTurn(t.Context(), tenant, x.luisPeer, agentEventTurn, "", "turn-2")
	if rows := parentQueue(t, m, tenant, x.f.run); len(rows) != 2 {
		t.Fatalf("after distinct turn-2 queued %d rows, want 2", len(rows))
	}
}
