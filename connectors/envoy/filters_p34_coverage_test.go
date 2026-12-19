// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	aldata "github.com/envoyproxy/go-control-plane/envoy/data/accesslog/v3"
	accesslogv3 "github.com/envoyproxy/go-control-plane/envoy/service/accesslog/v3"
	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p34Sink struct {
	obs []model.Observation
	err error
}

func (s *p34Sink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

type p34ALSStream struct {
	grpc.ServerStream
	msgs    []*accesslogv3.StreamAccessLogsMessage
	idx     int
	recvErr error
	closed  bool
}

func (s *p34ALSStream) Context() context.Context { return context.Background() }

func (s *p34ALSStream) Recv() (*accesslogv3.StreamAccessLogsMessage, error) {
	if s.recvErr != nil {
		return nil, s.recvErr
	}
	if s.idx >= len(s.msgs) {
		return nil, io.EOF
	}
	m := s.msgs[s.idx]
	s.idx++
	return m, nil
}

func (s *p34ALSStream) SendAndClose(*accesslogv3.StreamAccessLogsResponse) error {
	s.closed = true
	return nil
}

type p34ProcStream struct {
	grpc.ServerStream
	reqs  []*extprocv3.ProcessingRequest
	idx   int
	sends []*extprocv3.ProcessingResponse
}

func (s *p34ProcStream) Context() context.Context { return context.Background() }

func (s *p34ProcStream) Recv() (*extprocv3.ProcessingRequest, error) {
	if s.idx >= len(s.reqs) {
		return nil, io.EOF
	}
	r := s.reqs[s.idx]
	s.idx++
	return r, nil
}

func (s *p34ProcStream) Send(resp *extprocv3.ProcessingResponse) error {
	s.sends = append(s.sends, resp)
	return nil
}

func p34Now() time.Time {
	return time.Date(2026, 7, 4, 15, 0, 0, 0, time.UTC)
}

func TestDescriptorOpenAndCloseP34(t *testing.T) {
	t.Parallel()

	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}

	// Gather before Open returns error.
	if err := src.Gather(context.Background(), &p34Sink{}); err == nil || !strings.Contains(err.Error(), "not opened") {
		t.Errorf("Gather before Open err = %v", err)
	}

	// Unknown service rejected.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"listen_addr": "127.0.0.1:0",
		"services":    "als,bogus",
	}}); err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Errorf("Open(unknown service) err = %v", err)
	}

	// Comma-only services rejected.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"listen_addr": "127.0.0.1:0",
		"services":    " , , ",
	}}); err == nil || !strings.Contains(err.Error(), "no observation services") {
		t.Errorf("Open(empty services) err = %v", err)
	}

	// Non-loopback bind refused when allow_public_bind is false.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"listen_addr": "0.0.0.0:0",
		"services":    "als",
	}}); err == nil {
		t.Errorf("expected non-loopback bind to be refused")
		_ = src.Close(context.Background())
	}

	// Loopback bind with all 3 services succeeds; Close is idempotent.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"listen_addr": "127.0.0.1:0",
		"services":    "als, ext_authz, ext_proc,",
	}}); err != nil {
		t.Fatalf("Open(loopback all services) error: %v", err)
	}
	if !src.services[serviceALS] || !src.services[serviceExtAuthz] || !src.services[serviceExtProc] {
		t.Errorf("services map = %+v", src.services)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Errorf("first Close() error: %v", err)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Errorf("second Close() error: %v", err)
	}
}

func TestALSHelpersAndTCPEntryP34(t *testing.T) {
	t.Parallel()

	// alsOrigin precedence: URI SAN > Subject > Downstream addr > empty.
	withSubject := &aldata.AccessLogCommon{
		TlsProperties: &aldata.TLSProperties{
			PeerCertificateProperties: &aldata.TLSProperties_CertificateProperties{
				Subject: "CN=svc-worker",
			},
		},
	}
	if ref, verified := alsOrigin(withSubject); ref != "CN=svc-worker" || !verified {
		t.Errorf("alsOrigin(subject) = (%q, %v), want (CN=svc-worker, true)", ref, verified)
	}
	if ref, verified := alsOrigin(nil); ref != "" || verified {
		t.Errorf("alsOrigin(nil) = (%q, %v), want ('', false)", ref, verified)
	}

	// entryTime: proto timestamp, injected clock, and fallback.
	ts := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	if got := entryTime(&aldata.AccessLogCommon{StartTime: timestamppb.New(ts)}, p34Now); !got.Equal(ts) {
		t.Errorf("entryTime(ts) = %v, want %v", got, ts)
	}
	if got := entryTime(&aldata.AccessLogCommon{}, p34Now); !got.Equal(p34Now()) {
		t.Errorf("entryTime(nil ts) = %v, want %v", got, p34Now())
	}
	if got := entryTime(nil, nil); got.IsZero() {
		t.Errorf("entryTime(nil, nil) returned zero time")
	}

	// addrHostPort
	if h, p := addrHostPort(nil); h != "" || p != 0 {
		t.Errorf("addrHostPort(nil) = (%q, %d)", h, p)
	}

	// StreamAccessLogs with TCP entries (socket address and upstream cluster fallback).
	sink := &p34Sink{}
	obs := &obsServer{sink: sink, now: p34Now}
	tcpMsg := &accesslogv3.StreamAccessLogsMessage{
		LogEntries: &accesslogv3.StreamAccessLogsMessage_TcpLogs{
			TcpLogs: &accesslogv3.StreamAccessLogsMessage_TCPAccessLogEntries{
				LogEntry: []*aldata.TCPAccessLogEntry{
					{
						CommonProperties: &aldata.AccessLogCommon{
							UpstreamRemoteAddress: &corev3.Address{
								Address: &corev3.Address_SocketAddress{
									SocketAddress: &corev3.SocketAddress{
										Address:       "10.1.2.3",
										PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: 5432},
									},
								},
							},
						},
					},
					{
						CommonProperties: &aldata.AccessLogCommon{
							UpstreamCluster: "postgres-primary",
						},
					},
				},
			},
		},
	}
	stream := &p34ALSStream{msgs: []*accesslogv3.StreamAccessLogsMessage{tcpMsg}}
	if err := obs.StreamAccessLogs(stream); err != nil {
		t.Fatalf("StreamAccessLogs(tcp) error: %v", err)
	}
	if !stream.closed || len(sink.obs) != 2 {
		t.Fatalf("closed=%v obs=%d, want closed=true obs=2", stream.closed, len(sink.obs))
	}

	// Recv error propagates.
	wantErr := errors.New("stream reset")
	if err := obs.StreamAccessLogs(&p34ALSStream{recvErr: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("StreamAccessLogs(recvErr) = %v, want %v", err, wantErr)
	}
}

func TestExtAuthzAlwaysAllowsP34(t *testing.T) {
	t.Parallel()

	// peerOrigin: service fallback and empty.
	if ref, ok := peerOrigin(&authv3.AttributeContext_Peer{Service: "  billing  "}); ref != "billing" || ok {
		t.Errorf("peerOrigin(service) = (%q, %v), want (billing, false)", ref, ok)
	}
	if ref, ok := peerOrigin(nil); ref != "" || ok {
		t.Errorf("peerOrigin(nil) = (%q, %v), want ('', false)", ref, ok)
	}

	// Nil HTTP request still returns OK and emits nothing.
	sink := &p34Sink{}
	obs := &obsServer{sink: sink, now: p34Now}
	resp, err := obs.Check(context.Background(), &authv3.CheckRequest{})
	if err != nil || resp.GetStatus().GetCode() != 0 || resp.GetOkResponse() == nil || resp.GetDeniedResponse() != nil {
		t.Fatalf("Check(nil http) = (%+v, %v)", resp, err)
	}
	if len(sink.obs) != 0 {
		t.Errorf("expected 0 observations for nil http, got %d", len(sink.obs))
	}

	// Failing sink must never block Check (read-first invariant).
	failObs := &obsServer{sink: &p34Sink{err: errors.New("bus down")}, now: p34Now}
	req := &authv3.CheckRequest{
		Attributes: &authv3.AttributeContext{
			Source: &authv3.AttributeContext_Peer{Service: "checkout"},
			Request: &authv3.AttributeContext_Request{
				Http: &authv3.AttributeContext_HttpRequest{
					Method: "POST",
					Host:   "payments.internal",
				},
			},
		},
	}
	resp2, err := failObs.Check(context.Background(), req)
	if err != nil || resp2.GetStatus().GetCode() != 0 || resp2.GetOkResponse() == nil {
		t.Fatalf("Check(failing sink) = (%+v, %v), must still allow", resp2, err)
	}
}

func TestExtProcPhasesAndHelpersP34(t *testing.T) {
	t.Parallel()

	// headerMapToStrings: nil, Value, RawValue fallback, empty key skipped.
	if got := headerMapToStrings(nil); got != nil {
		t.Errorf("headerMapToStrings(nil) = %#v, want nil", got)
	}
	hm := headerMapToStrings(&corev3.HeaderMap{
		Headers: []*corev3.HeaderValue{
			{Key: "", Value: "ignored"},
			{Key: ":Authority", Value: "api.example.com"},
			{Key: ":Method", RawValue: []byte("POST")},
		},
	})
	if hm[":authority"] != "api.example.com" || hm[":method"] != "POST" || len(hm) != 2 {
		t.Errorf("headerMapToStrings = %#v", hm)
	}

	// Process across all phases: request body with secret (before headers -> host "unknown"),
	// request headers, response headers, clean response body, and trailers (default branch).
	sink := &p34Sink{}
	obs := &obsServer{sink: sink, now: p34Now}
	secretToken := "sk-ant-" + strings.Repeat("c", 32)
	stream := &p34ProcStream{
		reqs: []*extprocv3.ProcessingRequest{
			{
				Request: &extprocv3.ProcessingRequest_RequestBody{
					RequestBody: &extprocv3.HttpBody{Body: []byte("leaked " + secretToken)},
				},
			},
			{
				Request: &extprocv3.ProcessingRequest_RequestHeaders{
					RequestHeaders: &extprocv3.HttpHeaders{
						Headers: &corev3.HeaderMap{
							Headers: []*corev3.HeaderValue{
								{Key: ":authority", Value: "llm.internal"},
								{Key: ":method", Value: "POST"},
							},
						},
					},
				},
			},
			{
				Request: &extprocv3.ProcessingRequest_ResponseHeaders{
					ResponseHeaders: &extprocv3.HttpHeaders{},
				},
			},
			{
				Request: &extprocv3.ProcessingRequest_ResponseBody{
					ResponseBody: &extprocv3.HttpBody{Body: []byte("clean response body")},
				},
			},
			{
				Request: &extprocv3.ProcessingRequest_RequestTrailers{
					RequestTrailers: &extprocv3.HttpTrailers{},
				},
			},
		},
	}

	if err := obs.Process(stream); err != nil {
		t.Fatalf("Process() error: %v", err)
	}
	if len(stream.sends) != 5 {
		t.Fatalf("len(sends) = %d, want 5", len(stream.sends))
	}

	// Verify 1 sensitive_egress finding (with host="unknown" and LLM02:2025) and 1 edge observation.
	var findings []model.FindingReport
	var edges []model.EdgeObservation
	for _, o := range sink.obs {
		switch v := o.(type) {
		case model.FindingReport:
			findings = append(findings, v)
		case model.EdgeObservation:
			edges = append(edges, v)
		}
	}
	if len(findings) != 1 || findings[0].Kind != "sensitive_egress" || findings[0].SubjectRef != "unknown" {
		t.Errorf("findings = %+v", findings)
	}
	if len(findings) == 1 && (len(findings[0].OWASPLLM) != 1 || findings[0].OWASPLLM[0] != "LLM02:2025") {
		t.Errorf("OWASPLLM = %v, want [LLM02:2025]", findings[0].OWASPLLM)
	}
	if len(edges) != 1 || edges[0].ResourceRef != "llm.internal" {
		t.Errorf("edges = %+v", edges)
	}
}
