// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package hubble

import (
	"context"
	"strings"
	"testing"
	"time"

	flow "github.com/cilium/cilium/api/v1/flow"

	"github.com/olivaresai/olivares/sdk"
)

func TestEndpointIdentityFallbacksP64(t *testing.T) {
	cases := []struct {
		name string
		ep   *flow.Endpoint
		want string
	}{
		{"nil", nil, ""},
		{"ns-and-pod-trimmed", &flow.Endpoint{Namespace: " prod ", PodName: " api-1 "}, "prod/api-1"},
		{"pod-only", &flow.Endpoint{PodName: "standalone-pod"}, "standalone-pod"},
		{"ns-only", &flow.Endpoint{Namespace: "kube-system"}, "kube-system"},
		{"numeric-identity", &flow.Endpoint{Identity: 42}, "cilium-identity:42"},
		{"all-empty", &flow.Endpoint{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := endpointIdentity(tc.ep); got != tc.want {
				t.Errorf("endpointIdentity = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDestPortAndHTTPHeadersP64(t *testing.T) {
	if got := destPort(nil); got != 0 {
		t.Fatalf("destPort(nil) = %d, want 0", got)
	}
	if got := destPort(&flow.Layer4{}); got != 0 {
		t.Fatalf("destPort(empty) = %d, want 0", got)
	}
	tcpL4 := &flow.Layer4{Protocol: &flow.Layer4_TCP{TCP: &flow.TCP{DestinationPort: 8443}}}
	if got := destPort(tcpL4); got != 8443 {
		t.Fatalf("destPort(TCP) = %d, want 8443", got)
	}
	udpL4 := &flow.Layer4{Protocol: &flow.Layer4_UDP{UDP: &flow.UDP{DestinationPort: 53}}}
	if got := destPort(udpL4); got != 53 {
		t.Fatalf("destPort(UDP) = %d, want 53", got)
	}

	if got := httpHeaders(&flow.HTTP{}); got != nil {
		t.Fatalf("httpHeaders(empty) = %v, want nil", got)
	}
	hdrs := httpHeaders(&flow.HTTP{
		Headers: []*flow.HTTPHeader{
			{Key: "TraceParent", Value: testTraceParent},
			{Key: "", Value: "ignored"},
			{Key: "X-Custom", Value: "val"},
		},
	})
	if len(hdrs) != 2 {
		t.Fatalf("len(hdrs) = %d, want 2", len(hdrs))
	}
	if hdrs["traceparent"] != testTraceParent || hdrs["x-custom"] != "val" {
		t.Fatalf("unexpected normalized headers: %v", hdrs)
	}
}

func TestFlowTimeFallbacksAndNoDestinationSkippedP64(t *testing.T) {
	fixed := time.Date(2026, 7, 15, 8, 30, 0, 0, time.UTC)
	fl := &flow.Flow{Verdict: flow.Verdict_DROPPED}

	if got := flowTime(fl, func() time.Time { return fixed }); !got.Equal(fixed) {
		t.Fatalf("flowTime with injected clock = %v, want %v", got, fixed)
	}
	if got := flowTime(fl, nil); got.IsZero() {
		t.Fatal("flowTime with nil clock must fall back to non-zero time.Now()")
	}
	if _, ok := flowToRecord(fl, func() time.Time { return fixed }); ok {
		t.Fatal("dropped flow with neither DestinationNames nor IP.Destination must be skipped")
	}
}

func TestSourceDescriptorAndOpenOptionsP64(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || d.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if err := s.Gather(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "not opened") {
		t.Fatalf("Gather before Open = %v, want not-opened error", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close before Open = %v, want nil", err)
	}

	// allow_insecure_remote=true permits plaintext to a remote relay.
	sRemote := New()
	if err := sRemote.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"relay_addr":            "hubble-relay.example.internal:4245",
			"allow_insecure_remote": "true",
		},
	}); err != nil {
		t.Fatalf("Open with allow_insecure_remote=true failed: %v", err)
	}
	_ = sRemote.Close(context.Background())

	// insecure_skip_verify=true implies TLS and accepts remote relay.
	sSkip := New()
	if err := sSkip.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"relay_addr":           "hubble-relay.example.internal:4245",
			"insecure_skip_verify": "true",
		},
	}); err != nil {
		t.Fatalf("Open with insecure_skip_verify=true failed: %v", err)
	}
	_ = sSkip.Close(context.Background())

	// Nonexistent CA file fails TLS build.
	sBadCA := New()
	if err := sBadCA.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"relay_addr": "localhost:4245",
			"tls":        "true",
			"ca_file":    "/nonexistent/p64-ca.pem",
		},
	}); err == nil {
		_ = sBadCA.Close(context.Background())
		t.Fatal("expected error for nonexistent ca_file")
	}
}

func TestRelayIsLocalEdgeCasesP64(t *testing.T) {
	cases := map[string]bool{
		"unix:/tmp/hubble.sock": true,
		"localhost":             true,
		"127.0.0.1":             true,
		"::1":                   true,
		"":                      false,
		"relay.internal":        false,
	}
	for addr, want := range cases {
		if got := relayIsLocal(addr); got != want {
			t.Errorf("relayIsLocal(%q) = %v, want %v", addr, got, want)
		}
	}
}
