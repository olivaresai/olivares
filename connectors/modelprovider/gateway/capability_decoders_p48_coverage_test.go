// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func TestScanObjectAndScanArrayEdgeCasesP48(t *testing.T) {
	obj, kind := scanObject([]byte(`{"model":"gpt-4o","max_tokens":64}`))
	if kind != scanOK || len(obj) != 2 {
		t.Fatalf("scanObject(valid) = (%v, %v), want scanOK with 2 keys", obj, kind)
	}

	if _, kind := scanObject([]byte(`{"model":"a","model":"b"}`)); kind != scanDuplicate {
		t.Fatalf("scanObject(duplicate) kind = %v, want scanDuplicate", kind)
	}
	if _, kind := scanObject([]byte(`[1,2,3]`)); kind != scanNotObject {
		t.Fatalf("scanObject(array) kind = %v, want scanNotObject", kind)
	}
	if _, kind := scanObject([]byte(`{"a":1} {"b":2}`)); kind != scanSyntax {
		t.Fatalf("scanObject(trailing) kind = %v, want scanSyntax", kind)
	}
	if _, kind := scanObject([]byte(`{bad`)); kind != scanSyntax {
		t.Fatalf("scanObject(syntax) kind = %v, want scanSyntax", kind)
	}

	arr, kind := scanArray([]byte(`[{"role":"user","content":"hi"}]`))
	if kind != scanOK || len(arr) != 1 {
		t.Fatalf("scanArray(valid) = (%v, %v), want scanOK with 1 item", arr, kind)
	}
	if _, kind := scanArray([]byte(`{"not":"array"}`)); kind != scanNotObject {
		t.Fatalf("scanArray(object) kind = %v, want scanNotObject", kind)
	}
	if _, kind := scanArray([]byte(`[1] [2]`)); kind != scanSyntax {
		t.Fatalf("scanArray(trailing) kind = %v, want scanSyntax", kind)
	}
	if _, kind := scanArray([]byte(`[1,`)); kind != scanSyntax {
		t.Fatalf("scanArray(syntax) kind = %v, want scanSyntax", kind)
	}
}

func TestAdmitRefuseUnsupportedAndParseTextP48(t *testing.T) {
	valid := []byte(`{"model":"m1","max_tokens":128,"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hello"},{"role":"assistant","content":"hi"}]}`)
	req, err := admit(valid)
	if err != nil {
		t.Fatalf("admit(valid) err = %v", err)
	}
	if req.Model != "m1" || req.MaxTokens != 128 || len(req.Messages) != 3 {
		t.Fatalf("admit(valid) req = %+v", req)
	}

	refusedPayloads := map[string]string{
		"extra_top_key":     `{"model":"m1","messages":[{"role":"user","content":"hi"}],"tools":[]}`,
		"stream_flag":       `{"model":"m1","messages":[{"role":"user","content":"hi"}],"stream":false}`,
		"duplicate_top_key": `{"model":"m1","model":"m2","messages":[{"role":"user","content":"hi"}]}`,
		"non_object_root":   `["not","an","object"]`,
		"messages_not_arr":  `{"model":"m1","messages":"hello"}`,
		"msg_not_object":    `{"model":"m1","messages":["hello"]}`,
		"bad_role":          `{"model":"m1","messages":[{"role":"tool","content":"hi"}]}`,
		"non_string_body":   `{"model":"m1","messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`,
		"extra_msg_key":     `{"model":"m1","messages":[{"role":"user","content":"hi","name":"alice"}]}`,
	}
	for name, body := range refusedPayloads {
		err := refuseUnsupported([]byte(body))
		var ge *Error
		if !errors.As(err, &ge) || ge.Code != CodeNotImplemented || ge.HTTPStatus != http.StatusNotImplemented {
			t.Errorf("refuseUnsupported(%s) = %v, want CodeNotImplemented", name, err)
		}
	}

	var syntaxErr *Error
	if err := refuseUnsupported([]byte(`{invalid`)); !errors.As(err, &syntaxErr) || syntaxErr.Code != CodeBadRequest {
		t.Fatalf("refuseUnsupported(syntax) = %v, want CodeBadRequest", err)
	}

	if _, err := parseText([]byte(`{invalid`)); !errors.As(err, &syntaxErr) || syntaxErr.Code != CodeBadRequest {
		t.Fatalf("parseText(syntax) = %v, want CodeBadRequest", err)
	}

	for _, r := range []string{"system", "user", "assistant"} {
		if !textRole(r) {
			t.Errorf("textRole(%q) = false, want true", r)
		}
	}
	for _, r := range []string{"", "tool", "developer", "USER"} {
		if textRole(r) {
			t.Errorf("textRole(%q) = true, want false", r)
		}
	}

	var toErr *Error
	if err := textOnly(); !errors.As(err, &toErr) || toErr.Code != CodeNotImplemented || toErr.HTTPStatus != http.StatusNotImplemented {
		t.Fatalf("textOnly() = %v", err)
	}
}

func TestDecodeAnthropicOllamaOpenAIAndCopyHeadersP48(t *testing.T) {
	// decodeAnthropic: concatenates text blocks only, defaults empty role to assistant.
	antRaw := json.RawMessage(`{"id":"msg_1","model":"claude-sonnet","content":[{"type":"thinking","text":"ignored"},{"type":"text","text":"hello "},{"type":"text","text":"world"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	antResp, err := decodeAnthropic(antRaw)
	if err != nil {
		t.Fatalf("decodeAnthropic: %v", err)
	}
	if antResp.ID != "msg_1" || antResp.Role != "assistant" || antResp.Text != "hello world" || antResp.Stop != "end_turn" || antResp.Usage.InputTokens != 10 || antResp.Usage.OutputTokens != 5 {
		t.Fatalf("decodeAnthropic = %+v", antResp)
	}
	if _, err := decodeAnthropic(json.RawMessage(`{bad`)); err == nil {
		t.Fatalf("decodeAnthropic(bad) expected error")
	}

	// decodeOllama: maps counts, defaults empty role to assistant.
	olRaw := json.RawMessage(`{"model":"llama3","message":{"content":"pong"},"done":true,"prompt_eval_count":12,"eval_count":4}`)
	olResp, err := decodeOllama(olRaw)
	if err != nil {
		t.Fatalf("decodeOllama: %v", err)
	}
	if olResp.Model != "llama3" || olResp.Role != "assistant" || olResp.Text != "pong" || olResp.Usage.InputTokens != 12 || olResp.Usage.OutputTokens != 4 {
		t.Fatalf("decodeOllama = %+v", olResp)
	}
	if _, err := decodeOllama(json.RawMessage(`{bad`)); err == nil {
		t.Fatalf("decodeOllama(bad) expected error")
	}

	// decodeOpenAI: choice 0 + usage, and empty choices fallback.
	oaRaw := json.RawMessage(`{"id":"chatcmpl_1","model":"gpt-4o","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`)
	oaResp, err := decodeOpenAI(oaRaw)
	if err != nil {
		t.Fatalf("decodeOpenAI: %v", err)
	}
	if oaResp.ID != "chatcmpl_1" || oaResp.Role != "assistant" || oaResp.Text != "ok" || oaResp.Stop != "stop" || oaResp.Usage.InputTokens != 7 || oaResp.Usage.OutputTokens != 3 {
		t.Fatalf("decodeOpenAI = %+v", oaResp)
	}
	oaEmpty, err := decodeOpenAI(json.RawMessage(`{"id":"chatcmpl_2","model":"gpt-4o","choices":[]}`))
	if err != nil || oaEmpty.Role != "assistant" || oaEmpty.Text != "" || oaEmpty.Usage.InputTokens != 0 {
		t.Fatalf("decodeOpenAI(empty choices) = (%+v, %v)", oaEmpty, err)
	}
	if _, err := decodeOpenAI(json.RawMessage(`{bad`)); err == nil {
		t.Fatalf("decodeOpenAI(bad) expected error")
	}

	// copyHeaders: nil/empty returns nil; non-empty returns independent copy.
	if got := copyHeaders(nil); got != nil {
		t.Fatalf("copyHeaders(nil) = %v, want nil", got)
	}
	if got := copyHeaders(map[string]string{}); got != nil {
		t.Fatalf("copyHeaders(empty) = %v, want nil", got)
	}
	orig := map[string]string{"X-Test": "1"}
	cp := copyHeaders(orig)
	cp["X-Test"] = "2"
	if orig["X-Test"] != "1" {
		t.Fatalf("copyHeaders did not clone map")
	}
}
