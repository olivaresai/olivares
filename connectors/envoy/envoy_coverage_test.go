// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	aldata "github.com/envoyproxy/go-control-plane/envoy/data/accesslog/v3"
	accesslogv3 "github.com/envoyproxy/go-control-plane/envoy/service/accesslog/v3"
	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestDescriptorAndLifecycleCoverage(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) == 0 {
		t.Fatalf("unexpected Descriptor: %+v", d)
	}
	if err := s.Gather(context.Background(), &capturingSink{}); err == nil || !strings.Contains(err.Error(), "not opened") {
		t.Fatalf("expected not-opened error, got %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close before Open: %v", err)
	}
	if !errIsClosed(net.ErrClosed) {
		t.Error("errIsClosed(net.ErrClosed) = false, want true")
	}
	if errIsClosed(errors.New("other")) {
		t.Error("errIsClosed(other) = true, want false")
	}
}

func TestOpenServicesParsingCoverage(t *testing.T) {
	tests := []struct {
		name       string
		services   string
		wantErr    bool
		wantErrSub string
		wantALS    bool
		wantAuthz  bool
		wantProc   bool
	}{
		{
			name:     "default_als",
			services: "",
			wantALS:  true,
		},
		{
			name:      "all_three_with_case_and_spaces",
			services:  " ALS , ext_authz , EXT_PROC , ",
			wantALS:   true,
			wantAuthz: true,
			wantProc:  true,
		},
		{
			name:       "only_commas_rejected",
			services:   " , , ",
			wantErr:    true,
			wantErrSub: "no observation services enabled",
		},
		{
			name:       "unknown_service_rejected",
			services:   "als,metrics",
			wantErr:    true,
			wantErrSub: "unknown service",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
				"listen_addr": "127.0.0.1:0",
				"services":    tc.services,
			}})
			defer func() { _ = s.Close(context.Background()) }()
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected Open error: %v", err)
			}
			if s.services[serviceALS] != tc.wantALS || s.services[serviceExtAuthz] != tc.wantAuthz || s.services[serviceExtProc] != tc.wantProc {
				t.Errorf("services = %v", s.services)
			}
		})
	}
}

func TestHeaderMapToStringsAndAddrHostPortCoverage(t *testing.T) {
	t.Run("headerMapToStrings", func(t *testing.T) {
		if got := headerMapToStrings(nil); got != nil {
			t.Fatalf("nil HeaderMap should return nil, got %v", got)
		}
		hm := &corev3.HeaderMap{Headers: []*corev3.HeaderValue{
			{Key: "", Value: "ignored"},
			{Key: ":Authority", Value: "api.example.com", RawValue: []byte("raw-ignored")},
			{Key: "TraceParent", RawValue: []byte(testTraceParent)},
		}}
		got := headerMapToStrings(hm)
		if got[":authority"] != "api.example.com" || got["traceparent"] != testTraceParent || len(got) != 2 {
			t.Errorf("headerMapToStrings = %v", got)
		}
	})

	t.Run("addrHostPort", func(t *testing.T) {
		tests := []struct {
			name     string
			addr     *corev3.Address
			wantHost string
			wantPort int
		}{
			{"nil", nil, "", 0},
			{"pipe_address", &corev3.Address{Address: &corev3.Address_Pipe{Pipe: &corev3.Pipe{Path: "/tmp/s"}}}, "", 0},
			{
				name: "socket_address",
				addr: &corev3.Address{Address: &corev3.Address_SocketAddress{
					SocketAddress: &corev3.SocketAddress{Address: "10.1.2.3", PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: 8443}},
				}},
				wantHost: "10.1.2.3",
				wantPort: 8443,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				h, p := addrHostPort(tc.addr)
				if h != tc.wantHost || p != tc.wantPort {
					t.Errorf("addrHostPort = (%q, %d), want (%q, %d)", h, p, tc.wantHost, tc.wantPort)
				}
			})
		}
	})
}

func TestALSOriginAndEntryTimeCoverage(t *testing.T) {
	t.Run("alsOrigin", func(t *testing.T) {
		tests := []struct {
			name    string
			common  *aldata.AccessLogCommon
			wantRef string
			wantVer bool
		}{
			{"nil", nil, "", false},
			{
				name: "peer_cert_subject_fallback",
				common: &aldata.AccessLogCommon{
					TlsProperties: &aldata.TLSProperties{
						PeerCertificateProperties: &aldata.TLSProperties_CertificateProperties{
							Subject: "CN=worker,O=Acme",
						},
					},
				},
				wantRef: "CN=worker,O=Acme",
				wantVer: true,
			},
			{
				name: "downstream_remote_addr",
				common: &aldata.AccessLogCommon{
					DownstreamRemoteAddress: &corev3.Address{Address: &corev3.Address_SocketAddress{
						SocketAddress: &corev3.SocketAddress{Address: "192.0.2.10"},
					}},
				},
				wantRef: "192.0.2.10",
				wantVer: false,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				ref, ver := alsOrigin(tc.common)
				if ref != tc.wantRef || ver != tc.wantVer {
					t.Errorf("alsOrigin = (%q, %v), want (%q, %v)", ref, ver, tc.wantRef, tc.wantVer)
				}
			})
		}
	})

	t.Run("entryTime", func(t *testing.T) {
		ts := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
		if got := entryTime(&aldata.AccessLogCommon{StartTime: timestamppb.New(ts)}, testTime); !got.Equal(ts) {
			t.Errorf("entryTime(StartTime) = %v, want %v", got, ts)
		}
		if got := entryTime(&aldata.AccessLogCommon{}, testTime); !got.Equal(testTime()) {
			t.Errorf("entryTime(fallback now) = %v, want %v", got, testTime())
		}
		if got := entryTime(nil, nil); got.IsZero() {
			t.Error("entryTime(nil, nil) should fall back to time.Now()")
		}
	})
}

func TestPeerOriginAndExtAuthzNilHTTPCoverage(t *testing.T) {
	tests := []struct {
		name    string
		peer    *authv3.AttributeContext_Peer
		wantRef string
		wantVer bool
	}{
		{"nil_peer", nil, "", false},
		{"principal_trimmed", &authv3.AttributeContext_Peer{Principal: "  spiffe://c/ns/a/sa/b ", Service: "svc"}, "spiffe://c/ns/a/sa/b", true},
		{"service_fallback", &authv3.AttributeContext_Peer{Service: "  checkout-svc "}, "checkout-svc", false},
		{"empty_fields", &authv3.AttributeContext_Peer{Principal: " ", Service: " "}, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ref, ver := peerOrigin(tc.peer)
			if ref != tc.wantRef || ver != tc.wantVer {
				t.Errorf("peerOrigin = (%q, %v), want (%q, %v)", ref, ver, tc.wantRef, tc.wantVer)
			}
		})
	}

	sink := &capturingSink{}
	resp, err := newServer(sink).Check(context.Background(), &authv3.CheckRequest{})
	if err != nil || resp.GetStatus().GetCode() != 0 || resp.GetOkResponse() == nil {
		t.Fatalf("Check with nil HTTP must still allow: resp=%+v err=%v", resp, err)
	}
	if len(sink.obs) != 0 {
		t.Errorf("nil HTTP Check should emit 0 observations, got %d", len(sink.obs))
	}
}

func TestALSTCPAndExtProcPhasesCoverage(t *testing.T) {
	t.Run("als_tcp_upstream_addr_and_cluster_fallback", func(t *testing.T) {
		sink := &capturingSink{}
		tcpMsg := &accesslogv3.StreamAccessLogsMessage{
			LogEntries: &accesslogv3.StreamAccessLogsMessage_TcpLogs{
				TcpLogs: &accesslogv3.StreamAccessLogsMessage_TCPAccessLogEntries{
					LogEntry: []*aldata.TCPAccessLogEntry{
						{
							CommonProperties: &aldata.AccessLogCommon{
								UpstreamRemoteAddress: &corev3.Address{Address: &corev3.Address_SocketAddress{
									SocketAddress: &corev3.SocketAddress{Address: "10.2.0.5", PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: 5432}},
								}},
							},
						},
						{
							CommonProperties: &aldata.AccessLogCommon{
								UpstreamCluster: "postgres_cluster",
							},
						},
					},
				},
			},
		}
		if err := newServer(sink).StreamAccessLogs(&fakeALSStream{msgs: []*accesslogv3.StreamAccessLogsMessage{tcpMsg}}); err != nil {
			t.Fatalf("StreamAccessLogs TCP: %v", err)
		}
		edges := sink.edges()
		if len(edges) != 2 {
			t.Fatalf("got %d TCP edges, want 2", len(edges))
		}
		if edges[0].ToolRef != "envoy.als.tcp" || edges[1].ToolRef != "envoy.als.tcp" {
			t.Errorf("unexpected ToolRef: %+v", edges)
		}
	})

	t.Run("ext_proc_response_headers_body_and_default_phase", func(t *testing.T) {
		sink := &capturingSink{}
		stream := &fakeProcStream{reqs: []*extprocv3.ProcessingRequest{
			{Request: &extprocv3.ProcessingRequest_ResponseHeaders{ResponseHeaders: &extprocv3.HttpHeaders{}}},
			{Request: &extprocv3.ProcessingRequest_ResponseBody{ResponseBody: &extprocv3.HttpBody{Body: []byte(extProcBody)}}},
			{Request: &extprocv3.ProcessingRequest_ResponseBody{ResponseBody: &extprocv3.HttpBody{Body: nil}}},
			{Request: &extprocv3.ProcessingRequest_RequestTrailers{RequestTrailers: &extprocv3.HttpTrailers{}}},
		}}
		if err := newServer(sink).Process(stream); err != nil {
			t.Fatalf("Process: %v", err)
		}
		if len(stream.sends) != 4 {
			t.Fatalf("got %d responses, want 4", len(stream.sends))
		}
		fs := sink.findings()
		if len(fs) != 1 {
			t.Fatalf("got %d findings, want 1", len(fs))
		}
		if fs[0].SubjectRef != "unknown" || fs[0].Severity != model.SeverityHigh || !strings.Contains(fs[0].Title, "response body") {
			t.Errorf("unexpected finding: %+v", fs[0])
		}
	})
}
