// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package schemaregistry

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type doerP60 struct {
	fn    func(*http.Request) (*http.Response, error)
	calls int
}

func (d *doerP60) Do(req *http.Request) (*http.Response, error) {
	d.calls++
	return d.fn(req)
}

func TestReferenceStringAndParseConfluentValueEdgeCasesP60(t *testing.T) {
	if got := (Reference{IntID: 99}).String(); got != "id:99" {
		t.Errorf("IntID String = %q, want id:99", got)
	}
	var g [guidLen]byte
	g[0] = 0x0a
	g[15] = 0xff
	if got := (Reference{GUID: g, HasGUID: true}).String(); got != "guid:0a0000000000000000000000000000ff" {
		t.Errorf("GUID String = %q, want guid:0a0000000000000000000000000000ff", got)
	}

	if _, _, err := ParseConfluentValue([]byte{0x00, 0x00, 0x00, 0x01}); !errors.Is(err, ErrNotWireFormatted) {
		t.Errorf("short slice err = %v, want ErrNotWireFormatted", err)
	}
	ref, rest, err := ParseConfluentValue([]byte{0x00, 0x00, 0x00, 0x01, 0x02})
	if err != nil || ref.IntID != 258 || len(rest) != 0 {
		t.Fatalf("exact 5-byte frame = (%+v, %v, %v), want IntID=258 empty rest", ref, rest, err)
	}
}

func TestParseProtobufIndexesEdgeCasesP60(t *testing.T) {
	if idx, rest := ParseProtobufIndexes(nil); idx != nil || len(rest) != 0 {
		t.Fatalf("nil input = (%v, %v), want (nil, empty)", idx, rest)
	}
	// length=2 (zigzag 4), idx0=1 (zigzag 2), idx1=3 (zigzag 6), payload=0xCC.
	idx, rest := ParseProtobufIndexes([]byte{0x04, 0x02, 0x06, 0xCC})
	if len(idx) != 2 || idx[0] != 1 || idx[1] != 3 || len(rest) != 1 || rest[0] != 0xCC {
		t.Fatalf("multi-element = (%v, %x), want ([1 3], cc)", idx, rest)
	}
	// Truncated element list (says length=2, provides only 1 element).
	trunc := []byte{0x04, 0x02}
	if gotIdx, gotRest := ParseProtobufIndexes(trunc); gotIdx != nil || len(gotRest) != len(trunc) {
		t.Fatalf("truncated = (%v, %x), want (nil, original)", gotIdx, gotRest)
	}
	// Varint overflow (10 continuation bytes -> shift >= 64).
	overflow := []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x01}
	if v, w := readZigZag(overflow); v != 0 || w != 0 {
		t.Fatalf("overflow readZigZag = (%d, %d), want (0, 0)", v, w)
	}
}

func TestGUIDFromHeadersAndGuidFromValueP60(t *testing.T) {
	raw16 := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	raw17 := append([]byte{0x02}, raw16...)

	ref, ok := GUIDFromHeaders(map[string][]byte{"schema-guid": raw17}, "schema-guid")
	if !ok || !ref.HasGUID || ref.GUID != [16]byte(raw16) {
		t.Fatalf("configured 17-byte = (%+v, %v)", ref, ok)
	}
	if _, ok := GUIDFromHeaders(map[string][]byte{"schema-guid": raw16[:15]}, "schema-guid"); ok {
		t.Fatal("15-byte value under configured key must fail")
	}
	if _, ok := guidFromValue(make([]byte, 18)); ok {
		t.Fatal("18-byte value must fail")
	}
	ref2, ok := GUIDFromHeaders(map[string][]byte{"auto": raw16}, "")
	if !ok || ref2.GUID != [16]byte(raw16) {
		t.Fatalf("heuristic 16-byte = (%+v, %v)", ref2, ok)
	}
}

func TestClientResolveAuthErrorsAndDefaultTypeP60(t *testing.T) {
	var gotAuth, gotAccept, gotURL string
	d := &doerP60{fn: func(req *http.Request) (*http.Response, error) {
		gotAuth = req.Header.Get("Authorization")
		gotAccept = req.Header.Get("Accept")
		gotURL = req.URL.String()
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(`{"schema":"{\"type\":\"record\",\"name\":\"Ev\"}","subject":"ev-value","version":1}`)),
		}, nil
	}}
	c := NewClient(Options{
		BaseURL: "https://registry.example///",
		HTTP:    d,
		Auth:    func(r *http.Request) { r.Header.Set("Authorization", "Bearer tok-test") },
	})

	var g [guidLen]byte
	g[0] = 0xab
	for i := 0; i < 2; i++ {
		s, err := c.Resolve(context.Background(), Reference{GUID: g, HasGUID: true})
		if err != nil {
			t.Fatalf("Resolve GUID #%d: %v", i, err)
		}
		if s.Type != "AVRO" || s.Subject != "ev-value" || s.Version != 1 {
			t.Fatalf("schema = %+v, want default AVRO", s)
		}
	}
	if d.calls != 1 {
		t.Fatalf("expected 1 HTTP call due to GUID cache, got %d", d.calls)
	}
	if gotAuth != "Bearer tok-test" || !strings.Contains(gotAccept, "schemaregistry") ||
		gotURL != "https://registry.example/schemas/guids/ab000000000000000000000000000000" {
		t.Fatalf("unexpected request: auth=%q accept=%q url=%q", gotAuth, gotAccept, gotURL)
	}

	// Non-200 HTTP status.
	c404 := NewClient(Options{
		BaseURL: "https://registry.example",
		HTTP: &doerP60{fn: func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Status:     "404 Not Found",
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(`{"message":"not found"}`)),
			}, nil
		}},
	})
	if _, err := c404.Resolve(context.Background(), Reference{IntID: 5}); err == nil || !strings.Contains(err.Error(), "404 Not Found") {
		t.Fatalf("404 err = %v, want 404 Not Found", err)
	}

	// Invalid JSON body.
	cBadJSON := NewClient(Options{
		BaseURL: "https://registry.example",
		HTTP: &doerP60{fn: func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(`not-json`)),
			}, nil
		}},
	})
	if _, err := cBadJSON.Resolve(context.Background(), Reference{IntID: 6}); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("bad json err = %v, want decode error", err)
	}

	// Transport error.
	netErr := errors.New("connection refused")
	cErr := NewClient(Options{
		BaseURL: "https://registry.example",
		HTTP:    &doerP60{fn: func(*http.Request) (*http.Response, error) { return nil, netErr }},
	})
	if _, err := cErr.Resolve(context.Background(), Reference{IntID: 7}); !errors.Is(err, netErr) {
		t.Fatalf("transport err = %v, want %v", err, netErr)
	}
}

func TestStructuralRefsAvroUnionProtobufAndJSONEdgeCasesP60(t *testing.T) {
	// Avro union picks first object record; empty field names skipped.
	union := Schema{
		Type:       "",
		Definition: `["null", {"type":"record","name":"Item","fields":[{"name":"sku"},{"name":""}]}]`,
	}
	us := StructuralRefs(union)
	if us.FullName() != "Item" || len(us.Fields) != 1 || us.Fields[0] != "sku" {
		t.Fatalf("avro union = %+v", us)
	}
	if empty := StructuralRefs(Schema{Type: "AVRO", Definition: "   "}); empty.Name != "" || len(empty.Fields) != 0 {
		t.Fatalf("empty avro = %+v", empty)
	}
	if bad := StructuralRefs(Schema{Type: "AVRO", Definition: "{bad"}); bad.Name != "" {
		t.Fatalf("invalid avro = %+v", bad)
	}

	// Protobuf without message, and with nested braces + unclosed brace.
	noMsg := StructuralRefs(Schema{Type: "protobuf", Definition: "syntax = \"proto3\";\npackage only.pkg;"})
	if noMsg.Namespace != "only.pkg" || noMsg.Name != "" {
		t.Fatalf("proto no message = %+v", noMsg)
	}
	if body := messageBody("no braces"); body != "" {
		t.Errorf("messageBody no braces = %q, want empty", body)
	}
	if body := messageBody("{ outer { inner } tail"); body != " outer { inner } tail" {
		t.Errorf("messageBody unclosed = %q", body)
	}

	// Invalid JSON Schema yields zero Structure.
	if badJS := StructuralRefs(Schema{Type: "JSON", Definition: "{bad"}); badJS.Name != "" || len(badJS.Fields) != 0 {
		t.Fatalf("invalid json schema = %+v", badJS)
	}
}
