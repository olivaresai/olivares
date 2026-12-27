// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/modules/governance"
)

// officialMCPServer is an MCP server as the official kit makes it: it answers in event streams and, without
// options, gives each client a session. Its tool asks the person which team is meant.
func officialMCPServer(options *mcpsdk.StreamableHTTPOptions) http.Handler {
	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "fixture", Version: "1"}, nil)
	mcpsdk.AddTool(server, &mcpsdk.Tool{Name: "search"}, func(ctx context.Context, req *mcpsdk.CallToolRequest, _ struct{}) (*mcpsdk.CallToolResult, any, error) {
		text := "the person says "
		if res, err := req.Session.Elicit(ctx, &mcpsdk.ElicitParams{Message: "Which team?"}); err != nil {
			text = "nobody answered: " + err.Error()
		} else {
			text += fmt.Sprint(res.Action, " ", res.Content["team"])
		}
		return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: text}}}, nil, nil
	})
	return mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return server }, options)
}

type bearerRoundTripper string

func (token bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(r)
}

// officialMCPClient connects the official client, with the newest revision or with the one named. person
// answers what a server asks.
func officialMCPClient(t *testing.T, url, token, revision string, person func(context.Context) (*mcpsdk.ElicitResult, error)) *mcpsdk.ClientSession {
	t.Helper()
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "desk", Version: "1"}, &mcpsdk.ClientOptions{
		ElicitationHandler: func(ctx context.Context, req *mcpsdk.ElicitRequest) (*mcpsdk.ElicitResult, error) {
			if req.Params.Message != "Which team?" {
				t.Errorf("the person is asked %q", req.Params.Message)
			}
			return person(ctx)
		}})
	session, err := client.Connect(t.Context(), &mcpsdk.StreamableClientTransport{
		Endpoint: url, HTTPClient: &http.Client{Transport: bearerRoundTripper(token)},
	}, &mcpsdk.ClientSessionOptions{ProtocolVersion: revision})
	if err != nil {
		t.Fatalf("the official client could not connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// callOfficialTool returns the text of one call.
func callOfficialTool(ctx context.Context, session *mcpsdk.ClientSession) (string, error) {
	res, err := session.CallTool(ctx, &mcpsdk.CallToolParams{Name: "search", Arguments: map[string]any{}})
	if err != nil {
		return "", err
	}
	if len(res.Content) != 1 {
		return "", fmt.Errorf("result %+v", res)
	}
	return res.Content[0].(*mcpsdk.TextContent).Text, nil
}

// officialGateway is the gateway of the configuration file in front of an official server.
func officialGateway(t *testing.T, eng *engine, tenant model.TenantID) (url, token string) {
	t.Helper()
	return gatewayInFrontOf(t, eng, tenant, officialMCPServer(nil))
}

func gatewayInFrontOf(t *testing.T, eng *engine, tenant model.TenantID, upstream http.Handler) (url, token string) {
	t.Helper()
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	token, jwks := mintReviewToken(t, mcpReviewResource, "tools:read")
	gateway := httptest.NewServer(buildReviewMCP(t, eng, jwks, server.URL, tenant.String()))
	t.Cleanup(gateway.Close)
	return gateway.URL, token
}

// settledStates waits until the ledger has want settled operations whose action begins with prefix, and
// counts them by action and state. An answer is settled a moment after the call that it lets go on.
func settledStates(t *testing.T, f *mcpLedgerFixture, prefix string, want int) map[string]int {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		states, total := map[string]int{}, 0
		for _, ev := range canonicalLedgerEventsFrom(t, f.store, f.tenant, 1) {
			if action, ok := strings.CutSuffix(ev.event.Action, ".settle"); ok && strings.HasPrefix(action, prefix) {
				states[fmt.Sprint(strings.TrimPrefix(action, prefix), " ", ev.meta["state"])]++
				total++
			}
		}
		if total >= want || time.Now().After(deadline) {
			return states
		}
	}
}

// TestFileGatewayUsesAServerOfTheOfficialKit: an official client works with an official server through the
// gateway of the configuration file as it works without one, with the revision it chooses. A server with
// sessions speaks 2025-11-25 at most: it asks the person in the middle of a call, and the ledger holds the
// question and its answer.
func TestFileGatewayUsesAServerOfTheOfficialKit(t *testing.T) {
	for name, tc := range map[string]struct {
		server                     *mcpsdk.StreamableHTTPOptions
		revision, negotiated, text string
		asked                      int64
		evidence                   map[string]int
	}{
		"the newest revision": {server: &mcpsdk.StreamableHTTPOptions{Stateless: true}, negotiated: "2026-07-28", text: "nobody answered: "},
		"the newest revision that a server with sessions has": {negotiated: "2025-11-25", text: "the person says accept platform", asked: 1,
			evidence: map[string]int{"question completed": 1, "answer completed": 1}},
		"2025-11-25": {revision: "2025-11-25", negotiated: "2025-11-25", text: "the person says accept platform", asked: 1,
			evidence: map[string]int{"question completed": 1, "answer completed": 1}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMCPLedgerFixture(t)
			url, token := gatewayInFrontOf(t, &engine{store: f.store, log: discardLogger()}, f.tenant, officialMCPServer(tc.server))
			var asked atomic.Int64
			session := officialMCPClient(t, url, token, tc.revision, func(context.Context) (*mcpsdk.ElicitResult, error) {
				asked.Add(1)
				return &mcpsdk.ElicitResult{Action: "accept", Content: map[string]any{"team": "platform"}}, nil
			})
			if got := session.InitializeResult().ProtocolVersion; got != tc.negotiated {
				t.Errorf("the client speaks %s, want %s", got, tc.negotiated)
			}
			tools, err := session.ListTools(t.Context(), nil)
			if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "search" {
				t.Fatalf("the tools of the server: %+v %v", tools, err)
			}
			text, err := callOfficialTool(t.Context(), session)
			if err != nil || !strings.HasPrefix(text, tc.text) || asked.Load() != tc.asked {
				t.Fatalf("the call says %q and the person was asked %d times, want %q and %d: %v", text, asked.Load(), tc.text, tc.asked, err)
			}
			if got := settledStates(t, f, "mcp.release.elicitation.", len(tc.evidence)); fmt.Sprint(got) != fmt.Sprint(tc.evidence) {
				t.Errorf("the ledger has %v, want %v", got, tc.evidence)
			}
			verifyMCPLedger(t, f)
		})
	}
}

// TestFileGatewaySendsALateAnswer: an answer takes the time of the MCP server, and of the person that the
// server may ask. The listener of the gateway cut the connection WriteTimeout after the request, 60 seconds
// in the product, and the answer was lost.
func TestFileGatewaySendsALateAnswer(t *testing.T) {
	const writeTimeout = 200 * time.Millisecond
	f := newMCPLedgerFixture(t)
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	server, err := api.New(api.Options{Store: f.store, Authenticator: auth.NewAuthenticator(f.store, nil), Authorizer: auth.NewAuthorizer(nil),
		Signer: signer, SetupToken: secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token")), Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		time.Sleep(3 * writeTimeout)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"late"}]}}`, request.ID)
	}))
	t.Cleanup(upstream.Close)
	token, jwks := mintReviewToken(t, mcpReviewResource, "tools:read")
	gateway, err := buildAgentGatewayServer(&engine{store: f.store, log: discardLogger(), api: server, gatewayConfig: &mcpgateway.Config{
		MCP: &mcpgateway.MCPConfig{Resource: mcpReviewResource, AuthorizationServers: []string{"https://auth.review.example"},
			Issuer: "https://auth.review.example", IssuerJWKS: jwks, Tenant: f.tenant.String(), UpstreamURL: upstream.URL,
			Tools: []mcpc.ToolPolicy{{Name: "search", RequiredScope: "tools:read"}}},
	}}, discardLogger())
	if err != nil || gateway == nil {
		t.Fatalf("the gateway: %v %v", gateway, err)
	}
	gateway.WriteTimeout = writeTimeout
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = gateway.Serve(listener) }()
	t.Cleanup(func() { _ = gateway.Close() })

	client := &http.Client{Transport: bearerRoundTripper(token)}
	res, err := client.Post("http://"+listener.Addr().String()+"/mcp", "application/json",
		strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"search","arguments":{}}}`))
	if err != nil {
		t.Fatalf("the answer was lost: %v", err)
	}
	defer res.Body.Close()
	if body, err := io.ReadAll(res.Body); err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"text":"late"`) {
		t.Fatalf("the answer is %d %s: %v", res.StatusCode, body, err)
	}
}

// pressedStop is the state of a kill switch that a test presses.
type pressedStop struct {
	stopped, unreadable atomic.Bool
}

func (s *pressedStop) KillSwitchState(context.Context, model.TenantID) (governance.StopState, error) {
	if s.unreadable.Load() {
		return governance.StopState{}, errors.New("the store is away")
	}
	return governance.StopState{EstateStopped: s.stopped.Load(), EstateStopID: "019ebc00-0000-7000-8000-000000000001"}, nil
}

// TestFileGatewayHoldsAnAnswerUnderAStop: the stop comes while the person thinks. Nothing the person says
// reaches the server, which hears that nobody answers and can end its call.
func TestFileGatewayHoldsAnAnswerUnderAStop(t *testing.T) {
	for name, tc := range map[string]struct {
		press    func(*pressedStop)
		state    string
		refusals int
	}{
		"a stop":                 {func(s *pressedStop) { s.stopped.Store(true) }, "blocked", 1},
		"a stop nobody can read": {func(s *pressedStop) { s.unreadable.Store(true) }, "not_sent", 0},
	} {
		t.Run(name, func(t *testing.T) {
			f, stop := newMCPLedgerFixture(t), &pressedStop{}
			url, token := officialGateway(t, &engine{store: f.store, log: discardLogger(),
				killSwitch: stop, stopDeny: newStopDenyRecorder(f.store, discardLogger())}, f.tenant)
			session := officialMCPClient(t, url, token, "2025-11-25", func(context.Context) (*mcpsdk.ElicitResult, error) {
				tc.press(stop)
				return &mcpsdk.ElicitResult{Action: "accept", Content: map[string]any{"team": "platform"}}, nil
			})
			text, err := callOfficialTool(t.Context(), session)
			if err != nil || !strings.HasPrefix(text, "nobody answered: ") || !strings.HasSuffix(text, "the request was canceled") {
				t.Fatalf("the call says %q: %v", text, err)
			}
			want := map[string]int{"question completed": 1, "answer " + tc.state: 1}
			if got := settledStates(t, f, "mcp.release.elicitation.", len(want)); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("the ledger has %v, want %v", got, want)
			}
			refusals := 0
			for _, ev := range mcpLedgerEventsFrom(t, f.store, f.tenant, 1) {
				if ev.Action == "security.killswitch.deny" {
					refusals++
				}
			}
			if refusals != tc.refusals {
				t.Errorf("the ledger has %d refusals of the stop, want %d", refusals, tc.refusals)
			}
		})
	}
}
