// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

type timeoutErrP49 struct{}

func (timeoutErrP49) Error() string { return "deadline reached" }
func (timeoutErrP49) Timeout() bool { return true }

func TestChatTextModelAndUnicodeHelpersP49(t *testing.T) {
	if !chatTextModelValid("gpt-4.1-mini") || !chatTextModelValid("claude-3-7-sonnet") {
		t.Fatalf("expected valid model IDs to pass")
	}
	for _, bad := range []string{"", "has space", "has\ttab", "has\nnewline", "bad\x00ctrl", string([]byte{0xff, 0xfe})} {
		if chatTextModelValid(bad) {
			t.Fatalf("chatTextModelValid(%q) = true, want false", bad)
		}
	}

	if chatTextPresent(nil) || chatTextPresent(json.RawMessage("null")) || chatTextPresent(json.RawMessage("  null  ")) {
		t.Fatalf("expected nil/null raw messages not to be present")
	}
	if !chatTextPresent(json.RawMessage(`""`)) || !chatTextPresent(json.RawMessage(`0`)) {
		t.Fatalf("expected non-null raw messages to be present")
	}

	if !chatTextUnicodeValid([]byte(`{"text":"plain \u0041 \uD83D\uDE00 \\n"}`)) {
		t.Fatalf("expected valid BMP and surrogate pair escapes to pass")
	}
	badUnicode := [][]byte{
		[]byte(`{"text":"\uDC00"}`),
		[]byte(`{"text":"\uD800"}`),
		[]byte(`{"text":"\uD800abc"}`),
		[]byte(`{"text":"\uD800\u0041"}`),
	}
	for _, raw := range badUnicode {
		if chatTextUnicodeValid(raw) {
			t.Fatalf("chatTextUnicodeValid(%s) = true, want false", string(raw))
		}
	}
}

func TestChatTextUnsupportedStringCounterUsageP49(t *testing.T) {
	if err := chatTextUnsupported(map[string]json.RawMessage{
		"tool_calls": json.RawMessage(`[]`),
		"audio":      json.RawMessage(`null`),
	}); err != nil {
		t.Fatalf("empty tool_calls and null audio should be allowed: %v", err)
	}
	for _, field := range []string{"tools", "function_call", "audio", "tool_calls"} {
		err := chatTextUnsupported(map[string]json.RawMessage{
			field: json.RawMessage(`[{"id":"1"}]`),
		})
		var ce *ChatTextCodecError
		if !errors.As(err, &ce) || ce.Kind != ChatTextUnsupportedResponse || ce.Field != field {
			t.Fatalf("chatTextUnsupported(%s) = %v, want unsupported_response(%s)", field, err, field)
		}
	}

	if s, err := chatTextString(json.RawMessage("null"), "content"); err != nil || s != nil {
		t.Fatalf("chatTextString(null) = (%v, %v), want (nil, nil)", s, err)
	}
	if s, err := chatTextString(json.RawMessage(`"ok"`), "content"); err != nil || s == nil || *s != "ok" {
		t.Fatalf("chatTextString(ok) = (%v, %v)", s, err)
	}
	if _, err := chatTextString(json.RawMessage(`[{"type":"text"}]`), "content"); err == nil {
		t.Fatalf("chatTextString(array) expected error")
	}

	if n, err := chatTextCounter(json.RawMessage("null"), "usage.prompt_tokens"); err != nil || n != nil {
		t.Fatalf("chatTextCounter(null) = (%v, %v), want (nil, nil)", n, err)
	}
	if n, err := chatTextCounter(json.RawMessage("0"), "usage.prompt_tokens"); err != nil || n == nil || *n != 0 {
		t.Fatalf("chatTextCounter(0) = (%v, %v)", n, err)
	}
	if _, err := chatTextCounter(json.RawMessage("-1"), "usage.prompt_tokens"); err == nil {
		t.Fatalf("chatTextCounter(-1) expected error")
	}

	usageRaw := json.RawMessage(`{
		"prompt_tokens": 12,
		"completion_tokens": 8,
		"total_tokens": 20,
		"prompt_tokens_details": {"cached_tokens": 4, "audio_tokens": 0},
		"completion_tokens_details": {"reasoning_tokens": 3, "audio_tokens": 0, "accepted_prediction_tokens": 1, "rejected_prediction_tokens": 2}
	}`)
	u, err := chatTextUsage(usageRaw)
	if err != nil {
		t.Fatalf("chatTextUsage valid unexpected error: %v", err)
	}
	if u == nil || u.PromptTokens == nil || *u.PromptTokens != 12 || u.PromptTokensDetails == nil || *u.PromptTokensDetails.CachedTokens != 4 ||
		u.CompletionTokensDetails == nil || *u.CompletionTokensDetails.ReasoningTokens != 3 || *u.CompletionTokensDetails.RejectedPredictionTokens != 2 {
		t.Fatalf("chatTextUsage decoded unexpected struct: %+v", u)
	}
	if _, err := chatTextUsage(json.RawMessage(`{"prompt_tokens_details":{"cached_tokens":-2}}`)); err == nil {
		t.Fatalf("expected negative cached_tokens to fail")
	}
	if _, err := chatTextUsage(json.RawMessage(`{"prompt_tokens":1,"prompt_tokens":2}`)); err == nil {
		t.Fatalf("expected duplicate usage key to fail")
	}
}

func TestChatEndpointAndBearerValidationP49(t *testing.T) {
	if !chatEndpointValid("https://api.example.test/v1/chat/completions", false) {
		t.Fatalf("expected valid https endpoint")
	}
	if chatEndpointValid("http://127.0.0.1:8080/v1/chat/completions", false) {
		t.Fatalf("expected http endpoint rejected when allowHTTP=false")
	}
	if !chatEndpointValid("http://127.0.0.1:8080/v1/chat/completions", true) {
		t.Fatalf("expected http endpoint accepted when allowHTTP=true")
	}
	badEndpoints := []string{
		"",
		"/relative/path",
		"https://api.example.test/v1?x=1",
		"https://api.example.test/v1#frag",
		"https://user:pass@api.example.test/v1",
		"https://api.example.test:/v1",
		"https://api.example.test:0/v1",
		"https://api.example.test:65536/v1",
		"ftp://api.example.test/v1",
	}
	for _, ep := range badEndpoints {
		if chatEndpointValid(ep, true) {
			t.Fatalf("chatEndpointValid(%q, true) = true, want false", ep)
		}
	}

	for _, good := range []string{"abcDEF012-._~+/", "token==", "a="} {
		if !chatBearerValid(good) {
			t.Fatalf("chatBearerValid(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "=", "==", "tok=en", "has space", "bad\r\n", "nonascii-\u00e9"} {
		if chatBearerValid(bad) {
			t.Fatalf("chatBearerValid(%q) = true, want false", bad)
		}
	}
}

func TestChatRetryAfterAndTransportFailureP49(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	if d, ok := chatRetryAfter("120", now); !ok || d != 120*time.Second {
		t.Fatalf("chatRetryAfter(120) = (%v, %v), want (120s, true)", d, ok)
	}
	if _, ok := chatRetryAfter("86401", now); ok {
		t.Fatalf("chatRetryAfter(>24h) should fail")
	}
	if _, ok := chatRetryAfter("", now); ok {
		t.Fatalf("chatRetryAfter(empty) should fail")
	}
	if _, ok := chatRetryAfter(strings.Repeat("1", 65), now); ok {
		t.Fatalf("chatRetryAfter(>64 bytes) should fail")
	}

	futureDate := now.Add(45 * time.Second).Format(http.TimeFormat)
	if d, ok := chatRetryAfter(futureDate, now); !ok || d != 45*time.Second {
		t.Fatalf("chatRetryAfter(future HTTP-date) = (%v, %v), want (45s, true)", d, ok)
	}
	pastDate := now.Add(-10 * time.Second).Format(http.TimeFormat)
	if d, ok := chatRetryAfter(pastDate, now); !ok || d != 0 {
		t.Fatalf("chatRetryAfter(past HTTP-date) = (%v, %v), want (0, true)", d, ok)
	}
	tooFarDate := now.Add(25 * time.Hour).Format(http.TimeFormat)
	if _, ok := chatRetryAfter(tooFarDate, now); ok {
		t.Fatalf("chatRetryAfter(>24h HTTP-date) should fail")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	fCancel := chatTransportFailure(canceledCtx, errors.New("boom"), ChatTransportNetwork, true, 502)
	if fCancel.Kind != ChatTransportCanceled || !fCancel.Attempted || fCancel.StatusCode != 502 {
		t.Fatalf("unexpected canceled failure: %+v", fCancel)
	}

	fTimeout := chatTransportFailure(context.Background(), timeoutErrP49{}, ChatTransportRead, true, 200)
	if fTimeout.Kind != ChatTransportTimeout || !fTimeout.Attempted || fTimeout.StatusCode != 200 {
		t.Fatalf("unexpected timeout failure: %+v", fTimeout)
	}

	fFallback := chatTransportFailure(context.Background(), errors.New("eof"), ChatTransportRead, false, 0)
	if fFallback.Kind != ChatTransportRead || fFallback.Attempted {
		t.Fatalf("unexpected fallback failure: %+v", fFallback)
	}

	if got := (&ChatTextCodecError{Kind: ChatTextInvalidJSON, Field: "response"}).Error(); got != "modelprovider: chat text: invalid_json (response)" {
		t.Fatalf("ChatTextCodecError.Error() = %q", got)
	}
	if got := (&ChatTransportError{Kind: ChatTransportHTTP}).Error(); got != "modelprovider: chat transport: http_status" {
		t.Fatalf("ChatTransportError.Error() = %q", got)
	}
}
