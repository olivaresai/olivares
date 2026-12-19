// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package modelprovider

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"testing"
)

func assertChatTextErrorP41(t *testing.T, err error, wantKind ChatTextErrorKind, wantField string) {
	t.Helper()
	var ce *ChatTextCodecError
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v, want *ChatTextCodecError", err)
	}
	if ce.Kind != wantKind || ce.Field != wantField {
		t.Fatalf("ChatTextCodecError = (%q, %q), want (%q, %q)", ce.Kind, ce.Field, wantKind, wantField)
	}
}

func TestPrepareChatTextRequestValidationP41(t *testing.T) {
	// Zero value contract.
	var zero PreparedChatTextRequest
	if !zero.IsZero() || zero.Bytes() != nil || zero.Digest() != ([sha256.Size]byte{}) {
		t.Fatalf("unexpected zero PreparedChatTextRequest")
	}

	// Invalid model values.
	for _, badModel := range []string{"", "gpt 4", "gpt\n4", "gpt\x004", string([]byte{0xff})} {
		_, err := PrepareChatTextRequest(ChatTextRequest{Model: badModel, Input: "hi", MaxCompletionTokens: 16})
		assertChatTextErrorP41(t, err, ChatTextInvalidRequest, "model")
	}

	// Invalid input values.
	for _, badInput := range []string{"", "   \t\n ", string([]byte{0xff, 0xfe})} {
		_, err := PrepareChatTextRequest(ChatTextRequest{Model: "gpt-4.1", Input: badInput, MaxCompletionTokens: 16})
		assertChatTextErrorP41(t, err, ChatTextInvalidRequest, "input")
	}

	// Non-positive MaxCompletionTokens.
	for _, badMax := range []int64{0, -1} {
		_, err := PrepareChatTextRequest(ChatTextRequest{Model: "gpt-4.1", Input: "hello", MaxCompletionTokens: badMax})
		assertChatTextErrorP41(t, err, ChatTextInvalidRequest, "max_completion_tokens")
	}

	// Valid request preserves exact input, produces defensive copy of Bytes, and matches SHA-256 Digest.
	prep, err := PrepareChatTextRequest(ChatTextRequest{
		Model:               "gpt-4.1",
		Input:               "  keep spaces  ",
		MaxCompletionTokens: 64,
	})
	if err != nil {
		t.Fatalf("PrepareChatTextRequest failed: %v", err)
	}
	if prep.IsZero() {
		t.Fatalf("prepared request must not be zero")
	}
	b1 := prep.Bytes()
	if prep.Digest() != sha256.Sum256(b1) {
		t.Fatalf("Digest mismatch")
	}
	b1[0] = 'X'
	if bytes.Equal(b1, prep.Bytes()) {
		t.Fatalf("Bytes() must return a caller-owned copy")
	}
}

func TestChatTextUnicodeValidP41(t *testing.T) {
	valid := []string{
		`{"a":"plain ascii"}`,
		`{"a":"\u0041\n\t\\"}`,
		`{"a":"\uD83D\uDE00"}`, // valid surrogate pair (U+1F600)
	}
	for _, s := range valid {
		if !chatTextUnicodeValid([]byte(s)) {
			t.Errorf("chatTextUnicodeValid(%s) = false, want true", s)
		}
	}

	invalid := []string{
		`{"a":"\uDC00"}`,       // lone low surrogate
		`{"a":"\uD800"}`,       // lone high surrogate at end
		`{"a":"\uD800abc"}`,    // high surrogate not followed by \u
		`{"a":"\uD800\u0041"}`, // high surrogate followed by non-low surrogate
	}
	for _, s := range invalid {
		if chatTextUnicodeValid([]byte(s)) {
			t.Errorf("chatTextUnicodeValid(%s) = true, want false", s)
		}
	}
}

func TestDecodeChatTextResponseErrorsP41(t *testing.T) {
	_, err := DecodeChatTextResponse([]byte(`{}`), 0)
	assertChatTextErrorP41(t, err, ChatTextInvalidLimit, "response")

	_, err = DecodeChatTextResponse([]byte(`{"a":1}`), 3)
	assertChatTextErrorP41(t, err, ChatTextLimitExceeded, "response")

	_, err = DecodeChatTextResponse([]byte(`{not-json`), 1024)
	assertChatTextErrorP41(t, err, ChatTextInvalidJSON, "response")

	_, err = DecodeChatTextResponse([]byte(`{"model":"m","x":"\uD800"}`), 1024)
	assertChatTextErrorP41(t, err, ChatTextInvalidJSON, "response")

	// Duplicate keys rejected by chatTextObject.
	dupKey := `{"model":"m","model":"m2","choices":[]}`
	_, err = DecodeChatTextResponse([]byte(dupKey), 1024)
	assertChatTextErrorP41(t, err, ChatTextInvalidResponse, "response")

	// Present error object rejected.
	_, err = DecodeChatTextResponse([]byte(`{"error":{"message":"bad"}}`), 1024)
	assertChatTextErrorP41(t, err, ChatTextInvalidResponse, "error")

	// Wrong object type.
	_, err = DecodeChatTextResponse([]byte(`{"object":"text_completion","model":"m","choices":[]}`), 1024)
	assertChatTextErrorP41(t, err, ChatTextInvalidResponse, "object")

	// Unsupported finish_reason (tool_calls) and unknown finish_reason.
	toolFinish := `{"model":"m","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"hi"}}]}`
	_, err = DecodeChatTextResponse([]byte(toolFinish), 1024)
	assertChatTextErrorP41(t, err, ChatTextUnsupportedResponse, "finish_reason")

	badFinish := `{"model":"m","choices":[{"index":0,"finish_reason":"mystery","message":{"role":"assistant","content":"hi"}}]}`
	_, err = DecodeChatTextResponse([]byte(badFinish), 1024)
	assertChatTextErrorP41(t, err, ChatTextInvalidResponse, "finish_reason")

	// Non-empty tool_calls in message is unsupported.
	withTools := `{"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"hi","tool_calls":[{"id":"1"}]}}]}`
	_, err = DecodeChatTextResponse([]byte(withTools), 1024)
	assertChatTextErrorP41(t, err, ChatTextUnsupportedResponse, "tool_calls")

	// Stopped with null content and no refusal is invalid.
	nullStop := `{"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":null}}]}`
	_, err = DecodeChatTextResponse([]byte(nullStop), 1024)
	assertChatTextErrorP41(t, err, ChatTextInvalidResponse, "message.content")
}

func TestDecodeChatTextResponseStatesAndUsageP41(t *testing.T) {
	// Full valid response with empty tool_calls array (allowed) and detailed usage counters.
	body := `{
		"object": "chat.completion",
		"model": "gpt-4.1",
		"choices": [{
			"index": 0,
			"finish_reason": "stop",
			"message": {"role": "assistant", "content": "hello", "tool_calls": []}
		}],
		"usage": {
			"prompt_tokens": 10,
			"completion_tokens": 5,
			"total_tokens": 15,
			"prompt_tokens_details": {"cached_tokens": 4, "audio_tokens": 0},
			"completion_tokens_details": {"reasoning_tokens": 2, "audio_tokens": 0, "accepted_prediction_tokens": 1, "rejected_prediction_tokens": 0}
		}
	}`
	resp, err := DecodeChatTextResponse([]byte(body), 4096)
	if err != nil {
		t.Fatalf("DecodeChatTextResponse failed: %v", err)
	}
	if resp.State != ChatTextStopped || resp.Text == nil || *resp.Text != "hello" || resp.Usage == nil {
		t.Fatalf("unexpected resp: %+v", resp)
	}
	if *resp.Usage.PromptTokens != 10 || *resp.Usage.PromptTokensDetails.CachedTokens != 4 || *resp.Usage.CompletionTokensDetails.ReasoningTokens != 2 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}

	// Refusal overrides state to ChatTextRefused while preserving FinishReason.
	refusalBody := `{"model":"gpt-4.1","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":null,"refusal":"cannot help"}}]}`
	refResp, err := DecodeChatTextResponse([]byte(refusalBody), 1024)
	if err != nil {
		t.Fatalf("refusal decode failed: %v", err)
	}
	if refResp.State != ChatTextRefused || refResp.FinishReason != "stop" || refResp.Refusal == nil || *refResp.Refusal != "cannot help" {
		t.Fatalf("unexpected refusal resp: %+v", refResp)
	}

	// Length and content_filter states allow null content.
	for _, tc := range []struct {
		reason string
		want   ChatTextState
	}{
		{"length", ChatTextLengthLimited},
		{"content_filter", ChatTextContentFiltered},
	} {
		raw := `{"model":"gpt-4.1","choices":[{"index":0,"finish_reason":"` + tc.reason + `","message":{"role":"assistant","content":null}}]}`
		r, err := DecodeChatTextResponse([]byte(raw), 1024)
		if err != nil || r.State != tc.want {
			t.Errorf("reason %q -> (%+v, %v), want state %q", tc.reason, r, err, tc.want)
		}
	}

	// Negative usage counter fails.
	negUsage := `{"model":"gpt-4.1","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":-1}}`
	_, err = DecodeChatTextResponse([]byte(negUsage), 1024)
	assertChatTextErrorP41(t, err, ChatTextInvalidResponse, "usage.prompt_tokens")

	// ChatTextCodecError.Error format.
	if got := chatTextError(ChatTextInvalidJSON, "response").Error(); got != "modelprovider: chat text: invalid_json (response)" {
		t.Errorf("Error() = %q", got)
	}
}
