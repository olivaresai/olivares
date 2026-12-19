// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package grok

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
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
	body, err := os.ReadFile(fixtureTurno)
	if err != nil {
		t.Fatal(err)
	}

	r := NewOTLPReceiver("", 0, nil)
	r.SetAuthToken("grok-secret-token")

	cases := []struct {
		name       string
		authHeader string
		wantStatus int
		wantSpans  bool
	}{
		{name: "missing header", authHeader: "", wantStatus: http.StatusUnauthorized, wantSpans: false},
		{name: "wrong token", authHeader: "Bearer wrong", wantStatus: http.StatusUnauthorized, wantSpans: false},
		{name: "wrong scheme", authHeader: "Basic grok-secret-token", wantStatus: http.StatusUnauthorized, wantSpans: false},
		{name: "valid bearer", authHeader: "Bearer grok-secret-token", wantStatus: http.StatusOK, wantSpans: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r.Drain()
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(body))
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			r.ServeHTTP(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", w.Code, tc.wantStatus)
			}
			spans, _ := r.Drain()
			if tc.wantSpans && len(spans) == 0 {
				t.Fatal("valid bearer request was not ingested")
			}
			if !tc.wantSpans && len(spans) != 0 {
				t.Fatalf("unauthenticated request ingested %d span(s)", len(spans))
			}
		})
	}
}

func TestValidateOTLPBindAndFailClosedServe(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:4318", "[::1]:4318", "localhost:4318"} {
		if err := ValidateOTLPBind(addr, ""); err != nil {
			t.Errorf("loopback %q without token should pass, got %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:4318", ":4318", "10.0.0.5:4318", "[::]:4318"} {
		if err := ValidateOTLPBind(addr, ""); !errors.Is(err, ErrOTLPAuthRequired) {
			t.Errorf("non-loopback %q without token: got %v, want ErrOTLPAuthRequired", addr, err)
		}
		if err := ValidateOTLPBind(addr, "grok-secret-token"); err != nil {
			t.Errorf("non-loopback %q with token should pass, got %v", addr, err)
		}
	}

	// Non-loopback listener without auth token fails closed.
	r := NewOTLPReceiver("", 0, nil)
	nonLoopback := &stubListener{addr: &net.TCPAddr{IP: net.IPv4zero, Port: 4318}}
	r.Serve(nonLoopback)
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
	rLoop := NewOTLPReceiver("", 0, nil)
	rLoop.Serve(lis)
	defer func() { _ = rLoop.Close(context.Background()) }()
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
	if !errors.Is(err, ErrOTLPAuthRequired) {
		_ = sNoAuth.Close(t.Context())
		t.Fatalf("non-loopback Open without auth_token = %v, want ErrOTLPAuthRequired", err)
	}

	body, err := os.ReadFile(fixtureTurno)
	if err != nil {
		t.Fatal(err)
	}

	// Non-loopback bind with auth_token opens cleanly and enforces Bearer auth.
	sAuth := New()
	if err := sAuth.Open(t.Context(), sdk.Config{Settings: map[string]string{
		"otlp_http":              "true",
		"otlp_http_addr":         "0.0.0.0:0",
		"otlp_allow_public_bind": "true",
		"auth_token":             "grok-open-secret",
	}}); err != nil {
		t.Fatalf("non-loopback Open with auth_token failed: %v", err)
	}
	defer func() { _ = sAuth.Close(t.Context()) }()

	_, port, err := net.SplitHostPort(sAuth.otlpLis.Addr().String())
	if err != nil {
		t.Fatalf("split host/port: %v", err)
	}
	endpoint := "http://127.0.0.1:" + port + "/v1/traces"

	unauthReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request status = %d, want 401", unauthResp.StatusCode)
	}

	authReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	authReq.Header.Set("Authorization", "Bearer grok-open-secret")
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

	loopReq, err := http.NewRequest(http.MethodPost, "http://"+sLoop.otlpLis.Addr().String()+"/v1/traces", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	loopResp, err := http.DefaultClient.Do(loopReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = loopResp.Body.Close()
	if loopResp.StatusCode != http.StatusOK {
		t.Fatalf("loopback request without auth_token status = %d, want 200", loopResp.StatusCode)
	}
}
