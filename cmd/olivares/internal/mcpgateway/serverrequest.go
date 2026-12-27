// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package mcpgateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
)

// serverrequest.go takes what a server sends its client before it answers a call. Up to revision
// 2025-11-25 that includes requests: the server asks something in the event stream that answers the call,
// and waits for a POST with the answer.

// serverMessage is a request or a notification of a server.
type serverMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// serverRequests takes the messages of the server during one call.
type serverRequests struct {
	f       *UpstreamForwarder
	session *managedMCPSession // as the call names it
	trace   string
	ask     func(context.Context, mcpc.UpstreamQuestion) (withdraw func()) // nil: this client cannot be asked
	clock   *callClock
	open    map[string]func() // withdraws a question from the client, by its id at the server
}

// serve answers a message of the server, or asks its client. It never waits for a person.
func (s *serverRequests) serve(ctx context.Context, m serverMessage) error {
	switch {
	case len(m.ID) == 0:
		var canceled struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		//nolint:misspell // external protocol value
		if m.Method == "notifications/cancelled" && json.Unmarshal(m.Params, &canceled) == nil {
			if withdraw := s.open[string(canceled.RequestID)]; withdraw != nil {
				withdraw()
			}
		}
		return nil
	case m.ID[0] != '"' && m.ID[0] != '-' && (m.ID[0] < '0' || m.ID[0] > '9'):
		return errors.New("mcp gateway: a server request has an invalid id")
	case m.Method == "ping":
		_, _ = s.answer(ctx, m.ID, json.RawMessage(`{}`), nil)
		return nil
	case s.ask == nil:
		_, _ = s.answer(ctx, m.ID, nil, &mcpc.StrictRPCError{Code: -32601, Message: "method not found"})
		return nil
	}
	over := sync.OnceFunc(func() { s.clock.wait(-1) })
	withdraw := s.ask(ctx, mcpc.UpstreamQuestion{Method: m.Method, Params: m.Params,
		Answer: func(ctx context.Context, result json.RawMessage, refusal *mcpc.StrictRPCError) (mcpc.DispatchState, error) {
			defer over()
			return s.answer(ctx, m.ID, result, refusal)
		}})
	s.clock.wait(1)
	if withdraw == nil {
		over()
		return nil
	}
	s.open[string(m.ID)] = func() {
		withdraw()
		over()
	}
	return nil
}

// answer sends the server the answer to its request id: result, byte for byte, or refusal.
func (s *serverRequests) answer(ctx context.Context, id, result json.RawMessage, refusal *mcpc.StrictRPCError) (mcpc.DispatchState, error) {
	body := fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%s,"result":%s}`, id, result)
	if refusal != nil {
		message, err := json.Marshal(refusal.Message)
		if err != nil {
			return mcpc.DispatchNotSent, err
		}
		body = fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":%s}}`, id, refusal.Code, message)
	}
	req, err := s.f.newRequest(ctx, body, s.session, s.trace)
	if err != nil {
		return mcpc.DispatchNotSent, err
	}
	resp, state, err := s.f.send(s.f.client(), req)
	if err != nil {
		return state, err
	}
	defer resp.Body.Close()
	return acknowledged(resp)
}

// callClock is http.Client.Timeout for a call whose server can ask something: the time that the server
// waits for an answer of its client does not count.
type callClock struct {
	mu      sync.Mutex
	timer   *time.Timer
	left    time.Duration
	running time.Time // since when
	waiting int       // questions without an answer
}

func startCallClock(limit time.Duration, expired func()) *callClock {
	return &callClock{timer: time.AfterFunc(limit, expired), left: limit, running: time.Now()}
}

// wait adds n questions to those without an answer. An answer may be counted before its question.
func (c *callClock) wait(n int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	before := c.waiting
	c.waiting += n
	switch {
	case before <= 0 && c.waiting > 0:
		c.timer.Stop()
		c.left -= time.Since(c.running)
	case before > 0 && c.waiting <= 0:
		c.running = time.Now()
		c.timer.Reset(c.left)
	}
}
