// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/olivaresai/olivares/sdk/model"
	"github.com/olivaresai/olivares/sdk/plugin"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

type fakeIngestPushStream struct {
	grpc.ClientStream
	sent         []*pb.IngestEnvelope
	sendErr      error
	closeSummary *pb.IngestSummary
	closeErr     error
	closeCalls   int
	closed       chan struct{}
}

// newFakeIngestPushStream returns f as a core that answers once the stream is half-closed.
func newFakeIngestPushStream(f fakeIngestPushStream) *fakeIngestPushStream {
	f.closed = make(chan struct{})
	return &f
}

func (f *fakeIngestPushStream) Send(env *pb.IngestEnvelope) error {
	if f.sendErr != nil {
		return f.sendErr
	}
	f.sent = append(f.sent, env)
	return nil
}

func (f *fakeIngestPushStream) CloseSend() error {
	f.closeCalls++
	close(f.closed)
	return nil
}

func (f *fakeIngestPushStream) RecvMsg(m any) error {
	<-f.closed
	if f.closeErr != nil {
		return f.closeErr
	}
	m.(*pb.IngestSummary).Accepted = uint64(len(f.sent))
	if f.closeSummary != nil {
		m.(*pb.IngestSummary).Accepted = f.closeSummary.GetAccepted()
	}
	return nil
}

func (f *fakeIngestPushStream) Trailer() metadata.MD { return nil }

func (f *fakeIngestPushStream) CloseAndRecv() (*pb.IngestSummary, error) {
	_ = f.CloseSend()
	m := new(pb.IngestSummary)
	return m, f.RecvMsg(m)
}

type fakeIngestClient struct {
	pushCalls  int
	pushStream pb.IngestService_PushClient
	pushErr    error
}

func (c *fakeIngestClient) Push(
	_ context.Context,
	_ ...grpc.CallOption,
) (grpc.ClientStreamingClient[pb.IngestEnvelope, pb.IngestSummary], error) {
	c.pushCalls++
	if c.pushErr != nil {
		return nil, c.pushErr
	}
	return c.pushStream, nil
}

func TestIngestObservationPBRoundTripCoverage(t *testing.T) {
	when := time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC)

	cases := []struct {
		name     string
		obs      model.Observation
		wantType model.ObservationType
	}{
		{
			name: "edge observation",
			obs: model.EdgeObservation{
				OriginKind:   "agent",
				OriginRef:    "agent-1",
				ResourceKind: "postgres.table",
				ResourceRef:  "public.orders",
				Mode:         model.ModeRead,
				Source:       model.SignalPGAudit,
				Confidence:   model.ConfidenceAttributed,
				ToolRef:      "sql_query",
				ObservedAt:   when,
			},
			wantType: model.ObsEdge,
		},
		{
			name: "cost sample",
			obs: model.CostSample{
				ProviderRef:  "anthropic",
				ModelRef:     "claude-sonnet",
				SessionRef:   "sess-1",
				InputTokens:  1200,
				OutputTokens: 300,
				CostMicroUSD: 4500,
				OccurredAt:   when,
				Gateway:      model.GatewayDirect,
				Provenance:   model.ProvenanceEstimated,
			},
			wantType: model.ObsCost,
		},
		{
			name: "finding report",
			obs: model.FindingReport{
				Kind:        "guardrail",
				Severity:    model.SeverityHigh,
				SubjectKind: "agent",
				SubjectRef:  "agent-1",
				Title:       "blocked exfiltration attempt",
			},
			wantType: model.ObsFinding,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := plugin.ObservationToPB(tc.obs)
			if err != nil {
				t.Fatalf("ObservationToPB() unexpected error: %v", err)
			}
			got, err := plugin.ObservationFromPB(wire)
			if err != nil {
				t.Fatalf("ObservationFromPB() unexpected error: %v", err)
			}
			if got.ObservationType() != tc.wantType {
				t.Errorf("ObservationType() = %q, want %q", got.ObservationType(), tc.wantType)
			}
		})
	}

	t.Run("ObservationToPB rejects typed nil inventory start", func(t *testing.T) {
		var nilStart *model.InventoryCollectionStart
		if _, err := plugin.ObservationToPB(nilStart); err == nil {
			t.Errorf("ObservationToPB(nil *InventoryCollectionStart) = nil error, want error")
		}
	})

	t.Run("ObservationFromPB rejects nil and empty oneof", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			in   *pb.Observation
		}{
			{"nil observation", nil},
			{"empty oneof", &pb.Observation{}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := plugin.ObservationFromPB(tc.in); err == nil {
					t.Errorf("ObservationFromPB(%s) = nil error, want error", tc.name)
				}
			})
		}
	})
}

func TestIngestSinkEmitAndCloseLifecycleCoverage(t *testing.T) {
	ctx := context.Background()
	sampleEdge := model.EdgeObservation{
		OriginKind:   "agent",
		OriginRef:    "agent-a",
		ResourceKind: "s3.bucket",
		ResourceRef:  "arn:aws:s3:::logs",
		Mode:         model.ModeWrite,
		Source:       model.SignalCloudTrail,
		Confidence:   model.ConfidenceAttributed,
		ObservedAt:   time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
	}

	t.Run("CloseAndRecv without Emit is a no-op", func(t *testing.T) {
		client := &fakeIngestClient{}
		sink := plugin.NewIngestSink(client, "tenant-a", "src-a")
		accepted, err := sink.CloseAndRecv()
		if err != nil {
			t.Fatalf("CloseAndRecv() unexpected error: %v", err)
		}
		if accepted != 0 || client.pushCalls != 0 {
			t.Errorf("accepted=%d pushCalls=%d, want 0/0", accepted, client.pushCalls)
		}
	})

	t.Run("lazy stream reuse and idempotent CloseAndRecv", func(t *testing.T) {
		stream := newFakeIngestPushStream(fakeIngestPushStream{closeSummary: &pb.IngestSummary{Accepted: 2}})
		client := &fakeIngestClient{pushStream: stream}
		sink := plugin.NewIngestSink(client, "tenant-a", "collector-1")

		if err := sink.Emit(ctx, sampleEdge); err != nil {
			t.Fatalf("first Emit() error: %v", err)
		}
		if err := sink.Emit(ctx, sampleEdge); err != nil {
			t.Fatalf("second Emit() error: %v", err)
		}
		if client.pushCalls != 1 {
			t.Errorf("Push() called %d times, want 1", client.pushCalls)
		}
		if len(stream.sent) != 2 {
			t.Fatalf("sent %d envelopes, want 2", len(stream.sent))
		}
		for i, env := range stream.sent {
			if env.GetTenant() != "tenant-a" || env.GetSource() != "collector-1" {
				t.Errorf("envelope[%d] tenant/source = %q/%q, want tenant-a/collector-1", i, env.GetTenant(), env.GetSource())
			}
			if _, err := plugin.ObservationFromPB(env.GetObservation()); err != nil {
				t.Errorf("envelope[%d] invalid observation: %v", i, err)
			}
		}

		accepted, err := sink.CloseAndRecv()
		if err != nil {
			t.Fatalf("CloseAndRecv() error: %v", err)
		}
		if accepted != 2 || stream.closeCalls != 1 {
			t.Errorf("accepted=%d closeCalls=%d, want 2/1", accepted, stream.closeCalls)
		}

		// Second CloseAndRecv is a safe no-op.
		accepted2, err := sink.CloseAndRecv()
		if err != nil || accepted2 != 0 || stream.closeCalls != 1 {
			t.Errorf("second CloseAndRecv() = (%d, %v), closeCalls=%d; want (0, nil), 1", accepted2, err, stream.closeCalls)
		}
	})

	t.Run("error propagation paths", func(t *testing.T) {
		pushErr := errors.New("dial failed")
		sendErr := errors.New("broken pipe")
		closeErr := errors.New("eof before summary")

		cases := []struct {
			name    string
			setup   func() (*plugin.IngestSink, *fakeIngestPushStream)
			run     func(*plugin.IngestSink) error
			wantErr error
		}{
			{
				name: "Push error returned by Emit",
				setup: func() (*plugin.IngestSink, *fakeIngestPushStream) {
					return plugin.NewIngestSink(&fakeIngestClient{pushErr: pushErr}, "t", "s"), nil
				},
				run: func(s *plugin.IngestSink) error {
					return s.Emit(ctx, sampleEdge)
				},
				wantErr: pushErr,
			},
			{
				name: "Encode error stops before Send",
				setup: func() (*plugin.IngestSink, *fakeIngestPushStream) {
					st := newFakeIngestPushStream(fakeIngestPushStream{})
					return plugin.NewIngestSink(&fakeIngestClient{pushStream: st}, "t", "s"), st
				},
				run: func(s *plugin.IngestSink) error {
					var nilStart *model.InventoryCollectionStart
					return s.Emit(ctx, nilStart)
				},
				wantErr: nil,
			},
			{
				name: "Send error returned by Emit",
				setup: func() (*plugin.IngestSink, *fakeIngestPushStream) {
					st := newFakeIngestPushStream(fakeIngestPushStream{sendErr: sendErr})
					return plugin.NewIngestSink(&fakeIngestClient{pushStream: st}, "t", "s"), st
				},
				run: func(s *plugin.IngestSink) error {
					return s.Emit(ctx, sampleEdge)
				},
				wantErr: sendErr,
			},
			{
				name: "CloseAndRecv error returned",
				setup: func() (*plugin.IngestSink, *fakeIngestPushStream) {
					st := newFakeIngestPushStream(fakeIngestPushStream{closeErr: closeErr})
					return plugin.NewIngestSink(&fakeIngestClient{pushStream: st}, "t", "s"), st
				},
				run: func(s *plugin.IngestSink) error {
					if err := s.Emit(ctx, sampleEdge); err != nil {
						return err
					}
					_, err := s.CloseAndRecv()
					return err
				},
				wantErr: closeErr,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				sink, st := tc.setup()
				err := tc.run(sink)
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
					t.Errorf("error = %v, want %v", err, tc.wantErr)
				}
				if tc.name == "Encode error stops before Send" && len(st.sent) != 0 {
					t.Errorf("Send called %d times on encode error, want 0", len(st.sent))
				}
			})
		}
	})
}
