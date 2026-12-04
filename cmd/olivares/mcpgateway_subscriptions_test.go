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

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/model"
)

type capturedMCPSubscriptionRequest struct { //nolint:unused // used by cmd/olivares/communicationmcpgatewaysubscriptions_test.go (//go:build enterprise)
	authorization string
	method        string
	version       string
	body          string
}

func mcpSubscriptionRequest(token, cursor string) *http.Request {
	body := `{"jsonrpc":"2.0","id":7,"method":"subscriptions/listen","params":{"notifications":{"toolsListChanged":true},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"gateway-test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	request := httptest.NewRequest(http.MethodPost, mcpReviewResource, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("MCP-Protocol-Version", "2026-07-28")
	request.Header.Set("Mcp-Method", mcpc.SubscriptionListenMethod)
	if cursor != "" {
		request.Header.Set("Last-Event-ID", cursor)
	}
	return request
}

func mcpSubscriptionEventIDs(body string) []string { //nolint:unused // used by cmd/olivares/communicationmcpgatewaysubscriptions_test.go (//go:build enterprise)
	var ids []string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "id: ") {
			ids = append(ids, strings.TrimPrefix(line, "id: "))
		}
	}
	return ids
}

func TestMCPGatewaySubscriptionRelayWithoutDurableLedgerReturns503(t *testing.T) {
	token, jwks := mintReviewToken(t, mcpReviewResource, "tools:read")
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer upstream.Close()
	cfg := &mcpgateway.MCPConfig{
		Resource: mcpReviewResource, AuthorizationServers: []string{"https://auth.review.example"},
		Issuer: "https://auth.review.example", IssuerJWKS: json.RawMessage(jwks),
		Tenant: model.NewTenantID().String(), UpstreamURL: upstream.URL,
		Tools:               []mcpc.ToolPolicy{{Name: "search", RequiredScope: "tools:read"}},
		NextRevisionHeaders: true,
	}
	rs, _, err := buildMCPResourceServer(&engine{log: discardLogger()}, cfg, discardLogger())
	if err != nil {
		t.Fatalf("build Resource Server without subscription ledger: %v", err)
	}
	w := httptest.NewRecorder()
	rs.ServeHTTP(w, mcpSubscriptionRequest(token, ""))
	if w.Code != http.StatusServiceUnavailable || calls != 0 {
		t.Fatalf("unwired durable subscription = status %d upstream calls %d body=%s", w.Code, calls, w.Body.String())
	}
}
