// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
)

// A Claude Code session asks the engine about a tool call through two hooks, and the call
// runs only when both agree:
//
//   - the command hook (ConfigureClaudeHookPEP), a program Claude Code starts beside the
//     tool, which resolves the call's paths where the tool sees them and asks the hook
//     endpoint for the decision;
//   - the hook of this file, registered on the control protocol the engine already holds
//     with Claude Code (its stdin and stdout). It needs no process in the session.
//
// The decision is taken once, for the command hook. The engine gives the second hook that
// same decision, for that same call: the call id, the tool and the input must be equal, and
// a decision serves one call once.
//
// Every answer given here is a complete decision about the call that was asked about. A
// question that ends without one is answered with a refusal.

const (
	claudeToolHookCallback   = "olivares-tool-call"
	claudePromptHookCallback = "olivares-prompt"
	// maxToolHookPayload is the largest hook input the command hook reads (maxClientBody in
	// connectors/claude): it refuses a larger one by itself, without asking the endpoint.
	maxToolHookPayload = 1 << 20
)

// Variables so tests stay fast. Each bound outlasts the one inside it: the client of the
// command hook, this answer, and the timeout Claude Code is given for both hooks.
var (
	claudeToolHookStartWait  = 30 * time.Second
	claudeToolHookAnswerWait = ClaudeHookPEPClientTimeout + 15*time.Second
	claudeToolEndWait        = 2 * time.Second
	// claudeToolHookKeep is how long a decision nobody came for is kept.
	claudeToolHookKeep = 5 * time.Minute
)

// What Claude Code, and through it the person, reads when the engine refuses a call itself.
const (
	toolHookNotStarted = "the approval check for this tool call did not start, so the call was refused"
	toolHookEnded      = "the approval check for this tool call ended before it answered, so the call was refused"
	toolHookLate       = "the approval check for this tool call did not answer in time, so the call was refused"
	toolHookOtherCall  = "the approval check answered for a different tool call, so this call was refused"
	toolHookUnreadable = "this tool call could not be read, so it was refused"
	toolHookTooLarge   = "this tool call is too large to be checked, so it was refused"
	toolHookCanceled   = "this tool call was canceled"
)

// claudeToolHooks is one process's pairing of the two hooks. The zero value is a launch
// without them: nothing is registered and nothing is taken from the stream.
type claudeToolHooks struct {
	installed bool // set before the bridge starts, never changed

	mu        sync.Mutex
	confirmed bool                          // Claude Code has asked one of the callbacks
	closed    bool                          // the process is gone
	asks      map[string][]*toolHookAsk     // by call id: what the command hook asked
	calls     map[string]context.CancelFunc // by control request id: calls waiting for an answer
	refused   map[string]time.Time          // by call id: calls the engine refused itself
	changed   chan struct{}                 // closed when a new ask arrives
}

// toolHookAsk is one question of the command hook. body is the decision given to it, nil
// when it ended without one; both are read after done is closed.
type toolHookAsk struct {
	call    toolHookCall
	cancel  context.CancelFunc
	done    chan struct{}
	body    []byte
	endedAt time.Time
}

// toolHookCall identifies one tool call: two calls are the same only when all of it is.
type toolHookCall struct {
	id    string
	tool  string
	input [sha256.Size]byte
}

// readToolHookCall reads the call from a PreToolUse hook input. The command hook
// sends the paths it resolved, and beside them the paths as the tool wrote them.
func readToolHookCall(payload []byte) (toolHookCall, error) {
	var in struct {
		Event    string            `json:"hook_event_name"`
		Tool     string            `json:"tool_name"`
		ID       string            `json:"tool_use_id"`
		Input    json.RawMessage   `json:"tool_input"`
		Original map[string]string `json:"olivares_original_paths"`
	}
	if err := json.Unmarshal(payload, &in); err != nil {
		return toolHookCall{}, err
	}
	if in.Event != "PreToolUse" || in.Tool == "" || in.ID == "" {
		return toolHookCall{}, errors.New("sessions: not a tool call")
	}
	// Numbers are kept as written: two inputs that differ past a float's precision differ.
	d := json.NewDecoder(bytes.NewReader(in.Input))
	d.UseNumber()
	var input map[string]any
	if err := d.Decode(&input); err != nil {
		return toolHookCall{}, err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) || input == nil {
		return toolHookCall{}, errors.New("sessions: the tool input is not one object")
	}
	for _, key := range []string{"file_path", "notebook_path"} {
		if _, ok := input[key].(string); !ok {
			continue
		}
		if written, ok := in.Original[key]; ok {
			input[key] = written
		}
	}
	canonical, err := json.Marshal(input) // sorted keys
	if err != nil {
		return toolHookCall{}, err
	}
	return toolHookCall{id: in.ID, tool: in.Tool, input: sha256.Sum256(canonical)}, nil
}

// BeginToolHook records that a session's command hook asked about a tool call. The caller
// decides under the returned context, which ends when Claude Code no longer waits for the
// call, and then calls finish once with the answer it gives, nil when it gives none. A
// request that is not about a tool call of a session with both hooks is left alone.
func (m *Module) BeginToolHook(ctx context.Context, tenant model.TenantID, runRef string, payload []byte) (context.Context, func(answer []byte)) {
	none := func([]byte) {}
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok || !lr.toolHooks.installed {
		return ctx, none
	}
	call, err := readToolHookCall(payload)
	if err != nil {
		return ctx, none
	}
	h := &lr.toolHooks
	ctx, cancel := context.WithCancel(ctx)
	ask := &toolHookAsk{call: call, cancel: cancel, done: make(chan struct{})}
	h.mu.Lock()
	h.sweepLocked()
	// A command hook that comes after its call was refused asks nobody: Claude Code has its
	// answer already.
	if _, refused := h.refused[call.id]; h.closed || refused {
		h.mu.Unlock()
		cancel()
		return ctx, none
	}
	if h.asks == nil {
		h.asks = map[string][]*toolHookAsk{}
	}
	h.asks[call.id] = append(h.asks[call.id], ask)
	if h.changed != nil {
		close(h.changed)
		h.changed = nil
	}
	h.mu.Unlock()
	var once sync.Once
	return ctx, func(answer []byte) {
		once.Do(func() {
			// A decision taken after the asker left was given to nobody.
			if ctx.Err() == nil {
				ask.body = completeToolDecision(answer)
			}
			ask.endedAt = time.Now()
			close(ask.done)
			cancel()
		})
	}
}

// sweepLocked drops the decisions whose call never came for them, and the refusals whose
// command hook can no longer come.
func (h *claudeToolHooks) sweepLocked() {
	for id, at := range h.refused {
		if time.Since(at) > ClaudeHookPEPCommandTimeout {
			delete(h.refused, id)
		}
	}
	for id, asks := range h.asks {
		kept := asks[:0]
		for _, ask := range asks {
			select {
			case <-ask.done:
				if time.Since(ask.endedAt) > claudeToolHookKeep {
					continue
				}
			default:
			}
			kept = append(kept, ask)
		}
		if len(kept) == 0 {
			delete(h.asks, id)
		} else {
			h.asks[id] = kept
		}
	}
}

// close ends every question and every wait of a process that is gone, so no request stays
// open for a tool that no longer exists.
func (h *claudeToolHooks) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, asks := range h.asks {
		for _, ask := range asks {
			ask.cancel()
		}
	}
	for _, cancel := range h.calls {
		cancel()
	}
}

type toolDecision struct {
	Output struct {
		Event      string `json:"hookEventName"`
		Permission string `json:"permissionDecision"`
	} `json:"hookSpecificOutput"`
}

func toolDecisionOf(body []byte) string {
	var d toolDecision
	if json.Unmarshal(body, &d) != nil || d.Output.Event != "PreToolUse" {
		return ""
	}
	switch d.Output.Permission {
	case "allow", "ask", "deny":
		return d.Output.Permission
	}
	return ""
}

// completeToolDecision returns the answer as one line when it is a complete decision about a
// tool call, and nil otherwise.
func completeToolDecision(body []byte) []byte {
	if toolDecisionOf(body) == "" {
		return nil
	}
	var line bytes.Buffer
	if json.Compact(&line, body) != nil {
		return nil
	}
	return line.Bytes()
}

func toolRefusal(reason string) []byte {
	body, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason,
	}})
	return body
}

// decision waits for the answer the command hook got for call and takes it. The second
// result is the engine's own reason when it refuses the call itself.
func (h *claudeToolHooks) decision(ctx context.Context, call toolHookCall) (body []byte, refused string) {
	start := time.NewTimer(claudeToolHookStartWait)
	defer start.Stop()
	refuse := func(reason string) ([]byte, string) {
		h.mu.Lock()
		asks := h.asks[call.id]
		delete(h.asks, call.id)
		if h.refused == nil {
			h.refused = map[string]time.Time{}
		}
		h.refused[call.id] = time.Now()
		h.mu.Unlock()
		for _, ask := range asks {
			ask.cancel() // nobody waits for it: its request closes
		}
		return toolRefusal(reason), reason
	}
	over := func() ([]byte, string) {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return refuse(toolHookLate)
		}
		return refuse(toolHookCanceled)
	}
	for {
		if ctx.Err() != nil {
			return over()
		}
		h.mu.Lock()
		asks := h.asks[call.id]
		var open *toolHookAsk
		other := false
		for _, ask := range asks {
			other = other || ask.call != call
			select {
			case <-ask.done:
			default:
				open = ask
			}
		}
		if len(asks) > 0 && !other && open == nil {
			delete(h.asks, call.id)
			h.mu.Unlock()
			return strictestDecision(asks)
		}
		if len(asks) == 0 && h.changed == nil {
			h.changed = make(chan struct{})
		}
		changed := h.changed
		h.mu.Unlock()
		switch {
		case other:
			return refuse(toolHookOtherCall)
		case open != nil:
			select {
			case <-open.done:
			case <-ctx.Done():
			}
		default:
			select {
			case <-changed:
			case <-ctx.Done():
			case <-start.C:
				return refuse(toolHookNotStarted)
			}
		}
	}
}

// strictestDecision is the one answer of every question asked about a call: one that ended
// without an answer refuses it.
func strictestDecision(asks []*toolHookAsk) ([]byte, string) {
	chosen := asks[0].body
	for _, ask := range asks {
		switch toolDecisionOf(ask.body) {
		case "":
			return toolRefusal(toolHookEnded), toolHookEnded
		case "deny":
			chosen = ask.body
		case "ask":
			if toolDecisionOf(chosen) == "allow" {
				chosen = ask.body
			}
		}
	}
	return chosen, ""
}

// claudeHookFrame is what Claude Code writes when it asks a registered callback, or no
// longer waits for its answer.
type claudeHookFrame struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype  string          `json:"subtype"`
		Callback string          `json:"callback_id"`
		Input    json.RawMessage `json:"input"`
		Oversize bool            `json:"olivares_oversize"`
	} `json:"request"`
}

// takeClaudeHookFrame answers Claude Code's question to a callback of this launch and
// reports whether the line was one. It is read before the redactor, because the input must
// be the one the tool runs with; it is neither published nor recorded. The answers are
// written off the bridge, which must keep draining while a person decides.
func (m *Module) takeClaudeHookFrame(lr *liveRun, data []byte) bool {
	h := &lr.toolHooks
	if !h.installed || (!bytes.Contains(data, []byte(`"hook_callback"`)) && !bytes.Contains(data, []byte(`"control_cancel_request"`))) {
		return false
	}
	var f claudeHookFrame
	if json.Unmarshal(data, &f) != nil {
		return false
	}
	if f.Type == "control_cancel_request" {
		h.mu.Lock()
		cancel := h.calls[f.RequestID]
		h.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return true
	}
	if f.Type != "control_request" || f.Request.Subtype != "hook_callback" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), claudeToolHookAnswerWait)
	h.mu.Lock()
	h.confirmed = true
	if h.calls == nil {
		h.calls = map[string]context.CancelFunc{}
	}
	h.calls[f.RequestID] = cancel
	closed := h.closed
	h.mu.Unlock()
	if closed {
		cancel()
	}
	go func() {
		defer func() {
			cancel()
			h.mu.Lock()
			delete(h.calls, f.RequestID)
			h.mu.Unlock()
		}()
		m.answerClaudeHook(ctx, lr, f)
	}()
	return true
}

func (m *Module) answerClaudeHook(ctx context.Context, lr *liveRun, f claudeHookFrame) {
	body := []byte(`{}`) // the prompt callback only proves the registration
	if f.Request.Callback != claudePromptHookCallback {
		var refused string
		call, err := readToolHookCall(f.Request.Input)
		switch {
		case f.Request.Oversize || len(f.Request.Input) > maxToolHookPayload:
			refused = toolHookTooLarge
		case err != nil:
			refused = toolHookUnreadable
		default:
			body, refused = lr.toolHooks.decision(ctx, call)
		}
		if refused != "" {
			body = toolRefusal(refused)
			if refused != toolHookCanceled {
				m.warnf("sessions: a tool call was refused without a decision", "run_ref", lr.runRef, "tool", call.tool, "reason", refused)
			}
		}
	}
	id, _ := json.Marshal(f.RequestID)
	line := make([]byte, 0, len(body)+len(id)+96)
	line = append(line, `{"type":"control_response","response":{"subtype":"success","request_id":`...)
	line = append(line, id...)
	line = append(line, `,"response":`...)
	line = append(line, body...)
	line = append(line, `}}`...)
	// Not canceled by the call: a frame canceled mid-write breaks the session's stdin. A call
	// whose answer cannot be written does not run.
	if err := lr.proc.Send(context.Background(), line); err != nil {
		m.warnf("sessions: the answer about a tool call was not delivered", "run_ref", lr.runRef)
	}
}

// claudeToolHookRegistration is the hooks member of the `initialize` request.
func claudeToolHookRegistration() map[string]any {
	timeout := int(ClaudeHookPEPCommandTimeout / time.Second)
	return map[string]any{
		"UserPromptSubmit": []any{map[string]any{"hookCallbackIds": []string{claudePromptHookCallback}}},
		"PreToolUse":       []any{map[string]any{"matcher": "*", "hookCallbackIds": []string{claudeToolHookCallback}, "timeout": timeout}},
	}
}

// registerClaudeToolHooks registers the callbacks before any input reaches the tool and
// waits until Claude Code confirms it. The answer also carries the tool's commands, which
// the "/" menu then has without asking again (older versions answer `initialize` once).
func (m *Module) registerClaudeToolHooks(ctx context.Context, lr *liveRun) error {
	c := &lr.commands
	if err := c.acquire(ctx); err != nil {
		return err
	}
	defer c.release()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(driverHandshakeBudget)
	}
	raw, err := m.askClaudeInitialize(ctx, lr, claudeToolHookRegistration(), deadline)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return ctx.Err()
		}
		// A tool that is ending did not refuse anything: it is said as for any other tool
		// that stops before it has started. Its stdin breaks a moment before its end is known.
		ended := errors.Is(err, errToolEnded)
		if !ended && lr.toolEndsWithin(claudeToolEndWait) {
			ended = true
		}
		if ended {
			return errors.New("sessions: Claude Code ended before it confirmed its tool-call hooks")
		}
		return refusalWithCause(claudeToolHooksRefusal(), err)
	}
	var env struct {
		Response struct {
			Subtype string `json:"subtype"`
			Error   string `json:"error"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return refusalWithCause(claudeToolHooksRefusal(), err)
	}
	// An answer over the line limit is an answer: only its catalog is lost.
	if env.Response.Subtype != "success" && env.Response.Error != claudeCatalogTooLong {
		return refusalWithCause(claudeToolHooksRefusal(), errors.New(clipCause(env.Response.Error)))
	}
	if items, _, err := parseClaudeCommands(raw); err == nil {
		c.items, c.at, c.ok, c.stale, c.failure = items, time.Now(), true, false, nil
	}
	return nil
}

// toolEndsWithin reports that the run's process ended, now or within wait.
func (lr *liveRun) toolEndsWithin(wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-lr.finalizedCh:
		return true
	case <-timer.C:
		return false
	}
}

// claudeOldestSupported is the oldest Claude Code this server supports, which honors both
// callbacks.
func claudeOldestSupported() string {
	facts, _ := driverfacts.Lookup(providerDriverClaude)
	return facts.SupportedFrom
}

func claudeToolHooksRefusal() *runErr {
	return &runErr{http.StatusConflict, "this Claude Code did not accept the check that Olivares AI makes before each tool call, so the session was not started; " +
		"install Claude Code " + claudeOldestSupported() + " or later and start it again"}
}

// claudeToolHooksUnproven ends a session whose tool calls a tool before it has asked either
// callback: it confirmed the registration and does not honor it.
func claudeToolHooksUnproven() string {
	return "this Claude Code calls tools without the check that Olivares AI makes before each one, so the session was stopped; " +
		"install Claude Code " + claudeOldestSupported() + " or later"
}

// toolHooksUnproven reports an assistant frame that calls a tool while no callback has been
// asked yet. A prompt asks one before the model answers, and the local commands that ask
// none call no tool.
func (lr *liveRun) toolHooksUnproven(data []byte) bool {
	h := &lr.toolHooks
	if !h.installed || !bytes.Contains(data, []byte(`"tool_use"`)) {
		return false
	}
	h.mu.Lock()
	confirmed := h.confirmed
	h.mu.Unlock()
	if confirmed {
		return false
	}
	var f struct {
		Message struct {
			Content []struct {
				Type string `json:"type"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(data, &f) != nil {
		return true // it names a tool and cannot be read
	}
	for _, block := range f.Message.Content {
		if block.Type == "tool_use" {
			return true
		}
	}
	return false
}

// oversizedHookCallback stands in for a callback question over the output line limit, so
// it is answered with a refusal and does not leave Claude Code waiting.
func oversizedHookCallback(prefix []byte) []byte {
	head := prefix[:min(len(prefix), 4<<10)]
	if !bytes.Contains(head, []byte(`"hook_callback"`)) {
		return nil
	}
	var kind, id, callback string
	one := func(into *string, path ...string) bool {
		values := toolResponseFields(prefix, path...)
		return len(values) == 1 && json.Unmarshal(values[0], into) == nil
	}
	if !one(&kind, "type") || kind != "control_request" || !one(&id, "request_id") || !one(&callback, "request", "callback_id") ||
		(callback != claudeToolHookCallback && callback != claudePromptHookCallback) {
		return nil
	}
	out, _ := json.Marshal(map[string]any{"type": kind, "request_id": id, "request": map[string]any{
		"subtype": "hook_callback", "callback_id": callback, "olivares_oversize": true,
	}})
	return out
}
