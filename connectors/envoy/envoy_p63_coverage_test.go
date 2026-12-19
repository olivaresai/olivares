// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"context"
	"errors"
	"io"
	"net"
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

type p63EnvoySink struct {
	obs []model.Observation
	err error
}

func (s *p63EnvoySink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

type p63ALSStream struct {
	grpc.ServerStream
	msgs    []*accesslogv3.StreamAccessLogsMessage
	idx     int
	recvErr error
	closed  bool
}

func (f *p63ALSStream) Recv() (*accesslogv3.StreamAccessLogsMessage, error) {
	if f.recvErr != nil {
		return nil, f.recvErr
	}
	if f.idx >= len(f.msgs) {
		return nil, io.EOF
	}
	m := f.msgs[f.idx]
	f.idx++
	return m, nil
}

func (f *p63ALSStream) SendAndClose(*accesslogv3.StreamAccessLogsResponse) error {
	f.closed = true
	return nil
}

func (f *p63ALSStream) Context() context.Context { return context.Background() }

type p63ExtProcStream struct {
	grpc.ServerStream
	reqs  []*extprocv3.ProcessingRequest
	idx   int
	resps []*extprocv3.ProcessingResponse
}

func (f *p63ExtProcStream) Recv() (*extprocv3.ProcessingRequest, error) {
	if f.idx >= len(f.reqs) {
		return nil, io.EOF
	}
	r := f.reqs[f.idx]
	f.idx++
	return r, nil
}

func (f *p63ExtProcStream) Send(r *extprocv3.ProcessingResponse) error {
	f.resps = append(f.resps, r)
	return nil
}

func (f *p63ExtProcStream) Context() context.Context { return context.Background() }

func p63FixedClock() time.Time { return time.Date(2026, 7, 1, 9, 30, 0, 0, time.UTC) }

func TestSourceDescriptorOpenAndLifecycleP63(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if len(desc.ConfigFields) != 3 {
		t.Fatalf("len(ConfigFields) = %d, want 3", len(desc.ConfigFields))
	}

	// Gather before Open returns error
	if err := src.Gather(context.Background(), &p63EnvoySink{}); err == nil || !strings.Contains(err.Error(), "not opened") {
		t.Fatalf("Gather before Open = %v, want not opened error", err)
	}

	// Unknown service rejected
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"listen_addr": "127.0.0.1:0",
		"services":    "als,bogus",
	}}); err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("Open unknown service = %v", err)
	}

	// Empty comma-only service spec rejected
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"listen_addr": "127.0.0.1:0",
		"services":    " , , ",
	}}); err == nil || !strings.Contains(err.Error(), "no observation services enabled") {
		t.Fatalf("Open empty services = %v", err)
	}

	// Valid loopback ephemeral bind with all three services
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"listen_addr": "127.0.0.1:0",
		"services":    "ALS, ext_authz, ext_proc,",
	}}); err != nil {
		t.Fatalf("Open valid loopback: %v", err)
	}
	if !src.services[serviceALS] || !src.services[serviceExtAuthz] || !src.services[serviceExtProc] {
		t.Fatalf("unexpected enabled services: %+v", src.services)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("second Close (idempotent): %v", err)
	}
}

func TestHeaderAddrAndClosedErrorHelpersP63(t *testing.T) {
	if got := headerMapToStrings(nil); got != nil {
		t.Fatalf("headerMapToStrings(nil) = %v, want nil", got)
	}
	hm := &corev3.HeaderMap{
		Headers: []*corev3.HeaderValue{
			{Key: ":Method", Value: "POST"},
			{Key: ":Authority", RawValue: []byte("api.example.com")},
			{Key: "", Value: "ignored"},
		},
	}
	flat := headerMapToStrings(hm)
	if len(flat) != 2 || flat[":method"] != "POST" || flat[":authority"] != "api.example.com" {
		t.Fatalf("headerMapToStrings = %+v", flat)
	}

	if host, port := addrHostPort(nil); host != "" || port != 0 {
		t.Fatalf("addrHostPort(nil) = (%q, %d), want (\"\", 0)", host, port)
	}
	addr := &corev3.Address{Address: &corev3.Address_SocketAddress{
		SocketAddress: &corev3.SocketAddress{
			Address:       "10.1.2.3",
			PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: 8080},
		},
	}}
	if host, port := addrHostPort(addr); host != "10.1.2.3" || port != 8080 {
		t.Fatalf("addrHostPort(socket) = (%q, %d), want (10.1.2.3, 8080)", host, port)
	}

	if !errIsClosed(net.ErrClosed) {
		t.Fatal("errIsClosed(net.ErrClosed) = false, want true")
	}
	if errIsClosed(errors.New("other")) {
		t.Fatal("errIsClosed(other) = true, want false")
	}
}

func TestALSOriginEntryTimeAndTCPFallbackP63(t *testing.T) {
	// Subject fallback when SAN URI is absent
	withSubject := &aldata.AccessLogCommon{
		TlsProperties: &aldata.TLSProperties{
			PeerCertificateProperties: &aldata.TLSProperties_CertificateProperties{
				Subject: "CN=payments-worker",
			},
		},
	}
	if orig, verified := alsOrigin(withSubject); orig != "CN=payments-worker" || !verified {
		t.Fatalf("alsOrigin(subject) = (%q, %v), want (CN=payments-worker, true)", orig, verified)
	}
	if orig, verified := alsOrigin(nil); orig != "" || verified {
		t.Fatalf("alsOrigin(nil) = (%q, %v), want (\"\", false)", orig, verified)
	}

	// entryTime uses StartTime when present, else injected clock
	ts := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
	if got := entryTime(&aldata.AccessLogCommon{StartTime: timestamppb.New(ts)}, p63FixedClock); !got.Equal(ts) {
		t.Fatalf("entryTime(StartTime) = %v, want %v", got, ts)
	}
	if got := entryTime(&aldata.AccessLogCommon{}, p63FixedClock); !got.Equal(p63FixedClock()) {
		t.Fatalf("entryTime(fallback) = %v, want %v", got, p63FixedClock())
	}

	// TCP entry falls back to UpstreamCluster when UpstreamRemoteAddress is absent
	sink := &p63EnvoySink{}
	srv := &obsServer{sink: sink, now: p63FixedClock}
	tcpMsg := &accesslogv3.StreamAccessLogsMessage{
		LogEntries: &accesslogv3.StreamAccessLogsMessage_TcpLogs{
			TcpLogs: &accesslogv3.StreamAccessLogsMessage_TCPAccessLogEntries{
				LogEntry: []*aldata.TCPAccessLogEntry{
					{
						CommonProperties: &aldata.AccessLogCommon{
							UpstreamCluster: "postgres_primary",
							DownstreamRemoteAddress: &corev3.Address{Address: &corev3.Address_SocketAddress{
								SocketAddress: &corev3.SocketAddress{Address: "10.9.0.4"},
							}},
						},
					},
				},
			},
		},
	}
	stream := &p63ALSStream{msgs: []*accesslogv3.StreamAccessLogsMessage{tcpMsg}}
	if err := srv.StreamAccessLogs(stream); err != nil {
		t.Fatalf("StreamAccessLogs(tcp): %v", err)
	}
	if !stream.closed || len(sink.obs) != 1 {
		t.Fatalf("closed=%v obs=%d, want true and 1", stream.closed, len(sink.obs))
	}
	edge, ok := sink.obs[0].(model.EdgeObservation)
	if !ok || edge.Source != SignalEnvoyALS || edge.ToolRef != "envoy.als.tcp" || edge.OriginRef != "10.9.0.4" {
		t.Fatalf("unexpected TCP edge: %+v", sink.obs[0])
	}

	// Recv error propagates
	wantErr := errors.New("stream broken")
	if err := srv.StreamAccessLogs(&p63ALSStream{recvErr: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("StreamAccessLogs(recvErr) = %v, want %v", err, wantErr)
	}
}

func TestExtAuthzAlwaysAllowsAndPeerOriginP63(t *testing.T) {
	if o, v := peerOrigin(&authv3.AttributeContext_Peer{Principal: " spiffe://mesh/ns/a/sa/b ", Service: "svc-a"}); o != "spiffe://mesh/ns/a/sa/b" || !v {
		t.Fatalf("peerOrigin(principal) = (%q, %v)", o, v)
	}
	if o, v := peerOrigin(&authv3.AttributeContext_Peer{Service: " svc-a "}); o != "svc-a" || v {
		t.Fatalf("peerOrigin(service) = (%q, %v)", o, v)
	}
	if o, v := peerOrigin(nil); o != "" || v {
		t.Fatalf("peerOrigin(nil) = (%q, %v)", o, v)
	}

	// Even when the sink fails, Check must still return OK (never deny or fail the request)
	srv := &obsServer{sink: &p63EnvoySink{err: errors.New("sink down")}, now: p63FixedClock}
	resp, err := srv.Check(context.Background(), &authv3.CheckRequest{
		Attributes: &authv3.AttributeContext{
			Source: &authv3.AttributeContext_Peer{Service: "frontend"},
			Request: &authv3.AttributeContext_Request{
				Http: &authv3.AttributeContext_HttpRequest{
					Host:   "api.internal",
					Method: "GET",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Check with failing sink returned error: %v", err)
	}
	if resp.GetStatus().GetCode() != 0 || resp.GetOkResponse() == nil {
		t.Fatalf("Check must always allow: %+v", resp)
	}

	// Nil HTTP request attribute emits nothing and still allows
	goodSink := &p63EnvoySink{}
	srvOK := &obsServer{sink: goodSink, now: p63FixedClock}
	resp2, err := srvOK.Check(context.Background(), &authv3.CheckRequest{})
	if err != nil || resp2.GetOkResponse() == nil || len(goodSink.obs) != 0 {
		t.Fatalf("Check(nil http): resp=%+v err=%v obs=%d", resp2, err, len(goodSink.obs))
	}
}

func TestExtProcPhasesAndSecretBodyScanP63(t *testing.T) {
	sink := &p63EnvoySink{}
	srv := &obsServer{sink: sink, now: p63FixedClock}

	secretVal := "AKIA" + "IOSFODNN7EXAMPLE"
	stream := &p63ExtProcStream{
		reqs: []*extprocv3.ProcessingRequest{
			// Body before headers (host falls back to "unknown") with secret
			{Request: &extprocv3.ProcessingRequest_RequestBody{RequestBody: &extprocv3.HttpBody{Body: []byte("leak " + secretVal)}}},
			// Request headers establish authority
			{Request: &extprocv3.ProcessingRequest_RequestHeaders{RequestHeaders: &extprocv3.HttpHeaders{
				Headers: &corev3.HeaderMap{Headers: []*corev3.HeaderValue{
					{Key: ":authority", Value: "llm.example.com"},
					{Key: ":method", Value: "POST"},
				}},
			}}},
			// Response headers phase
			{Request: &extprocv3.ProcessingRequest_ResponseHeaders{ResponseHeaders: &extprocv3.HttpHeaders{}}},
			// Clean response body (no finding)
			{Request: &extprocv3.ProcessingRequest_ResponseBody{ResponseBody: &extprocv3.HttpBody{Body: []byte("all clear")}}},
			// Unknown/empty oneof phase
			{},
		},
	}

	if err := srv.Process(stream); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if len(stream.resps) != 5 {
		t.Fatalf("len(resps) = %d, want 5", len(stream.resps))
	}
	if stream.resps[0].GetRequestBody().GetResponse().GetStatus() != extprocv3.CommonResponse_CONTINUE {
		t.Fatal("RequestBody response did not CONTINUE")
	}
	if stream.resps[1].GetRequestHeaders().GetResponse().GetStatus() != extprocv3.CommonResponse_CONTINUE {
		t.Fatal("RequestHeaders response did not CONTINUE")
	}
	if stream.resps[2].GetResponseHeaders().GetResponse().GetStatus() != extprocv3.CommonResponse_CONTINUE {
		t.Fatal("ResponseHeaders response did not CONTINUE")
	}
	if stream.resps[3].GetResponseBody().GetResponse().GetStatus() != extprocv3.CommonResponse_CONTINUE {
		t.Fatal("ResponseBody response did not CONTINUE")
	}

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
	if len(findings) != 1 || findings[0].SubjectRef != "unknown" || strings.Contains(findings[0].Title, secretVal) {
		t.Fatalf("unexpected findings: %+v", findings)
	}
	if len(edges) != 1 || edges[0].Source != SignalEnvoyExtProc || edges[0].ResourceRef != "llm.example.com" {
		t.Fatalf("unexpected edges: %+v", edges)
	}
}
