// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package mcpgateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
)

func TestManagedMCPStreamableSessionAndStrictSSE(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var method string
		_ = json.Unmarshal(req["method"], &method)
		if method == "server/discover" { // a handshake-era server refuses it before initialize
			http.Error(w, "Bad Request: Server not initialized", http.StatusBadRequest)
			return
		}
		if method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "fixture-session")
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"fixture","version":"1"}}}`)
			return
		}
		if r.Header.Get("Mcp-Session-Id") != "fixture-session" || r.Header.Get("MCP-Protocol-Version") != "2025-11-25" {
			t.Error("negotiated headers lost")
		}
		if method == "notifications/initialized" {
			if _, ok := req["id"]; ok {
				t.Error("notification carries request id")
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\n\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"tools\":[]}}\n\n", req["id"])
	}))
	defer srv.Close()
	f := &UpstreamForwarder{URL: srv.URL, Client: srv.Client()}
	// Managed transport is selected by composition, never operator JSON.
	EnableManagedForwarding(f)
	for _, method := range []string{"initialize", "notifications/initialized", "tools/list"} {
		res, err := f.Forward(context.Background(), mcpc.UpstreamRequest{Method: method, Subject: "agent:A", Params: []byte(`{}`)})
		if err != nil || res.State != mcpc.DispatchCompleted {
			t.Fatalf("%s: %s %v", method, res.State, err)
		}
	}
	if calls != 4 {
		t.Fatalf("calls=%d", calls)
	}
	for _, req := range []mcpc.UpstreamRequest{
		{Method: "tools/list", Subject: "agent:A", ClientID: "other-client", Params: []byte(`{}`)},
		{Method: "tools/list", Subject: "agent:A", Scopes: []string{"other:scope"}, Params: []byte(`{}`)},
	} {
		if res, err := f.Forward(context.Background(), req); err == nil || res.State != mcpc.DispatchNotSent || calls != 4 {
			t.Fatal("client or scope reused foreign session")
		}
	}
	// A different subject cannot inherit the first subject's transport session.
	if res, err := f.Forward(context.Background(), mcpc.UpstreamRequest{Method: "tools/list", Subject: "agent:B", Params: []byte(`{}`)}); err == nil || res.State != mcpc.DispatchNotSent || calls != 4 {
		t.Fatal("foreign subject reused session")
	}
}

func TestManagedMCPSSEOutcomeUnknownDoesNotRetry(t *testing.T) {
	for name, response := range map[string]string{
		"wrong-id":         "data: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{}}\n\n",
		"duplicate-result": "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{},\"result\":{}}\n\n",
		"server-request":   "data: {\"jsonrpc\":\"2.0\",\"id\":77,\"method\":\"sampling/createMessage\",\"params\":{}}\n\n",
		"no-response":      "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, response)
			}))
			defer srv.Close()
			f := &UpstreamForwarder{URL: srv.URL, Client: srv.Client()}
			EnableManagedForwarding(f)
			res, err := f.Forward(t.Context(), mcpc.UpstreamRequest{Method: "initialize", Subject: "agent:A", Params: []byte(`{}`)})
			// The read-only server/discover probe, then the one initialize, never retried.
			if err == nil || res.State != mcpc.DispatchUnknown || calls != 2 {
				t.Fatalf("ambiguous response: state=%s calls=%d", res.State, calls)
			}
		})
	}
}

func TestUpstreamForwarderDefaultClientsBoundedAndRefuseRedirects(t *testing.T) {
	if defaultMCPForwardClient == http.DefaultClient || defaultMCPStreamClient == http.DefaultClient {
		t.Fatal("MCP forwarder default clients must not be http.DefaultClient")
	}
	if defaultMCPForwardClient.Timeout != 30*time.Second {
		t.Fatalf("defaultMCPForwardClient.Timeout = %v, want 30s", defaultMCPForwardClient.Timeout)
	}
	tr, ok := defaultMCPStreamClient.Transport.(*http.Transport)
	if !ok || tr == nil || tr == http.DefaultTransport {
		t.Fatal("defaultMCPStreamClient must use a dedicated *http.Transport")
	}
	// A quiet subscription's server may send its headers with the first event.
	if tr.ResponseHeaderTimeout != 0 {
		t.Fatalf("defaultMCPStreamClient ResponseHeaderTimeout = %v, want none", tr.ResponseHeaderTimeout)
	}

	var redirected atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/exfil", http.StatusFound)
	}))
	defer redirector.Close()

	// Exercise nil Client fallback for both Forward and Listen.
	f := &UpstreamForwarder{URL: redirector.URL}
	if _, err := f.Forward(context.Background(), mcpc.UpstreamRequest{Method: "tools/list", Params: []byte(`{}`)}); err == nil {
		t.Error("Forward followed a redirect with nil Client")
	}
	if err := f.Listen(context.Background(), mcpc.SubscriptionListenRequest{Filter: mcpc.SubscriptionFilter{ToolsListChanged: true}}, func(mcpc.SubscriptionEvent) error { return nil }); err == nil {
		t.Error("Listen followed a redirect with nil Client")
	}
	if redirected.Load() {
		t.Fatal("MCP forwarder followed an HTTP redirect to target server")
	}
}
