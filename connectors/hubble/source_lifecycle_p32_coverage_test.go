// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package hubble

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	flow "github.com/cilium/cilium/api/v1/flow"
	observer "github.com/cilium/cilium/api/v1/observer"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p32FakeFlowsStream struct {
	grpc.ServerStreamingClient[observer.GetFlowsResponse]
	responses []*observer.GetFlowsResponse
	finalErr  error
	idx       int
}

func (f *p32FakeFlowsStream) Recv() (*observer.GetFlowsResponse, error) {
	if f.idx < len(f.responses) {
		r := f.responses[f.idx]
		f.idx++
		return r, nil
	}
	if f.finalErr != nil {
		return nil, f.finalErr
	}
	return nil, io.EOF
}

type p32FakeObserverClient struct {
	observer.ObserverClient
	stream  grpc.ServerStreamingClient[observer.GetFlowsResponse]
	callErr error
	lastReq *observer.GetFlowsRequest
}

func (c *p32FakeObserverClient) GetFlows(_ context.Context, in *observer.GetFlowsRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[observer.GetFlowsResponse], error) {
	c.lastReq = in
	if c.callErr != nil {
		return nil, c.callErr
	}
	return c.stream, nil
}

type p32Sink struct {
	all   []model.Observation
	errAt int
	err   error
}

func (s *p32Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil && len(s.all) == s.errAt {
		return s.err
	}
	s.all = append(s.all, obs)
	return nil
}

func TestDescriptorAndClockP32(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name {
		t.Fatalf("Descriptor.Name = %q, want %q", d.Name, Name)
	}
	if d.Version == "" || d.APIVersion != sdk.APIVersion || d.Type != sdk.TypeSource {
		t.Fatalf("Descriptor metadata invalid: %+v", d)
	}
	if len(d.ConfigFields) != 7 {
		t.Fatalf("Descriptor.ConfigFields len = %d, want 7", len(d.ConfigFields))
	}

	sZero := &Source{}
	before := time.Now().Add(-time.Second)
	got := sZero.clock()
	after := time.Now().Add(time.Second)
	if got.Before(before) || got.After(after) {
		t.Fatalf("zero-value clock %v outside [%v, %v]", got, before, after)
	}

	fixed := time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)
	sZero.now = func() time.Time { return fixed }
	if !sZero.clock().Equal(fixed) {
		t.Fatalf("injected clock = %v, want %v", sZero.clock(), fixed)
	}
}

func TestOpenVariantsAndCloseIdempotencyP32(t *testing.T) {
	// Close before Open is a no-op.
	s0 := New()
	if err := s0.Close(context.Background()); err != nil {
		t.Fatalf("Close before Open: %v", err)
	}

	cases := []struct {
		name     string
		settings map[string]string
		wantErr  bool
		wantAddr string
	}{
		{
			name:     "default relay addr localhost",
			settings: map[string]string{},
			wantAddr: defaultRelayAddr,
		},
		{
			name:     "unix socket plaintext accepted",
			settings: map[string]string{"relay_addr": "unix:///var/run/cilium/hubble.sock"},
			wantAddr: "unix:///var/run/cilium/hubble.sock",
		},
		{
			name:     "remote plaintext with explicit allow_insecure_remote",
			settings: map[string]string{"relay_addr": "hubble-relay.kube-system:4245", "allow_insecure_remote": "true"},
			wantAddr: "hubble-relay.kube-system:4245",
		},
		{
			name:     "remote with insecure_skip_verify implies TLS",
			settings: map[string]string{"relay_addr": "hubble-relay.kube-system:4245", "insecure_skip_verify": "true"},
			wantAddr: "hubble-relay.kube-system:4245",
		},
		{
			name:     "invalid ca_file fails TLS build",
			settings: map[string]string{"relay_addr": "localhost:4245", "tls": "true", "ca_file": filepath.Join(t.TempDir(), "missing-ca.pem")},
			wantErr:  true,
		},
	}

	for _, tc := range cases {
		s := &Source{}
		err := s.Open(context.Background(), sdk.Config{Settings: tc.settings})
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr=%v", tc.name, err, tc.wantErr)
			continue
		}
		if tc.wantErr {
			continue
		}
		if s.relayAddr != tc.wantAddr {
			t.Errorf("%s: relayAddr = %q, want %q", tc.name, s.relayAddr, tc.wantAddr)
		}
		if s.client == nil || s.conn == nil {
			t.Errorf("%s: expected non-nil client and conn after Open", tc.name)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("%s: first Close: %v", tc.name, err)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("%s: second Close: %v", tc.name, err)
		}
	}
}

func TestGatherStreamingSuccessAndFilteringP32(t *testing.T) {
	fixed := time.Date(2026, 8, 2, 10, 30, 0, 0, time.UTC)
	fwdFlow := &flow.Flow{
		Verdict:          flow.Verdict_FORWARDED,
		Time:             timestamppb.New(fixed),
		Source:           &flow.Endpoint{Namespace: "prod", PodName: "worker-1"},
		DestinationNames: []string{"api.openai.com"},
		L4:               &flow.Layer4{Protocol: &flow.Layer4_TCP{TCP: &flow.TCP{DestinationPort: 443}}},
		L7:               &flow.Layer7{Record: &flow.Layer7_Http{Http: &flow.HTTP{Method: "GET"}}},
	}
	dropFlow := &flow.Flow{
		Verdict:          flow.Verdict_DROPPED,
		Time:             timestamppb.New(fixed),
		Source:           &flow.Endpoint{Namespace: "prod", PodName: "worker-1"},
		DestinationNames: []string{"blocked.example.com"},
		L4:               &flow.Layer4{Protocol: &flow.Layer4_TCP{TCP: &flow.TCP{DestinationPort: 443}}},
	}
	errFlow := &flow.Flow{
		Verdict:          flow.Verdict_ERROR,
		DestinationNames: []string{"ignored.example.com"},
	}

	fakeStream := &p32FakeFlowsStream{
		responses: []*observer.GetFlowsResponse{
			{}, // nil Flow -> skipped
			{ResponseTypes: &observer.GetFlowsResponse_Flow{Flow: errFlow}},
			{ResponseTypes: &observer.GetFlowsResponse_Flow{Flow: fwdFlow}},
			{ResponseTypes: &observer.GetFlowsResponse_Flow{Flow: dropFlow}},
		},
	}
	fakeClient := &p32FakeObserverClient{stream: fakeStream}

	s := New()
	s.now = func() time.Time { return fixed }
	s.client = fakeClient

	sink := &p32Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if fakeClient.lastReq == nil || !fakeClient.lastReq.Follow {
		t.Fatalf("expected GetFlowsRequest with Follow=true, got %+v", fakeClient.lastReq)
	}
	if len(sink.all) != 2 {
		t.Fatalf("got %d observations, want 2: %+v", len(sink.all), sink.all)
	}
	if _, ok := sink.all[0].(model.EdgeObservation); !ok {
		t.Errorf("obs[0] = %T, want EdgeObservation", sink.all[0])
	}
	if _, ok := sink.all[1].(model.FindingReport); !ok {
		t.Errorf("obs[1] = %T, want FindingReport", sink.all[1])
	}
}

func TestGatherErrorPathsP32(t *testing.T) {
	// 1. Unopened connector returns error.
	if err := New().Gather(context.Background(), &p32Sink{}); err == nil {
		t.Fatal("Gather on unopened Source should error")
	}

	// 2. GetFlows error (non-canceled) wraps error.
	wantCallErr := errors.New("unavailable")
	sCall := New()
	sCall.client = &p32FakeObserverClient{callErr: wantCallErr}
	if err := sCall.Gather(context.Background(), &p32Sink{}); !errors.Is(err, wantCallErr) {
		t.Fatalf("Gather GetFlows err = %v, want %v", err, wantCallErr)
	}

	// 3. GetFlows error with canceled ctx returns ctx.Err().
	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sCall.Gather(ctxCancel, &p32Sink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather GetFlows canceled = %v, want context.Canceled", err)
	}

	// 4. Recv error (non-canceled) wraps error.
	wantRecvErr := errors.New("stream broken")
	sRecv := New()
	sRecv.client = &p32FakeObserverClient{stream: &p32FakeFlowsStream{finalErr: wantRecvErr}}
	if err := sRecv.Gather(context.Background(), &p32Sink{}); !errors.Is(err, wantRecvErr) {
		t.Fatalf("Gather Recv err = %v, want %v", err, wantRecvErr)
	}

	// 5. Recv error with canceled ctx returns ctx.Err().
	if err := sRecv.Gather(ctxCancel, &p32Sink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather Recv canceled = %v, want context.Canceled", err)
	}

	// 6. Sink emit error propagates.
	wantSinkErr := errors.New("sink full")
	fixed := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)
	sSink := New()
	sSink.client = &p32FakeObserverClient{
		stream: &p32FakeFlowsStream{
			responses: []*observer.GetFlowsResponse{
				{
					ResponseTypes: &observer.GetFlowsResponse_Flow{
						Flow: &flow.Flow{
							Verdict:          flow.Verdict_DROPPED,
							Time:             timestamppb.New(fixed),
							Source:           &flow.Endpoint{Namespace: "ns", PodName: "p"},
							DestinationNames: []string{"evil.example.com"},
						},
					},
				},
			},
		},
	}
	if err := sSink.Gather(context.Background(), &p32Sink{errAt: 0, err: wantSinkErr}); !errors.Is(err, wantSinkErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantSinkErr)
	}
}
