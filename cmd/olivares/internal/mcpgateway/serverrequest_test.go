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
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
)

type upstreamCredential string

func (c upstreamCredential) Credential(context.Context, string) (string, error) {
	return string(c), nil
}

// TestAServerAsksItsClientBeforeItAnswers: what an official server asks in the middle of a call reaches the
// client of that call, and the answer reaches the server in that client's session, with the credential of
// the gateway.
func TestAServerAsksItsClientBeforeItAnswers(t *testing.T) {
	elicit := func(ctx context.Context, session *mcpsdk.ServerSession) string {
		res, err := session.Elicit(ctx, &mcpsdk.ElicitParams{Message: "Your name?"})
		if err != nil {
			return err.Error()
		}
		return fmt.Sprint(res.Action, " ", res.Content)
	}
	ping := func(ctx context.Context, session *mcpsdk.ServerSession) string {
		return fmt.Sprint("the client is there: ", session.Ping(ctx, nil) == nil)
	}
	accept := json.RawMessage(`{"action":"accept","content":{"name":"Ada"}}`)
	for name, tc := range map[string]struct {
		asks    func(context.Context, *mcpsdk.ServerSession) string
		client  bool // the client can be asked
		result  json.RawMessage
		refusal *mcpc.StrictRPCError
		later   bool // a person answers; otherwise the answer comes before Ask returns
		asked   int
		want    string
	}{
		"the client answers":                             {asks: elicit, client: true, result: accept, later: true, asked: 1, want: "accept map[name:Ada]"},
		"the client refuses":                             {asks: elicit, client: true, refusal: &mcpc.StrictRPCError{Code: -1, Message: `no, "thanks"`}, later: true, asked: 1, want: `no, "thanks"`},
		"the gateway answers for the client":             {asks: elicit, client: true, result: json.RawMessage(`{"action":"decline"}`), asked: 1, want: "decline map[]"},
		"the client cannot be asked":                     {asks: elicit, want: "method not found"},
		"the server asks if its client is there":         {asks: ping, client: true, want: "the client is there: true"},
		"a client that cannot be asked is there as well": {asks: ping, want: "the client is there: true"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newOfficialServer(t, nil)
			s.CredProv = upstreamCredential("Bearer the-gateway-itself")
			s.asks = tc.asks
			s.open(t, "agent:A", "desk", `{"elicitation":{}}`)
			req, asked := whoami("agent:A"), 0
			var answered sync.WaitGroup
			if tc.client {
				req.Ask = func(ctx context.Context, q mcpc.UpstreamQuestion) (withdraw func()) {
					asked++
					if q.Method != "elicitation/create" || !strings.Contains(string(q.Params), `"message":"Your name?"`) {
						t.Errorf("the client is asked %s %s", q.Method, q.Params)
					}
					answer := func() {
						if state, err := q.Answer(ctx, tc.result, tc.refusal); state != mcpc.DispatchCompleted || err != nil {
							t.Errorf("the answer is %s: %v", state, err)
						}
					}
					if !tc.later {
						answer()
						return nil
					}
					answered.Go(answer)
					return func() { t.Error("an answered question was taken back") }
				}
			}
			got, err := s.answer(t.Context(), req)
			answered.Wait()
			if err != nil || got != tc.want && !strings.HasSuffix(got, ": "+tc.want) || asked != tc.asked {
				t.Fatalf("the tool answers %q after %d questions, want %q after %d: %v", got, asked, tc.want, tc.asked, err)
			}
		})
	}
}

// TestAServerTakesItsQuestionBack: the client hears that the question is over, once, and the call goes on.
func TestAServerTakesItsQuestionBack(t *testing.T) {
	s := newOfficialServer(t, nil)
	asked, over := make(chan struct{}), make(chan struct{})
	s.asks = func(ctx context.Context, session *mcpsdk.ServerSession) string {
		ctx, cancel := context.WithCancel(ctx)
		go func() {
			<-asked
			cancel()
		}()
		_, err := session.Elicit(ctx, &mcpsdk.ElicitParams{Message: "Your name?"})
		select {
		case <-over: // the official kit tells its client on the side
		case <-time.After(10 * time.Second):
			t.Error("the question of the client was not taken back")
		}
		return fmt.Sprint(err)
	}
	s.open(t, "agent:A", "desk", `{"elicitation":{}}`)
	req := whoami("agent:A")
	req.Ask = func(context.Context, mcpc.UpstreamQuestion) (withdraw func()) {
		close(asked)
		return func() { close(over) }
	}
	if got, err := s.answer(t.Context(), req); err != nil || got != context.Canceled.Error() {
		t.Fatalf("the tool answers %q: %v", got, err)
	}
}

// TestAQuestionHoldsNoOtherCallOfItsClient: a managed server takes the calls of one client one after the
// other, and a person may take minutes to answer.
func TestAQuestionHoldsNoOtherCallOfItsClient(t *testing.T) {
	answered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m serverMessage
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch m.Method {
		case "server/discover": // a server of revision 2025-11-25
			http.Error(w, "Bad Request: Server not initialized", http.StatusBadRequest)
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "session-of-the-client")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"fixture","version":"1"}}}`, m.ID)
		case "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"jsonrpc":"2.0","id":"q-1","method":"elicitation/create","params":{"message":"Your name?"}}`+"\n\n")
			_ = http.NewResponseController(w).Flush()
			select {
			case <-answered:
			case <-r.Context().Done():
			}
			_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[]}}\n\n", m.ID)
		case "tools/list":
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[]}}`, m.ID)
		case "": // the answer to the question
			if string(m.ID) != `"q-1"` || r.Header.Get("Mcp-Session-Id") != "session-of-the-client" || r.Header.Get("MCP-Protocol-Version") != "2025-11-25" {
				t.Errorf("the answer to %s came in the session %q, version %q", m.ID, r.Header.Get("Mcp-Session-Id"), r.Header.Get("MCP-Protocol-Version"))
			}
			close(answered)
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(srv.Close)
	f := &UpstreamForwarder{URL: srv.URL, Client: srv.Client()}
	EnableManagedForwarding(f)
	forward := func(req mcpc.UpstreamRequest) chan error {
		done := make(chan error, 1)
		req.Subject = "agent:A"
		go func() {
			_, err := f.Forward(t.Context(), req)
			done <- err
		}()
		return done
	}
	finishes := func(what string, done chan error) {
		t.Helper()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s waits for the person", what)
		}
	}
	finishes("initialize", forward(mcpc.UpstreamRequest{Method: "initialize", Params: []byte(`{}`)}))
	questions := make(chan mcpc.UpstreamQuestion, 1)
	call := forward(mcpc.UpstreamRequest{Method: "tools/call", Params: []byte(`{"name":"ask"}`),
		Ask: func(_ context.Context, q mcpc.UpstreamQuestion) (withdraw func()) {
			questions <- q
			return func() {}
		}})
	question := <-questions
	finishes("another call", forward(mcpc.UpstreamRequest{Method: "tools/list", Params: []byte(`{}`)}))
	if state, err := question.Answer(t.Context(), json.RawMessage(`{"action":"decline"}`), nil); state != mcpc.DispatchCompleted || err != nil {
		t.Fatalf("the answer is %s: %v", state, err)
	}
	finishes("the call that asked", call)
}

// scriptedServer writes the event stream that answers one POST. It has no network, so that in a synctest
// bubble the time of a call is exact.
type scriptedServer func(ctx context.Context, message serverMessage, stream io.Writer)

func (s scriptedServer) RoundTrip(r *http.Request) (*http.Response, error) {
	var message serverMessage
	if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
		return nil, err
	}
	reader, writer := io.Pipe()
	stop := context.AfterFunc(r.Context(), func() { _ = reader.CloseWithError(context.Cause(r.Context())) })
	go func() {
		s(r.Context(), message, writer)
		stop()
		_ = writer.Close()
	}()
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader, Request: r}, nil
}

// TestTheTimeOfAPersonIsNotTheTimeOfTheServer: the limit of a call counts what the server takes, and stands
// still while the server waits for an answer.
func TestTheTimeOfAPersonIsNotTheTimeOfTheServer(t *testing.T) {
	const limit = 30 * time.Second
	for name, tc := range map[string]struct {
		before, after time.Duration   // the server works before it asks, and after it was told
		people        []time.Duration // what each question takes to its answer
		state         mcpc.DispatchState
		took          time.Duration
	}{
		"nobody is asked":                            {before: 29 * time.Second, state: mcpc.DispatchCompleted, took: 29 * time.Second},
		"the server takes too long":                  {before: 31 * time.Second, state: mcpc.DispatchUnknown, took: limit},
		"a person takes ten minutes":                 {before: 10 * time.Second, people: []time.Duration{10 * time.Minute}, after: 19 * time.Second, state: mcpc.DispatchCompleted, took: 10*time.Minute + 29*time.Second},
		"two questions are open at a time":           {before: 10 * time.Second, people: []time.Duration{time.Minute, 10 * time.Minute}, after: 19 * time.Second, state: mcpc.DispatchCompleted, took: 10*time.Minute + 29*time.Second},
		"the server takes too long after the answer": {before: 10 * time.Second, people: []time.Duration{10 * time.Minute}, after: 21 * time.Second, state: mcpc.DispatchUnknown, took: 10*time.Minute + limit},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				told := make(chan struct{}, len(tc.people))
				f := &UpstreamForwarder{URL: "http://server.example/mcp", Client: &http.Client{Timeout: limit, Transport: scriptedServer(
					func(ctx context.Context, message serverMessage, stream io.Writer) {
						if message.Method == "" {
							told <- struct{}{}
							return
						}
						works := func(d time.Duration) bool { // false: the call ended before
							select {
							case <-time.After(d):
								return true
							case <-ctx.Done():
								return false
							}
						}
						if !works(tc.before) {
							return
						}
						for id := range tc.people {
							_, _ = fmt.Fprintf(stream, "data: {\"jsonrpc\":\"2.0\",\"id\":%d,\"method\":\"elicitation/create\",\"params\":{}}\n\n", id)
						}
						for range tc.people {
							<-told
						}
						if !works(tc.after) {
							return
						}
						_, _ = fmt.Fprintf(stream, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[]}}\n\n", message.ID)
					})}}
				req, asked := whoami("agent:A"), 0
				req.Ask = func(ctx context.Context, q mcpc.UpstreamQuestion) (withdraw func()) {
					thinks := tc.people[asked]
					asked++
					go func() {
						time.Sleep(thinks)
						if state, err := q.Answer(ctx, json.RawMessage(`{"action":"decline"}`), nil); state != mcpc.DispatchCompleted || err != nil {
							t.Errorf("the answer is %s: %v", state, err)
						}
					}()
					return func() {}
				}
				start := time.Now()
				res, err := f.Forward(t.Context(), req)
				if took := time.Since(start); res.State != tc.state || (err == nil) != (tc.state == mcpc.DispatchCompleted) || took != tc.took {
					t.Fatalf("the call is %s after %s, want %s after %s: %v", res.State, took, tc.state, tc.took, err)
				}
			})
		})
	}
}

// TestARequestOfAServerNeedsAnID: the gateway could not answer it, so the outcome of the call is unknown.
func TestARequestOfAServerNeedsAnID(t *testing.T) {
	for _, id := range []string{"null", "{}", "[1]", "true"} {
		f := &UpstreamForwarder{URL: "http://server.example/mcp", Client: &http.Client{Transport: scriptedServer(
			func(_ context.Context, message serverMessage, stream io.Writer) {
				_, _ = fmt.Fprintf(stream, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"method\":\"elicitation/create\",\"params\":{}}\n\n", id)
				_, _ = fmt.Fprintf(stream, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[]}}\n\n", message.ID)
			})}}
		req := whoami("agent:A")
		req.Ask = func(context.Context, mcpc.UpstreamQuestion) (withdraw func()) {
			t.Errorf("the client was asked a request with the id %s", id)
			return nil
		}
		if res, err := f.Forward(t.Context(), req); err == nil || res.State != mcpc.DispatchUnknown {
			t.Errorf("a request with the id %s: %s %v", id, res.State, err)
		}
	}
}
