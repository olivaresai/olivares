// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package hubble

import (
	"context"
	"strings"
	"testing"
	"time"

	flow "github.com/cilium/cilium/api/v1/flow"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/olivaresai/olivares/connectors/internal/meshobs"
	"github.com/olivaresai/olivares/sdk"
)

func TestEndpointIdentity(t *testing.T) {
	tests := []struct {
		name string
		ep   *flow.Endpoint
		want string
	}{
		{name: "nil endpoint", ep: nil, want: ""},
		{name: "namespace and pod", ep: &flow.Endpoint{Namespace: " prod ", PodName: " api-1 "}, want: "prod/api-1"},
		{name: "pod only", ep: &flow.Endpoint{PodName: "api-1"}, want: "api-1"},
		{name: "namespace only", ep: &flow.Endpoint{Namespace: "prod"}, want: "prod"},
		{name: "numeric identity fallback", ep: &flow.Endpoint{Identity: 12345}, want: "cilium-identity:12345"},
		{name: "empty endpoint", ep: &flow.Endpoint{}, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := endpointIdentity(tc.ep); got != tc.want {
				t.Errorf("endpointIdentity() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDestPort(t *testing.T) {
	tests := []struct {
		name string
		l4   *flow.Layer4
		want int
	}{
		{name: "nil layer4", l4: nil, want: 0},
		{name: "tcp port", l4: &flow.Layer4{Protocol: &flow.Layer4_TCP{TCP: &flow.TCP{DestinationPort: 443}}}, want: 443},
		{name: "udp port", l4: &flow.Layer4{Protocol: &flow.Layer4_UDP{UDP: &flow.UDP{DestinationPort: 53}}}, want: 53},
		{name: "empty layer4", l4: &flow.Layer4{}, want: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := destPort(tc.l4); got != tc.want {
				t.Errorf("destPort() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestHTTPHeaders(t *testing.T) {
	tests := []struct {
		name    string
		http    *flow.HTTP
		wantNil bool
		want    map[string]string
	}{
		{name: "nil http", http: nil, wantNil: true},
		{name: "empty headers", http: &flow.HTTP{}, wantNil: true},
		{
			name: "normalizes keys to lowercase and skips empty keys",
			http: &flow.HTTP{
				Headers: []*flow.HTTPHeader{
					{Key: "TraceParent", Value: "00-abcd"},
					{Key: "", Value: "ignored"},
					{Key: "X-Custom", Value: "val"},
				},
			},
			want: map[string]string{
				"traceparent": "00-abcd",
				"x-custom":    "val",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := httpHeaders(tc.http)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("httpHeaders() = %v, want nil", got)
				}
				return
			}
			if len(got) != len(tc.want) {
				t.Fatalf("httpHeaders() len = %d, want %d (%v)", len(got), len(tc.want), got)
			}
			for k, wantV := range tc.want {
				if got[k] != wantV {
					t.Errorf("httpHeaders()[%q] = %q, want %q", k, got[k], wantV)
				}
			}
		})
	}
}

func TestFlowTime(t *testing.T) {
	protoAt := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	clockAt := time.Date(2026, 7, 2, 11, 0, 0, 0, time.UTC)

	if got := flowTime(&flow.Flow{Time: timestamppb.New(protoAt)}, func() time.Time { return clockAt }); !got.Equal(protoAt) {
		t.Errorf("flowTime(proto) = %v, want %v", got, protoAt)
	}
	if got := flowTime(&flow.Flow{}, func() time.Time { return clockAt }); !got.Equal(clockAt) {
		t.Errorf("flowTime(clock) = %v, want %v", got, clockAt)
	}
	if got := flowTime(&flow.Flow{}, nil); got.IsZero() {
		t.Error("flowTime(nil clock) returned zero time")
	}
}

func TestFlowToRecordEdgeCases(t *testing.T) {
	fixed := func() time.Time { return time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC) }

	tests := []struct {
		name        string
		fl          *flow.Flow
		wantOK      bool
		wantFQDN    string
		wantPort    int
		wantVerdict meshobs.Verdict
	}{
		{
			name: "dropped flow without destination name or IP is skipped",
			fl: &flow.Flow{
				Verdict: flow.Verdict_DROPPED,
				Source:  &flow.Endpoint{Namespace: "default", PodName: "app"},
			},
			wantOK: false,
		},
		{
			name: "forwarded HTTP flow with empty destination name falls back to IP",
			fl: &flow.Flow{
				Verdict:          flow.Verdict_FORWARDED,
				DestinationNames: []string{""},
				IP:               &flow.IP{Destination: "198.51.100.10"},
				L4:               &flow.Layer4{Protocol: &flow.Layer4_TCP{TCP: &flow.TCP{DestinationPort: 8443}}},
				L7:               &flow.Layer7{Record: &flow.Layer7_Http{Http: &flow.HTTP{Method: "GET"}}},
			},
			wantOK:      true,
			wantFQDN:    "198.51.100.10",
			wantPort:    8443,
			wantVerdict: meshobs.VerdictAllowed,
		},
		{
			name: "forwarded UDP flow with destination name is kept",
			fl: &flow.Flow{
				Verdict:          flow.Verdict_FORWARDED,
				Source:           &flow.Endpoint{Identity: 99},
				DestinationNames: []string{"dns.example.com"},
				L4:               &flow.Layer4{Protocol: &flow.Layer4_UDP{UDP: &flow.UDP{DestinationPort: 53}}},
			},
			wantOK:      true,
			wantFQDN:    "dns.example.com",
			wantPort:    53,
			wantVerdict: meshobs.VerdictAllowed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec, ok := flowToRecord(tc.fl, fixed)
			if ok != tc.wantOK {
				t.Fatalf("flowToRecord() ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if rec.FQDN != tc.wantFQDN || rec.Port != tc.wantPort || rec.Verdict != tc.wantVerdict {
				t.Errorf("rec = %+v, want fqdn=%q port=%d verdict=%q", rec, tc.wantFQDN, tc.wantPort, tc.wantVerdict)
			}
		})
	}
}

func TestRelayIsLocalBareHosts(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{addr: "localhost", want: true},
		{addr: "127.0.0.1", want: true},
		{addr: "::1", want: true},
		{addr: "unix:/tmp/hubble.sock", want: true},
		{addr: "relay.example.com", want: false},
		{addr: "192.0.2.5", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.addr, func(t *testing.T) {
			if got := relayIsLocal(tc.addr); got != tc.want {
				t.Errorf("relayIsLocal(%q) = %v, want %v", tc.addr, got, tc.want)
			}
		})
	}
}

func TestSourceDescriptorOpenCloseAndUnopenedGather(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) == 0 {
		t.Fatalf("unexpected Descriptor: %+v", d)
	}

	// Gather before Open returns an error.
	if err := s.Gather(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "not opened") {
		t.Fatalf("Gather before Open = %v, want not opened error", err)
	}

	// Close before Open is idempotent.
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close before Open: %v", err)
	}

	// Open with empty relay_addr defaults to localhost:4245.
	sDefault := &Source{}
	if err := sDefault.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open default: %v", err)
	}
	if sDefault.relayAddr != defaultRelayAddr {
		t.Errorf("default relayAddr = %q, want %q", sDefault.relayAddr, defaultRelayAddr)
	}
	if err := sDefault.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Second Close is idempotent.
	if err := sDefault.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	// allow_insecure_remote=true permits plaintext remote relay.
	sAllow := New()
	if err := sAllow.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"relay_addr":            "hubble-relay.example:4245",
		"allow_insecure_remote": "true",
	}}); err != nil {
		t.Fatalf("Open allow_insecure_remote: %v", err)
	}
	_ = sAllow.Close(context.Background())

	// insecure_skip_verify=true implies TLS for remote relay.
	sSkip := New()
	if err := sSkip.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"relay_addr":           "hubble-relay.example:4245",
		"insecure_skip_verify": "true",
	}}); err != nil {
		t.Fatalf("Open insecure_skip_verify: %v", err)
	}
	_ = sSkip.Close(context.Background())
}
