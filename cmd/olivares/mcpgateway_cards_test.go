// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// TestFileGatewayServesTheCardsItsFileDeclares: ui_templates in the gateway's file is the
// inventory of MCP App cards. A declared card reaches the client, one that is not declared
// never leaves the upstream, and one that asks for consent waits for a person's approval,
// given for one reader and one card.
func TestFileGatewayServesTheCardsItsFileDeclares(t *testing.T) {
	h := newHarness(t)
	_, approver := h.createApprover(t, "cards@bridge.test")
	reads := map[string]int{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Params struct {
				URI string `json:"uri"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		uri := req.Params.URI
		reads[uri]++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
			"contents": []any{map[string]any{"uri": uri, "mimeType": "text/html;profile=mcp-app", "text": "card " + uri}},
		}})
	}))
	defer upstream.Close()

	tokens, jwks := mintReviewTokens(t, mcpReviewResource, "resources:read", "agent:review", "agent:other")
	cfg := loadGatewayMCPConfig(t, `{"mcp":{"resource":"`+mcpReviewResource+`",
		"authorization_servers":["https://auth.review.example"],
		"issuer":"https://auth.review.example","issuer_jwks":`+string(jwks)+`,
		"tenant":"`+h.tenantA+`","upstream_url":"`+upstream.URL+`",
		"ui_templates":[{"uri":"ui://lab/order"},{"uri":"ui://lab/refund","require_consent":true}]}}`)
	rs, _, err := buildMCPResourceServer(&engine{
		store: h.st, approvalBridge: buildBridge(t, h, h.mintBoundToken(t, auth.RoleEditor)), log: discardLogger(),
	}, cfg, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	read := func(token, uri string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, mcpReviewResource, strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"`+uri+`"}}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		rs.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}

	if code, body := read(tokens[0], "ui://lab/order"); code != http.StatusOK || !strings.Contains(body, "card ui://lab/order") {
		t.Fatalf("declared card = %d %s, want it served", code, body)
	}
	if code, body := read(tokens[0], "ui://lab/other"); code != http.StatusForbidden || reads["ui://lab/other"] != 0 {
		t.Fatalf("card nobody declared = %d %s, upstream reads %d; want 403 and none", code, body, reads["ui://lab/other"])
	}

	// A card that asks for consent: refused, with one approval open that names the card.
	for range 2 {
		if code, body := read(tokens[0], "ui://lab/refund"); code != http.StatusForbidden || !strings.Contains(body, "consent") {
			t.Fatalf("card before the approval = %d %s, want 403 for the missing consent", code, body)
		}
	}
	var pending struct {
		Items []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"items"`
	}
	if code := h.reqInto("GET", "/v1/m/governance/approvals?action=mcp.tool.call", h.adminToken, h.tenantA, nil, &pending); code != http.StatusOK ||
		len(pending.Items) != 1 || !strings.Contains(pending.Items[0].Reason, "Show the MCP App card ui://lab/refund to agent:review") {
		t.Fatalf("approvals = %d %+v, want one that names the card and its reader", code, pending.Items)
	}
	if code, body := h.decide(t, approver, pending.Items[0].ID, "approve"); code != http.StatusOK {
		t.Fatalf("approve = %d %s", code, body)
	}
	if code, body := read(tokens[0], "ui://lab/refund"); code != http.StatusOK || !strings.Contains(body, "card ui://lab/refund") {
		t.Fatalf("card after the approval = %d %s, want it served", code, body)
	}
	if code, body := read(tokens[1], "ui://lab/refund"); code != http.StatusForbidden || reads["ui://lab/refund"] != 1 {
		t.Fatalf("another reader = %d %s, upstream reads %d; an approval is for one reader", code, body, reads["ui://lab/refund"])
	}
}

// TestFileGatewayRefusesACardThatIsNotOne: an entry that names no ui:// card, or names one
// twice, keeps the gateway from mounting.
func TestFileGatewayRefusesACardThatIsNotOne(t *testing.T) {
	_, jwks := mintReviewToken(t, mcpReviewResource, "resources:read")
	for name, cards := range map[string]string{
		"another scheme": `[{"uri":"https://lab.example/order"}]`,
		"twice":          `[{"uri":"ui://lab/order"},{"uri":"ui://lab/order","require_consent":true}]`,
	} {
		t.Run(name, func(t *testing.T) {
			cfg := loadGatewayMCPConfig(t, `{"mcp":{"resource":"`+mcpReviewResource+`","authorization_servers":["https://auth.review.example"],
				"issuer":"https://auth.review.example","issuer_jwks":`+string(jwks)+`,"ui_templates":`+cards+`}}`)
			if rs, _, err := buildMCPResourceServer(&engine{log: discardLogger()}, cfg, discardLogger()); err == nil || rs != nil {
				t.Fatalf("ui_templates %s mounted the gateway", cards)
			}
		})
	}
}
