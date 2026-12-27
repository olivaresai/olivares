// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestParseACPMessageLinesCoalescesChunksSplitsOnToolsAndRedacts(t *testing.T) {
	const secret = "sk-acp-secret-value-987654"
	redact := newSecretRedactor([]SecretEnvRef{{Env: "DEPLOY_KEY", Secret: "deploy-key"}}, []EnvVar{{Name: "DEPLOY_KEY", Value: secret}})
	ts := "2026-12-07T15:53:58Z"
	lines := []acpMessageLine{
		{data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_1","update":{"sessionUpdate":"available_commands_update"}}}`), at: ts},
		{data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"RUN: echo ok"}}}}`), at: ts},
		{data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking privately"}}}}`), at: ts},
		{data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Running "}}}}`), at: ts},
		{data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"command..."}}}}`), at: ts},
		{data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_1","update":{"sessionUpdate":"tool_call_update","toolCallId":"call_1","status":"completed"}}}`), at: ts},
		{data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OPENCODE_COMPLETE: "}}}}`), at: ts},
		{data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"token="}}}}`), at: ts},
		{data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"` + secret + `"}}}}`), at: ts},
	}

	got := parseACPMessageLines(lines, redact)
	if len(got) != 3 {
		t.Fatalf("messages = %d (%+v), want 3 (user, pre-tool assistant, post-tool assistant)", len(got), got)
	}
	if got[0].role != messageRoleUser || got[0].text != "RUN: echo ok" {
		t.Errorf("msg[0] = %+v", got[0])
	}
	if got[1].role != messageRoleAssistant || got[1].text != "Running command..." {
		t.Errorf("msg[1] = %+v", got[1])
	}
	if got[2].role != messageRoleAssistant || !strings.Contains(got[2].text, "OPENCODE_COMPLETE:") || strings.Contains(got[2].text, secret) || !strings.Contains(got[2].text, "deploy-key") {
		t.Errorf("msg[2] = %+v (must contain reply and redact secret)", got[2])
	}
}

func TestAgentSummaryMessagesAndSearchWorkForLiveACPOpenCodeChild(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, _ := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant

	// Turn Luis's second session into a live OpenCode ACP child.
	x.started(t, x.luisPeer)
	setRunColumns(t, m, tenant, x.luisPeer, model.Record{colRunProfileDriver: providerDriverOpenCode})
	lr, ok := m.rt.getLive(tenant, x.luisPeer)
	if !ok || lr == nil || lr.ring == nil {
		t.Fatalf("expected live ring for %s", x.luisPeer)
	}
	now := time.Now().UTC()
	lr.ring.append(streamStdout, []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_oc","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"RUN: echo cross-tool-ok"}}}}`), now)
	lr.ring.append(streamStdout, []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_oc","update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}}}`), now)
	lr.ring.append(streamStdout, []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_oc","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OPENCODE_CHILD_"}}}}`), now)
	lr.ring.append(streamStdout, []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_oc","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"SUMMARY_OK"}}}}`), now)

	// 1. agentSummary returns the OpenCode child's final assistant reply (not empty).
	rec, err := m.loadRun(t.Context(), tenant, x.luisPeer)
	if err != nil {
		t.Fatal(err)
	}
	if sum := m.agentSummary(t.Context(), tenant, rec); sum != "OPENCODE_CHILD_SUMMARY_OK" {
		t.Fatalf("agentSummary(opencode) = %q, want %q", sum, "OPENCODE_CHILD_SUMMARY_OK")
	}

	// 2. AgentMessages returns both user and assistant messages for Luis's calling session.
	raw, err := m.AgentMessages(t.Context(), tenant, x.session, luis, x.luisPeer, 10, 0, 0)
	if err != nil {
		t.Fatalf("AgentMessages(opencode) = %v", err)
	}
	dto, ok := raw.(messagesDTO)
	if !ok {
		t.Fatalf("AgentMessages returned %T, want messagesDTO", raw)
	}
	if dto.Driver != providerDriverOpenCode || dto.Transcript != activityTranscriptRead || len(dto.Items) != 2 {
		t.Fatalf("AgentMessages dto = %+v, want driver=opencode transcript=read 2 items", dto)
	}
	if dto.Items[1].Role != messageRoleAssistant || dto.Items[1].Text != "OPENCODE_CHILD_SUMMARY_OK" {
		t.Fatalf("assistant item = %+v", dto.Items[1])
	}

	// 3. AgentSessions with InMessages=true matches text inside the OpenCode child.
	page, err := m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{
		Query: "OPENCODE_CHILD_SUMMARY_OK", InMessages: true, IncludeDelegated: true,
	})
	if err != nil {
		t.Fatalf("AgentSessions(InMessages) = %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].RunRef != x.luisPeer {
		t.Fatalf("InMessages search = %+v, want [%s]", page.Items, x.luisPeer)
	}

	// 4. Another person's session is still concealed (404).
	if _, err := m.AgentMessages(t.Context(), tenant, x.session, luis, x.anaRun, 10, 0, 0); agentStatus(err) != http.StatusNotFound {
		t.Fatalf("AgentMessages(ana) status = %d (%v), want 404", agentStatus(err), err)
	}
}

func TestAgentMessagesReportsPartialWhenLiveACPRingEvictedEarlierFrames(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, _ := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant

	x.started(t, x.luisPeer)
	setRunColumns(t, m, tenant, x.luisPeer, model.Record{colRunProfileDriver: providerDriverOpenCode})
	lr, ok := m.rt.getLive(tenant, x.luisPeer)
	if !ok || lr == nil {
		t.Fatalf("expected live run for %s", x.luisPeer)
	}
	// Bounded ring of 2 frames: appending 3 evicts seq 1 so reading from seq 1 sees gap=true.
	lr.ring = newOutputRing(2, 4096)
	now := time.Now().UTC()
	lr.ring.append(streamStdout, []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_oc","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"FIRST_EVICTED"}}}}`), now)
	lr.ring.append(streamStdout, []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_oc","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"SECOND_KEPT"}}}}`), now)
	lr.ring.append(streamStdout, []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_oc","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"THIRD_KEPT"}}}}`), now)

	raw, err := m.AgentMessages(t.Context(), tenant, x.session, luis, x.luisPeer, 10, 0, 0)
	if err != nil {
		t.Fatalf("AgentMessages(evicted ring) = %v", err)
	}
	dto, ok := raw.(messagesDTO)
	if !ok {
		t.Fatalf("AgentMessages returned %T, want messagesDTO", raw)
	}
	if dto.Driver != providerDriverOpenCode || dto.Transcript != activityTranscriptPartial {
		t.Fatalf("dto = %+v, want driver=opencode transcript=partial", dto)
	}
	if len(dto.Items) != 2 || dto.Items[0].Text != "SECOND_KEPT" || dto.Items[1].Text != "THIRD_KEPT" {
		t.Fatalf("retained items = %+v, want [SECOND_KEPT, THIRD_KEPT]", dto.Items)
	}
}
