// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codex

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

type stubListener struct {
	addr   net.Addr
	closed bool
}

func (s *stubListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (s *stubListener) Close() error              { s.closed = true; return nil }
func (s *stubListener) Addr() net.Addr            { return s.addr }

func TestOTLPReceiverBearerAuth(t *testing.T) {
	r := newOTLPReceiver("/", 100, nil)
	r.setAuthToken("codex-secret-token")
	payload := exportMedido("codex.user_prompt")

	cases := []struct {
		name       string
		authHeader string
		wantStatus int
		wantEvents int
	}{
		{name: "missing header", authHeader: "", wantStatus: http.StatusUnauthorized, wantEvents: 0},
		{name: "wrong token", authHeader: "Bearer wrong", wantStatus: http.StatusUnauthorized, wantEvents: 0},
		{name: "wrong scheme", authHeader: "Basic codex-secret-token", wantStatus: http.StatusUnauthorized, wantEvents: 0},
		{name: "valid bearer", authHeader: "Bearer codex-secret-token", wantStatus: http.StatusOK, wantEvents: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r.drain()
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/x-protobuf")
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			r.ServeHTTP(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", w.Code, tc.wantStatus)
			}
			evs, _ := r.drain()
			if len(evs) != tc.wantEvents {
				t.Fatalf("ingested = %d, want %d", len(evs), tc.wantEvents)
			}
		})
	}
}

func TestValidateOTLPBindAndFailClosedServe(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:4318", "[::1]:4318", "localhost:4318"} {
		if err := validateOTLPBind(addr, ""); err != nil {
			t.Errorf("loopback %q without token should pass, got %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:4318", ":4318", "10.0.0.5:4318", "[::]:4318"} {
		if err := validateOTLPBind(addr, ""); !errors.Is(err, errOTLPAuthRequired) {
			t.Errorf("non-loopback %q without token: got %v, want errOTLPAuthRequired", addr, err)
		}
		if err := validateOTLPBind(addr, "codex-secret-token"); err != nil {
			t.Errorf("non-loopback %q with token should pass, got %v", addr, err)
		}
	}

	// Non-loopback listener without auth token fails closed.
	r := newOTLPReceiver("/", 100, nil)
	nonLoopback := &stubListener{addr: &net.TCPAddr{IP: net.IPv4zero, Port: 4318}}
	r.serve(nonLoopback)
	if !nonLoopback.closed {
		t.Fatal("non-loopback listener without auth token was not closed")
	}
	if r.srv != nil {
		t.Fatal("non-loopback listener without auth token must not start HTTP server")
	}

	// Loopback listener without auth token continues working by default.
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rLoop := newOTLPReceiver("/", 100, nil)
	rLoop.serve(lis)
	defer func() { _ = rLoop.close(context.Background()) }()
	if rLoop.srv == nil {
		t.Fatal("loopback listener without auth token should start HTTP server")
	}
}

func TestSourceOpenOTLPAuth(t *testing.T) {
	// Descriptor declares auth_token as a secret field.
	var foundAuthField bool
	for _, f := range New().Descriptor().ConfigFields {
		if f.Key == "auth_token" {
			foundAuthField = f.Secret
			break
		}
	}
	if !foundAuthField {
		t.Fatal("Descriptor() must declare secret auth_token config field")
	}

	// Non-loopback bind without auth_token fails loudly at Open.
	sNoAuth := New()
	err := sNoAuth.Open(t.Context(), sdk.Config{Settings: map[string]string{
		"otlp_http":              "true",
		"otlp_http_addr":         "0.0.0.0:0",
		"otlp_allow_public_bind": "true",
	}})
	if !errors.Is(err, errOTLPAuthRequired) {
		_ = sNoAuth.Close(t.Context())
		t.Fatalf("non-loopback Open without auth_token = %v, want errOTLPAuthRequired", err)
	}

	// Non-loopback bind with auth_token opens cleanly and enforces Bearer auth.
	sAuth := New()
	if err := sAuth.Open(t.Context(), sdk.Config{Settings: map[string]string{
		"otlp_http":              "true",
		"otlp_http_addr":         "0.0.0.0:0",
		"otlp_allow_public_bind": "true",
		"auth_token":             "codex-open-secret",
	}}); err != nil {
		t.Fatalf("non-loopback Open with auth_token failed: %v", err)
	}
	defer func() { _ = sAuth.Close(t.Context()) }()

	_, port, err := net.SplitHostPort(sAuth.otlpLis.Addr().String())
	if err != nil {
		t.Fatalf("split host/port: %v", err)
	}
	endpoint := "http://127.0.0.1:" + port + "/"
	payload := exportMedido("codex.user_prompt")

	unauthReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	unauthReq.Header.Set("Content-Type", "application/x-protobuf")
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request status = %d, want 401", unauthResp.StatusCode)
	}

	authReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	authReq.Header.Set("Content-Type", "application/x-protobuf")
	authReq.Header.Set("Authorization", "Bearer codex-open-secret")
	authResp, err := http.DefaultClient.Do(authReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated request status = %d, want 200", authResp.StatusCode)
	}

	// Loopback bind without auth_token continues working cleanly.
	sLoop := New()
	if err := sLoop.Open(t.Context(), sdk.Config{Settings: map[string]string{
		"otlp_http":      "true",
		"otlp_http_addr": "127.0.0.1:0",
	}}); err != nil {
		t.Fatalf("loopback Open without auth_token failed: %v", err)
	}
	defer func() { _ = sLoop.Close(t.Context()) }()

	loopReq, err := http.NewRequest(http.MethodPost, "http://"+sLoop.otlpLis.Addr().String()+"/", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	loopReq.Header.Set("Content-Type", "application/x-protobuf")
	loopResp, err := http.DefaultClient.Do(loopReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = loopResp.Body.Close()
	if loopResp.StatusCode != http.StatusOK {
		t.Fatalf("loopback request without auth_token status = %d, want 200", loopResp.StatusCode)
	}
}
