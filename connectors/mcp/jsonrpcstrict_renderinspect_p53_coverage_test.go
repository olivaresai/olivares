// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

type stubRenderInspectorP53 struct {
	decision RenderInspectionDecision
}

func (s stubRenderInspectorP53) InspectRender(_ context.Context, _ RenderInspectionInput) RenderInspectionDecision {
	return s.decision
}

func TestParseStrictJSONRPCResponseSuccessAndErrorP53(t *testing.T) {
	rawResult := []byte(`{"jsonrpc":"2.0","id":42,"result":{"ok":true,"items":[1,2,3]}}`)
	res, rpcErr, err := ParseStrictJSONRPCResponse(rawResult, 42)
	if err != nil {
		t.Fatalf("ParseStrictJSONRPCResponse(result) unexpected error: %v", err)
	}
	if rpcErr != nil {
		t.Fatalf("ParseStrictJSONRPCResponse(result) got rpcErr=%+v, want nil", rpcErr)
	}
	if string(res) != `{"ok":true,"items":[1,2,3]}` {
		t.Fatalf("result = %s, want verbatim JSON object", string(res))
	}

	rawErr := []byte(`{"jsonrpc":"2.0","id":7,"error":{"code":-32601,"message":"method not found","data":{"detail":"x"}}}`)
	res, rpcErr, err = ParseStrictJSONRPCResponse(rawErr, 7)
	if err != nil {
		t.Fatalf("ParseStrictJSONRPCResponse(error) unexpected error: %v", err)
	}
	if res != nil {
		t.Fatalf("ParseStrictJSONRPCResponse(error) got res=%s, want nil", string(res))
	}
	if rpcErr == nil || rpcErr.Code != -32601 || rpcErr.Message != "method not found" {
		t.Fatalf("rpcErr = %+v, want code=-32601 message='method not found'", rpcErr)
	}
}

func TestParseStrictJSONRPCResponseRejectsMalformedAndAmbiguousP53(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		wantID int64
		errSub string
	}{
		{
			name:   "non-object",
			raw:    `[1,2,3]`,
			wantID: 1,
			errSub: "not a JSON object",
		},
		{
			name:   "trailing data",
			raw:    `{"jsonrpc":"2.0","id":1,"result":{}} {"extra":true}`,
			wantID: 1,
		},
		{
			name:   "duplicate key",
			raw:    `{"jsonrpc":"2.0","id":1,"result":{"a":1},"result":{"a":2}}`,
			wantID: 1,
		},
		{
			name:   "case-variant reserved member",
			raw:    `{"JSONRPC":"2.0","id":1,"result":{}}`,
			wantID: 1,
			errSub: "case-variant alias",
		},
		{
			name:   "case-variant result",
			raw:    `{"jsonrpc":"2.0","id":1,"Result":{}}`,
			wantID: 1,
			errSub: "case-variant alias",
		},
		{
			name:   "missing jsonrpc",
			raw:    `{"id":1,"result":{}}`,
			wantID: 1,
			errSub: "jsonrpc member missing",
		},
		{
			name:   "wrong jsonrpc version",
			raw:    `{"jsonrpc":"1.0","id":1,"result":{}}`,
			wantID: 1,
			errSub: "jsonrpc member missing",
		},
		{
			name:   "string id does not correlate",
			raw:    `{"jsonrpc":"2.0","id":"1","result":{}}`,
			wantID: 1,
			errSub: "id member missing or not a number",
		},
		{
			name:   "float id rejected",
			raw:    `{"jsonrpc":"2.0","id":1.5,"result":{}}`,
			wantID: 1,
			errSub: "id does not correlate",
		},
		{
			name:   "mismatched id",
			raw:    `{"jsonrpc":"2.0","id":2,"result":{}}`,
			wantID: 1,
			errSub: "id does not correlate",
		},
		{
			name:   "both result and error",
			raw:    `{"jsonrpc":"2.0","id":1,"result":{},"error":{"code":-1,"message":"bad"}}`,
			wantID: 1,
			errSub: "BOTH result and error",
		},
		{
			name:   "neither result nor error",
			raw:    `{"jsonrpc":"2.0","id":1}`,
			wantID: 1,
			errSub: "NEITHER result nor error",
		},
		{
			name:   "error not an object",
			raw:    `{"jsonrpc":"2.0","id":1,"error":"boom"}`,
			wantID: 1,
			errSub: "error member is not an object",
		},
		{
			name:   "error code missing",
			raw:    `{"jsonrpc":"2.0","id":1,"error":{"message":"boom"}}`,
			wantID: 1,
			errSub: "error.code missing",
		},
		{
			name:   "error code float",
			raw:    `{"jsonrpc":"2.0","id":1,"error":{"code":1.2,"message":"boom"}}`,
			wantID: 1,
			errSub: "error.code is not an integer",
		},
		{
			name:   "error message non-string",
			raw:    `{"jsonrpc":"2.0","id":1,"error":{"code":-1,"message":123}}`,
			wantID: 1,
			errSub: "error.message missing or not a string",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, rpcErr, err := ParseStrictJSONRPCResponse([]byte(tc.raw), tc.wantID)
			if err == nil {
				t.Fatalf("expected error, got res=%s rpcErr=%+v", string(res), rpcErr)
			}
			if tc.errSub != "" && !strings.Contains(err.Error(), tc.errSub) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.errSub)
			}
		})
	}
}

func TestExtractHTMLFromResultP53(t *testing.T) {
	t.Run("empty whitespace is not ambiguous", func(t *testing.T) {
		html, amb := extractHTMLFromResult(json.RawMessage("   \n\t "))
		if html != nil || amb {
			t.Fatalf("got (%q, %v), want (nil, false)", string(html), amb)
		}
	})

	t.Run("extracts first ui scheme text", func(t *testing.T) {
		raw := json.RawMessage(`{"contents":[123,{"uri":"https://example.com","text":"skip"},{"uri":"ui://app/index","mimeType":"text/html","text":"<html>ok</html>"}]}`)
		html, amb := extractHTMLFromResult(raw)
		if amb || string(html) != "<html>ok</html>" {
			t.Fatalf("got (%q, %v), want (%q, false)", string(html), amb, "<html>ok</html>")
		}
	})

	t.Run("no ui entries or non-array contents returns nil non-ambiguous", func(t *testing.T) {
		for _, raw := range []string{
			`{"contents":"not-array"}`,
			`{"other":1}`,
			`{"contents":[{"uri":"ui://app/empty","text":""},{"uri":"file:///tmp/a","text":"nope"}]}`,
		} {
			html, amb := extractHTMLFromResult(json.RawMessage(raw))
			if html != nil || amb {
				t.Fatalf("raw=%s: got (%q, %v), want (nil, false)", raw, string(html), amb)
			}
		}
	})

	t.Run("ambiguous on invalid json, non-object, or case-variant aliases", func(t *testing.T) {
		for _, raw := range []string{
			`{invalid`,
			`["not-an-object"]`,
			`{"Contents":[{"uri":"ui://app/x","text":"<p>x</p>"}]}`,
			`{"contents":[{"URI":"ui://app/x","text":"<p>x</p>"}]}`,
			`{"contents":[{"uri":"ui://app/x","Text":"<p>x</p>"}]}`,
			`{"contents":[{"uri":"ui://app/x","MimeType":"text/html","text":"<p>x</p>"}]}`,
		} {
			html, amb := extractHTMLFromResult(json.RawMessage(raw))
			if html != nil || !amb {
				t.Fatalf("raw=%s: got (%q, %v), want (nil, true)", raw, string(html), amb)
			}
		}
	})
}

func TestContentSHA256AndRenderInspectorNowP53(t *testing.T) {
	payload := []byte("<html><body>hello</body></html>")
	sum := sha256.Sum256(payload)
	want := hex.EncodeToString(sum[:])
	if got := contentSHA256(payload); got != want {
		t.Fatalf("contentSHA256 = %q, want %q", got, want)
	}

	staticIns := stubRenderInspectorP53{decision: RenderInspectionDecision{Allow: true}}
	liveIns := stubRenderInspectorP53{decision: RenderInspectionDecision{Allow: false, Reason: "blocked"}}

	rs := &ResourceServer{renderInspector: staticIns}
	got := rs.renderInspectorNow()
	if got == nil {
		t.Fatalf("expected static renderInspector")
	}
	if d := got.InspectRender(context.Background(), RenderInspectionInput{}); !d.Allow {
		t.Fatalf("expected Allow=true from static inspector")
	}

	rs.renderLive = func() RenderInspector { return liveIns }
	got = rs.renderInspectorNow()
	if got == nil {
		t.Fatalf("expected live renderInspector")
	}
	if d := got.InspectRender(context.Background(), RenderInspectionInput{}); d.Allow || d.Reason != "blocked" {
		t.Fatalf("got decision %+v, want Allow=false Reason=blocked from live inspector", d)
	}
}
