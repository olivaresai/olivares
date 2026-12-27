// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

// upstreamquestion.go relays what an MCP server asks its client in the middle of a tools/call. Up to
// revision 2025-11-25, a server that needs something from the person (elicitation/create) or from the
// client's model (sampling/createMessage) sends the client a request of its own in the event stream that
// answers the call, and the client answers it with a POST of its own. The gateway is the client of that
// server and the server of that client: a question gets an id of this server, passes the mediator and
// leaves evidence as on the elicitation and sampling routes (rs.go), and its answer goes back to the
// server that asked. Revision 2026-07-28 has no such requests: there a server asks in its result (MRTR).

const (
	// maxOpenQuestions bounds the questions one call has open at its client at a time.
	maxOpenQuestions = 16
	// questionKeepAlive is the longest silence on the client's stream while a person thinks: proxies cut
	// a connection that says nothing, commonly after 60 seconds.
	questionKeepAlive = 25 * time.Second

	rpcMethodNotFound   = -32601
	rpcSamplingRejected = -1 // the code MCP gives a client that does not answer a sampling request
)

// UpstreamQuestion is a request that a server sent its client before it answered a call.
type UpstreamQuestion struct {
	Method string
	Params json.RawMessage
	// Answer sends the server the answer of its client: a result, or the error that stands for one. It
	// is called at most once, and classifies the delivery as Upstream.Forward does.
	Answer func(ctx context.Context, result json.RawMessage, refusal *StrictRPCError) (DispatchState, error)
}

// questionKind is how a method that servers ask with is governed.
type questionKind struct {
	reserved []string // the members of its params that this server reads
	channel  string   // its channel at the mediator
	class    string   // its class in the evidence
}

var questionKinds = map[string]questionKind{
	"elicitation/create":     {elicitationReservedKeys, ChannelElicitationRequest, releaseClassElicitation},
	"sampling/createMessage": {samplingReservedKeys, ChannelSamplingRequest, releaseClassSampling},
}

// inspected is what the mediator reads of a question. A question without a text goes to it as well: its
// policy also decides about a channel, and about the address of a link. ambiguous: the mediator cannot read
// these params, or two readers could read two different questions.
func (k questionKind) inspected(params *canonicalMediatedParams, trace string) (in ElicitationInspectionInput, ambiguous bool) {
	in.Channel, in.TraceParent = k.channel, trace
	if k.class == releaseClassSampling {
		system, unreadable := params.textMember("systemPrompt")
		in.Content, ambiguous = extractSamplingText(params.treeMember("messages"))
		if system != "" {
			in.Content = append([]byte("system: "+system+"\n"), in.Content...)
		}
		in.ParamsHash = params.hashWithoutMeta()
		return in, ambiguous || unreadable
	}
	message, ambiguous := params.textMember("message")
	in.Content = []byte(message)
	in.URLTarget = params.elicitationURLTarget()
	in.SchemaHash = rawSHA256(params.rawMember("requestedSchema"))
	return in, ambiguous
}

// readQuestion tells the mediator what its policy reads of a question of revision 2026-07-28 besides the
// text: the method, the address of a link, the form. The text stays the whole entry of the result,
// {id: {method, params}}. ambiguous is as in inspected.
func (in *ElicitationInspectionInput) readQuestion() (ambiguous bool) {
	entry, err := decodeStrictJSON(in.Content)
	if err != nil || len(entry.obj) != 1 {
		return true
	}
	question, err := canonicalizeMediatedParams(encodeCanonical(entry.obj[0].val), []string{"method", "params"})
	if err != nil {
		return true
	}
	if in.Method, ambiguous = question.textMember("method"); ambiguous {
		return true
	}
	kind, known := questionKinds[in.Method]
	if !known {
		return false
	}
	params, err := canonicalizeMediatedParams(question.rawMember("params"), kind.reserved)
	if err != nil {
		return true
	}
	seen, ambiguous := kind.inspected(&params, in.TraceParent)
	in.URLTarget, in.SchemaHash, in.ParamsHash = seen.URLTarget, seen.SchemaHash, seen.ParamsHash
	return ambiguous
}

// callQuestions asks the client of one tools/call what the server asks before it answers.
type callQuestions struct {
	rs                 *ResourceServer
	stream             *callStream
	tok                validatedToken
	tool, scope, trace string
	parent             sdk.EvidenceBinding // the operation of the call
	asked, open        int                 // guarded by rs.questions.mu
}

// forward is Upstream.Forward for a call whose client can be asked. The answer of the server ends its
// open questions, and the client hears that before it gets the result.
func (c *callQuestions) forward(ctx context.Context, req UpstreamRequest) (UpstreamResult, error) {
	req.Ask = c.ask
	defer func() {
		for _, id := range c.rs.questions.of(c) {
			c.withdraw(id)
		}
	}()
	return c.rs.upstream.Forward(ctx, req)
}

// ask puts a question to the client and returns without waiting for the person. A question that may not
// be asked is answered here, so that the server can go on with its call.
func (c *callQuestions) ask(ctx context.Context, asked UpstreamQuestion) (withdraw func()) {
	rs := c.rs
	refuse := func(code int64, message string) {
		_, _ = asked.Answer(ctx, nil, &StrictRPCError{Code: code, Message: message})
	}
	kind, known := questionKinds[asked.Method]
	if !known {
		refuse(rpcMethodNotFound, "method not found")
		return nil
	}
	q := &openQuestion{call: c, kind: kind, answer: asked.Answer}
	params, err := canonicalizeMediatedParams(asked.Params, kind.reserved)
	inspected, ambiguous := kind.inspected(&params, c.trace)
	if err != nil || params.Presence != paramsPresent || ambiguous {
		q.audit(ctx, c.tok, "question of the server refused: malformed, or ambiguous to the mediator")
		refuse(rpcInvalidParams, "malformed "+asked.Method+" params")
		return nil
	}
	if sdk.CapabilityEnabled(rs.elicitationMediator) {
		if refused := rs.inspectContent(ctx, c.tok, inspected); refused != nil {
			rs.auditor.Record(ctx, refused.record, sdk.EvidenceBinding{})
			q.end(ctx, "decline")
			return nil
		}
	}
	id, ok := rs.questions.add(q, cmp.Or(rs.questionLimit, askStateTTL), func(id int64) {
		if c.withdraw(id) {
			q.end(ctx, "cancel")
		}
	})
	if !ok {
		q.end(ctx, "cancel")
		return nil
	}
	// The client gets the params as the server wrote them: a form keeps the order of its fields.
	if q.put(ctx, rpcRequest{ID: id, Method: asked.Method, Params: asked.Params}, resultDigest(asked.Params)) {
		return func() { c.withdraw(id) }
	}
	if rs.questions.take(id, nil) != nil {
		q.end(ctx, "cancel")
	}
	return nil
}

// withdraw takes the question id back from the client, and reports whether it was still open.
func (c *callQuestions) withdraw(id int64) bool {
	if c.rs.questions.take(id, nil) == nil {
		return false
	}
	message, err := rpcRequest{
		Method: "notifications/cancelled", //nolint:misspell // external protocol value
		Params: map[string]any{"requestId": id, "reason": "an answer is no longer needed"}, isNotification: true,
	}.marshal()
	if err == nil {
		c.stream.begin()
		_, _ = c.stream.Write(message)
	}
	return true
}

// openQuestion is one question of a call at its client.
type openQuestion struct {
	call   *callQuestions
	kind   questionKind
	number int // its place in the call
	answer func(context.Context, json.RawMessage, *StrictRPCError) (DispatchState, error)
	timer  *time.Timer
}

// put sends the question to the client as one release of evidence, and reports whether the client has it.
func (q *openQuestion) put(ctx context.Context, request rpcRequest, digest string) bool {
	message, err := request.marshal()
	if err != nil {
		return false
	}
	release, ok := q.release(ctx, q.call.tok, "question", digest)
	if !ok {
		return false
	}
	q.call.stream.begin()
	return release.emit(ctx, q.call.stream, digest, func(w http.ResponseWriter) error {
		_, err := w.Write(message)
		return err
	}).err == nil
}

// end answers the server in the place of the client: action is «decline» for a question or an answer
// that may not pass, and «cancel» for a question that got no answer.
func (q *openQuestion) end(ctx context.Context, action string) {
	if q.kind.class == releaseClassSampling {
		_, _ = q.answer(ctx, nil, &StrictRPCError{Code: rpcSamplingRejected, Message: "the client did not answer the request (" + action + ")"})
		return
	}
	_, _ = q.answer(ctx, json.RawMessage(`{"action":"`+action+`"}`), nil)
}

// binding names the release of one side of the question, «question» to the client or «answer» to the
// server: an operation of its own under the operation of the call.
func (q *openQuestion) binding(side, digest string) sdk.EvidenceBinding {
	class := fmt.Sprintf("%s.%s#%d", q.kind.class, side, q.number)
	return deriveResponseReleaseBinding(q.call.rs.tenant, q.call.parent, class, digest)
}

func (q *openQuestion) decision(tok validatedToken, side, verdict string) ToolDecision {
	d := q.call.rs.releaseDecision(tok, q.call.tool, q.call.scope, q.kind.class+"."+side, "MCP10", q.call.trace)
	d.Reason = q.kind.class + " " + side + " in the middle of a call " + verdict
	return d
}

func (q *openQuestion) release(ctx context.Context, tok validatedToken, side, digest string) (*anchoredRelease, bool) {
	return q.call.rs.anchorRelease(ctx, q.decision(tok, side, "authorized"), q.binding(side, digest), "the "+side,
		func(reason string) { q.audit(ctx, tok, reason) })
}

// audit records a refusal or a fault of the evidence.
func (q *openQuestion) audit(ctx context.Context, tok validatedToken, reason string) {
	q.call.rs.auditElicitationTraced(ctx, tok, q.kind.channel, false, reason, q.call.trace)
}

// openQuestions holds the questions without an answer. Whoever takes one ends it. The zero value is ready.
type openQuestions struct {
	mu     sync.Mutex
	byID   map[int64]*openQuestion
	closed bool
}

// EndQuestions ends the questions that clients have not answered, as if their time had passed, and asks no
// more. It is for a server that another one replaces: the answers go to that one, which did not ask.
func (rs *ResourceServer) EndQuestions() {
	o := &rs.questions
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	for _, q := range o.byID {
		q.timer.Reset(0)
	}
}

// add opens q under a new id. When nobody took it before limit, expired runs. ok is false when its call
// has maxOpenQuestions open, or when no more are asked.
func (o *openQuestions) add(q *openQuestion, limit time.Duration, expired func(id int64)) (id int64, ok bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || q.call.open == maxOpenQuestions {
		return 0, false
	}
	for id == 0 || o.byID[id] != nil {
		var random [8]byte
		_, _ = rand.Read(random[:])                          // crypto/rand never fails
		id = int64(binary.BigEndian.Uint64(random[:]) >> 11) // 53 bits: exact in the numbers of every client
	}
	if o.byID == nil {
		o.byID = map[int64]*openQuestion{}
	}
	o.byID[id] = q
	q.call.open++
	q.call.asked++
	q.number = q.call.asked
	q.timer = time.AfterFunc(limit, func() { expired(id) })
	return id, true
}

// take removes the open question id and returns it, or nil. by is who answers it, and only the principal
// that was asked may; the gateway itself takes with nil.
func (o *openQuestions) take(id int64, by *taskOwner) *openQuestion {
	o.mu.Lock()
	defer o.mu.Unlock()
	q := o.byID[id]
	if q == nil || by != nil && !by.equals(taskOwnerFromToken(q.call.rs.tenant, q.call.tok)) {
		return nil
	}
	delete(o.byID, id)
	q.call.open--
	q.timer.Stop()
	return q
}

// of lists the open questions of one call.
func (o *openQuestions) of(c *callQuestions) (ids []int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for id, q := range o.byID {
		if q.call == c {
			ids = append(ids, id)
		}
	}
	return ids
}

// answerQuestion takes a JSON-RPC response as the client's answer to an open question, and reports whether
// body is a response at all. An answer gets 202 whatever was decided, and also when its question is over:
// an HTTP error would end the connection of some official clients, with every call that runs on it. The
// server that asked is told what was decided.
func (rs *ResourceServer) answerQuestion(w http.ResponseWriter, r *http.Request, body []byte, tok validatedToken) bool {
	var response struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &response) != nil || (rsRequest{ID: response.ID}).isNotification() ||
		response.Result == nil && response.Error == nil {
		return false
	}
	if reason, ok := rs.headerBodyConsistent(r, rsRequest{}, false); !ok {
		rs.writeHeaderMismatch(w, reason)
		return true
	}
	ctx, by := r.Context(), taskOwnerFromToken(rs.tenant, tok)
	var q *openQuestion
	id, err := strconv.ParseInt(string(bytes.TrimSpace(response.ID)), 10, 64)
	if err == nil {
		q = rs.questions.take(id, &by)
	}
	if q == nil {
		w.WriteHeader(http.StatusAccepted)
		return true
	}

	result, refusal, err := ParseStrictJSONRPCResponse(body, id)
	var content []byte
	ambiguous := err != nil
	if !ambiguous && refusal == nil && q.kind.class == releaseClassElicitation {
		content, ambiguous = extractElicitationResponseContent(result)
	}
	if ambiguous {
		q.audit(ctx, tok, "answer of the client refused: malformed, or ambiguous to the mediator")
		q.end(ctx, "cancel")
		rs.writeRPCError(w, http.StatusBadRequest, response.ID, rpcInvalidRequest, "malformed JSON-RPC response")
		return true
	}
	digest := resultDigest(result)
	if len(content) > 0 && sdk.CapabilityEnabled(rs.elicitationMediator) {
		if refused := rs.inspectContent(ctx, tok, ElicitationInspectionInput{
			Channel: ChannelElicitationResponse, Content: content, TraceParent: q.call.trace,
		}); refused != nil {
			rs.auditor.Record(ctx, refused.record, sdk.EvidenceBinding{})
			rs.settleWithheldRelease(ctx, q.decision(tok, "answer", "withheld by policy"), q.binding("answer", digest), digest,
				func(reason string) { q.audit(ctx, tok, reason) })
			q.end(ctx, "decline")
			w.WriteHeader(http.StatusAccepted)
			return true
		}
	}
	if refusal != nil {
		refusal.Message = "the client refused the request" // its own words stay here
	}
	release, ok := q.release(ctx, tok, "answer", digest)
	if !ok {
		q.end(ctx, "cancel")
		rs.writeRPCError(w, http.StatusServiceUnavailable, response.ID, rpcEvidenceUnavailable,
			"governance evidence unavailable; the response was not forwarded")
		return true
	}
	delivered, err := q.answer(ctx, result, refusal)
	state, _ := classifyDispatch(UpstreamResult{State: delivered}, err)
	release.settle(ctx, state, digest)
	w.WriteHeader(http.StatusAccepted)
	return true
}

var errAnswerEnded = errors.New("mcp: rs: the answer to the call has ended")

// callStream writes the answer to one tools/call: the JSON response it always was or, once the server
// asked something, an event stream with the questions and then the response.
type callStream struct {
	http.ResponseWriter
	mu    sync.Mutex
	idle  *time.Timer // set in an event stream: breaks its silences
	ended bool
}

// begin makes the answer an event stream.
func (s *callStream) begin() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idle != nil || s.ended {
		return
	}
	header := s.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-store")
	header.Set("X-Accel-Buffering", "no")
	s.ResponseWriter.WriteHeader(http.StatusOK)
	s.idle = time.AfterFunc(questionKeepAlive, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, _ = s.send(": keep-alive\n\n")
	})
}

func (s *callStream) WriteHeader(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idle == nil {
		s.ResponseWriter.WriteHeader(status)
	}
}

// Write takes one whole JSON-RPC message, which its encoder writes on one line.
func (s *callStream) Write(message []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idle == nil && !s.ended {
		return s.ResponseWriter.Write(message)
	}
	n, err := s.send("data: " + string(bytes.TrimRight(message, "\n")) + "\n\n")
	if err != nil {
		return min(n, len(message)), err
	}
	return len(message), nil
}

// send writes to the event stream and passes it on at once. The caller holds mu.
func (s *callStream) send(text string) (int, error) {
	if s.ended {
		return 0, errAnswerEnded
	}
	s.idle.Reset(questionKeepAlive)
	n, err := io.WriteString(s.ResponseWriter, text)
	if err == nil {
		err = http.NewResponseController(s.ResponseWriter).Flush()
	}
	return n, err
}

// end is the return of the handler: nothing may write to its ResponseWriter after that.
func (s *callStream) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = true
	if s.idle != nil {
		s.idle.Stop()
	}
}

func (s *callStream) Unwrap() http.ResponseWriter { return s.ResponseWriter }
