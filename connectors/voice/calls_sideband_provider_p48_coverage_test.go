// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package voice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type roundTripFuncP48 func(*http.Request) (*http.Response, error)

func (f roundTripFuncP48) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCallWebhookHeaderAndBase64HelpersP48(t *testing.T) {
	ev := CallWebhookEvent{
		SIPHeaders: []SIPHeader{
			{Name: "from", Value: "sip:alice@example.com"},
			{Name: "From", Value: "sip:second@example.com"},
			{Name: "CALL-ID", Value: "call-123"},
		},
	}
	if got := ev.sipHeader("FROM"); got != "sip:alice@example.com" {
		t.Fatalf("sipHeader(FROM) = %q, want first match", got)
	}
	if got := ev.sipHeader("call-id"); got != "call-123" {
		t.Fatalf("sipHeader(call-id) = %q, want call-123", got)
	}
	if got := ev.sipHeader("To"); got != "" {
		t.Fatalf("sipHeader(To) = %q, want empty", got)
	}

	h := http.Header{
		"webhook-id":    {"msg_1"},
		"X-Empty-Slice": {},
		"Canonical-Key": {"val_canon"},
	}
	if got := headerValue(h, "Canonical-Key"); got != "val_canon" {
		t.Fatalf("headerValue(Canonical-Key) = %q, want val_canon", got)
	}
	if got := headerValue(h, "WEBHOOK-ID"); got != "msg_1" {
		t.Fatalf("headerValue(WEBHOOK-ID) = %q, want msg_1", got)
	}
	if got := headerValue(h, "x-empty-slice"); got != "" {
		t.Fatalf("headerValue(x-empty-slice) = %q, want empty", got)
	}
	if got := headerValue(h, "missing"); got != "" {
		t.Fatalf("headerValue(missing) = %q, want empty", got)
	}

	raw := []byte("hello-world")
	padded := base64.StdEncoding.EncodeToString(raw)
	unpadded := base64.RawStdEncoding.EncodeToString(raw)
	for name, enc := range map[string]string{"padded": padded, "unpadded": unpadded} {
		got, err := decodeBase64(enc)
		if err != nil {
			t.Fatalf("decodeBase64(%s) unexpected err: %v", name, err)
		}
		if string(got) != string(raw) {
			t.Fatalf("decodeBase64(%s) = %q, want %q", name, got, raw)
		}
	}
	if _, err := decodeBase64("!!!not-base64!!!"); err == nil {
		t.Fatalf("decodeBase64(invalid) expected error, got nil")
	}

	key := []byte("secret-key-bytes")
	gotMAC := computeCallWebhookMAC(key, "msg_1", "1700000000", []byte(`{"a":1}`))
	wantMAC := hmac.New(sha256.New, key)
	wantMAC.Write([]byte(`msg_1.1700000000.{"a":1}`))
	if !hmac.Equal(gotMAC, wantMAC.Sum(nil)) {
		t.Fatalf("computeCallWebhookMAC mismatch")
	}
}

func TestNormalizeSidebandBaseAndDialerValidationP48(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "", want: openaiDefaultSidebandBase},
		{in: "   ", want: openaiDefaultSidebandBase},
		{in: "https://api.example.com/", want: "wss://api.example.com"},
		{in: "http://localhost:8080///", want: "ws://localhost:8080"},
		{in: "wss://realtime.example.com/base/", want: "wss://realtime.example.com/base"},
		{in: "ws://127.0.0.1:9000", want: "ws://127.0.0.1:9000"},
		{in: "://bad-url", want: "://bad-url"},
	}
	for _, tc := range cases {
		if got := normalizeSidebandBase(tc.in); got != tc.want {
			t.Errorf("normalizeSidebandBase(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	dialer := NewOpenAISidebandDialer("sk-test", "https://api.example.com")
	if _, err := dialer(context.Background(), "   "); err == nil || !strings.Contains(err.Error(), "missing call id") {
		t.Fatalf("dialer with blank callID err = %v, want missing call id", err)
	}
}

func TestDefaultTransportAndEmptyEventStreamP48(t *testing.T) {
	def := defaultTransport(nil)
	hc, ok := def.(*http.Client)
	if !ok {
		t.Fatalf("defaultTransport(nil) type = %T, want *http.Client", def)
	}
	if hc.Timeout != defaultTimeout {
		t.Fatalf("defaultTransport(nil).Timeout = %v, want %v", hc.Timeout, defaultTimeout)
	}

	custom := roundTripFuncP48(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("unused")
	})
	if got := defaultTransport(custom); got == nil {
		t.Fatalf("defaultTransport(custom) returned nil")
	}

	ch := emptyEventStream()
	if ev, ok := <-ch; ok {
		t.Fatalf("emptyEventStream() yielded event %+v, want closed empty channel", ev)
	}
}

func TestCallClientPostValidationAndErrorPathsP48(t *testing.T) {
	var seenReq *http.Request
	var seenBody string
	okTransport := roundTripFuncP48(func(req *http.Request) (*http.Response, error) {
		seenReq = req
		if req.Body != nil {
			b, _ := io.ReadAll(req.Body)
			seenBody = string(b)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	})

	client := CallClient{
		APIKey:    "test-key",
		BaseURL:   "https://calls.example.com///",
		Transport: okTransport,
	}
	if err := client.post(context.Background(), "  ", "hangup", nil); err == nil || !strings.Contains(err.Error(), "missing call id") {
		t.Fatalf("post with blank callID err = %v, want missing call id", err)
	}

	if err := client.post(context.Background(), "call/1", "accept", []byte(`{"type":"realtime"}`)); err != nil {
		t.Fatalf("post(accept) unexpected err: %v", err)
	}
	if seenReq == nil || seenReq.URL.String() != "https://calls.example.com/v1/realtime/calls/call%2F1/accept" {
		t.Fatalf("post(accept) URL = %v", seenReq)
	}
	if got := seenReq.Header.Get("Authorization"); got != "Bearer test-key" {
		t.Fatalf("Authorization = %q, want Bearer test-key", got)
	}
	if got := seenReq.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	if seenBody != `{"type":"realtime"}` {
		t.Fatalf("body = %q, want json payload", seenBody)
	}

	seenReq = nil
	if err := client.post(context.Background(), "call-2", "hangup", nil); err != nil {
		t.Fatalf("post(hangup) unexpected err: %v", err)
	}
	if got := seenReq.Header.Get("Content-Type"); got != "" {
		t.Fatalf("hangup Content-Type = %q, want empty", got)
	}

	statusClient := CallClient{
		APIKey:  "k",
		BaseURL: "https://calls.example.com",
		Transport: roundTripFuncP48(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Body:       io.NopCloser(strings.NewReader("rate limited")),
			}, nil
		}),
	}
	if err := statusClient.post(context.Background(), "call-3", "reject", nil); err == nil || !strings.Contains(err.Error(), "http 429") {
		t.Fatalf("non-2xx err = %v, want http 429", err)
	}

	innerErr := errors.New("connection reset")
	errClient := CallClient{
		APIKey:  "k",
		BaseURL: "https://calls.example.com",
		Transport: roundTripFuncP48(func(*http.Request) (*http.Response, error) {
			return nil, &url.Error{Op: "Post", URL: "https://calls.example.com", Err: innerErr}
		}),
	}
	err := errClient.post(context.Background(), "call-4", "hangup", nil)
	if !errors.Is(err, innerErr) {
		t.Fatalf("transport error = %v, want wrapped %v", err, innerErr)
	}
}
