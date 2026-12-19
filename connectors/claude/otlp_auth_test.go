// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claude

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/olivaresai/olivares/sdk"
)

func TestOTLPHTTPBearerAuth(t *testing.T) {
	r, otel, _ := newTestReceiver()
	r.authToken = "test-secret-token"
	srv := httptest.NewServer(r.httpHandler("/hooks"))
	defer srv.Close()

	body, err := proto.Marshal(exportLogs(
		[]*commonpb.KeyValue{kvStr(attrSessionID, "s-auth")},
		logRecord(evtToolResult, testTime, kvStr(attrToolName, "Read")),
	))
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		authHeader string
		wantStatus int
		wantIngest int
	}{
		{name: "missing header", authHeader: "", wantStatus: http.StatusUnauthorized, wantIngest: 0},
		{name: "wrong token", authHeader: "Bearer wrong-token", wantStatus: http.StatusUnauthorized, wantIngest: 0},
		{name: "wrong scheme", authHeader: "Basic test-secret-token", wantStatus: http.StatusUnauthorized, wantIngest: 0},
		{name: "valid bearer", authHeader: "Bearer test-secret-token", wantStatus: http.StatusOK, wantIngest: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			*otel = nil
			req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/logs", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/x-protobuf")
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			if len(*otel) != tc.wantIngest {
				t.Fatalf("ingested = %d, want %d", len(*otel), tc.wantIngest)
			}
		})
	}
}

func TestOTLPGRPCBearerAuth(t *testing.T) {
	r, otel, _ := newTestReceiver()
	r.authToken = "grpc-secret-token"
	logsSvc := &logsService{r: r}
	metricsSvc := &metricsService{r: r}
	traceSvc := &traceService{r: r}

	logsReq := exportLogs(
		[]*commonpb.KeyValue{kvStr(attrSessionID, "s-grpc")},
		logRecord(evtToolResult, testTime, kvStr(attrToolName, "Read")),
	)

	// Missing metadata -> Unauthenticated.
	if _, err := logsSvc.Export(context.Background(), logsReq); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("logs missing auth: got %v, want Unauthenticated", err)
	}
	if len(*otel) != 0 {
		t.Fatalf("unauthenticated logs request was ingested: %d", len(*otel))
	}

	// Wrong token -> Unauthenticated.
	badCtx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer wrong"))
	if _, err := metricsSvc.Export(badCtx, &colmetricspb.ExportMetricsServiceRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("metrics wrong auth: got %v, want Unauthenticated", err)
	}
	if _, err := traceSvc.Export(badCtx, &coltracepb.ExportTraceServiceRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("trace wrong auth: got %v, want Unauthenticated", err)
	}

	// Valid token -> OK.
	goodCtx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer grpc-secret-token"))
	if _, err := logsSvc.Export(goodCtx, logsReq); err != nil {
		t.Fatalf("logs valid auth: %v", err)
	}
	if len(*otel) != 1 {
		t.Fatalf("valid logs request not ingested: %d", len(*otel))
	}
	if _, err := metricsSvc.Export(goodCtx, &colmetricspb.ExportMetricsServiceRequest{}); err != nil {
		t.Fatalf("metrics valid auth: %v", err)
	}
	if _, err := traceSvc.Export(goodCtx, &coltracepb.ExportTraceServiceRequest{}); err != nil {
		t.Fatalf("trace valid auth: %v", err)
	}
}

func TestValidateOTLPBind(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:4318", "[::1]:4318", "localhost:4318"} {
		if err := validateOTLPBind(addr, ""); err != nil {
			t.Errorf("loopback %q without token should pass, got %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:4318", ":4318", "10.0.0.5:4318", "[::]:4318"} {
		err := validateOTLPBind(addr, "")
		if !errors.Is(err, ErrOTLPAuthRequired) {
			t.Errorf("non-loopback %q without token: got %v, want ErrOTLPAuthRequired", addr, err)
		}
		if err := validateOTLPBind(addr, "configured-token"); err != nil {
			t.Errorf("non-loopback %q with token should pass, got %v", addr, err)
		}
	}
}

func TestSourceOpenOTLPAuth(t *testing.T) {
	// Descriptor declares auth_token as a secret field.
	var foundAuthField bool
	for _, f := range New().Descriptor().ConfigFields {
		if f.Key == cfgAuthToken {
			foundAuthField = f.Secret
			break
		}
	}
	if !foundAuthField {
		t.Fatal("Descriptor() must declare secret auth_token config field")
	}

	// Non-loopback HTTP bind with allow_public_bind=true but no auth_token fails at Open.
	sNoAuthHTTP := New()
	err := sNoAuthHTTP.Open(t.Context(), sdk.Config{Settings: map[string]string{
		cfgEnableGRPC:      "false",
		cfgEnableHTTP:      "true",
		cfgHTTPAddr:        "0.0.0.0:0",
		cfgAllowPublicBind: "true",
	}})
	if !errors.Is(err, ErrOTLPAuthRequired) {
		_ = sNoAuthHTTP.Close(t.Context())
		t.Fatalf("non-loopback HTTP Open without auth_token = %v, want ErrOTLPAuthRequired", err)
	}

	// Non-loopback gRPC bind with allow_public_bind=true but no auth_token fails at Open.
	sNoAuthGRPC := New()
	err = sNoAuthGRPC.Open(t.Context(), sdk.Config{Settings: map[string]string{
		cfgEnableGRPC:      "true",
		cfgEnableHTTP:      "false",
		cfgGRPCAddr:        "0.0.0.0:0",
		cfgAllowPublicBind: "true",
	}})
	if !errors.Is(err, ErrOTLPAuthRequired) {
		_ = sNoAuthGRPC.Close(t.Context())
		t.Fatalf("non-loopback gRPC Open without auth_token = %v, want ErrOTLPAuthRequired", err)
	}

	// Non-loopback HTTP bind with auth_token opens cleanly and enforces Bearer auth.
	sAuth := New()
	if err := sAuth.Open(t.Context(), sdk.Config{Settings: map[string]string{
		cfgEnableGRPC:      "false",
		cfgEnableHTTP:      "true",
		cfgHTTPAddr:        "0.0.0.0:0",
		cfgAllowPublicBind: "true",
		cfgAuthToken:       "claude-open-secret",
	}}); err != nil {
		t.Fatalf("non-loopback Open with auth_token failed: %v", err)
	}
	_, port, err := net.SplitHostPort(sAuth.httpLis.Addr().String())
	if err != nil {
		_ = sAuth.Close(t.Context())
		t.Fatalf("split host/port: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sAuth.Gather(ctx, &fakeSink{}) }()

	payload, err := proto.Marshal(exportLogs(
		[]*commonpb.KeyValue{kvStr(attrSessionID, "s-open-auth")},
		logRecord(evtToolResult, testTime, kvStr(attrToolName, "Read")),
	))
	if err != nil {
		cancel()
		<-done
		t.Fatal(err)
	}
	endpoint := "http://127.0.0.1:" + port + "/v1/logs"

	unauthReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		cancel()
		<-done
		t.Fatal(err)
	}
	unauthReq.Header.Set("Content-Type", "application/x-protobuf")
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		cancel()
		<-done
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		cancel()
		<-done
		t.Fatalf("unauthenticated request status = %d, want 401", unauthResp.StatusCode)
	}

	authReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		cancel()
		<-done
		t.Fatal(err)
	}
	authReq.Header.Set("Content-Type", "application/x-protobuf")
	authReq.Header.Set("Authorization", "Bearer claude-open-secret")
	authResp, err := http.DefaultClient.Do(authReq)
	if err != nil {
		cancel()
		<-done
		t.Fatal(err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		cancel()
		<-done
		t.Fatalf("authenticated request status = %d, want 200", authResp.StatusCode)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Gather returned error: %v", err)
	}

	// Loopback bind without auth_token continues working cleanly.
	sLoop := New()
	if err := sLoop.Open(t.Context(), sdk.Config{Settings: map[string]string{
		cfgEnableGRPC: "false",
		cfgEnableHTTP: "true",
		cfgHTTPAddr:   "127.0.0.1:0",
	}}); err != nil {
		t.Fatalf("loopback Open without auth_token failed: %v", err)
	}
	if err := sLoop.Close(t.Context()); err != nil {
		t.Fatalf("loopback Close failed: %v", err)
	}
}
