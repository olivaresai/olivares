// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestBatchEndpointDetectorsP27(t *testing.T) {
	if isBatchEndpoint(nil) || isOpaqueBatchEndpoint(nil) || hasBatchesPath(nil) || isBatchSubmission(nil) {
		t.Fatalf("nil URL/request must return false for all batch detectors")
	}

	uAnthropic, _ := url.Parse("https://api.anthropic.com/v1/messages/batches/")
	if !isBatchEndpoint(uAnthropic) || isOpaqueBatchEndpoint(uAnthropic) || !hasBatchesPath(uAnthropic) {
		t.Fatalf("unexpected classification for /v1/messages/batches/: batch=%v opaque=%v has=%v",
			isBatchEndpoint(uAnthropic), isOpaqueBatchEndpoint(uAnthropic), hasBatchesPath(uAnthropic))
	}

	uOpenAI, _ := url.Parse("https://api.openai.com/v1/batches")
	if isBatchEndpoint(uOpenAI) || !isOpaqueBatchEndpoint(uOpenAI) || !hasBatchesPath(uOpenAI) {
		t.Fatalf("unexpected classification for /v1/batches: batch=%v opaque=%v has=%v",
			isBatchEndpoint(uOpenAI), isOpaqueBatchEndpoint(uOpenAI), hasBatchesPath(uOpenAI))
	}

	uNormal, _ := url.Parse("https://api.openai.com/v1/chat/completions")
	if isBatchEndpoint(uNormal) || isOpaqueBatchEndpoint(uNormal) || hasBatchesPath(uNormal) {
		t.Fatalf("unexpected classification for /v1/chat/completions")
	}

	getReq := httptest.NewRequest(http.MethodGet, "https://api.anthropic.com/v1/messages/batches", nil)
	headReq := httptest.NewRequest(http.MethodHead, "https://api.anthropic.com/v1/messages/batches", nil)
	postReq := httptest.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages/batches", nil)
	if isBatchSubmission(getReq) || isBatchSubmission(headReq) || !isBatchSubmission(postReq) {
		t.Fatalf("isBatchSubmission mismatch: GET=%v HEAD=%v POST=%v",
			isBatchSubmission(getReq), isBatchSubmission(headReq), isBatchSubmission(postReq))
	}
}

func TestIsJSONMediaTypeAndHasBOMOrNulHazardP27(t *testing.T) {
	jsonCases := []struct {
		mt   string
		want bool
	}{
		{"application/json", true},
		{"text/json", true},
		{"application/problem+json", true},
		{"application/merge-patch+json", true},
		{"text/plain", false},
		{"multipart/form-data", false},
	}
	for _, tc := range jsonCases {
		if got := isJSONMediaType(tc.mt); got != tc.want {
			t.Errorf("isJSONMediaType(%q) = %v, want %v", tc.mt, got, tc.want)
		}
	}

	hazardCases := []struct {
		name string
		body []byte
		want bool
	}{
		{"plain json", []byte(`{"model":"gpt-4o"}`), false},
		{"single utf8 bom", append([]byte{0xef, 0xbb, 0xbf}, []byte(`{"model":"gpt-4o"}`)...), false},
		{"double utf8 bom", []byte{0xef, 0xbb, 0xbf, 0xef, 0xbb, 0xbf, '{', '}'}, true},
		{"leading space before utf8 bom", []byte{' ', 0xef, 0xbb, 0xbf, '{', '}'}, true},
		{"utf16le bom", []byte{0xff, 0xfe, '{', 0x00}, true},
		{"utf16be bom", []byte{0xfe, 0xff, 0x00, '{'}, true},
		{"leading nul", []byte{0x00, '{', '}'}, true},
		{"utf16le json without bom", []byte{'{', 0x00, '}', 0x00}, true},
	}
	for _, tc := range hazardCases {
		if got := hasBOMOrNulHazard(tc.body); got != tc.want {
			t.Errorf("%s: hasBOMOrNulHazard = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDecodeDeflateAndDecodeRequestBodyP27(t *testing.T) {
	payload := []byte(`{"model":"claude-3-7-sonnet"}`)

	// zlib-wrapped deflate.
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write(payload)
	_ = zw.Close()
	if got, err := decodeDeflate(zbuf.Bytes()); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("decodeDeflate(zlib) = (%q, %v), want %q", got, err, payload)
	}

	// Raw RFC 1951 deflate.
	var fbuf bytes.Buffer
	fw, _ := flate.NewWriter(&fbuf, flate.DefaultCompression)
	_, _ = fw.Write(payload)
	_ = fw.Close()
	if got, err := decodeDeflate(fbuf.Bytes()); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("decodeDeflate(raw flate) = (%q, %v), want %q", got, err, payload)
	}

	// Corrupt deflate fails closed with requestModelError.
	if _, err := decodeDeflate([]byte{0x01, 0x02, 0x03}); err == nil {
		t.Fatalf("decodeDeflate(corrupt) expected error")
	}

	// Gzipped request body is decoded and r.Body is restored intact for upstream forwarding.
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write(payload)
	_ = gw.Close()
	req := httptest.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages", bytes.NewReader(gzBuf.Bytes()))
	req.Header.Set("Content-Encoding", "gzip")
	decoded, err := decodeRequestBody(req)
	if err != nil || !bytes.Equal(decoded, payload) {
		t.Fatalf("decodeRequestBody(gzip) = (%q, %v), want %q", decoded, err, payload)
	}
	restored, err := io.ReadAll(req.Body)
	if err != nil || !bytes.Equal(restored, gzBuf.Bytes()) {
		t.Fatalf("decodeRequestBody did not restore raw body: err=%v len=%d", err, len(restored))
	}

	// Stacked Content-Encoding and unsupported encodings fail closed.
	stacked := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", bytes.NewReader(payload))
	stacked.Header.Set("Content-Encoding", "gzip, deflate")
	var rme *requestModelError
	if _, err := decodeRequestBody(stacked); !errors.As(err, &rme) {
		t.Fatalf("decodeRequestBody(stacked) = %v, want *requestModelError", err)
	}

	unsupported := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", bytes.NewReader(payload))
	unsupported.Header.Set("Content-Encoding", "br")
	if _, err := decodeRequestBody(unsupported); !errors.As(err, &rme) {
		t.Fatalf("decodeRequestBody(br) = %v, want *requestModelError", err)
	}
}

func TestAppendUniqueAndWriteModelRefusalP27(t *testing.T) {
	got := appendUnique([]string{"a"}, "b", "a", "c", "b")
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("appendUnique = %v, want %v", got, want)
	}

	rr := httptest.NewRecorder()
	writeModelRefusal(rr, "model gpt-4o is not permitted")
	if rr.Code != http.StatusForbidden {
		t.Fatalf("writeModelRefusal status = %d, want 403", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if cc := rr.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var body struct {
		Type  string            `json:"type"`
		Error map[string]string `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal refusal body: %v", err)
	}
	if body.Type != "error" || body.Error["code"] != "source_binding_refused" || body.Error["message"] != "model gpt-4o is not permitted" {
		t.Fatalf("unexpected refusal JSON: %+v", body)
	}
}

func TestBodyModelsFailClosedP27(t *testing.T) {
	var rme *requestModelError

	// Opaque batch submission fails closed.
	opaqueReq := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/batches", nil)
	if _, _, _, err := bodyModels(opaqueReq, []byte(`{"input_file_id":"file-1"}`)); !errors.As(err, &rme) {
		t.Errorf("opaque batch expected *requestModelError, got %v", err)
	}

	// Multiple Content-Type headers fail closed.
	multiCT := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/chat/completions", nil)
	multiCT.Header.Add("Content-Type", "application/json")
	multiCT.Header.Add("Content-Type", "text/plain")
	if _, _, _, err := bodyModels(multiCT, []byte(`{"model":"gpt-4o"}`)); !errors.As(err, &rme) {
		t.Errorf("multiple Content-Type expected *requestModelError, got %v", err)
	}

	// Non-UTF-8 JSON charset fails closed.
	utf16CT := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/chat/completions", nil)
	utf16CT.Header.Set("Content-Type", "application/json; charset=utf-16")
	if _, _, _, err := bodyModels(utf16CT, []byte(`{"model":"gpt-4o"}`)); !errors.As(err, &rme) {
		t.Errorf("non-UTF-8 charset expected *requestModelError, got %v", err)
	}

	// Empty batch submission returns an ambiguous refusal message.
	emptyBatch := httptest.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages/batches", nil)
	_, _, amb, err := bodyModels(emptyBatch, nil)
	if err != nil || !strings.Contains(amb, "missing requests") {
		t.Errorf("empty batch = (amb=%q, err=%v), want missing requests message", amb, err)
	}

	// Multipart on batch submission fails closed.
	mpBatch := httptest.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages/batches", nil)
	mpBatch.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
	if _, _, _, err := bodyModels(mpBatch, []byte("--abc--\r\n")); !errors.As(err, &rme) {
		t.Errorf("multipart batch expected *requestModelError, got %v", err)
	}
}
