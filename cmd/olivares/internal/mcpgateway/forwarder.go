// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package mcpgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/connectors/shared/delivery"
	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/license"
)

const (
	defaultMCPForwardTimeout        = 30 * time.Second
	defaultMCPResponseHeaderTimeout = 30 * time.Second
)

var defaultMCPForwardTransport = airgap.GuardTransport(&http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          100,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ResponseHeaderTimeout: defaultMCPResponseHeaderTimeout,
	ExpectContinueTimeout: time.Second,
})

// defaultMCPStreamTransport is defaultMCPForwardTransport without the limit on the wait for
// headers: a server may send them only with the first event of a quiet subscription.
var defaultMCPStreamTransport = func() *http.Transport {
	tr := defaultMCPForwardTransport.Clone()
	tr.ResponseHeaderTimeout = 0
	return tr
}()

func refuseMCPForwardRedirect(*http.Request, []*http.Request) error {
	return mcpc.ErrStreamableRedirectRefused
}

var (
	defaultMCPForwardClient = &http.Client{
		Timeout:       defaultMCPForwardTimeout,
		Transport:     defaultMCPForwardTransport,
		CheckRedirect: refuseMCPForwardRedirect,
	}
	// defaultMCPStreamClient bounds dial and TLS handshake via defaultMCPStreamTransport
	// while leaving whole-request Timeout unset so a long-lived SSE subscription stream
	// stays governed by the downstream request ctx.
	defaultMCPStreamClient = &http.Client{
		Transport:     defaultMCPStreamTransport,
		CheckRedirect: refuseMCPForwardRedirect,
	}
)

// UpstreamForwarder forwards an admitted/gated MCP method to the upstream tool
// backend over JSON-RPC. CRITICAL (no token passthrough): it authenticates with its OWN
// credential (via CredProv) and NEVER sees the inbound bearer — the
// mcpc.UpstreamRequest it receives carries no token, so the inbound credential is
// structurally unreachable from this request.
type UpstreamForwarder struct {
	URL      string
	CredProv CredentialProvider // resolves the SEPARATE upstream credential; NEVER the inbound token
	Client   *http.Client
	managed  bool
	mu       sync.Mutex // guards sessions and tick, never held across an upstream call
	sessions map[string]*managedMCPSession
	tick     uint64 // orders the sessions' use for the eviction at managedSessionLimit
	// keepsSessions: the server of the configuration file's gateway gave some client a session.
	keepsSessions atomic.Bool
	// A session-owned forwarder uses this authenticated identity for both
	// catalog inspection and tool calls. Shared gateway forwarders leave it nil.
	SessionIdentity *mcpc.SessionToolIdentity
}

var _ mcpc.SubscriptionUpstream = (*UpstreamForwarder)(nil)

// mcpForwardMaxResponse caps an upstream response body: the bound every MCP client of
// the engine reads to (mcpc.MaxHTTPBody). The forwarder reads ONE byte past it so an
// over-limit body is DETECTED (a truncated body can never be validated, so it can
// never confirm an outcome).
const mcpForwardMaxResponse = mcpc.MaxHTTPBody

// Forward classifies every leg per the dispatch contract (mcpc.Upstream):
// errors BEFORE http.Client.Do are proven not_sent; after invoking Do, the ONLY
// path to `completed` is a 2xx response whose body is a STRICTLY VALID JSON-RPC
// 2.0 response CORRELATED to the sent id and carrying exactly one of
// result|error (mcpc.ParseStrictJSONRPCResponse — a valid JSON-RPC error object
// IS a completed round-trip). EVERYTHING else after Do — timeout, reset,
// cancellation, read failure, over-limit body, non-2xx status, malformed or
// uncorrelated body — is `unknown`: the request may have been transmitted and
// nothing observed can confirm the outcome.
func (f *UpstreamForwarder) Forward(ctx context.Context, req mcpc.UpstreamRequest) (mcpc.UpstreamResult, error) {
	if f.managed {
		if f.SessionIdentity != nil {
			req.Subject = f.SessionIdentity.Subject
			req.ClientID = f.SessionIdentity.ClientID
			req.Scopes = f.SessionIdentity.Scopes
		}
		session, err := f.managedSession(req)
		if err != nil {
			return mcpc.UpstreamResult{State: mcpc.DispatchNotSent}, err
		}
		// f.mu guards the map only. The principal's own lock keeps its calls in order and
		// is held across the upstream round trip; other principals do not wait on it. A call
		// whose server asks something gives it back: a person may take minutes to answer.
		session.mu.Lock()
		unlock := sync.OnceFunc(session.mu.Unlock)
		defer unlock()
		if ask := req.Ask; ask != nil {
			req.Ask = func(ctx context.Context, q mcpc.UpstreamQuestion) (withdraw func()) {
				unlock()
				return ask(ctx, q)
			}
		}
		if req.Method == "initialize" {
			// The principal's one session object is reset, not replaced, so this initialize
			// waits for the principal's calls in flight and the calls after it wait for this one.
			session.id, session.version = "", ""
			if res, done, err := f.discoverLatest(ctx, session); done {
				return res, err
			}
			res, err := f.forward(ctx, req, session)
			if err == nil {
				f.keep(session, session, req.Params)
			}
			return res, err
		} else if session.version == "" {
			return mcpc.UpstreamResult{State: mcpc.DispatchNotSent}, errManagedInitializeRequired
		} else if session.version == mcpc.LatestRevision { // it has no sessions
			if req.Method == "notifications/initialized" {
				return mcpc.UpstreamResult{State: mcpc.DispatchCompleted}, nil // no handshake to finish
			}
			params, err := mcpc.LatestParams(req.Params)
			if err != nil {
				return mcpc.UpstreamResult{State: mcpc.DispatchNotSent}, err
			}
			req.Params = params
			return f.forward(ctx, req, session)
		}
		// As in forwardFile. A refused call asked nothing, so it still holds the principal's lock.
		call := f.ready(ctx, req, session)
		res, err := f.forward(ctx, req, call)
		if !refusedForSession(res, err, call) || !f.renew(ctx, req, session) || req.OperationID != "" {
			return res, err
		}
		return f.forward(ctx, req, session.one())
	}
	return f.forwardFile(ctx, req)
}

// discoverLatest answers a client's initialize from server/discover when the
// upstream speaks mcpc.LatestRevision; the session then carries that revision
// and no session id. done is false for any other answer: the upstream has not
// moved and gets the client's initialize. A refused credential answer ends the
// initialize instead of being retried.
func (f *UpstreamForwarder) discoverLatest(ctx context.Context, session *managedMCPSession) (res mcpc.UpstreamResult, done bool, err error) {
	params, err := mcpc.LatestParams(nil)
	if err != nil {
		return mcpc.UpstreamResult{}, false, nil
	}
	res, err = f.forward(ctx, mcpc.UpstreamRequest{Method: "server/discover", Params: params}, session)
	if errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
		return res, true, err
	}
	init, ok := mcpc.InitializeFromDiscover(res.Result)
	if err != nil || !ok {
		return mcpc.UpstreamResult{}, false, nil
	}
	session.version = mcpc.LatestRevision
	return mcpc.UpstreamResult{Result: init, State: mcpc.DispatchCompleted}, true, nil
}

func (f *UpstreamForwarder) forward(ctx context.Context, req mcpc.UpstreamRequest, session *managedMCPSession) (mcpc.UpstreamResult, error) {
	notSent := mcpc.UpstreamResult{State: mcpc.DispatchNotSent}
	// sentID correlates the response: the SAME number is sent and validated.
	// The envelope is the official go-sdk encoding; the params are the governed
	// bytes, carried verbatim.
	sentID := session.nextID()
	msg := &jsonrpc.Request{Method: req.Method, Params: json.RawMessage(req.Params)}
	notification := strings.HasPrefix(req.Method, "notifications/")
	if !notification {
		id, err := jsonrpc.MakeID(float64(sentID))
		if err != nil {
			return notSent, err
		}
		msg.ID = id
	}
	body, err := jsonrpc.EncodeMessage(msg)
	if err != nil {
		return notSent, err
	}
	client := f.client()
	callCtx := ctx
	var serve func(serverMessage) error
	if !notification && req.Method != "initialize" && req.Method != "server/discover" && session != nil && session.version != mcpc.LatestRevision {
		asks := &serverRequests{f: f, session: &managedMCPSession{id: session.id, version: session.version},
			trace: req.TraceParent, ask: req.Ask, open: map[string]func(){}}
		serve = func(m serverMessage) error { return asks.serve(ctx, m) }
		if req.Ask != nil && client.Timeout > 0 {
			var cancel context.CancelFunc
			callCtx, cancel = context.WithCancel(ctx)
			defer cancel()
			asks.clock = startCallClock(client.Timeout, cancel)
			defer asks.clock.timer.Stop()
			untimed := *client
			untimed.Timeout = 0
			client = &untimed
		}
	}
	httpReq, err := f.newRequest(callCtx, body, session, req.TraceParent)
	if err != nil {
		return notSent, err
	}
	// Propagate the operation identity + fence token for receiver-side
	// idempotency/fencing (identifiers only, never credentials). An
	// upstream that understands them can reject a stale epoch; one that does not
	// ignores unknown headers (the check-to-effect window residual remains).
	if req.OperationID != "" {
		httpReq.Header.Set("Olivares-Operation-Id", string(req.OperationID))
	}
	if req.EffectDigest != "" {
		httpReq.Header.Set("Olivares-Effect-Digest", string(req.EffectDigest))
	}
	// The MCP ROUTING MIRRORS, derived by the connector from
	// these exact params (mcpc.UpstreamRoutingHeaders) so a header can never
	// contradict the body it mirrors. They are written LAST, after the operator and
	// credential headers, for the same reason the connector's own client writes them
	// last: a mirror that lied about the body is a -32020 HeaderMismatch, and a
	// strict RC upstream refuses a tasks/* request that carries none — which would
	// leave a retained task record permanently unreadable and therefore undrainable.
	for k, v := range mcpc.UpstreamRoutingHeaders(req.Method, req.Params) {
		httpReq.Header.Set(k, v)
	}
	if req.FenceToken != "" {
		httpReq.Header.Set("Olivares-Fence-Token", req.FenceToken)
	}
	resp, state, err := f.send(client, httpReq)
	if err != nil {
		return mcpc.UpstreamResult{State: state}, err
	}
	defer resp.Body.Close()
	if f.managed {
		return managedAnswer(resp, req.Method, sentID, session, serve)
	}
	return fileAnswer(resp, req.Method, sentID, session, serve)
}

func (f *UpstreamForwarder) client() *http.Client {
	if f.Client == nil {
		return defaultMCPForwardClient
	}
	return f.Client
}

// newRequest is the POST of one JSON-RPC message, with the session it belongs to and the
// forwarder's own credential.
func (f *UpstreamForwarder) newRequest(ctx context.Context, body []byte, session *managedMCPSession, trace string) (*http.Request, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, f.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	if session != nil {
		if session.id != "" {
			httpReq.Header.Set("Mcp-Session-Id", session.id)
		}
		if session.version != "" {
			httpReq.Header.Set("MCP-Protocol-Version", session.version)
		}
	}
	if f.CredProv != nil {
		authHdr, cerr := f.CredProv.Credential(ctx, f.URL)
		if cerr != nil {
			// An ENTITLEMENT refusal is not a transport fault, and collapsing the two is
			// how "your license lapsed" reaches an operator dressed as "the upstream is
			// down". The enterprise credential minter (credminter) raises
			// license.ErrAddonRequiresLicense; give it a stable, self-describing wrapper
			// so logs, tests and the client can tell the two apart.
			//
			// The dispatch state stays not_sent, which is PROVABLY true here: we refuse
			// before http.Client.Do, so nothing was transmitted (mcpc.Upstream contract).
			if addon, op, ok := license.AddonRefusal(cerr); ok {
				return nil, addonRefusal(addon, op, cerr)
			}
			return nil, fmt.Errorf("mcp gateway: credential provider: %w", cerr)
		}
		if authHdr != "" {
			httpReq.Header.Set("Authorization", authHdr) // separate credential — no passthrough
		}
	}
	if trace != "" {
		httpReq.Header.Set("traceparent", trace)
	}
	return httpReq, nil
}

// send makes one HTTP exchange. With an error comes what is known of the message.
func (f *UpstreamForwarder) send(client *http.Client, httpReq *http.Request) (*http.Response, mcpc.DispatchState, error) {
	// Asked here and not of the client, which may be a caller's own that asks nothing. Nothing
	// has left yet, so this is a refusal and not an unknown outcome.
	if err := delivery.RefusePrivateKey(httpReq); err != nil {
		return nil, mcpc.DispatchNotSent, fmt.Errorf("mcp gateway: upstream credential: %w", err)
	}
	resp, err := doMCPForwardRequest(client, httpReq)
	if err != nil {
		if errors.Is(err, mcpc.ErrUpstreamCredentialTooShort) || errors.Is(err, mcpc.ErrUpstreamCredentialInvalid) {
			return nil, mcpc.DispatchNotSent, err
		}
		// After invoking Do the request may have reached the wire: unknown.
		return nil, mcpc.DispatchUnknown, fmt.Errorf("mcp gateway: upstream forward: %w", err)
	}
	return resp, "", nil
}

// acknowledged classifies the answer to a message that has no JSON-RPC response: a notification, or
// the answer to a request of the server. Its body is read for the credential guard alone.
func acknowledged(resp *http.Response) (mcpc.DispatchState, error) {
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, mcpForwardMaxResponse)); errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
		return mcpc.DispatchUnknown, fmt.Errorf("mcp gateway: read upstream response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mcpc.DispatchUnknown, upstreamStatusError(resp.StatusCode)
	}
	return mcpc.DispatchCompleted, nil
}

// managedAnswer classifies the upstream's answer to one request of a store-owned server.
func managedAnswer(resp *http.Response, method string, sentID int64, session *managedMCPSession, serve func(serverMessage) error) (mcpc.UpstreamResult, error) {
	unknown := mcpc.UpstreamResult{State: mcpc.DispatchUnknown}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return unknown, upstreamStatusError(resp.StatusCode)
	}
	if strings.HasPrefix(method, "notifications/") {
		if resp.StatusCode != http.StatusAccepted {
			return unknown, errors.New("mcp gateway: invalid notification acknowledgment")
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, mcpForwardMaxResponse+1))
		if errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
			return unknown, err
		}
		if err != nil || len(raw) != 0 {
			return unknown, errors.New("mcp gateway: notification acknowledgment has a body")
		}
		return mcpc.UpstreamResult{State: mcpc.DispatchCompleted}, nil
	}
	raw, err := readMCPResponse(resp, sentID, serve)
	if err != nil {
		return unknown, err
	}
	result, rpcErr, err := mcpc.ParseStrictJSONRPCResponse(raw, sentID)
	if err != nil {
		return unknown, errors.New("mcp gateway: upstream response failed strict validation")
	}
	if rpcErr != nil {
		return mcpc.UpstreamResult{State: mcpc.DispatchCompleted}, errors.New("mcp gateway: upstream RPC refusal")
	}
	if method == "initialize" {
		version := initializedVersion(result)
		if version != mcpc.LegacyRevision {
			return mcpc.UpstreamResult{State: mcpc.DispatchCompleted}, errors.New("mcp gateway: unsupported negotiated protocol")
		}
		sid := resp.Header.Get("Mcp-Session-Id")
		if !validManagedMCPSessionID(sid) {
			return mcpc.UpstreamResult{State: mcpc.DispatchCompleted}, errors.New("mcp gateway: invalid upstream session identifier")
		}
		session.id = sid
		session.version = version
	}
	return mcpc.UpstreamResult{Result: result, State: mcpc.DispatchCompleted}, nil
}

// fileAnswer classifies the upstream's answer to one request of the configuration file's gateway.
func fileAnswer(resp *http.Response, method string, sentID int64, session *managedMCPSession, serve func(serverMessage) error) (mcpc.UpstreamResult, error) {
	unknown := mcpc.UpstreamResult{State: mcpc.DispatchUnknown}
	// Review round-1 P1 + round-2 NEW-1: "completed" means an upstream response was
	// OBSERVED and STRICTLY CONFIRMED. A non-2xx status is not a confirmed JSON-RPC
	// outcome (an intermediary may have produced it after the origin possibly
	// acted) → unknown.
	if strings.HasPrefix(method, "notifications/") || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		state, err := acknowledged(resp)
		return mcpc.UpstreamResult{State: state}, err
	}
	raw, err := readMCPResponse(resp, sentID, serve)
	if err != nil {
		return unknown, err
	}
	// A 2xx body must pass the connector's strict validation (exact member casing,
	// duplicate-key + trailing-data rejection, correlated integer id == sentID,
	// exactly one of result|error, error carrying an integer code + string message)
	// → anything else is unknown.
	result, rpcErr, err := mcpc.ParseStrictJSONRPCResponse(raw, sentID)
	if err != nil {
		return unknown, fmt.Errorf("mcp gateway: upstream response failed strict validation (outcome unknown): %w", err)
	}
	if rpcErr != nil {
		// A strictly valid JSON-RPC error IS a completed round-trip (design §1).
		return mcpc.UpstreamResult{State: mcpc.DispatchCompleted},
			fmt.Errorf("mcp gateway: upstream rpc %d %s", rpcErr.Code, rpcErr.Message)
	}
	if method == "initialize" && session != nil {
		// What the server sent reaches its client as it is; only a session the gateway can name again is kept.
		if sid := resp.Header.Get("Mcp-Session-Id"); validManagedMCPSessionID(sid) {
			session.id = sid
		}
		if version := initializedVersion(result); validManagedMCPSessionID(version) {
			session.version = version
		}
	}
	return mcpc.UpstreamResult{Result: result, State: mcpc.DispatchCompleted}, nil
}

// upstreamStatusError is an upstream's HTTP refusal.
type upstreamStatusError int

func (e upstreamStatusError) Error() string {
	return fmt.Sprintf("mcp gateway: upstream http %d (outcome unknown)", int(e))
}

// initializedVersion is the protocol version an initialize result negotiated.
func initializedVersion(result json.RawMessage) string {
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(result, &init)
	return init.ProtocolVersion
}

// Listen opens one long-lived upstream subscriptions/listen request. It uses
// the forwarder's separate credential provider and a copy of its HTTP client
// with no whole-request timeout: the downstream request context is the stream
// lifetime and canceling it is MCP's unsubscribe signal.
func (f *UpstreamForwarder) Listen(
	ctx context.Context,
	req mcpc.SubscriptionListenRequest,
	emit func(mcpc.SubscriptionEvent) error,
) error {
	const requestID int64 = 1
	body, params, err := mcpc.MarshalSubscriptionUpstreamRequest(requestID, req)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, f.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if f.CredProv != nil {
		authHeader, credentialErr := f.CredProv.Credential(ctx, f.URL)
		if credentialErr != nil {
			if addon, operation, ok := license.AddonRefusal(credentialErr); ok {
				return addonRefusal(addon, operation, credentialErr)
			}
			return fmt.Errorf("mcp gateway: subscription credential provider: %w", credentialErr)
		}
		if authHeader != "" {
			httpReq.Header.Set("Authorization", authHeader)
		}
	}
	if req.TraceParent != "" {
		httpReq.Header.Set("traceparent", req.TraceParent)
	}
	for key, value := range mcpc.UpstreamRoutingHeaders(mcpc.SubscriptionListenMethod, params) {
		httpReq.Header.Set(key, value)
	}

	if err := delivery.RefusePrivateKey(httpReq); err != nil {
		return fmt.Errorf("mcp gateway: subscription credential: %w", err)
	}
	client := defaultMCPStreamClient
	if f.Client != nil {
		streamClient := *f.Client
		streamClient.Timeout = 0
		if streamClient.Transport == nil {
			streamClient.Transport = defaultMCPStreamTransport
		}
		if streamClient.CheckRedirect == nil {
			streamClient.CheckRedirect = refuseMCPForwardRedirect
		}
		client = &streamClient
	}
	resp, err := doMCPForwardRequest(client, httpReq)
	if err != nil {
		if errors.Is(err, mcpc.ErrUpstreamCredentialTooShort) || errors.Is(err, mcpc.ErrUpstreamCredentialInvalid) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: upstream listen: %v", mcpc.ErrSubscriptionRelayTruncated, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, mcpForwardMaxResponse))
		return fmt.Errorf("mcp gateway: upstream listen http %d", resp.StatusCode)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		return fmt.Errorf("mcp gateway: upstream listen is not an event stream")
	}
	err = mcpc.ConsumeSubscriptionUpstreamStream(resp.Body, requestID, emit)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
