// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

type srcCovServerStream struct {
	grpc.ServerStream
	ctx     context.Context
	sent    []*pb.Observation
	sendErr error
}

func (s *srcCovServerStream) Context() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

func (s *srcCovServerStream) Send(obs *pb.Observation) error {
	if s.sendErr != nil {
		return s.sendErr
	}
	s.sent = append(s.sent, obs)
	return nil
}

type srcCovClientStream struct {
	grpc.ClientStream
	msgs    []*pb.Observation
	idx     int
	recvErr error
}

func (s *srcCovClientStream) Recv() (*pb.Observation, error) {
	if s.idx < len(s.msgs) {
		m := s.msgs[s.idx]
		s.idx++
		return m, nil
	}
	if s.recvErr != nil {
		return nil, s.recvErr
	}
	return nil, io.EOF
}

type srcCovConnector struct {
	desc      sdk.Descriptor
	openErr   error
	gatherFn  func(context.Context, sdk.Sink) error
	closeErr  error
	openedCfg sdk.Config
}

func (c *srcCovConnector) Descriptor() sdk.Descriptor { return c.desc }

func (c *srcCovConnector) Open(_ context.Context, cfg sdk.Config) error {
	c.openedCfg = cfg
	return c.openErr
}

func (c *srcCovConnector) Gather(ctx context.Context, sink sdk.Sink) error {
	if c.gatherFn != nil {
		return c.gatherFn(ctx, sink)
	}
	return nil
}

func (c *srcCovConnector) Close(_ context.Context) error { return c.closeErr }

type srcCovServiceClient struct {
	openErr         error
	gatherStream    grpc.ServerStreamingClient[pb.Observation]
	gatherErr       error
	gatherInvStream grpc.ServerStreamingClient[pb.Observation]
	gatherInvErr    error
	closeErr        error
}

func (c *srcCovServiceClient) Describe(_ context.Context, _ *pb.Empty, _ ...grpc.CallOption) (*pb.DescribeResponse, error) {
	return &pb.DescribeResponse{}, nil
}

func (c *srcCovServiceClient) Open(_ context.Context, _ *pb.OpenRequest, _ ...grpc.CallOption) (*pb.Empty, error) {
	if c.openErr != nil {
		return nil, c.openErr
	}
	return &pb.Empty{}, nil
}

func (c *srcCovServiceClient) Gather(_ context.Context, _ *pb.Empty, _ ...grpc.CallOption) (grpc.ServerStreamingClient[pb.Observation], error) {
	if c.gatherErr != nil {
		return nil, c.gatherErr
	}
	return c.gatherStream, nil
}

func (c *srcCovServiceClient) GatherInventory(_ context.Context, _ *pb.GatherInventoryRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[pb.Observation], error) {
	if c.gatherInvErr != nil {
		return nil, c.gatherInvErr
	}
	return c.gatherInvStream, nil
}

func (c *srcCovServiceClient) Close(_ context.Context, _ *pb.Empty, _ ...grpc.CallOption) (*pb.Empty, error) {
	if c.closeErr != nil {
		return nil, c.closeErr
	}
	return &pb.Empty{}, nil
}

type srcCovSink struct {
	got     []model.Observation
	emitErr error
}

func (s *srcCovSink) Emit(_ context.Context, obs model.Observation) error {
	if s.emitErr != nil {
		return s.emitErr
	}
	s.got = append(s.got, obs)
	return nil
}

func TestInventoryStreamErrorTableCoverage(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantNil  bool
		wantCode codes.Code
	}{
		{
			name:    "nil error stays nil",
			err:     nil,
			wantNil: true,
		},
		{
			name:     "context canceled maps to Canceled",
			err:      fmt.Errorf("wrapped: %w", context.Canceled),
			wantCode: codes.Canceled,
		},
		{
			name:     "context deadline maps to DeadlineExceeded",
			err:      fmt.Errorf("wrapped: %w", context.DeadlineExceeded),
			wantCode: codes.DeadlineExceeded,
		},
		{
			name:     "plain error maps to Internal without leaking detail",
			err:      errors.New("raw backend secret detail"),
			wantCode: codes.Internal,
		},
		{
			name:     "grpc Unknown maps to Internal",
			err:      status.Error(codes.Unknown, "raw backend secret detail"),
			wantCode: codes.Internal,
		},
		{
			name:     "grpc Unavailable preserves code with bounded message",
			err:      status.Error(codes.Unavailable, "raw backend secret detail"),
			wantCode: codes.Unavailable,
		},
		{
			name:     "grpc PermissionDenied preserves code with bounded message",
			err:      status.Error(codes.PermissionDenied, "raw backend secret detail"),
			wantCode: codes.PermissionDenied,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inventoryStreamError(tc.err)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("inventoryStreamError(nil) = %v, want nil", got)
				}
				return
			}
			if status.Code(got) != tc.wantCode {
				t.Fatalf("code = %v, want %v (err=%v)", status.Code(got), tc.wantCode, got)
			}
			if strings.Contains(got.Error(), "raw backend secret detail") {
				t.Fatalf("bounded error leaked backend detail: %v", got)
			}
		})
	}
}

func TestStreamSinkEmitTableCoverage(t *testing.T) {
	edge := model.EdgeObservation{
		OriginKind:   "agent",
		OriginRef:    "a1",
		ResourceKind: "s3.bucket",
		ResourceRef:  "bucket-1",
		Mode:         model.ModeRead,
		Source:       model.SignalCloudTrail,
		Confidence:   model.ConfidenceAttributed,
	}
	var nilMember *model.InventoryCollectionMember
	var nilStart *model.InventoryCollectionStart

	cases := []struct {
		name       string
		legacy     bool
		closed     bool
		presetFail error
		sendErr    error
		obs        model.Observation
		wantSent   int
		wantErr    bool
		wantCode   codes.Code
		wantRetain bool
	}{
		{
			name:     "legacy drops InventoryCollectionStart value",
			legacy:   true,
			obs:      model.InventoryCollectionStart{},
			wantSent: 0,
		},
		{
			name:     "legacy drops InventoryCollectionStart pointer",
			legacy:   true,
			obs:      &model.InventoryCollectionStart{},
			wantSent: 0,
		},
		{
			name:     "legacy drops InventoryCollectionReport value",
			legacy:   true,
			obs:      model.InventoryCollectionReport{},
			wantSent: 0,
		},
		{
			name:     "legacy drops InventoryCollectionReport pointer",
			legacy:   true,
			obs:      &model.InventoryCollectionReport{},
			wantSent: 0,
		},
		{
			name:     "legacy unwraps InventoryCollectionMember value to edge",
			legacy:   true,
			obs:      model.InventoryCollectionMember{Edge: edge},
			wantSent: 1,
		},
		{
			name:     "legacy unwraps InventoryCollectionMember pointer to edge",
			legacy:   true,
			obs:      &model.InventoryCollectionMember{Edge: edge},
			wantSent: 1,
		},
		{
			name:    "legacy rejects nil InventoryCollectionMember pointer",
			legacy:  true,
			obs:     nilMember,
			wantErr: true,
		},
		{
			name:     "negotiated rejects emit on closed stream",
			legacy:   false,
			closed:   true,
			obs:      edge,
			wantErr:  true,
			wantCode: codes.FailedPrecondition,
		},
		{
			name:       "negotiated returns retained failure immediately",
			legacy:     false,
			presetFail: status.Error(codes.Unavailable, "retained"),
			obs:        edge,
			wantErr:    true,
			wantCode:   codes.Unavailable,
		},
		{
			name:       "negotiated records InvalidArgument on codec refusal",
			legacy:     false,
			obs:        nilStart,
			wantErr:    true,
			wantRetain: true,
		},
		{
			name:       "negotiated records bounded failure on send error",
			legacy:     false,
			sendErr:    errors.New("transport reset"),
			obs:        edge,
			wantErr:    true,
			wantRetain: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stream := &srcCovServerStream{sendErr: tc.sendErr}
			sink := &streamSink{
				stream:  stream,
				legacy:  tc.legacy,
				closed:  tc.closed,
				failure: tc.presetFail,
			}
			err := sink.Emit(context.Background(), tc.obs)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.wantCode != codes.OK && status.Code(err) != tc.wantCode {
					t.Fatalf("code = %v, want %v", status.Code(err), tc.wantCode)
				}
				if tc.wantRetain && sink.failure == nil {
					t.Fatal("expected sink.failure to be retained")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if len(stream.sent) != tc.wantSent {
				t.Fatalf("sent = %d, want %d", len(stream.sent), tc.wantSent)
			}
		})
	}
}

func TestSourceServerAndClientCoverage(t *testing.T) {
	sentinel := errors.New("connector fault")

	t.Run("server Describe Open Close and GatherInventory capability check", func(t *testing.T) {
		srv := &sourceServer{impl: &srcCovConnector{
			desc:     sdk.Descriptor{Name: "acme.source", Type: sdk.TypeSource},
			openErr:  sentinel,
			closeErr: sentinel,
		}}
		descResp, err := srv.Describe(context.Background(), &pb.Empty{})
		if err != nil {
			t.Fatalf("Describe unexpected err: %v", err)
		}
		if descResp.GetDescriptor_().GetName() != "acme.source" {
			t.Fatalf("Describe name = %q, want %q", descResp.GetDescriptor_().GetName(), "acme.source")
		}
		if _, err := srv.Open(context.Background(), &pb.OpenRequest{}); !errors.Is(err, sentinel) {
			t.Fatalf("Open err = %v, want %v", err, sentinel)
		}
		if _, err := srv.Close(context.Background(), &pb.Empty{}); !errors.Is(err, sentinel) {
			t.Fatalf("Close err = %v, want %v", err, sentinel)
		}
		if err := srv.GatherInventory(&pb.GatherInventoryRequest{Capability: "inventory-coverage-v99"}, &srcCovServerStream{}); err == nil {
			t.Fatal("expected unsupported capability error")
		}
	})

	t.Run("server GatherInventory canceled context overrides gather return", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		srv := &sourceServer{impl: &srcCovConnector{
			gatherFn: func(_ context.Context, _ sdk.Sink) error { return nil },
		}}
		err := srv.GatherInventory(
			&pb.GatherInventoryRequest{Capability: model.InventoryCoverageCapability},
			&srcCovServerStream{ctx: ctx},
		)
		if status.Code(err) != codes.Canceled {
			t.Fatalf("code = %v, want Canceled (err=%v)", status.Code(err), err)
		}
	})

	clientCases := []struct {
		name      string
		coverage  bool
		msgs      []*pb.Observation
		streamErr error
		recvErr   error
		sinkErr   error
		wantGot   int
		wantErr   string
	}{
		{
			name:     "legacy stream delivers edge observation",
			coverage: false,
			msgs: []*pb.Observation{
				{Payload: &pb.Observation_Edge{Edge: &pb.EdgeObservation{OriginRef: "a1", ResourceRef: "r1"}}},
			},
			wantGot: 1,
		},
		{
			name:     "legacy stream rejects unnegotiated CollectionStart",
			coverage: false,
			msgs: []*pb.Observation{
				{Payload: &pb.Observation_CollectionStart{CollectionStart: &pb.InventoryCollectionStart{}}},
			},
			wantErr: "unnegotiated inventory frame",
		},
		{
			name:     "legacy stream rejects unnegotiated CollectionMember",
			coverage: false,
			msgs: []*pb.Observation{
				{Payload: &pb.Observation_CollectionMember{CollectionMember: &pb.InventoryCollectionMember{}}},
			},
			wantErr: "unnegotiated inventory frame",
		},
		{
			name:     "legacy stream rejects unnegotiated CollectionReport",
			coverage: false,
			msgs: []*pb.Observation{
				{Payload: &pb.Observation_CollectionReport{CollectionReport: &pb.InventoryCollectionReport{}}},
			},
			wantErr: "unnegotiated inventory frame",
		},
		{
			name:     "negotiated stream accepts CollectionReport",
			coverage: true,
			msgs: []*pb.Observation{
				{Payload: &pb.Observation_CollectionReport{CollectionReport: &pb.InventoryCollectionReport{State: "complete"}}},
			},
			wantGot: 1,
		},
		{
			name:      "stream open error propagates",
			coverage:  true,
			streamErr: sentinel,
			wantErr:   sentinel.Error(),
		},
		{
			name:     "stream recv error propagates",
			coverage: false,
			recvErr:  sentinel,
			wantErr:  sentinel.Error(),
		},
		{
			name:     "empty observation payload fails decode",
			coverage: true,
			msgs:     []*pb.Observation{{}},
			wantErr:  "payload",
		},
		{
			name:     "sink emit error propagates",
			coverage: false,
			msgs: []*pb.Observation{
				{Payload: &pb.Observation_Edge{Edge: &pb.EdgeObservation{OriginRef: "a1"}}},
			},
			sinkErr: sentinel,
			wantErr: sentinel.Error(),
		},
	}

	for _, tc := range clientCases {
		t.Run("client/"+tc.name, func(t *testing.T) {
			stream := &srcCovClientStream{msgs: tc.msgs, recvErr: tc.recvErr}
			svc := &srcCovServiceClient{
				gatherStream:    stream,
				gatherErr:       tc.streamErr,
				gatherInvStream: stream,
				gatherInvErr:    tc.streamErr,
			}
			cli := &sourceClient{
				client:   svc,
				desc:     sdk.Descriptor{Name: "acme.src"},
				coverage: tc.coverage,
			}
			if cli.Descriptor().Name != "acme.src" {
				t.Fatalf("Descriptor().Name = %q, want %q", cli.Descriptor().Name, "acme.src")
			}
			sink := &srcCovSink{emitErr: tc.sinkErr}
			err := cli.Gather(context.Background(), sink)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
					t.Fatalf("Gather err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Gather unexpected err: %v", err)
			}
			if len(sink.got) != tc.wantGot {
				t.Fatalf("sink.got = %d, want %d", len(sink.got), tc.wantGot)
			}
		})
	}

	t.Run("client Open and Close propagate errors", func(t *testing.T) {
		cli := &sourceClient{
			client: &srcCovServiceClient{openErr: sentinel, closeErr: sentinel},
		}
		if err := cli.Open(context.Background(), sdk.Config{}); !errors.Is(err, sentinel) {
			t.Fatalf("Open err = %v, want %v", err, sentinel)
		}
		if err := cli.Close(context.Background()); !errors.Is(err, sentinel) {
			t.Fatalf("Close err = %v, want %v", err, sentinel)
		}
	})
}
