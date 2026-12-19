// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type p36CostHook struct {
	reserveRes Reservation
	reserveErr error
	commits    atomic.Int32
	releases   atomic.Int32
	lastUsage  Usage
}

func (h *p36CostHook) Reserve(context.Context, Estimate) (Reservation, error) {
	if h.reserveErr != nil {
		return Reservation{}, h.reserveErr
	}
	return h.reserveRes, nil
}

func (h *p36CostHook) Commit(_ context.Context, _ Reservation, actual Usage) error {
	h.commits.Add(1)
	h.lastUsage = actual
	return nil
}

func (h *p36CostHook) Release(context.Context, Reservation) error {
	h.releases.Add(1)
	return nil
}

func TestReadSSEAndParsersP36(t *testing.T) {
	// readSSE: leading blank lines, comments, CRLF, multi-line data.
	raw := "\r\n: keepalive\r\nevent: content_block_delta\r\ndata: line1\r\ndata: line2\r\n\r\n"
	name, data, err := readSSE(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("readSSE: %v", err)
	}
	if name != "content_block_delta" || data != "line1\nline2" {
		t.Errorf("readSSE = (%q, %q), want (content_block_delta, line1\\nline2)", name, data)
	}

	// parseOpenAISSE: text delta, usage-only, finish_reason stop, [DONE], invalid JSON.
	oaiStream := strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"hello"}}]}`,
		"",
		`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
		"",
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		"",
		`data: [DONE]`,
		"",
	}, "\n") + "\n"
	oaiReader := bufio.NewReader(strings.NewReader(oaiStream))

	ev1, err := parseOpenAISSE(oaiReader)
	if err != nil || ev1.Type != EventTextDelta || ev1.Text != "hello" {
		t.Fatalf("oai ev1 = (%+v, %v)", ev1, err)
	}
	ev2, err := parseOpenAISSE(oaiReader)
	if err != nil || ev2.Type != EventUsage || ev2.Usage == nil || ev2.Usage.InputTokens != 10 || ev2.Usage.OutputTokens != 5 {
		t.Fatalf("oai ev2 = (%+v, %v)", ev2, err)
	}
	ev3, err := parseOpenAISSE(oaiReader)
	if err != nil || ev3.Type != EventStop {
		t.Fatalf("oai ev3 = (%+v, %v)", ev3, err)
	}
	if _, err := parseOpenAISSE(oaiReader); !errors.Is(err, io.EOF) {
		t.Fatalf("oai [DONE] err = %v, want io.EOF", err)
	}
	if _, err := parseOpenAISSE(bufio.NewReader(strings.NewReader("data: {bad\n\n"))); err == nil {
		t.Error("expected error for invalid OpenAI SSE JSON")
	}

	// parseAnthropicSSE: skip ping, message_start usage, delta text, message_delta usage, error, message_stop.
	anthStream := strings.Join([]string{
		"event: ping",
		`data: {"type":"ping"}`,
		"",
		"event: message_start",
		`data: {"message":{"usage":{"input_tokens":12,"output_tokens":0}}}`,
		"",
		"event: content_block_delta",
		`data: {"delta":{"type":"text_delta","text":"world"}}`,
		"",
		"event: message_delta",
		`data: {"delta":{},"usage":{"output_tokens":7}}`,
		"",
		"event: message_stop",
		`data: {}`,
		"",
	}, "\n") + "\n"
	anthReader := bufio.NewReader(strings.NewReader(anthStream))

	a1, err := parseAnthropicSSE(anthReader)
	if err != nil || a1.Usage == nil || a1.Usage.InputTokens != 12 {
		t.Fatalf("anthropic a1 = (%+v, %v)", a1, err)
	}
	a2, err := parseAnthropicSSE(anthReader)
	if err != nil || a2.Type != EventTextDelta || a2.Text != "world" {
		t.Fatalf("anthropic a2 = (%+v, %v)", a2, err)
	}
	a3, err := parseAnthropicSSE(anthReader)
	if err != nil || a3.Type != EventUsage || a3.Usage == nil || a3.Usage.OutputTokens != 7 {
		t.Fatalf("anthropic a3 = (%+v, %v)", a3, err)
	}
	if _, err := parseAnthropicSSE(anthReader); !errors.Is(err, io.EOF) {
		t.Fatalf("anthropic message_stop err = %v, want io.EOF", err)
	}
	if _, err := parseAnthropicSSE(bufio.NewReader(strings.NewReader("event: error\ndata: {}\n\n"))); err == nil {
		t.Error("expected error for anthropic error event")
	}
	if _, err := parseAnthropicSSE(bufio.NewReader(strings.NewReader("event: content_block_delta\ndata: {bad\n\n"))); err == nil {
		t.Error("expected error for invalid anthropic JSON")
	}

	// parseOllamaNDJSON: blank lines skipped, text delta, done with usage, invalid JSON.
	olStream := "\n  \n" + `{"message":{"content":"hi"},"done":false}` + "\n" +
		`{"message":{"content":""},"done":true,"prompt_eval_count":9,"eval_count":4}` + "\n"
	olReader := bufio.NewReader(strings.NewReader(olStream))

	o1, err := parseOllamaNDJSON(olReader)
	if err != nil || o1.Type != EventTextDelta || o1.Text != "hi" {
		t.Fatalf("ollama o1 = (%+v, %v)", o1, err)
	}
	o2, err := parseOllamaNDJSON(olReader)
	if err != nil || o2.Type != EventStop || o2.Usage == nil || o2.Usage.InputTokens != 9 || o2.Usage.OutputTokens != 4 {
		t.Fatalf("ollama o2 = (%+v, %v)", o2, err)
	}
	if _, err := parseOllamaNDJSON(bufio.NewReader(strings.NewReader("{bad\n"))); err == nil {
		t.Error("expected error for invalid Ollama NDJSON")
	}
}

func TestPullStreamLifecycleP36(t *testing.T) {
	// Normal completion commits once and tracks usage; subsequent Recv returns EOF; Close is idempotent.
	hook := &p36CostHook{reserveRes: Reservation{Allowed: true, Handle: "h1"}}
	body := io.NopCloser(strings.NewReader(
		`{"message":{"content":"tok"},"done":false}` + "\n" +
			`{"message":{"content":""},"done":true,"prompt_eval_count":15,"eval_count":6}` + "\n",
	))
	ps := newPullStream(context.Background(), body, parseOllamaNDJSON, hook, Reservation{Allowed: true, Handle: "h1"})

	ev, err := ps.Recv()
	if err != nil || ev.Text != "tok" {
		t.Fatalf("Recv 1 = (%+v, %v)", ev, err)
	}
	ev, err = ps.Recv()
	if err != nil || ev.Type != EventStop {
		t.Fatalf("Recv 2 = (%+v, %v)", ev, err)
	}
	if _, err := ps.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("Recv 3 = %v, want io.EOF", err)
	}
	if got := ps.Usage(); got.InputTokens != 15 || got.OutputTokens != 6 {
		t.Errorf("Usage() = %+v, want {15, 6}", got)
	}
	if hook.commits.Load() != 1 || hook.releases.Load() != 0 {
		t.Errorf("commits=%d releases=%d, want 1/0", hook.commits.Load(), hook.releases.Load())
	}
	if err := ps.Close(); err != nil {
		t.Errorf("Close 1: %v", err)
	}
	if err := ps.Close(); err != nil {
		t.Errorf("Close 2: %v", err)
	}
	if _, err := ps.Recv(); err == nil {
		t.Error("expected error on Recv after Close")
	}

	// Closing before completion releases reservation.
	hookRel := &p36CostHook{}
	psRel := newPullStream(context.Background(), io.NopCloser(strings.NewReader("")), parseOllamaNDJSON, hookRel, Reservation{Allowed: true})
	_ = psRel.Close()
	if hookRel.releases.Load() != 1 || hookRel.commits.Load() != 0 {
		t.Errorf("early close: commits=%d releases=%d, want 0/1", hookRel.commits.Load(), hookRel.releases.Load())
	}

	// Parser error releases reservation.
	hookErr := &p36CostHook{}
	psErr := newPullStream(context.Background(), io.NopCloser(strings.NewReader("{bad\n")), parseOllamaNDJSON, hookErr, Reservation{Allowed: true})
	if _, err := psErr.Recv(); err == nil {
		t.Error("expected parser error from Recv")
	}
	if hookErr.releases.Load() != 1 {
		t.Errorf("expected release on parser error, got %d", hookErr.releases.Load())
	}
	_ = psErr.Close()
}

func TestCostHookAndTransportHelpersP36(t *testing.T) {
	if _, ok := hookOrNop(nil).(NopCostHook); !ok {
		t.Error("hookOrNop(nil) did not return NopCostHook")
	}
	nop := NopCostHook{}
	res, err := nop.Reserve(context.Background(), Estimate{Model: "m", MaxTokens: 10})
	if err != nil || !res.Allowed || res.Handle != "nop" {
		t.Errorf("NopCostHook.Reserve = (%+v, %v)", res, err)
	}
	if err := nop.Commit(context.Background(), res, Usage{}); err != nil {
		t.Errorf("NopCostHook.Commit: %v", err)
	}
	if err := nop.Release(context.Background(), res); err != nil {
		t.Errorf("NopCostHook.Release: %v", err)
	}

	req := MessageRequest{Model: "gpt-4o", Messages: []Message{{Role: "user", Content: "hi"}}, MaxTokens: 64}
	if est := estimateOf(req); est.Model != "gpt-4o" || est.MaxTokens != 64 {
		t.Errorf("estimateOf = %+v", est)
	}

	// Denied with default reason and custom reason.
	deniedDefault := &p36CostHook{reserveRes: Reservation{Allowed: false}}
	if _, err := reserveOrDeny(context.Background(), deniedDefault, req); err == nil || !strings.Contains(err.Error(), "budget denied") {
		t.Errorf("expected default budget denied error, got %v", err)
	}
	deniedCustom := &p36CostHook{reserveRes: Reservation{Allowed: false, Reason: "daily cap"}}
	if _, err := reserveOrDeny(context.Background(), deniedCustom, req); err == nil || !strings.Contains(err.Error(), "daily cap") {
		t.Errorf("expected custom reason error, got %v", err)
	}
	errHook := &p36CostHook{reserveErr: context.Canceled}
	if _, err := reserveOrDeny(context.Background(), errHook, req); err == nil {
		t.Error("expected mapped error when Reserve fails")
	}

	// newHTTPDriver empty base URL and Descriptor transports.
	if _, err := newHTTPDriver(Config{}, DriverOpenAICompat, ProtocolOpenAICompat, "/v1/chat/completions", nil); err == nil {
		t.Error("expected error for empty BaseURL")
	}
	dOl, err := NewOllama(Config{BaseURL: "http://127.0.0.1:11434"})
	if err != nil {
		t.Fatalf("NewOllama: %v", err)
	}
	if desc := dOl.Descriptor(); len(desc.Transports) != 1 || desc.Transports[0] != TransportHTTP {
		t.Errorf("Ollama Descriptor transports = %v, want [http]", desc.Transports)
	}
	dOai, err := NewOpenAICompat(Config{BaseURL: "http://127.0.0.1:8080/v1"})
	if err != nil {
		t.Fatalf("NewOpenAICompat: %v", err)
	}
	if desc := dOai.Descriptor(); len(desc.Transports) != 2 {
		t.Errorf("OpenAI Descriptor transports = %v, want [http sse]", desc.Transports)
	}

	var target map[string]string
	if err := decodeJSON(json.RawMessage(`{invalid`), &target); err == nil {
		t.Error("expected decodeJSON error on invalid JSON")
	}

	// Ollama StreamMessage end-to-end via httptest (NDJSON success + 429 error).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Custom") == "fail" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`rate limited`))
			return
		}
		_, _ = w.Write([]byte(`{"message":{"content":"ok"},"done":true,"prompt_eval_count":3,"eval_count":2}` + "\n"))
	}))
	defer srv.Close()

	olOK, err := NewOllama(Config{BaseURL: srv.URL, Headers: map[string]string{"X-Custom": "pass"}})
	if err != nil {
		t.Fatalf("NewOllama ok: %v", err)
	}
	st, err := olOK.StreamMessage(context.Background(), req)
	if err != nil {
		t.Fatalf("Ollama StreamMessage: %v", err)
	}
	ev, err := st.Recv()
	if err != nil || ev.Type != EventStop || ev.Text != "ok" {
		t.Fatalf("Ollama stream Recv = (%+v, %v)", ev, err)
	}
	_ = st.Close()

	olFail, err := NewOllama(Config{BaseURL: srv.URL, Headers: map[string]string{"X-Custom": "fail"}})
	if err != nil {
		t.Fatalf("NewOllama fail: %v", err)
	}
	if _, err := olFail.StreamMessage(context.Background(), req); err == nil {
		t.Error("expected error for 429 Ollama StreamMessage")
	}
}
