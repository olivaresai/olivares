// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package mcpgateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
)

// TestASessionNeverReusesARequestID: a server routes its answers by request id and still holds the
// id of a call its client gave up on, so every request of one upstream session carries its own.
func TestASessionNeverReusesARequestID(t *testing.T) {
	seen := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "server/discover": // a handshake-era server refuses it before initialize
			http.Error(w, "Bad Request: Server not initialized", http.StatusBadRequest)
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "fixture-session")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"fixture","version":"1"}}}`, req.ID)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		default:
			if seen[string(req.ID)] {
				http.Error(w, "duplicate in-flight request ID", http.StatusBadRequest)
				return
			}
			seen[string(req.ID)] = true
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[]}}`, req.ID)
		}
	}))
	defer srv.Close()
	f := &UpstreamForwarder{URL: srv.URL, Client: srv.Client()}
	EnableManagedForwarding(f)
	for _, method := range []string{"initialize", "notifications/initialized", "tools/list", "tools/list", "tools/list"} {
		res, err := f.Forward(t.Context(), mcpc.UpstreamRequest{Method: method, Subject: "agent:A", Params: []byte(`{}`)})
		if err != nil || res.State != mcpc.DispatchCompleted {
			t.Fatalf("%s after the ids %v: %s %v", method, seen, res.State, err)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("three calls carried the ids %v", seen)
	}
}
