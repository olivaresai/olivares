// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package mcpgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
)

// maxKeptInitialize bounds the initialize request kept for one client; a larger one is not kept.
const maxKeptInitialize = 16 << 10

// sessionSilence is how long a session may go unused before an operation first makes sure that the
// server still keeps it. Servers restart, and end the sessions that nobody uses, while an operation is sent
// once: it must not be the request that finds its session gone.
const sessionSilence = time.Minute

// sessionCheckTimeout bounds that question. A server that does not answer it in time gets the operation.
const sessionCheckTimeout = 5 * time.Second

// defaultInitialize opens the session of a client whose own initialize this gateway did not see, for
// example one that stayed connected while the gateway restarted. It declares no capability, because
// nobody said that this client can be asked anything.
const defaultInitialize = `{"protocolVersion":"` + mcpc.LegacyRevision + `","capabilities":{},"clientInfo":{"name":"olivares-mcp-gateway","version":"1"}}`

// forwardFile is Forward for the gateway of the configuration file. Its clients never see an upstream
// session, so it keeps the one their initialize opened, sends it with every later call, and opens it
// again when the server lost it. A server that keeps no sessions sees each request as it always did.
func (f *UpstreamForwarder) forwardFile(ctx context.Context, req mcpc.UpstreamRequest) (mcpc.UpstreamResult, error) {
	if mcpc.UpstreamRoutingHeaders(req.Method, req.Params)["MCP-Protocol-Version"] == mcpc.LatestRevision {
		return f.forward(ctx, req, nil) // that revision has no sessions
	}
	kept, err := f.managedSession(req)
	if err != nil {
		return mcpc.UpstreamResult{State: mcpc.DispatchNotSent}, err
	}
	if req.Method == "initialize" {
		opened := &managedMCPSession{}
		res, err := f.forward(ctx, req, opened)
		if err == nil {
			kept.mu.Lock()
			f.keep(kept, opened, req.Params)
			kept.mu.Unlock()
		}
		return res, err
	}
	call := f.fileCall(ctx, req, kept)
	res, err := f.forward(ctx, req, call)
	if !refusedForSession(res, err, call) || !f.reopen(ctx, req, kept, call.id) {
		return res, err
	}
	// The next call has a session. This one goes again only if it was not governed: an operation is
	// sent once, whatever its answer.
	if req.OperationID != "" {
		return res, err
	}
	return f.forward(ctx, req, f.fileCall(ctx, req, kept))
}

// fileCall is ready for a caller that does not hold kept.mu: the calls of a client run side by side.
func (f *UpstreamForwarder) fileCall(ctx context.Context, req mcpc.UpstreamRequest, kept *managedMCPSession) *managedMCPSession {
	kept.mu.Lock()
	defer kept.mu.Unlock()
	return f.ready(ctx, req, kept)
}

// ready is the session as one request sees it. A client that never opened a session gets one first
// when this server is known to need it, and an operation after a silence makes sure of its own. The caller
// holds kept.mu.
func (f *UpstreamForwarder) ready(ctx context.Context, req mcpc.UpstreamRequest, kept *managedMCPSession) *managedMCPSession {
	switch {
	case !kept.opened && f.keepsSessions.Load():
		f.open(ctx, req, kept)
	case req.OperationID != "" && kept.id != "" && time.Since(kept.used) > sessionSilence:
		f.renew(ctx, req, kept)
	}
	return kept.one()
}

// one is the session for one request: the calls of a client run side by side, so each takes a copy with
// its own number. The caller holds s.mu.
func (s *managedMCPSession) one() *managedMCPSession {
	one := &managedMCPSession{id: s.id, version: s.version, requests: s.requests, opened: s.opened}
	s.requests++
	s.used = time.Now()
	return one
}

// refusedForSession reports a refusal that may be about the session and not about the request:
// Streamable HTTP answers 404 to a session the server no longer keeps, and official kits answer 400, or a
// JSON-RPC error, to a request that names none.
func refusedForSession(res mcpc.UpstreamResult, err error, call *managedMCPSession) bool {
	if err == nil || call.opened && call.id == "" {
		return false // the latter: this server keeps no sessions
	}
	var status upstreamStatusError
	if errors.As(err, &status) {
		return status == http.StatusNotFound || status == http.StatusBadRequest
	}
	return !call.opened && res.State == mcpc.DispatchCompleted
}

// reopen is renew after a request was refused under the session lost. Calls refused together open the
// session once.
func (f *UpstreamForwarder) reopen(ctx context.Context, req mcpc.UpstreamRequest, kept *managedMCPSession, lost string) bool {
	kept.mu.Lock()
	defer kept.mu.Unlock()
	if kept.id != lost {
		return kept.id != ""
	}
	return f.renew(ctx, req, kept)
}

// renew opens the client's session again, unless the server says that it still keeps it, and reports
// whether there is a new one. The caller holds kept.mu, so the client's other calls wait for it.
func (f *UpstreamForwarder) renew(ctx context.Context, req mcpc.UpstreamRequest, kept *managedMCPSession) bool {
	if kept.id != "" {
		checkCtx, cancel := context.WithTimeout(ctx, sessionCheckTimeout)
		defer cancel()
		ping := kept.one()
		if res, err := f.forward(checkCtx, own(req, "ping", nil), ping); !refusedForSession(res, err, ping) {
			return false
		}
	}
	return f.open(ctx, req, kept)
}

// open initializes a session for the client of req as that client had, and reports whether the server
// gave one. The caller holds kept.mu.
func (f *UpstreamForwarder) open(ctx context.Context, req mcpc.UpstreamRequest, kept *managedMCPSession) bool {
	params := kept.initialize
	if len(params) == 0 {
		params = json.RawMessage(defaultInitialize)
	}
	opened := &managedMCPSession{}
	res, err := f.forward(ctx, own(req, "initialize", params), opened)
	if res.State != mcpc.DispatchCompleted || err != nil && f.keepsSessions.Load() {
		return false // the next refused call tries again
	}
	if opened.id != "" {
		if _, err := f.forward(ctx, own(req, "notifications/initialized", nil), opened); err != nil {
			return false
		}
	}
	f.keep(kept, opened, params)
	return kept.id != ""
}

// own is a request that the gateway itself makes for the client of req.
func own(req mcpc.UpstreamRequest, method string, params json.RawMessage) mcpc.UpstreamRequest {
	return mcpc.UpstreamRequest{Method: method, Params: params, Subject: req.Subject, ClientID: req.ClientID, Scopes: req.Scopes, TraceParent: req.TraceParent}
}

// keep records what a server answered to an initialize. The caller holds kept.mu.
func (f *UpstreamForwarder) keep(kept, opened *managedMCPSession, initialize json.RawMessage) {
	kept.opened, kept.id, kept.version, kept.initialize, kept.used = true, opened.id, opened.version, nil, time.Now()
	if kept.id == "" {
		return
	}
	f.keepsSessions.Store(true)
	if len(initialize) <= maxKeptInitialize {
		kept.initialize = append(json.RawMessage(nil), initialize...)
	}
}
