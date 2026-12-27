// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package mcpgateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
)

// officialServer is an MCP server built with the official Go kit, behind the gateway of the
// configuration file. By default that kit answers in event streams and keeps a session per client.
type officialServer struct {
	*UpstreamForwarder
	t        *testing.T
	handler  atomic.Pointer[mcpsdk.StreamableHTTPHandler]
	options  *mcpsdk.StreamableHTTPOptions
	requests atomic.Int64                                        // HTTP requests the server received
	calls    atomic.Int64                                        // times the tool ran
	inTool   func(context.Context)                               // runs inside the tool
	asks     func(context.Context, *mcpsdk.ServerSession) string // the tool answers with it, not with who called
	instead  func(http.ResponseWriter, *http.Request) bool       // answers a request in the server's place
}

func newOfficialServer(t *testing.T, options *mcpsdk.StreamableHTTPOptions) *officialServer {
	t.Helper()
	s := &officialServer{t: t, options: options}
	s.restart()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.UpstreamForwarder = &UpstreamForwarder{URL: srv.URL, Client: srv.Client()}
	return s
}

func (s *officialServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.requests.Add(1)
	if r.Header.Get("Mcp-Session-Id") != "" && r.Header.Get("MCP-Protocol-Version") != "2025-11-25" {
		s.t.Errorf("a request of a session names the protocol version %q", r.Header.Get("MCP-Protocol-Version"))
	}
	if s.CredProv != nil && r.Header.Get("Authorization") != "Bearer the-gateway-itself" {
		s.t.Errorf("a request without the credential of the gateway: %q", r.Header.Get("Authorization"))
	}
	if s.instead == nil || !s.instead(w, r) {
		s.handler.Load().ServeHTTP(w, r)
	}
}

// restart makes the server forget its sessions, as a restarted server does.
func (s *officialServer) restart() {
	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "fixture", Version: "1"}, nil)
	mcpsdk.AddTool(server, &mcpsdk.Tool{Name: "whoami"}, func(ctx context.Context, req *mcpsdk.CallToolRequest, _ struct{}) (*mcpsdk.CallToolResult, any, error) {
		s.calls.Add(1)
		if s.inTool != nil {
			s.inTool(ctx)
		}
		who := "nobody"
		if client := req.Session.InitializeParams(); client.ClientInfo != nil {
			who = client.ClientInfo.Name
			if client.Capabilities != nil && client.Capabilities.Elicitation != nil {
				who += ", can be asked"
			}
		}
		if s.asks != nil {
			who = s.asks(ctx, req.Session)
		}
		return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: who}}}, nil, nil
	})
	s.handler.Store(mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return server }, s.options))
}

// open is what an MCP client does first.
func (s *officialServer) open(t *testing.T, subject, name, capabilities string) {
	t.Helper()
	params := fmt.Sprintf(`{"protocolVersion":"2025-11-25","capabilities":%s,"clientInfo":{"name":%q,"version":"1"}}`, capabilities, name)
	for _, req := range []mcpc.UpstreamRequest{
		{Method: "initialize", Subject: subject, Params: []byte(params)},
		{Method: "notifications/initialized", Subject: subject},
	} {
		if res, err := s.Forward(t.Context(), req); err != nil || res.State != mcpc.DispatchCompleted {
			t.Fatalf("%s: %s %v", req.Method, res.State, err)
		}
	}
}

func whoami(subject string) mcpc.UpstreamRequest {
	return mcpc.UpstreamRequest{Method: "tools/call", Subject: subject, Params: []byte(`{"name":"whoami","arguments":{}}`)}
}

// answer calls the tool and returns its text.
func (s *officialServer) answer(ctx context.Context, req mcpc.UpstreamRequest) (string, error) {
	res, err := s.Forward(ctx, req)
	if err != nil {
		return "", fmt.Errorf("%s: %w", res.State, err)
	}
	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(res.Result, &result); err != nil || len(result.Content) != 1 {
		return "", fmt.Errorf("result %s: %v", res.Result, err)
	}
	return result.Content[0].Text, nil
}

func (s *officialServer) wants(t *testing.T, subject, want string) {
	t.Helper()
	if got, err := s.answer(t.Context(), whoami(subject)); err != nil || got != want {
		t.Fatalf("the call of %s reached the server as %q, want %q: %v", subject, got, want, err)
	}
}

func TestTheFileGatewayReadsAnAnswerSentAsAnEventStream(t *testing.T) {
	const answer = `{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}`
	for name, tc := range map[string]struct {
		stream string
		state  mcpc.DispatchState
	}{
		"the answer alone": {"event: message\ndata: " + answer + "\n\n", mcpc.DispatchCompleted},
		"the answer after a priming event, a comment and a notification": {"id: 1\nretry: 1000\ndata:\n\n: keep-alive\n\n" +
			`data: {"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":1,"progress":0.5}}` + "\n\nid: 2\ndata: " + answer + "\n\n", mcpc.DispatchCompleted},
		"the line ends of HTTP":       {"event: message\r\ndata: " + answer + "\r\n\r\n", mcpc.DispatchCompleted},
		"the answer to another call":  {"data: " + `{"jsonrpc":"2.0","id":7,"result":{"tools":[]}}` + "\n\n", mcpc.DispatchUnknown},
		"a stream without the answer": {"data: " + `{"jsonrpc":"2.0","method":"notifications/progress","params":{}}` + "\n\n", mcpc.DispatchUnknown},
		"an event that is not JSON":   {"data: later\n\n", mcpc.DispatchUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.stream)
			}))
			defer srv.Close()
			f := &UpstreamForwarder{URL: srv.URL, Client: srv.Client()}
			res, err := f.Forward(t.Context(), mcpc.UpstreamRequest{Method: "tools/list", Params: []byte(`{}`)})
			if res.State != tc.state || (err == nil) != (tc.state == mcpc.DispatchCompleted) {
				t.Fatalf("state %s, want %s: %v", res.State, tc.state, err)
			}
			if err == nil && string(res.Result) != `{"tools":[]}` {
				t.Fatalf("result %s", res.Result)
			}
		})
	}
}

// TestTheFileGatewayKeepsEachClientsUpstreamSession: the clients of the gateway never see the session
// their server opened, so the gateway sends it with their calls.
func TestTheFileGatewayKeepsEachClientsUpstreamSession(t *testing.T) {
	s := newOfficialServer(t, nil)
	s.open(t, "agent:A", "desk", `{"elicitation":{}}`)
	s.open(t, "agent:B", "phone", `{}`)
	s.wants(t, "agent:A", "desk, can be asked")
	s.wants(t, "agent:B", "phone")
	// A client that stayed connected while the gateway restarted opened its session elsewhere. Its
	// calls need one too, an operation of its own included, and nobody said that it can be asked.
	governed := whoami("agent:C")
	governed.OperationID = "op-1"
	if got, err := s.answer(t.Context(), governed); err != nil || got != "olivares-mcp-gateway" {
		t.Fatalf("the call of a client without a session reached the server as %q: %v", got, err)
	}
}

// TestTheFirstClientNeedNotOpenTheUpstreamSession: official kits refuse a request without a session in
// different words.
func TestTheFirstClientNeedNotOpenTheUpstreamSession(t *testing.T) {
	t.Run("a JSON-RPC error", func(t *testing.T) {
		newOfficialServer(t, nil).wants(t, "agent:A", "olivares-mcp-gateway")
	})
	t.Run("HTTP 400", func(t *testing.T) {
		s := newOfficialServer(t, nil)
		s.instead = func(w http.ResponseWriter, r *http.Request) bool {
			if r.Header.Get("Mcp-Method") == "initialize" || r.Header.Get("Mcp-Session-Id") != "" {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","error":{"code":-32000,"message":"Bad Request: Mcp-Session-Id header is required"},"id":null}`)
			return true
		}
		s.wants(t, "agent:A", "olivares-mcp-gateway")
	})
}

func TestTheCallsOfOneClientRunSideBySideInItsUpstreamSession(t *testing.T) {
	const calls = 4
	s := newOfficialServer(t, nil)
	var arrived atomic.Int64
	all := make(chan struct{})
	s.inTool = func(ctx context.Context) {
		if arrived.Add(1) == calls {
			close(all)
		}
		select {
		case <-all:
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			t.Error("a call waited for the one before it")
		}
	}
	s.open(t, "agent:A", "desk", `{}`)
	errs := make(chan error, calls)
	for range calls {
		go func() {
			got, err := s.answer(t.Context(), whoami("agent:A"))
			if err == nil && got != "desk" {
				err = fmt.Errorf("the call reached the server as %q", got)
			}
			errs <- err
		}()
	}
	for range calls {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

// onEachGateway runs a test on the gateway of the configuration file and on that of a managed server.
func onEachGateway(t *testing.T, test func(*testing.T, *officialServer)) {
	t.Run("the configuration file", func(t *testing.T) { test(t, newOfficialServer(t, nil)) })
	t.Run("a managed server", func(t *testing.T) {
		s := newOfficialServer(t, nil)
		EnableManagedForwarding(s.UpstreamForwarder)
		test(t, s)
	})
}

// TestALostUpstreamSessionOpensAgain: a server that restarted refuses the sessions it gave before.
func TestALostUpstreamSessionOpensAgain(t *testing.T) { onEachGateway(t, losesItsSessions) }

func losesItsSessions(t *testing.T, s *officialServer) {
	s.open(t, "agent:A", "desk", `{"elicitation":{}}`)
	s.restart()
	s.wants(t, "agent:A", "desk, can be asked")

	// An operation is sent once, whatever the answer: this one ends unknown and the next one works.
	s.restart()
	ran, governed := s.calls.Load(), whoami("agent:A")
	governed.OperationID = "op-1"
	if res, err := s.Forward(t.Context(), governed); err == nil || res.State != mcpc.DispatchUnknown || s.calls.Load() != ran {
		t.Fatalf("an operation that met a lost session: %s, ran %d times: %v", res.State, s.calls.Load()-ran, err)
	}
	governed.OperationID = "op-2"
	if got, err := s.answer(t.Context(), governed); err != nil || got != "desk, can be asked" {
		t.Fatalf("the operation after it reached the server as %q: %v", got, err)
	}

	// A server that cannot open a session yet is asked again by the next call.
	s.restart()
	s.instead = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Mcp-Method") != "initialize" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"starting"}}`)
		return true
	}
	if got, err := s.answer(t.Context(), whoami("agent:A")); err == nil {
		t.Fatalf("a call without a session reached the server as %q", got)
	}
	s.instead = nil
	s.wants(t, "agent:A", "desk, can be asked")
}

// TestAnUpstreamSessionThatIsNotLostStays: a server may refuse a request for what it asks, and it still
// knows its client.
func TestAnUpstreamSessionThatIsNotLostStays(t *testing.T) { onEachGateway(t, refusesARequest) }

func refusesARequest(t *testing.T, s *officialServer) {
	opened := 0
	s.instead = func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Mcp-Method") == "initialize" {
			opened++
		}
		return false
	}
	s.open(t, "agent:A", "desk", `{}`)
	unknown := mcpc.UpstreamRequest{Method: "tasks/get", Subject: "agent:A", Params: []byte(`{"taskId":"1"}`)}
	if res, err := s.Forward(t.Context(), unknown); err == nil || res.State != mcpc.DispatchUnknown {
		t.Fatalf("a method that this server does not have: %s %v", res.State, err)
	}
	s.wants(t, "agent:A", "desk")
	if opened != 1 {
		t.Fatalf("one client opened %d sessions", opened)
	}
}

// TestAServerWithoutSessionsSeesOnlyItsClientsRequests: Streamable HTTP makes sessions optional.
func TestAServerWithoutSessionsSeesOnlyItsClientsRequests(t *testing.T) {
	s := newOfficialServer(t, &mcpsdk.StreamableHTTPOptions{Stateless: true})
	s.open(t, "agent:A", "desk", `{}`)
	s.wants(t, "agent:A", "nobody")
	s.wants(t, "agent:B", "nobody")
	missing := mcpc.UpstreamRequest{Method: "tools/call", Subject: "agent:A", Params: []byte(`{"name":"missing","arguments":{}}`)}
	if res, err := s.Forward(t.Context(), missing); err == nil || res.State != mcpc.DispatchCompleted {
		t.Fatalf("a tool the server does not have: %s %v", res.State, err)
	}
	if got := s.requests.Load(); got != 5 {
		t.Fatalf("five requests of its clients became %d", got)
	}
}
