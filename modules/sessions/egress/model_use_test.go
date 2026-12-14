// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"
)

// Each request a session sends to a provider is decided on the model it names, wherever it
// names it, and a refused one never reaches the provider: the tool reads the refusal in the
// provider's own error shape. A request whose model the proxy cannot read is decided on ""
// (the session's own model, sessions decides), and reaches the provider whole.
func TestEachProviderRequestIsDecidedOnTheModelItNames(t *testing.T) {
	var (
		mu      sync.Mutex
		reached []string
	)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reached = append(reached, r.URL.Path+" "+string(body))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer provider.Close()
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer control.Close()

	var asked []string
	policy := Policy{
		Providers: []string{provider.URL},
		Controls:  []string{control.URL + "/session/mcp"},
		UseModel: func(_ context.Context, model string) error {
			mu.Lock()
			asked = append(asked, model)
			mu.Unlock()
			if model == "forbidden-model" {
				return errors.New("Your organization does not let you use the model forbidden-model here")
			}
			return nil
		},
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPolicyProxy(context.Background(), policy, ds)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	client := proxyClient(t, p)

	postType := func(path, contentType, encoding string, body []byte) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, provider.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if encoding != "" {
			req.Header.Set("Content-Encoding", encoding)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}
	post := func(path, encoding string, body []byte) (int, string) {
		t.Helper()
		return postType(path, "application/json", encoding, body)
	}
	gz := func(s string) []byte {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		_, _ = io.WriteString(w, s)
		_ = w.Close()
		return b.Bytes()
	}

	if code, body := post("/v1/messages", "", []byte(`{"model":"allowed-model","max_tokens":1}`)); code != http.StatusOK {
		t.Errorf("an allowed model = %d %s, want 200", code, body)
	}
	for _, c := range []struct {
		name, path, encoding string
		body                 []byte
	}{
		{"in the JSON body", "/v1/messages", "", []byte(`{"model":"forbidden-model","max_tokens":1}`)},
		{"in a gzip body", "/v1/chat/completions", "gzip", gz(`{"model":"forbidden-model"}`)},
		{"in the path", "/v1beta/models/forbidden-model:generateContent", "", []byte(`{}`)},
	} {
		code, body := post(c.path, c.encoding, c.body)
		if code != http.StatusForbidden {
			t.Errorf("a forbidden model %s = %d %s, want 403", c.name, code, body)
			continue
		}
		var refusal struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(body), &refusal) != nil || !strings.Contains(refusal.Error.Message, "forbidden-model") {
			t.Errorf("a forbidden model %s is refused with %s, want error.message naming it", c.name, body)
		}
	}
	// A non-JSON body the proxy cannot read the model of is asked as "" and reaches the provider whole.
	odd := []byte("not json at all")
	if code, body := postType("/v1/messages", "text/plain", "", odd); code != http.StatusOK {
		t.Errorf("a non-JSON body naming no model = %d %s, want 200", code, body)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, r := range reached {
		if strings.Contains(r, "forbidden-model") {
			t.Errorf("a refused request reached the provider: %s", r)
		}
	}
	if len(reached) != 2 || !strings.HasSuffix(reached[1], string(odd)) {
		t.Errorf("the provider received %q, want the allowed request and the unreadable one whole", reached)
	}
	want := []string{"allowed-model", "forbidden-model", "forbidden-model", "forbidden-model", ""}
	if strings.Join(asked, ",") != strings.Join(want, ",") {
		t.Errorf("the proxy asked about %q, want %q", asked, want)
	}
}

// Adversarial provider requests must not evade per-request model enforcement:
// case-variant or duplicate JSON "model" keys, path dot-segment smuggling or
// path-vs-body disagreement, compressed bodies (x-gzip, deflate, raw deflate),
// unsupported/corrupt Content-Encoding, UTF-8 BOM JSON, and AWS Bedrock singular
// /model/{id}/invoke|converse paths must all be refused and never reach upstream.
func TestProviderRequestModelBypassVectorsAreRefused(t *testing.T) {
	var (
		mu      sync.Mutex
		reached []string
	)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reached = append(reached, r.URL.EscapedPath()+" "+string(body))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer provider.Close()
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer control.Close()

	policy := Policy{
		Providers: []string{provider.URL},
		Controls:  []string{control.URL + "/session/mcp"},
		UseModel: func(_ context.Context, model string) error {
			if model == "" {
				model = "allowed-model"
			}
			if model == "forbidden-model" || model == "anthropic.claude-3-5-sonnet-20241022-v2:0" {
				return errors.New("Your organization does not let you use the model " + model + " here")
			}
			return nil
		},
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPolicyProxy(context.Background(), policy, ds)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	client := proxyClient(t, p)

	gz := func(s string) []byte {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		_, _ = io.WriteString(w, s)
		_ = w.Close()
		return b.Bytes()
	}
	zl := func(s string) []byte {
		var b bytes.Buffer
		w := zlib.NewWriter(&b)
		_, _ = io.WriteString(w, s)
		_ = w.Close()
		return b.Bytes()
	}
	rawDeflate := func(s string) []byte {
		var b bytes.Buffer
		w, _ := flate.NewWriter(&b, flate.DefaultCompression)
		_, _ = io.WriteString(w, s)
		_ = w.Close()
		return b.Bytes()
	}

	send := func(path string, encodings []string, body []byte) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, provider.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		for _, enc := range encodings {
			req.Header.Add("Content-Encoding", enc)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}

	refusedCases := []struct {
		name      string
		path      string
		encodings []string
		body      []byte
		wantName  string
	}{
		{
			name:     "JSON case-folding lowercase forbidden then uppercase allowed",
			path:     "/v1/messages",
			body:     []byte(`{"model":"forbidden-model","MODEL":"allowed-model"}`),
			wantName: "forbidden-model",
		},
		{
			name:     "JSON case-folding lowercase forbidden then empty Model",
			path:     "/v1/messages",
			body:     []byte(`{"model":"forbidden-model","Model":""}`),
			wantName: "forbidden-model",
		},
		{
			name:     "JSON duplicate model keys forbidden then allowed",
			path:     "/v1/messages",
			body:     []byte(`{"model":"forbidden-model","model":"allowed-model"}`),
			wantName: "forbidden-model",
		},
		{
			name: "JSON duplicate model keys both allowed (ambiguous)",
			path: "/v1/messages",
			body: []byte(`{"model":"allowed-model","model":"allowed-model"}`),
		},
		{
			name: "path dot-segment smuggling with allowed path and forbidden body",
			path: "/v1/models/allowed-model/%2e%2e/%2e%2e/v1/chat/completions",
			body: []byte(`{"model":"forbidden-model"}`),
		},
		{
			name:     "path names allowed model while body names forbidden model",
			path:     "/v1beta/models/allowed-model:generateContent",
			body:     []byte(`{"model":"forbidden-model"}`),
			wantName: "forbidden-model",
		},
		{
			name: "path and body name different allowed models (inconsistent)",
			path: "/v1beta/models/allowed-a:generateContent",
			body: []byte(`{"model":"allowed-b"}`),
		},
		{
			name:      "Content-Encoding x-gzip hiding forbidden model",
			path:      "/v1/messages",
			encodings: []string{"x-gzip"},
			body:      gz(`{"model":"forbidden-model"}`),
			wantName:  "forbidden-model",
		},
		{
			name:      "Content-Encoding deflate (zlib) hiding forbidden model",
			path:      "/v1/messages",
			encodings: []string{"deflate"},
			body:      zl(`{"model":"forbidden-model"}`),
			wantName:  "forbidden-model",
		},
		{
			name:      "Content-Encoding deflate (raw) hiding forbidden model",
			path:      "/v1/messages",
			encodings: []string{"deflate"},
			body:      rawDeflate(`{"model":"forbidden-model"}`),
			wantName:  "forbidden-model",
		},
		{
			name:      "unsupported Content-Encoding br fails closed",
			path:      "/v1/messages",
			encodings: []string{"br"},
			body:      []byte("compressed-bytes"),
		},
		{
			name:      "unsupported Content-Encoding zstd fails closed",
			path:      "/v1/messages",
			encodings: []string{"zstd"},
			body:      []byte("compressed-bytes"),
		},
		{
			name:      "stacked multi-value Content-Encoding fails closed",
			path:      "/v1/messages",
			encodings: []string{"identity", "gzip"},
			body:      gz(`{"model":"forbidden-model"}`),
		},
		{
			name:      "corrupt gzip body fails closed",
			path:      "/v1/messages",
			encodings: []string{"gzip"},
			body:      []byte("not valid gzip"),
		},
		{
			name:     "UTF-8 BOM before JSON hiding forbidden model",
			path:     "/v1/messages",
			body:     append([]byte{0xef, 0xbb, 0xbf}, []byte(`{"model":"forbidden-model"}`)...),
			wantName: "forbidden-model",
		},
		{
			name: "trailing JSON object after allowed model fails closed",
			path: "/v1/messages",
			body: []byte(`{"model":"allowed-model"}{"model":"forbidden-model"}`),
		},
		{
			name:     "Bedrock singular /model/{id}/invoke",
			path:     "/model/forbidden-model/invoke",
			body:     []byte(`{"anthropic_version":"bedrock-2023-05-31","max_tokens":1}`),
			wantName: "forbidden-model",
		},
		{
			name:     "Bedrock singular /model/{id}/invoke-with-response-stream",
			path:     "/model/forbidden-model/invoke-with-response-stream",
			body:     []byte(`{}`),
			wantName: "forbidden-model",
		},
		{
			name:     "Bedrock singular /model/{id}/converse",
			path:     "/model/forbidden-model/converse",
			body:     []byte(`{}`),
			wantName: "forbidden-model",
		},
		{
			name:     "Bedrock URL-encoded model ID with colon /model/{id}/converse-stream",
			path:     "/model/anthropic.claude-3-5-sonnet-20241022-v2%3A0/converse-stream",
			body:     []byte(`{}`),
			wantName: "anthropic.claude-3-5-sonnet-20241022-v2:0",
		},
	}

	for _, tc := range refusedCases {
		code, body := send(tc.path, tc.encodings, tc.body)
		if code != http.StatusForbidden {
			t.Errorf("%s: status = %d %s, want 403", tc.name, code, body)
			continue
		}
		if tc.wantName != "" && !strings.Contains(body, tc.wantName) {
			t.Errorf("%s: refusal body = %s, want it to name %q", tc.name, body, tc.wantName)
		}
	}

	// Control: consistent allowed path + allowed body, allowed x-gzip/deflate, and allowed Bedrock path still pass.
	for _, tc := range []struct {
		name      string
		path      string
		encodings []string
		body      []byte
	}{
		{"consistent path and body", "/v1beta/models/allowed-model:generateContent", nil, []byte(`{"model":"allowed-model"}`)},
		{"allowed x-gzip", "/v1/messages", []string{"x-gzip"}, gz(`{"model":"allowed-model"}`)},
		{"allowed deflate", "/v1/messages", []string{"deflate"}, zl(`{"model":"allowed-model"}`)},
		{"allowed Bedrock invoke", "/model/allowed-model/invoke", nil, []byte(`{"max_tokens":1}`)},
	} {
		code, body := send(tc.path, tc.encodings, tc.body)
		if code != http.StatusOK {
			t.Errorf("control %s: status = %d %s, want 200", tc.name, code, body)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reached) != 4 {
		t.Errorf("upstream reached %d times (%q), want exactly 4 (the allowed controls only)", len(reached), reached)
	}
}

// Batch, path-smuggling, non-UTF-8/BOM JSON, and multipart/form-data provider requests
// must all enforce per-request model bindings fail-closed:
//   - Anthropic Message Batches (POST /v1/messages/batches): nested params/body model
//     inspection, case-variants, duplicates, non-strings, missing model, non-array requests,
//     and legitimate multi-model batches.
//   - Path smuggling: double slashes (//), encoded slashes/backslashes/NUL (%2f/%2F/%5c/%5C/%00),
//     and case-variant path keywords (MODELS, MODEL, DEPLOYMENTS).
//   - Non-UTF-8/BOM/malformed JSON: UTF-16/UTF-32 BOMs, BOM-less UTF-16 NUL bytes, whitespace
//     before UTF-8 BOM, multiple BOMs, non-UTF-8 bytes, non-UTF-8 charset, and non-object JSON.
//   - Multipart uploads: multipart/form-data name="model" (case-variants, duplicates, malformed).
func TestProviderRequestRound2BypassVectorsAndMultipartAreRefused(t *testing.T) {
	var (
		mu      sync.Mutex
		reached []string
	)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reached = append(reached, r.Method+" "+r.URL.EscapedPath()+" "+string(body))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer provider.Close()
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer control.Close()

	policy := Policy{
		Providers: []string{provider.URL},
		Controls:  []string{control.URL + "/session/mcp"},
		UseModel: func(_ context.Context, model string) error {
			if model == "" {
				model = "allowed-model"
			}
			if model == "forbidden-model" {
				return errors.New("Your organization does not let you use the model " + model + " here")
			}
			return nil
		},
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPolicyProxy(context.Background(), policy, ds)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	client := proxyClient(t, p)

	encodeUTF16 := func(s string, littleEndian, withBOM bool) []byte {
		units := utf16.Encode([]rune(s))
		var out bytes.Buffer
		if withBOM {
			if littleEndian {
				out.Write([]byte{0xff, 0xfe})
			} else {
				out.Write([]byte{0xfe, 0xff})
			}
		}
		for _, u := range units {
			if littleEndian {
				out.WriteByte(byte(u))
				out.WriteByte(byte(u >> 8))
			} else {
				out.WriteByte(byte(u >> 8))
				out.WriteByte(byte(u))
			}
		}
		return out.Bytes()
	}
	encodeUTF32BE := func(s string) []byte {
		var out bytes.Buffer
		out.Write([]byte{0x00, 0x00, 0xfe, 0xff})
		for _, r := range s {
			out.WriteByte(byte(r >> 24))
			out.WriteByte(byte(r >> 16))
			out.WriteByte(byte(r >> 8))
			out.WriteByte(byte(r))
		}
		return out.Bytes()
	}
	makeMultipart := func(fields [][2]string, includeFile bool) (string, []byte) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for _, f := range fields {
			if err := mw.WriteField(f[0], f[1]); err != nil {
				t.Fatal(err)
			}
		}
		if includeFile {
			fw, err := mw.CreateFormFile("file", "audio.wav")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = fw.Write([]byte("RIFF0000WAVE"))
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		return mw.FormDataContentType(), b.Bytes()
	}

	send := func(method, path, contentType string, body []byte) (int, string) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, provider.URL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}

	mpForbiddenType, mpForbiddenBody := makeMultipart([][2]string{{"model", "forbidden-model"}}, true)
	mpUpperType, mpUpperBody := makeMultipart([][2]string{{"MODEL", "forbidden-model"}}, true)
	mpUpperAllowedType, mpUpperAllowedBody := makeMultipart([][2]string{{"Model", "allowed-model"}}, true)
	mpConflictType, mpConflictBody := makeMultipart([][2]string{{"model", "allowed-model"}, {"model", "allowed-model-2"}}, true)
	mpDupType, mpDupBody := makeMultipart([][2]string{{"model", "allowed-model"}, {"model", "allowed-model"}}, true)
	mpAllowedType, mpAllowedBody := makeMultipart([][2]string{{"model", "allowed-model"}}, true)
	mpNoModelType, mpNoModelBody := makeMultipart([][2]string{{"purpose", "assistants"}}, true)

	refusedCases := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        []byte
		wantName    string
	}{
		// B1-R2a: Anthropic Message Batches
		{
			name:        "B1-R2a batch item params.model forbidden",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":[{"custom_id":"r1","params":{"model":"forbidden-model","max_tokens":16}}]}`),
			wantName:    "forbidden-model",
		},
		{
			name:        "B1-R2a batch mixed allowed and forbidden items",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":[{"custom_id":"r1","params":{"model":"allowed-model"}},{"custom_id":"r2","params":{"model":"forbidden-model"}}]}`),
			wantName:    "forbidden-model",
		},
		{
			name:        "B1-R2a batch item case-variant MODEL",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":[{"custom_id":"r1","params":{"MODEL":"allowed-model"}}]}`),
		},
		{
			name:        "B1-R2a batch item duplicate model keys",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":[{"custom_id":"r1","params":{"model":"forbidden-model","model":"allowed-model"}}]}`),
			wantName:    "forbidden-model",
		},
		{
			name:        "B1-R2a batch item non-string model",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":[{"custom_id":"r1","params":{"model":123}}]}`),
		},
		{
			name:        "B1-R2a batch item missing model in params",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":[{"custom_id":"r1","params":{"max_tokens":16}}]}`),
		},
		{
			name:        "B1-R2a batch item missing params/model",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":[{"custom_id":"r1"}]}`),
		},
		{
			name:        "B1-R2a batch non-array requests",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":"not-an-array"}`),
		},
		{
			name:        "B1-R2a batch missing requests key",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{}`),
		},
		{
			name:        "B1-R2a batch empty requests array",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":[]}`),
		},
		{
			name:        "B1-R2a batch non-canonical REQUESTS key",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"REQUESTS":[{"custom_id":"r1","params":{"model":"allowed-model"}}]}`),
		},
		{
			name:        "B1-R2a batch nested body.model forbidden",
			method:      http.MethodPost,
			path:        "/v1/messages/batches",
			contentType: "application/json",
			body:        []byte(`{"requests":[{"custom_id":"r1","body":{"model":"forbidden-model"}}]}`),
			wantName:    "forbidden-model",
		},

		// B1-R2b: Path smuggling
		{
			name:        "B1-R2b Bedrock double slash",
			method:      http.MethodPost,
			path:        "/model//forbidden-model/invoke",
			contentType: "application/json",
			body:        []byte(`{}`),
		},
		{
			name:        "B1-R2b Gemini double slash",
			method:      http.MethodPost,
			path:        "/v1beta/models//forbidden-model:generateContent",
			contentType: "application/json",
			body:        []byte(`{}`),
		},
		{
			name:        "B1-R2b Azure double slash",
			method:      http.MethodPost,
			path:        "/openai/deployments//forbidden-model/chat/completions",
			contentType: "application/json",
			body:        []byte(`{}`),
		},
		{
			name:        "B1-R2b Gemini encoded %2F after models",
			method:      http.MethodPost,
			path:        "/v1beta/models%2Fforbidden-model:generateContent",
			contentType: "application/json",
			body:        []byte(`{}`),
		},
		{
			name:        "B1-R2b Bedrock encoded %2f after model",
			method:      http.MethodPost,
			path:        "/model%2fforbidden-model/invoke",
			contentType: "application/json",
			body:        []byte(`{}`),
		},
		{
			name:        "B1-R2b encoded backslash %5C",
			method:      http.MethodPost,
			path:        "/v1beta/models%5Cforbidden-model:generateContent",
			contentType: "application/json",
			body:        []byte(`{}`),
		},
		{
			name:        "B1-R2b encoded NUL %00",
			method:      http.MethodPost,
			path:        "/v1/models/allowed-model%00",
			contentType: "application/json",
			body:        []byte(`{}`),
		},
		{
			name:        "B1-R2b uppercase MODELS path keyword",
			method:      http.MethodPost,
			path:        "/v1beta/MODELS/forbidden-model:generateContent",
			contentType: "application/json",
			body:        []byte(`{}`),
			wantName:    "forbidden-model",
		},
		{
			name:        "B1-R2b uppercase MODEL path keyword",
			method:      http.MethodPost,
			path:        "/MODEL/forbidden-model/invoke",
			contentType: "application/json",
			body:        []byte(`{}`),
			wantName:    "forbidden-model",
		},
		{
			name:        "B1-R2b uppercase DEPLOYMENTS path keyword",
			method:      http.MethodPost,
			path:        "/openai/DEPLOYMENTS/forbidden-model/chat/completions",
			contentType: "application/json",
			body:        []byte(`{}`),
			wantName:    "forbidden-model",
		},

		// B1-R2c: Non-UTF-8 / BOM / malformed JSON
		{
			name:        "B1-R2c UTF-16LE with BOM and JSON Content-Type",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/json",
			body:        encodeUTF16(`{"model":"forbidden-model"}`, true, true),
		},
		{
			name:        "B1-R2c UTF-16LE with BOM and omitted Content-Type",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "",
			body:        encodeUTF16(`{"model":"forbidden-model"}`, true, true),
		},
		{
			name:        "B1-R2c UTF-16BE with BOM",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/json",
			body:        encodeUTF16(`{"model":"forbidden-model"}`, false, true),
		},
		{
			name:        "B1-R2c UTF-32BE with BOM",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/json",
			body:        encodeUTF32BE(`{"model":"forbidden-model"}`),
		},
		{
			name:        "B1-R2c BOM-less UTF-16BE NUL-prefixed object",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/json",
			body:        encodeUTF16(`{"model":"forbidden-model"}`, false, false),
		},
		{
			name:        "B1-R2c BOM-less UTF-16LE NUL-second-byte object",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "",
			body:        encodeUTF16(`{"model":"forbidden-model"}`, true, false),
		},
		{
			name:        "B1-R2c BOM-less UTF-16LE with leading space",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "",
			body:        append([]byte{' ', 0x00}, encodeUTF16(`{"model":"forbidden-model"}`, true, false)...),
		},
		{
			name:        "B1-R2c leading whitespace before UTF-8 BOM",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/json",
			body:        append([]byte(" \xef\xbb\xbf"), []byte(`{"model":"forbidden-model"}`)...),
		},
		{
			name:        "B1-R2c double UTF-8 BOM",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/json",
			body:        append([]byte("\xef\xbb\xbf\xef\xbb\xbf"), []byte(`{"model":"forbidden-model"}`)...),
		},
		{
			name:        "B1-R2c invalid UTF-8 bytes inside JSON body",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/json",
			body:        []byte("{\"model\":\"allowed-model\",\"x\":\"\xff\xfe\"}"),
		},
		{
			name:        "B1-R2c non-UTF-8 charset parameter on application/json",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/json; charset=utf-16le",
			body:        []byte(`{"model":"allowed-model"}`),
		},
		{
			name:        "B1-R2c malformed non-object body with application/json",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/json",
			body:        []byte("not json at all"),
		},
		{
			name:        "B1-R2c JSON array with application/vnd.api+json",
			method:      http.MethodPost,
			path:        "/v1/messages",
			contentType: "application/vnd.api+json",
			body:        []byte(`[{"model":"forbidden-model"}]`),
		},

		// N7: multipart/form-data model field
		{
			name:        "N7 multipart forbidden model",
			method:      http.MethodPost,
			path:        "/v1/audio/transcriptions",
			contentType: mpForbiddenType,
			body:        mpForbiddenBody,
			wantName:    "forbidden-model",
		},
		{
			name:        "N7 multipart case-variant MODEL forbidden",
			method:      http.MethodPost,
			path:        "/v1/audio/translations",
			contentType: mpUpperType,
			body:        mpUpperBody,
			wantName:    "forbidden-model",
		},
		{
			name:        "N7 multipart case-variant Model allowed refused as non-canonical",
			method:      http.MethodPost,
			path:        "/v1/audio/transcriptions",
			contentType: mpUpperAllowedType,
			body:        mpUpperAllowedBody,
		},
		{
			name:        "N7 multipart conflicting multiple model fields",
			method:      http.MethodPost,
			path:        "/v1/audio/transcriptions",
			contentType: mpConflictType,
			body:        mpConflictBody,
		},
		{
			name:        "N7 multipart duplicate model fields",
			method:      http.MethodPost,
			path:        "/v1/audio/transcriptions",
			contentType: mpDupType,
			body:        mpDupBody,
		},
		{
			name:        "N7 malformed multipart missing boundary",
			method:      http.MethodPost,
			path:        "/v1/audio/transcriptions",
			contentType: "multipart/form-data",
			body:        mpAllowedBody,
		},
		{
			name:        "N7 malformed multipart corrupt body with boundary",
			method:      http.MethodPost,
			path:        "/v1/audio/transcriptions",
			contentType: "multipart/form-data; boundary=abc",
			body:        []byte(`{"model":"forbidden-model"}`),
		},
	}

	for _, tc := range refusedCases {
		code, body := send(tc.method, tc.path, tc.contentType, tc.body)
		if code != http.StatusForbidden {
			t.Errorf("%s: status = %d %s, want 403", tc.name, code, body)
			continue
		}
		if tc.wantName != "" && !strings.Contains(body, tc.wantName) {
			t.Errorf("%s: refusal body = %s, want it to name %q", tc.name, body, tc.wantName)
		}
	}

	allowedControls := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        []byte
	}{
		{"Anthropic multi-model batch with allowed models", http.MethodPost, "/v1/messages/batches", "application/json", []byte(`{"requests":[{"custom_id":"r1","params":{"model":"allowed-model"}},{"custom_id":"r2","params":{"model":"allowed-model-2"}}]}`)},
		{"Anthropic batch GET list", http.MethodGet, "/v1/messages/batches", "", nil},
		{"OpenAI chat completions JSON", http.MethodPost, "/v1/chat/completions", "application/json; charset=utf-8", []byte(`{"model":"allowed-model","messages":[{"role":"user","content":"hi"}]}`)},
		{"Anthropic messages JSON", http.MethodPost, "/v1/messages", "application/json", []byte(`{"model":"allowed-model","max_tokens":1}`)},
		{"Bedrock invoke", http.MethodPost, "/model/allowed-model/invoke", "application/json", []byte(`{"max_tokens":1}`)},
		{"Gemini generateContent", http.MethodPost, "/v1beta/models/allowed-model:generateContent", "application/json", []byte(`{}`)},
		{"Azure deployments chat completions", http.MethodPost, "/openai/deployments/allowed-model/chat/completions?api-version=2024-02-01", "application/json", []byte(`{"model":"allowed-model"}`)},
		{"Multipart allowed model", http.MethodPost, "/v1/audio/transcriptions", mpAllowedType, mpAllowedBody},
		{"Multipart file upload without model field", http.MethodPost, "/v1/files", mpNoModelType, mpNoModelBody},
	}
	for _, tc := range allowedControls {
		code, body := send(tc.method, tc.path, tc.contentType, tc.body)
		if code != http.StatusOK {
			t.Errorf("control %s: status = %d %s, want 200", tc.name, code, body)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reached) != len(allowedControls) {
		t.Errorf("upstream reached %d times (%q), want exactly %d (the allowed controls only)", len(reached), reached, len(allowedControls))
	}
}

// Round 4 regression coverage for OpenAI/Azure Batch API (B1-R3a), multipart Content-Disposition
// & Content-Transfer-Encoding smuggling (B1-R3b), and query/matrix/double-encoded/whitespace-BOM
// defense-in-depth hardening (N9).
func TestProviderRequestRound4BypassVectorsAreRefused(t *testing.T) {
	var (
		mu      sync.Mutex
		reached []string
	)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reached = append(reached, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer provider.Close()
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer control.Close()

	policy := Policy{
		Providers: []string{provider.URL},
		Controls:  []string{control.URL + "/session/mcp"},
		UseModel: func(_ context.Context, model string) error {
			if model == "" {
				model = "allowed-model"
			}
			if model == "forbidden-model" {
				return errors.New("Your organization does not let you use the model " + model + " here")
			}
			return nil
		},
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPolicyProxy(context.Background(), policy, ds)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	client := proxyClient(t, p)

	rawMultipart := func(parts ...string) (string, []byte) {
		const bnd = "round4bnd"
		var b bytes.Buffer
		for _, part := range parts {
			fmt.Fprintf(&b, "--%s\r\n%s\r\n", bnd, part)
		}
		fmt.Fprintf(&b, "--%s--\r\n", bnd)
		return "multipart/form-data; boundary=" + bnd, b.Bytes()
	}

	makeMultipart := func(fields [][2]string, fileName string, fileContent []byte) (string, []byte) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for _, f := range fields {
			if err := mw.WriteField(f[0], f[1]); err != nil {
				t.Fatal(err)
			}
		}
		if fileName != "" {
			fw, err := mw.CreateFormFile("file", fileName)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = fw.Write(fileContent)
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		return mw.FormDataContentType(), b.Bytes()
	}

	send := func(method, pathAndQuery, contentType string, body []byte) (int, string) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, provider.URL+pathAndQuery, rdr)
		if err != nil {
			t.Fatal(err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, pathAndQuery, err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}

	batchFileType, batchFileBody := makeMultipart(
		[][2]string{{"purpose", "batch"}},
		"batch.jsonl",
		[]byte(`{"custom_id":"r1","method":"POST","url":"/v1/chat/completions","body":{"model":"forbidden-model","messages":[{"role":"user","content":"hi"}]}}`+"\n"),
	)
	batchSpacePurposeType, batchSpacePurposeBody := makeMultipart(
		[][2]string{{"purpose", " BATCH "}},
		"batch.jsonl",
		[]byte(`{"custom_id":"r1"}`+"\n"),
	)
	batchDupPurposeType, batchDupPurposeBody := makeMultipart(
		[][2]string{{"purpose", "assistants"}, {"purpose", "batch"}},
		"batch.jsonl",
		[]byte(`{}`),
	)
	dupNonBatchPurposeType, dupNonBatchPurposeBody := makeMultipart(
		[][2]string{{"purpose", "assistants"}, {"purpose", "vision"}},
		"doc.txt",
		[]byte(`hello`),
	)
	casePurposeType, casePurposeBody := makeMultipart(
		[][2]string{{"Purpose", "assistants"}},
		"doc.txt",
		[]byte(`hello`),
	)
	allowedFileType, allowedFileBody := makeMultipart(
		[][2]string{{"purpose", "assistants"}},
		"doc.txt",
		[]byte(`hello`),
	)

	dupCDType, dupCDBody := rawMultipart(
		"Content-Disposition: form-data; name=\"other\"\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nforbidden-model",
	)
	missingCDType, missingCDBody := rawMultipart(
		"Content-Type: text/plain\r\n\r\nforbidden-model",
	)
	dupNameCDType, dupNameCDBody := rawMultipart(
		"Content-Disposition: form-data; name=\"model\"; name=\"other\"\r\n\r\nforbidden-model",
	)
	badQuoteCDType, badQuoteCDBody := rawMultipart(
		"Content-Disposition: form-data; name=\"model\"; filename=\"a\"b\"\r\n\r\nforbidden-model",
	)
	wsNameModelType, wsNameModelBody := rawMultipart(
		"Content-Disposition: form-data; name=\" model \"\r\n\r\nallowed-model",
	)
	wsNamePurposeType, wsNamePurposeBody := rawMultipart(
		"Content-Disposition: form-data; name=\" purpose \"\r\n\r\nassistants",
	)
	attachCDType, attachCDBody := rawMultipart(
		"Content-Disposition: attachment; name=\"model\"\r\n\r\nforbidden-model",
	)
	cteBase64Type, cteBase64Body := rawMultipart(
		"Content-Disposition: form-data; name=\"model\"\r\nContent-Transfer-Encoding: base64\r\n\r\nZm9yYmlkZGVuLW1vZGVs",
	)
	cteQPType, cteQPBody := rawMultipart(
		"Content-Disposition: form-data; name=\"model\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nallowed=2Dmodel",
	)
	cteMultiType, cteMultiBody := rawMultipart(
		"Content-Disposition: form-data; name=\"model\"\r\nContent-Transfer-Encoding: 8bit\r\nContent-Transfer-Encoding: base64\r\n\r\nallowed-model",
	)
	partCEType, partCEBody := rawMultipart(
		"Content-Disposition: form-data; name=\"model\"\r\nContent-Encoding: gzip\r\n\r\nallowed-model",
	)
	cte8bitAllowedType, cte8bitAllowedBody := rawMultipart(
		"Content-Disposition: form-data; name=\"model\"\r\nContent-Transfer-Encoding: 8bit\r\n\r\nallowed-model",
	)

	refusedCases := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        []byte
		wantName    string
	}{
		// B1-R3a: OpenAI / Azure Batch API
		{"B1-R3a OpenAI /v1/files purpose=batch", http.MethodPost, "/v1/files", batchFileType, batchFileBody, ""},
		{"B1-R3a OpenAI /v1/files purpose=BATCH trimmed", http.MethodPost, "/v1/files", batchSpacePurposeType, batchSpacePurposeBody, ""},
		{"B1-R3a OpenAI /v1/files duplicate purpose with batch", http.MethodPost, "/v1/files", batchDupPurposeType, batchDupPurposeBody, ""},
		{"B1-R3a OpenAI /v1/files duplicate non-batch purpose", http.MethodPost, "/v1/files", dupNonBatchPurposeType, dupNonBatchPurposeBody, ""},
		{"B1-R3a OpenAI /v1/files non-canonical Purpose field", http.MethodPost, "/v1/files", casePurposeType, casePurposeBody, ""},
		{"B1-R3a OpenAI POST /v1/batches input_file_id", http.MethodPost, "/v1/batches", "application/json", []byte(`{"input_file_id":"file-abc123","endpoint":"/v1/chat/completions","completion_window":"24h"}`), ""},
		{"B1-R3a Azure POST /openai/batches input_file_id", http.MethodPost, "/openai/batches", "application/json", []byte(`{"input_file_id":"file-abc123","endpoint":"/chat/completions","completion_window":"24h"}`), ""},
		{"B1-R3a uppercase POST /v1/BATCHES/ empty object", http.MethodPost, "/v1/BATCHES/", "application/json", []byte(`{}`), ""},
		{"B1-R3a /v1/messages/batches smuggling input_file_id", http.MethodPost, "/v1/messages/batches", "application/json", []byte(`{"input_file_id":"file-abc123","requests":[{"custom_id":"r1","params":{"model":"allowed-model"}}]}`), ""},
		{"B1-R3a /v1/batches sub-path carrying INPUT_FILE_ID", http.MethodPost, "/v1/batches/b1/cancel", "application/json", []byte(`{"INPUT_FILE_ID":"file-abc123"}`), ""},

		// B1-R3b: multipart Content-Disposition smuggling & Content-Transfer-Encoding
		{"B1-R3b duplicate Content-Disposition headers", http.MethodPost, "/v1/audio/transcriptions", dupCDType, dupCDBody, ""},
		{"B1-R3b missing Content-Disposition header", http.MethodPost, "/v1/audio/transcriptions", missingCDType, missingCDBody, ""},
		{"B1-R3b malformed Content-Disposition duplicate name param", http.MethodPost, "/v1/audio/transcriptions", dupNameCDType, dupNameCDBody, ""},
		{"B1-R3b malformed Content-Disposition bad filename quote", http.MethodPost, "/v1/audio/transcriptions", badQuoteCDType, badQuoteCDBody, ""},
		{"B1-R3b whitespace-padded name= model ", http.MethodPost, "/v1/audio/transcriptions", wsNameModelType, wsNameModelBody, ""},
		{"B1-R3b whitespace-padded name= purpose ", http.MethodPost, "/v1/files", wsNamePurposeType, wsNamePurposeBody, ""},
		{"B1-R3b non-form-data attachment disposition", http.MethodPost, "/v1/audio/transcriptions", attachCDType, attachCDBody, ""},
		{"B1-R3b Content-Transfer-Encoding base64", http.MethodPost, "/v1/audio/transcriptions", cteBase64Type, cteBase64Body, ""},
		{"B1-R3b Content-Transfer-Encoding quoted-printable", http.MethodPost, "/v1/audio/transcriptions", cteQPType, cteQPBody, ""},
		{"B1-R3b multiple Content-Transfer-Encoding headers", http.MethodPost, "/v1/audio/transcriptions", cteMultiType, cteMultiBody, ""},
		{"B1-R3b multipart part Content-Encoding header", http.MethodPost, "/v1/audio/transcriptions", partCEType, partCEBody, ""},

		// N9: query parameter model, matrix params, double-encoded dots, ASCII whitespace before BOM
		{"N9 realtime query param forbidden model", http.MethodPost, "/v1/realtime?model=forbidden-model", "application/sdp", []byte("v=0\r\no=- 0 0 IN IP4 127.0.0.1\r\n"), "forbidden-model"},
		{"N9 realtime query param case-variant MODEL", http.MethodPost, "/v1/realtime?MODEL=allowed-model", "application/sdp", []byte("v=0\r\n"), ""},
		{"N9 realtime query param whitespace-padded key", http.MethodPost, "/v1/realtime?%20model%20=allowed-model", "application/sdp", []byte("v=0\r\n"), ""},
		{"N9 realtime query param empty model", http.MethodPost, "/v1/realtime?model=", "application/sdp", []byte("v=0\r\n"), ""},
		{"N9 realtime duplicate query model params", http.MethodPost, "/v1/realtime?model=allowed-model&model=allowed-model-2", "application/sdp", []byte("v=0\r\n"), ""},
		{"N9 query model disagrees with body model", http.MethodPost, "/v1/realtime?model=allowed-a", "application/json", []byte(`{"model":"allowed-b"}`), ""},
		{"N9 query model disagrees with path model", http.MethodPost, "/v1beta/models/allowed-a:generateContent?model=allowed-b", "application/json", []byte(`{}`), ""},
		{"N9 semicolon query separator smuggling model", http.MethodPost, "/v1/realtime?x=1;model=forbidden-model", "application/sdp", []byte("v=0\r\n"), ""},
		{"N9 path semicolon matrix parameter", http.MethodPost, "/v1/models/allowed-model;matrix=1/chat/completions", "application/json", []byte(`{}`), ""},
		{"N9 path percent-encoded semicolon %3B", http.MethodPost, "/v1/models/allowed-model%3Bmatrix=1/chat/completions", "application/json", []byte(`{}`), ""},
		{"N9 double-encoded dot segment %252e", http.MethodPost, "/v1/models/allowed-model/%252e%252e/v1/chat/completions", "application/json", []byte(`{"model":"allowed-model"}`), ""},
		{"N9 double-encoded uppercase dot segment %252E", http.MethodPost, "/v1/models/allowed-model/%252E%252E/v1/chat/completions", "application/json", []byte(`{"model":"allowed-model"}`), ""},
		{"N9 vertical tab before UTF-8 BOM on text/plain", http.MethodPost, "/v1/messages", "text/plain", append([]byte("\v\xef\xbb\xbf"), []byte(`{"model":"forbidden-model"}`)...), ""},
		{"N9 form feed before UTF-8 BOM on text/plain", http.MethodPost, "/v1/messages", "text/plain", append([]byte("\f\xef\xbb\xbf"), []byte(`{"model":"forbidden-model"}`)...), ""},
		{"N9 vertical tab before UTF-16LE BOM on text/plain", http.MethodPost, "/v1/messages", "text/plain", append([]byte("\v\xff\xfe"), []byte(`{"model":"forbidden-model"}`)...), ""},
	}

	for _, tc := range refusedCases {
		code, body := send(tc.method, tc.path, tc.contentType, tc.body)
		if code != http.StatusForbidden {
			t.Errorf("%s: status = %d %s, want 403", tc.name, code, body)
			continue
		}
		if tc.wantName != "" && !strings.Contains(body, tc.wantName) {
			t.Errorf("%s: refusal body = %s, want it to name %q", tc.name, body, tc.wantName)
		}
	}

	allowedControls := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        []byte
	}{
		{"OpenAI GET /v1/batches list", http.MethodGet, "/v1/batches", "", nil},
		{"OpenAI HEAD /v1/batches/b1", http.MethodHead, "/v1/batches/b1", "", nil},
		{"OpenAI POST /v1/files purpose=assistants", http.MethodPost, "/v1/files", allowedFileType, allowedFileBody},
		{"Anthropic POST /v1/messages/batches allowed", http.MethodPost, "/v1/messages/batches", "application/json", []byte(`{"requests":[{"custom_id":"r1","params":{"model":"allowed-model"}}]}`)},
		{"Multipart allowed with Content-Transfer-Encoding 8bit", http.MethodPost, "/v1/audio/transcriptions", cte8bitAllowedType, cte8bitAllowedBody},
		{"Realtime SDP allowed query model", http.MethodPost, "/v1/realtime?model=allowed-model", "application/sdp", []byte("v=0\r\no=- 0 0 IN IP4 127.0.0.1\r\n")},
		{"Consistent path, query, and JSON body model", http.MethodPost, "/v1beta/models/allowed-model:generateContent?model=allowed-model", "application/json", []byte(`{"model":"allowed-model"}`)},
	}
	for _, tc := range allowedControls {
		code, body := send(tc.method, tc.path, tc.contentType, tc.body)
		if code != http.StatusOK {
			t.Errorf("control %s: status = %d %s, want 200", tc.name, code, body)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reached) != len(allowedControls) {
		t.Errorf("upstream reached %d times (%q), want exactly %d (the allowed controls only)", len(reached), reached, len(allowedControls))
	}
}
