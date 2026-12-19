// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package schemaregistry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type p34ErrDoer struct {
	err error
}

func (d p34ErrDoer) Do(*http.Request) (*http.Response, error) {
	return nil, d.err
}

func TestReferenceStringAndWireParsingP34(t *testing.T) {
	t.Parallel()

	var guid [guidLen]byte
	for i := range guid {
		guid[i] = byte(i)
	}
	if got := (Reference{IntID: 42}).String(); got != "id:42" {
		t.Errorf("IntID String() = %q, want id:42", got)
	}
	if got := (Reference{GUID: guid, HasGUID: true}).String(); got != "guid:000102030405060708090a0b0c0d0e0f" {
		t.Errorf("GUID String() = %q, want guid:000102030405060708090a0b0c0d0e0f", got)
	}

	// Valid classic Confluent value prefix.
	wire := []byte{0x00, 0x00, 0x00, 0x01, 0x02, 'a', 'b'}
	ref, rest, err := ParseConfluentValue(wire)
	if err != nil {
		t.Fatalf("ParseConfluentValue() error: %v", err)
	}
	if ref.HasGUID || ref.IntID != 258 {
		t.Errorf("ref = %+v, want IntID=258", ref)
	}
	if string(rest) != "ab" {
		t.Errorf("rest = %q, want ab", string(rest))
	}

	// Invalid prefixes -> ErrNotWireFormatted.
	for _, bad := range [][]byte{nil, {0x00, 1, 2, 3}, {0x01, 0, 0, 0, 1}} {
		if _, _, err := ParseConfluentValue(bad); !errors.Is(err, ErrNotWireFormatted) {
			t.Errorf("ParseConfluentValue(%x) err = %v, want ErrNotWireFormatted", bad, err)
		}
	}

	// GUIDFromHeaders: configured key (16 bytes and 17 bytes with version byte).
	versioned := append([]byte{0x01}, guid[:]...)
	headers := map[string][]byte{
		"x-schema-guid":     guid[:],
		"x-schema-ver-guid": versioned,
		"x-other":           []byte("short"),
	}
	if r, ok := GUIDFromHeaders(headers, "x-schema-guid"); !ok || !r.HasGUID || r.GUID != guid {
		t.Errorf("configured 16B GUIDFromHeaders = (%+v, %v)", r, ok)
	}
	if r, ok := GUIDFromHeaders(headers, "x-schema-ver-guid"); !ok || !r.HasGUID || r.GUID != guid {
		t.Errorf("configured 17B GUIDFromHeaders = (%+v, %v)", r, ok)
	}
	if _, ok := GUIDFromHeaders(headers, "x-missing"); ok {
		t.Errorf("missing configured key should return ok=false")
	}
	if _, ok := GUIDFromHeaders(headers, "x-other"); ok {
		t.Errorf("wrong-length configured key should return ok=false")
	}

	// Heuristic scan without configured key.
	if r, ok := GUIDFromHeaders(map[string][]byte{"any": versioned}, ""); !ok || r.GUID != guid {
		t.Errorf("heuristic 17B GUIDFromHeaders = (%+v, %v)", r, ok)
	}
	if _, ok := GUIDFromHeaders(map[string][]byte{"any": []byte("nope")}, ""); ok {
		t.Errorf("heuristic non-GUID should return ok=false")
	}
}

func TestParseProtobufIndexesP34(t *testing.T) {
	t.Parallel()

	// Optimized single [0] (single 0x00 byte).
	idx, payload := ParseProtobufIndexes([]byte{0x00, 0xaa, 0xbb})
	if len(idx) != 1 || idx[0] != 0 || len(payload) != 2 {
		t.Errorf("optimized [0]: idx=%v payload=%x", idx, payload)
	}

	// Multi-element: zig-zag(2) = 4, zig-zag(1) = 2, zig-zag(3) = 6, then payload 0xff.
	idx, payload = ParseProtobufIndexes([]byte{0x04, 0x02, 0x06, 0xff})
	if len(idx) != 2 || idx[0] != 1 || idx[1] != 3 || len(payload) != 1 || payload[0] != 0xff {
		t.Errorf("multi-element: idx=%v payload=%x", idx, payload)
	}

	// Malformed inputs return nil indexes and original slice unchanged.
	malformed := [][]byte{
		nil,
		{0x80},       // unterminated varint
		{0x04, 0x02}, // missing second index
		{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80}, // shift >= 64
	}
	for _, in := range malformed {
		gotIdx, gotPayload := ParseProtobufIndexes(in)
		if gotIdx != nil || len(gotPayload) != len(in) {
			t.Errorf("malformed(%x): idx=%v payload=%x", in, gotIdx, gotPayload)
		}
	}
}

func TestClientResolveAndCacheP34(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if got := r.Header.Get("X-Test-Auth"); got != "ok" {
			t.Errorf("missing auth header, got %q", got)
		}
		if !strings.Contains(r.Header.Get("Accept"), "application/json") {
			t.Errorf("unexpected Accept header: %q", r.Header.Get("Accept"))
		}
		switch r.URL.Path {
		case "/schemas/ids/7":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"schema":"{\"type\":\"record\",\"name\":\"Order\"}","subject":"orders-value","version":3}`))
		case "/schemas/guids/0102030405060708090a0b0c0d0e0f10":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"schema":"syntax=\"proto3\";","schemaType":"PROTOBUF","subject":"events","version":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code":40403,"message":"Schema not found"}`))
		}
	}))
	defer srv.Close()

	client := NewClient(Options{
		BaseURL: srv.URL + "/",
		HTTP:    srv.Client(),
		Auth: func(req *http.Request) {
			req.Header.Set("X-Test-Auth", "ok")
		},
	})

	ctx := context.Background()

	// Resolve by ID (defaults schemaType to AVRO) and verify cache hit on second call.
	s1, err := client.Resolve(ctx, Reference{IntID: 7})
	if err != nil {
		t.Fatalf("Resolve(id=7) error: %v", err)
	}
	if s1.Type != "AVRO" || s1.Subject != "orders-value" || s1.Version != 3 {
		t.Errorf("s1 = %+v", s1)
	}
	s1Cached, err := client.Resolve(ctx, Reference{IntID: 7})
	if err != nil || s1Cached != s1 {
		t.Fatalf("cached Resolve(id=7) = (%+v, %v)", s1Cached, err)
	}
	if hits.Load() != 1 {
		t.Errorf("hits after cached ID lookup = %d, want 1", hits.Load())
	}

	// Resolve by GUID and verify cache hit on second call.
	guid := [guidLen]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	s2, err := client.Resolve(ctx, Reference{GUID: guid, HasGUID: true})
	if err != nil {
		t.Fatalf("Resolve(guid) error: %v", err)
	}
	if s2.Type != "PROTOBUF" || s2.Subject != "events" || s2.Version != 1 {
		t.Errorf("s2 = %+v", s2)
	}
	s2Cached, err := client.Resolve(ctx, Reference{GUID: guid, HasGUID: true})
	if err != nil || s2Cached != s2 {
		t.Fatalf("cached Resolve(guid) = (%+v, %v)", s2Cached, err)
	}
	if hits.Load() != 2 {
		t.Errorf("hits after cached GUID lookup = %d, want 2", hits.Load())
	}
}

func TestClientErrorPathsP34(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/schemas/ids/404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`not found`))
		case "/schemas/ids/500":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{bad json`))
		case "/schemas/ids/999":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"schema":"` + strings.Repeat("x", 100) + `"}`))
		}
	}))
	defer srv.Close()

	ctx := context.Background()

	c := NewClient(Options{BaseURL: srv.URL, HTTP: srv.Client(), MaxResponseBytes: 16})
	if _, err := c.Resolve(ctx, Reference{IntID: 404}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("expected 404 error, got %v", err)
	}
	if _, err := c.Resolve(ctx, Reference{IntID: 500}); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("expected decode error, got %v", err)
	}
	if _, err := c.Resolve(ctx, Reference{IntID: 999}); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("expected truncated decode error, got %v", err)
	}

	// Transport error.
	cErr := NewClient(Options{BaseURL: "http://example.invalid", HTTP: p34ErrDoer{err: errors.New("dial refused")}})
	if _, err := cErr.Resolve(ctx, Reference{IntID: 1}); err == nil || !strings.Contains(err.Error(), "dial refused") {
		t.Errorf("expected transport error, got %v", err)
	}

	// Default options (nil HTTP and non-positive MaxResponseBytes) should initialize cleanly.
	cDef := NewClient(Options{BaseURL: "http://127.0.0.1:8081"})
	if cDef.http == nil || cDef.maxBody <= 0 {
		t.Errorf("NewClient defaults not applied: http=%v maxBody=%d", cDef.http, cDef.maxBody)
	}
}
