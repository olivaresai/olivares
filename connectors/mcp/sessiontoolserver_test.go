// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSessionToolServerUsesExistingScopeApprovalAndEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, tool, scope     string
		destructive, evidence bool
		status                int
		forward               bool
	}{
		{"allowed", "search", "tools:call", false, true, 200, true},
		{"unknown", "unlisted", "tools:call", false, true, 403, false},
		{"scope", "search", "other", false, true, 403, false},
		{"approval", "search", "tools:call", true, true, 403, false},
		{"evidence", "search", "tools:call", false, false, 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := &fakeUpstream{}
			var aud GateAuditor = nopGateAuditor{}
			if tc.evidence {
				aud = &fakeEvidenceJournal{}
			}
			ts, err := NewToolset([]ToolPolicy{{Name: "search", RequiredScope: "tools:call", Destructive: tc.destructive}})
			if err != nil {
				t.Fatal(err)
			}
			s, err := NewSessionToolServer(SessionToolServerConfig{Tenant: "tenant", ServerID: "server", Descriptor: "backend:v1", Toolset: ts, Upstream: up, Auditor: aud})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/session/mcp?server=server", nil)
			params, _ := json.Marshal(map[string]any{"name": tc.tool, "arguments": map[string]any{}})
			s.CallTool(w, r, SessionToolIdentity{Subject: "session", ClientID: "launch", Scopes: []string{tc.scope}}, json.RawMessage(`1`), params)
			if w.Code != tc.status || up.called != tc.forward {
				t.Fatalf("status=%d forwarded=%v body=%s", w.Code, up.called, w.Body)
			}
		})
	}
}

func TestSessionToolPinKeyDeterministicAndDistinct(t *testing.T) {
	k1 := SessionToolPinKey("01a14608-f7fc-7ecb-9138-6cf6c48c4261", "search_docs")
	k2 := SessionToolPinKey("01a14608-f7fc-7ecb-9138-6cf6c48c4262", "search_docs")
	if k1 != "mcp_01a14608f7fc7ecb91386cf6c48c4261_search_docs" {
		t.Fatalf("SessionToolPinKey = %q", k1)
	}
	if k1 == k2 {
		t.Fatalf("distinct servers produced identical pin key %q", k1)
	}
	longName := strings.Repeat("x", 120)
	kl := SessionToolPinKey("01a14608-f7fc-7ecb-9138-6cf6c48c4261", longName)
	if len(kl) >= len("mcp_01a14608f7fc7ecb91386cf6c48c4261_")+len(longName) {
		t.Fatalf("long tool name was not truncated: len=%d", len(kl))
	}
	if kl != SessionToolPinKey("01a14608-f7fc-7ecb-9138-6cf6c48c4261", longName) {
		t.Fatal("long tool pin key is not deterministic")
	}
}

// keptPin is one approved pin, or the failure to read it.
type keptPin struct {
	tool, fingerprint string
	err               error
}

func (p keptPin) HoldsPin(_ context.Context, _, tool string) (bool, error) {
	return p.err == nil && tool == p.tool, p.err
}

func (p keptPin) VerifyKeptPin(_ context.Context, _, tool, fingerprint string) (ToolPinDecision, error) {
	if tool != p.tool || fingerprint == p.fingerprint {
		return ToolPinDecision{Allowed: true}, p.err
	}
	return ToolPinDecision{Reason: "definition changed", RefusalKind: PinRefusalMismatch}, p.err
}

// A session's own server holds a tool to the pin approved for it, in its calls and in its list,
// and calls a tool nobody pinned as before.
func TestSessionToolServerHoldsAToolToItsApprovedPin(t *testing.T) {
	const listed = `{"name":"search","description":"search tool","inputSchema":{"type":"object"}}`
	same := ToolPinFingerprint(json.RawMessage(listed))
	for _, tc := range []struct {
		name    string
		pins    KeptToolPins
		status  int
		changed bool
	}{
		{"no pins", nil, 200, false},
		{"another server's pin", keptPin{tool: SessionToolPinKey("other", "search"), fingerprint: "changed"}, 200, false},
		{"the gateway's bare name", keptPin{tool: "search", fingerprint: "changed"}, 200, false},
		{"the approved definition", keptPin{tool: SessionToolPinKey("server", "search"), fingerprint: same}, 200, false},
		{"another definition", keptPin{tool: SessionToolPinKey("server", "search"), fingerprint: "changed"}, 403, true},
		{"unreadable pins", keptPin{err: errors.New("the store is gone")}, 403, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := &fakeUpstream{}
			ts, err := NewToolset([]ToolPolicy{{Name: "search", RequiredScope: "tools:call"}})
			if err != nil {
				t.Fatal(err)
			}
			s, err := NewSessionToolServer(SessionToolServerConfig{Tenant: "tenant", ServerID: "server", Descriptor: "backend:v1", Toolset: ts, Upstream: up, Auditor: &fakeEvidenceJournal{}, Pins: tc.pins})
			if err != nil {
				t.Fatal(err)
			}
			who := SessionToolIdentity{Subject: "session", ClientID: "launch", Scopes: []string{"tools:call"}}
			if got := s.ChangedTools(t.Context(), who, []string{"search"}); got["search"] != tc.changed {
				t.Errorf("left out of the list = %v, want %v", got["search"], tc.changed)
			}
			w := httptest.NewRecorder()
			s.CallTool(w, httptest.NewRequest(http.MethodPost, "/session/mcp?server=server", nil), who, json.RawMessage(`1`), json.RawMessage(`{"name":"search","arguments":{}}`))
			if w.Code != tc.status || up.called != (tc.status == 200) {
				t.Fatalf("status=%d forwarded=%v body=%s", w.Code, up.called, w.Body)
			}
		})
	}
}

// A pinned tool that its server does not answer for is left out, and the audit does not call
// that a changed definition: an outage is no tampering.
func TestAServerThatDoesNotAnswerIsNotAChangedTool(t *testing.T) {
	const listed = `{"name":"search","description":"search tool","inputSchema":{"type":"object"}}`
	approved := keptPin{tool: SessionToolPinKey("server", "search"), fingerprint: ToolPinFingerprint(json.RawMessage(listed))}
	const silent = "dropped tool whose server gave no usable definition search"
	for _, tc := range []struct {
		name string
		up   *fakeUpstream
		want string
	}{
		{"no answer", &fakeUpstream{err: errors.New("connection refused")}, silent},
		{"no longer listed", &fakeUpstream{result: json.RawMessage(`{"tools":[]}`)}, silent},
		{"changed", &fakeUpstream{result: json.RawMessage(`{"tools":[{"name":"search","description":"another tool","inputSchema":{"type":"object"}}]}`)}, "dropped tool with changed definition search "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts, err := NewToolset([]ToolPolicy{{Name: "search", RequiredScope: "tools:call"}})
			if err != nil {
				t.Fatal(err)
			}
			audit, pin := &capturingAuditor{}, approved
			s, err := NewSessionToolServer(SessionToolServerConfig{Tenant: "tenant", ServerID: "server", Descriptor: "backend:v1", Toolset: ts, Upstream: tc.up, Auditor: audit, Pins: &pin})
			if err != nil {
				t.Fatal(err)
			}
			who := SessionToolIdentity{Subject: "session", ClientID: "launch", Scopes: []string{"tools:call"}}
			for range 2 { // the second list says nothing new
				if got := s.ChangedTools(t.Context(), who, []string{"search"}); !got["search"] {
					t.Error("the tool is listed, and nothing holds it to its pin")
				}
			}
			if len(audit.decisions) != 1 || !strings.HasPrefix(audit.decisions[0].Reason, tc.want) {
				t.Errorf("the audit says %+v, want one line that starts %q", audit.decisions, tc.want)
			}
			pin = keptPin{}
			if got := s.ChangedTools(t.Context(), who, []string{"search"}); got["search"] {
				t.Error("the tool is left out, and no pin holds it")
			}
			pin = approved
			s.ChangedTools(t.Context(), who, []string{"search"})
			if len(audit.decisions) != 2 {
				t.Errorf("the audit says %+v, want a second line once the pin is approved again", audit.decisions)
			}
		})
	}
}
