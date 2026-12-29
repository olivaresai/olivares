// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

func TestObserveAgentSessionDoesNotStealChildReportFromParent(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, _ := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	ctx := t.Context()

	// Delegate x.luisPeer as a child of x.f.run.
	grant, err := m.AdmitAgentStart(ctx, tenant, x.session, luis)
	if err != nil {
		t.Fatalf("AdmitAgentStart: %v", err)
	}
	if err := m.RecordAgentStart(ctx, tenant, x.session, grant, x.luisPeer, AgentRelationChild); err != nil {
		t.Fatalf("RecordAgentStart: %v", err)
	}
	if grant.Release != nil {
		grant.Release()
	}

	// Register a read-only observer (as /mcp/sessions session_wait does).
	obsCh, stopObs := ObserveAgentSession(tenant, x.luisPeer)
	defer stopObs()

	// Child session finishes a turn; both the read-only observer AND the parent session's
	// queue must receive the completion report (B5).
	m.agentReportWithTurn(ctx, tenant, x.luisPeer, agentEventTurn, "", "turn-b5-1")

	select {
	case ev := <-obsCh:
		if ev.ChildRunRef != x.luisPeer || ev.ParentRunRef != x.f.run || ev.Event != agentEventTurn {
			t.Fatalf("unexpected observer event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ObserveAgentSession event")
	}

	// Verify the parent session received the <olivares_session_event> notice in its queue/audit.
	audits := agentAuditText(t, x.f.h.st, tenant, "sessions.run.agent_notice")
	foundNotice := false
	for _, meta := range audits {
		if strings.Contains(meta, `"run_ref":"`+x.luisPeer+`"`) && strings.Contains(meta, `"target_run_ref":"`+x.f.run+`"`) {
			foundNotice = true
			break
		}
	}
	if !foundNotice {
		var queuedTexts []string
		_ = x.f.h.st.View(ctx, tenant, func(sc store.Scope) error {
			rows, qerr := queueRows(ctx, sc, x.f.run)
			for _, r := range rows {
				queuedTexts = append(queuedTexts, r.String(colRunQueueText))
			}
			return qerr
		})
		hasQueued := false
		for _, txt := range queuedTexts {
			if strings.Contains(txt, x.luisPeer) && strings.Contains(txt, "<olivares_session_event>") {
				hasQueued = true
				break
			}
		}
		if !hasQueued {
			t.Fatalf("read-only ObserveAgentSession suppressed parent session's child report (audits=%q queued=%v)", audits, queuedTexts)
		}
	}
}
