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
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

type dlpCapturedRequest struct {
	method string
	path   string
	header http.Header
	body   []byte
}

type dlpUpstream struct {
	*httptest.Server
	mu   sync.Mutex
	seen []dlpCapturedRequest
}

func newDLPUpstream(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body []byte)) *dlpUpstream {
	t.Helper()
	u := &dlpUpstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.seen = append(u.seen, dlpCapturedRequest{
			method: r.Method,
			path:   r.URL.Path,
			header: r.Header.Clone(),
			body:   body,
		})
		u.mu.Unlock()
		if handler != nil {
			handler(w, r, body)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *dlpUpstream) requests() []dlpCapturedRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.seen)
}

func startDLPTestProxy(t *testing.T, upstreamURL string, inspector EgressContentInspector, respInspector ResponseStreamInspector) (*proxy, *http.Client) {
	t.Helper()
	return startDLPTestProxyProviders(t, []string{upstreamURL}, nil, inspector, respInspector)
}

func startDLPTestProxyProviders(t *testing.T, providers, publicProviders []string, inspector EgressContentInspector, respInspector ResponseStreamInspector) (*proxy, *http.Client) {
	t.Helper()
	policy := Policy{
		Providers:         providers,
		PublicProviders:   publicProviders,
		CredentialSHA256:  sha256.Sum256([]byte(sessionToken)),
		ProviderKey:       []byte(heldKey),
		ContentInspector:  inspector,
		ResponseInspector: respInspector,
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatalf("destinations: %v", err)
	}
	p, err := startPolicyProxy(context.Background(), policy, ds, withCredential(policy))
	if err != nil {
		t.Fatalf("startPolicyProxy: %v", err)
	}
	t.Cleanup(p.close)
	return p, proxyClient(t, p)
}

func gzipBytes(t *testing.T, plain []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(plain); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func zlibBytes(t *testing.T, plain []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(plain); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	return buf.Bytes()
}

func rawFlateBytes(t *testing.T, plain []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter: %v", err)
	}
	if _, err := fw.Write(plain); err != nil {
		t.Fatalf("flate write: %v", err)
	}
	if err := fw.Close(); err != nil {
		t.Fatalf("flate close: %v", err)
	}
	return buf.Bytes()
}

type failingInspector struct {
	mode InspectionMode
}

func (f failingInspector) Mode() InspectionMode {
	if f.mode == "" {
		return InspectionModeBlock
	}
	return f.mode
}

func (failingInspector) InspectRequest(context.Context, *InspectionRequest) (*InspectionResult, error) {
	return nil, errors.New("simulated inspector failure")
}

type nilResultInspector struct {
	mode InspectionMode
}

func (n nilResultInspector) Mode() InspectionMode {
	if n.mode == "" {
		return InspectionModeBlock
	}
	return n.mode
}

func (nilResultInspector) InspectRequest(context.Context, *InspectionRequest) (*InspectionResult, error) {
	return nil, nil
}

type recordingStubInspector struct {
	mu       sync.Mutex
	mode     InspectionMode
	maxBytes int
	fn       func(req *InspectionRequest) (*InspectionResult, error)
	reqs     []*InspectionRequest
}

func (s *recordingStubInspector) Mode() InspectionMode { return s.mode }

func (s *recordingStubInspector) MaxBodyBytes() int { return s.maxBytes }

func (s *recordingStubInspector) InspectRequest(_ context.Context, req *InspectionRequest) (*InspectionResult, error) {
	s.mu.Lock()
	cp := *req
	cp.Body = slices.Clone(req.Body)
	s.reqs = append(s.reqs, &cp)
	fn := s.fn
	s.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return &InspectionResult{Action: ActionAllow}, nil
}

func (s *recordingStubInspector) seen() []*InspectionRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reqs)
}

type testDetokenizingResponseWriter struct {
	http.ResponseWriter
	mu         sync.Mutex
	sawHeldKey bool
	finished   bool
	token      string
	clearText  string
}

func (w *testDetokenizingResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *testDetokenizingResponseWriter) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte(heldKey)) {
		w.mu.Lock()
		w.sawHeldKey = true
		w.mu.Unlock()
	}
	replaced := bytes.ReplaceAll(b, []byte(w.token), []byte(w.clearText))
	if _, err := w.ResponseWriter.Write(replaced); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (w *testDetokenizingResponseWriter) Finish() {
	w.mu.Lock()
	w.finished = true
	w.mu.Unlock()
}

type testResponseStreamInspector struct {
	mu       sync.Mutex
	wrapped  []*testDetokenizingResponseWriter
	contexts []ResponseStreamContext
	token    string
	clear    string
}

func (i *testResponseStreamInspector) WrapResponse(_ context.Context, meta ResponseStreamContext, w http.ResponseWriter) ResponseStreamWriter {
	tw := &testDetokenizingResponseWriter{
		ResponseWriter: w,
		token:          i.token,
		clearText:      i.clear,
	}
	i.mu.Lock()
	i.contexts = append(i.contexts, meta)
	i.wrapped = append(i.wrapped, tw)
	i.mu.Unlock()
	return tw
}

// TestEgressProxyNonKeyedBinaryPOSTPassthrough proves that content inspection is gated on
// d.keyed: binary POSTs to approved non-keyed destinations (such as a git remote receiving
// git-receive-pack or a package registry) pass through untouched and never invoke the model
// content or response inspectors, while keyed model-provider requests are inspected.
func TestEgressProxyNonKeyedBinaryPOSTPassthrough(t *testing.T) {
	modelUp := newDLPUpstream(t, nil)
	gitUp := newDLPUpstream(t, nil)

	stub := &recordingStubInspector{
		mode: InspectionModeBlock,
		fn: func(*InspectionRequest) (*InspectionResult, error) {
			return &InspectionResult{
				Action: ActionBlock,
				Reason: "session request denied by egress content policy: detected secrets",
			}, nil
		},
	}
	respInsp := &testResponseStreamInspector{token: "[[TOK]]", clear: "plain"}

	// First Providers entry is the keyed model endpoint; second Providers entry (or
	// PublicProviders) is a non-keyed approved destination such as a git remote.
	_, client := startDLPTestProxyProviders(t, []string{modelUp.URL, gitUp.URL}, nil, stub, respInsp)

	// Non-UTF-8 binary git-receive-pack payload to the non-keyed git remote must pass through untouched.
	gitPack := []byte("0032want deadbeef\nPACK\x00\x00\x00\x02\xff\xfe\xfd\x80binary-packfile")
	gitReq, err := http.NewRequest(http.MethodPost, gitUp.URL+"/org/repo.git/git-receive-pack", bytes.NewReader(gitPack))
	if err != nil {
		t.Fatalf("NewRequest git: %v", err)
	}
	gitReq.Header.Set("Content-Type", "application/x-git-receive-pack-request")

	gitResp, err := client.Do(gitReq)
	if err != nil {
		t.Fatalf("client.Do git: %v", err)
	}
	_, _ = io.ReadAll(gitResp.Body)
	_ = gitResp.Body.Close()

	if gitResp.StatusCode != http.StatusOK {
		t.Fatalf("non-keyed git binary POST status = %d, want 200", gitResp.StatusCode)
	}
	gitSeen := gitUp.requests()
	if len(gitSeen) != 1 {
		t.Fatalf("git upstream request count = %d, want 1", len(gitSeen))
	}
	if !bytes.Equal(gitSeen[0].body, gitPack) {
		t.Fatalf("git binary POST body was altered: got %x, want %x", gitSeen[0].body, gitPack)
	}
	if len(stub.seen()) != 0 {
		t.Fatalf("ContentInspector was invoked %d times for non-keyed destination, want 0", len(stub.seen()))
	}
	if len(respInsp.wrapped) != 0 {
		t.Fatalf("ResponseStreamInspector was invoked %d times for non-keyed destination, want 0", len(respInsp.wrapped))
	}

	// Keyed model-provider request IS inspected and blocked before reaching upstream.
	modelReq, err := http.NewRequest(http.MethodPost, modelUp.URL+"/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-6"}`))
	if err != nil {
		t.Fatalf("NewRequest model: %v", err)
	}
	modelReq.Header.Set("Content-Type", "application/json")
	modelReq.Header.Set("X-Api-Key", sessionToken)

	modelResp, err := client.Do(modelReq)
	if err != nil {
		t.Fatalf("client.Do model: %v", err)
	}
	_, _ = io.ReadAll(modelResp.Body)
	_ = modelResp.Body.Close()

	if modelResp.StatusCode != http.StatusForbidden {
		t.Fatalf("keyed model POST status = %d, want 403", modelResp.StatusCode)
	}
	if len(modelUp.requests()) != 0 {
		t.Fatalf("model upstream received %d requests after block, want 0", len(modelUp.requests()))
	}
	if len(stub.seen()) != 1 {
		t.Fatalf("ContentInspector invocation count = %d, want 1", len(stub.seen()))
	}
}

func TestEgressHookDecodeDeflateAndStackedEncodings(t *testing.T) {
	plain := []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hello deflate"}]}`)
	largePlain := []byte(`{"content":"` + strings.Repeat("x", 1024) + `"}`)

	tests := []struct {
		name            string
		encodingHeaders []string
		body            []byte
		limit           int
		wantBody        []byte
		wantMalformed   bool
		wantOversized   bool
	}{
		{
			name:            "zlib-wrapped deflate decodes cleanly",
			encodingHeaders: []string{"deflate"},
			body:            zlibBytes(t, plain),
			limit:           4096,
			wantBody:        plain,
		},
		{
			name:            "raw RFC 1951 deflate decodes cleanly",
			encodingHeaders: []string{"deflate"},
			body:            rawFlateBytes(t, plain),
			limit:           4096,
			wantBody:        plain,
		},
		{
			name:            "deflate expanding past cap flags Oversized",
			encodingHeaders: []string{"deflate"},
			body:            zlibBytes(t, largePlain),
			limit:           128,
			wantOversized:   true,
		},
		{
			name:            "stacked gzip and deflate encodings flag MalformedEncoding",
			encodingHeaders: []string{"gzip, deflate"},
			body:            gzipBytes(t, zlibBytes(t, plain)),
			limit:           4096,
			wantMalformed:   true,
		},
		{
			name:            "multiple Content-Encoding header lines flag MalformedEncoding",
			encodingHeaders: []string{"gzip", "deflate"},
			body:            gzipBytes(t, plain),
			limit:           4096,
			wantMalformed:   true,
		},
		{
			name:            "corrupt deflate payload flags MalformedEncoding",
			encodingHeaders: []string{"deflate"},
			body:            []byte{0x78, 0x9c, 0xff, 0xff, 0x00},
			limit:           4096,
			wantMalformed:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			up := newDLPUpstream(t, nil)
			stub := &recordingStubInspector{
				mode:     InspectionModeObserve,
				maxBytes: tc.limit,
			}
			_, client := startDLPTestProxy(t, up.URL, stub, nil)

			req, err := http.NewRequest(http.MethodPost, up.URL+"/v1/messages", bytes.NewReader(tc.body))
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Api-Key", sessionToken)
			for _, enc := range tc.encodingHeaders {
				req.Header.Add("Content-Encoding", enc)
			}

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("client.Do: %v", err)
			}
			_, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()

			reqs := stub.seen()
			if len(reqs) != 1 {
				t.Fatalf("inspector saw %d requests, want 1", len(reqs))
			}
			got := reqs[0]
			if got.MalformedEncoding != tc.wantMalformed {
				t.Errorf("MalformedEncoding = %v, want %v", got.MalformedEncoding, tc.wantMalformed)
			}
			if got.Oversized != tc.wantOversized {
				t.Errorf("Oversized = %v, want %v", got.Oversized, tc.wantOversized)
			}
			if tc.wantBody != nil && !bytes.Equal(got.Body, tc.wantBody) {
				t.Errorf("decoded Body = %q, want %q", string(got.Body), string(tc.wantBody))
			}
		})
	}
}

func TestEgressHookRefusalSanitization(t *testing.T) {
	tests := []struct {
		name        string
		rawMessage  string
		rawCode     string
		wantMessage string
		wantCode    string
	}{
		{
			name:        "safe ASCII message and code pass through",
			rawMessage:  "session request denied by egress content policy: detected secrets, pii",
			rawCode:     "egress_policy_blocked",
			wantMessage: "session request denied by egress content policy: detected secrets, pii",
			wantCode:    "egress_policy_blocked",
		},
		{
			name:        "control characters and newlines fall back to fixed message",
			rawMessage:  "leaked\r\nX-Injected: bad",
			rawCode:     "bad\ncode",
			wantMessage: defaultRefusalMessage,
			wantCode:    defaultRefusalCode,
		},
		{
			name:        "quotes and HTML punctuation fall back to fixed message",
			rawMessage:  `detected secret "<script>AKIAIOSFODNN7EXAMPLE</script>"`,
			rawCode:     "BAD_UPPER",
			wantMessage: defaultRefusalMessage,
			wantCode:    defaultRefusalCode,
		},
		{
			name:        "overlong reason falls back to fixed message",
			rawMessage:  strings.Repeat("a", maxRefusalMessageLen+1),
			rawCode:     strings.Repeat("b", maxRefusalCodeLen+1),
			wantMessage: defaultRefusalMessage,
			wantCode:    defaultRefusalCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeContentPolicyRefusal(rec, tc.rawMessage, tc.rawCode)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
			var body struct {
				Type  string `json:"type"`
				Error struct {
					Type    string `json:"type"`
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal refusal: %v", err)
			}
			if body.Error.Message != tc.wantMessage {
				t.Errorf("message = %q, want %q", body.Error.Message, tc.wantMessage)
			}
			if body.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", body.Error.Code, tc.wantCode)
			}
		})
	}
}

func TestEgressHookFailClosedOnInspectorErrorAndNilResult(t *testing.T) {
	tests := []struct {
		name      string
		inspector EgressContentInspector
	}{
		{name: "inspector error in block mode", inspector: failingInspector{mode: InspectionModeBlock}},
		{name: "inspector error in redact mode", inspector: failingInspector{mode: InspectionModeRedact}},
		{name: "nil result in block mode", inspector: nilResultInspector{mode: InspectionModeBlock}},
		{name: "nil result in redact mode", inspector: nilResultInspector{mode: InspectionModeRedact}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			up := newDLPUpstream(t, nil)
			_, client := startDLPTestProxy(t, up.URL, tc.inspector, nil)

			req, err := http.NewRequest(http.MethodPost, up.URL+"/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-6"}`))
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Api-Key", sessionToken)

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("client.Do: %v", err)
			}
			_, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", resp.StatusCode)
			}
			if len(up.requests()) != 0 {
				t.Fatalf("upstream received %d requests, want 0", len(up.requests()))
			}
		})
	}
}

func TestEgressResponseStreamInspectorHook(t *testing.T) {
	const (
		surrogate = "[[PII_EMAIL_1]]"
		original  = "alice@example.invalid"
	)

	// Upstream echoes both a surrogate token and the real held provider key to prove that
	// keyAnswerWriter scrubs heldKey BEFORE ResponseStreamInspector sees response bytes.
	up := newDLPUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: reply for "+surrogate+" key="+heldKey+"\n\n")
	})

	respInsp := &testResponseStreamInspector{token: surrogate, clear: original}
	canaryKey := "AKIA" + "IOSFODNN7EXAMPLE"
	reqInsp := &recordingStubInspector{
		mode: InspectionModeBlock,
		fn: func(req *InspectionRequest) (*InspectionResult, error) {
			if bytes.Contains(req.Body, []byte(canaryKey)) {
				return &InspectionResult{
					Action: ActionBlock,
					Reason: "session request denied by egress content policy: detected secrets",
				}, nil
			}
			return &InspectionResult{Action: ActionAllow}, nil
		},
	}

	_, client := startDLPTestProxy(t, up.URL, reqInsp, respInsp)

	// 1. Clean request passes inspection -> keyAnswerWriter scrubs heldKey -> ResponseStreamInspector detokenizes & finishes.
	req, err := http.NewRequest(http.MethodPost, up.URL+"/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hello"}]}`))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", sessionToken)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(string(body), original) {
		t.Errorf("response body was not detokenized: %s", string(body))
	}
	if strings.Contains(string(body), heldKey) {
		t.Errorf("response body leaked real provider key: %s", string(body))
	}
	if len(respInsp.wrapped) != 1 {
		t.Fatalf("WrapResponse count = %d, want 1", len(respInsp.wrapped))
	}
	if respInsp.wrapped[0].sawHeldKey {
		t.Errorf("ResponseStreamInspector saw real ProviderKey; keyAnswerWriter must scrub before it")
	}
	if !respInsp.wrapped[0].finished {
		t.Errorf("ResponseStreamWriter.Finish was not called")
	}
	if respInsp.contexts[0].RequestID == "" || respInsp.contexts[0].Path != "/v1/messages" {
		t.Errorf("unexpected ResponseStreamContext: %+v", respInsp.contexts[0])
	}

	// 2. Blocked request never invokes WrapResponse.
	blockedReq, err := http.NewRequest(http.MethodPost, up.URL+"/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"`+canaryKey+`"}]}`))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	blockedReq.Header.Set("Content-Type", "application/json")
	blockedReq.Header.Set("X-Api-Key", sessionToken)

	blockedResp, err := client.Do(blockedReq)
	if err != nil {
		t.Fatalf("client.Do blocked: %v", err)
	}
	_, _ = io.ReadAll(blockedResp.Body)
	_ = blockedResp.Body.Close()

	if blockedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("blocked status = %d, want 403", blockedResp.StatusCode)
	}
	if len(respInsp.wrapped) != 1 {
		t.Errorf("WrapResponse count after blocked request = %d, want 1 (never called on block)", len(respInsp.wrapped))
	}
}
