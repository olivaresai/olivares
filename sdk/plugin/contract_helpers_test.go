// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/sdk/model"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

func TestHandshakeAndPluginMaps(t *testing.T) {
	if ProtocolVersion != 2 {
		t.Fatalf("ProtocolVersion = %d, want 2", ProtocolVersion)
	}
	if Handshake.ProtocolVersion != ProtocolVersion {
		t.Fatalf("Handshake.ProtocolVersion = %d, want %d", Handshake.ProtocolVersion, ProtocolVersion)
	}
	if Handshake.MagicCookieKey != magicCookieKey || Handshake.MagicCookieValue != magicCookieValue {
		t.Fatalf("Handshake magic cookie mismatch: %+v", Handshake)
	}

	if SourcePluginName != "source" || OutputPluginName != "output" ||
		ContentSourcePluginName != "content_source" || ModulePluginName != "module" {
		t.Fatalf("unexpected plugin dispense keys: %q %q %q %q",
			SourcePluginName, OutputPluginName, ContentSourcePluginName, ModulePluginName)
	}

	srcMap := SourcePluginMap()
	if len(srcMap) != 1 {
		t.Fatalf("SourcePluginMap len = %d, want 1", len(srcMap))
	}
	if sp, ok := srcMap[SourcePluginName].(*SourcePlugin); !ok || sp.Impl != nil {
		t.Fatalf("SourcePluginMap entry invalid: %#v", srcMap[SourcePluginName])
	}

	outMap := OutputPluginMap()
	if len(outMap) != 1 {
		t.Fatalf("OutputPluginMap len = %d, want 1", len(outMap))
	}
	if op, ok := outMap[OutputPluginName].(*OutputPlugin); !ok || op.Impl != nil {
		t.Fatalf("OutputPluginMap entry invalid: %#v", outMap[OutputPluginName])
	}

	csMap := ContentSourcePluginMap()
	if len(csMap) != 1 {
		t.Fatalf("ContentSourcePluginMap len = %d, want 1", len(csMap))
	}
	if cp, ok := csMap[ContentSourcePluginName].(*ContentSourcePlugin); !ok || cp.Impl != nil {
		t.Fatalf("ContentSourcePluginMap entry invalid: %#v", csMap[ContentSourcePluginName])
	}
}

func TestInventoryStreamError(t *testing.T) {
	if got := inventoryStreamError(nil); got != nil {
		t.Fatalf("inventoryStreamError(nil) = %v, want nil", got)
	}

	cases := []struct {
		name     string
		in       error
		wantCode codes.Code
	}{
		{"canceled", context.Canceled, codes.Canceled},
		{"deadline", context.DeadlineExceeded, codes.DeadlineExceeded},
		{"plain error", errors.New("raw provider body with secret"), codes.Internal},
		{"unknown status", status.Error(codes.Unknown, "raw backend detail"), codes.Internal},
		{"permission denied", status.Error(codes.PermissionDenied, "secret detail"), codes.PermissionDenied},
		{"invalid argument", status.Error(codes.InvalidArgument, "bad input detail"), codes.InvalidArgument},
		{"unavailable", status.Error(codes.Unavailable, "upstream down"), codes.Unavailable},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inventoryStreamError(tc.in)
			st, ok := status.FromError(got)
			if !ok {
				t.Fatalf("expected gRPC status error, got %v", got)
			}
			if st.Code() != tc.wantCode {
				t.Errorf("code = %v, want %v", st.Code(), tc.wantCode)
			}
			if st.Message() != "plugin: inventory stream failed" {
				t.Errorf("message = %q, want bounded message", st.Message())
			}
			if strings.Contains(st.Message(), "secret") || strings.Contains(st.Message(), "raw") {
				t.Errorf("message leaked underlying detail: %q", st.Message())
			}
		})
	}
}

// fakeIngestPushStream is a core that answers once the stream is half-closed.
type fakeIngestPushStream struct {
	grpc.ClientStream
	sent      []*pb.IngestEnvelope
	sendErr   error
	closeResp *pb.IngestSummary
	closeErr  error
	closed    chan struct{}
}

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
	close(f.closed)
	return nil
}

func (f *fakeIngestPushStream) RecvMsg(m any) error {
	<-f.closed
	if f.closeErr != nil {
		return f.closeErr
	}
	m.(*pb.IngestSummary).Accepted = f.closeResp.GetAccepted()
	return nil
}

func (f *fakeIngestPushStream) Trailer() metadata.MD { return nil }

func (f *fakeIngestPushStream) CloseAndRecv() (*pb.IngestSummary, error) {
	_ = f.CloseSend()
	m := new(pb.IngestSummary)
	return m, f.RecvMsg(m)
}

type fakeIngestClient struct {
	pushCalls int
	stream    pb.IngestService_PushClient
	pushErr   error
}

func (f *fakeIngestClient) Push(_ context.Context, _ ...grpc.CallOption) (pb.IngestService_PushClient, error) {
	f.pushCalls++
	if f.pushErr != nil {
		return nil, f.pushErr
	}
	return f.stream, nil
}

func TestIngestSinkLifecycleAndErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("close without emit is noop", func(t *testing.T) {
		client := &fakeIngestClient{}
		sink := NewIngestSink(client, "tenant-1", "src-1")
		accepted, err := sink.CloseAndRecv()
		if err != nil || accepted != 0 || client.pushCalls != 0 {
			t.Fatalf("CloseAndRecv() = (%d, %v), pushCalls=%d; want (0, nil), 0", accepted, err, client.pushCalls)
		}
	})

	t.Run("lazy stream reuse and close summary", func(t *testing.T) {
		st := newFakeIngestPushStream(fakeIngestPushStream{closeResp: &pb.IngestSummary{Accepted: 2}})
		client := &fakeIngestClient{stream: st}
		sink := NewIngestSink(client, "tenant-1", "collector-a")

		if err := sink.Emit(ctx, model.EdgeObservation{ResourceRef: "public.t", Mode: model.ModeRead}); err != nil {
			t.Fatalf("first Emit: %v", err)
		}
		if err := sink.Emit(ctx, model.MetricSample{Name: "m", Value: 3}); err != nil {
			t.Fatalf("second Emit: %v", err)
		}
		if client.pushCalls != 1 {
			t.Fatalf("Push called %d times, want 1 (stream must be reused)", client.pushCalls)
		}
		if len(st.sent) != 2 {
			t.Fatalf("sent %d envelopes, want 2", len(st.sent))
		}
		for i, env := range st.sent {
			if env.GetTenant() != "tenant-1" || env.GetSource() != "collector-a" || env.GetObservation() == nil {
				t.Fatalf("envelope[%d] = %+v, missing tenant/source/observation", i, env)
			}
		}

		accepted, err := sink.CloseAndRecv()
		if err != nil || accepted != 2 {
			t.Fatalf("CloseAndRecv() = (%d, %v), want (2, nil)", accepted, err)
		}
		// Second close after reset is a no-op.
		accepted, err = sink.CloseAndRecv()
		if err != nil || accepted != 0 {
			t.Fatalf("second CloseAndRecv() = (%d, %v), want (0, nil)", accepted, err)
		}
	})

	t.Run("push open error propagates", func(t *testing.T) {
		wantErr := errors.New("dial failed")
		sink := NewIngestSink(&fakeIngestClient{pushErr: wantErr}, "tenant-1", "src-1")
		if err := sink.Emit(ctx, model.MetricSample{Name: "m", Value: 1}); !errors.Is(err, wantErr) {
			t.Fatalf("Emit err = %v, want %v", err, wantErr)
		}
	})

	t.Run("send error propagates", func(t *testing.T) {
		wantErr := errors.New("stream broken")
		st := newFakeIngestPushStream(fakeIngestPushStream{sendErr: wantErr})
		sink := NewIngestSink(&fakeIngestClient{stream: st}, "tenant-1", "src-1")
		if err := sink.Emit(ctx, model.MetricSample{Name: "m", Value: 1}); !errors.Is(err, wantErr) {
			t.Fatalf("Emit err = %v, want %v", err, wantErr)
		}
	})

	t.Run("close error propagates", func(t *testing.T) {
		wantErr := errors.New("flush failed")
		st := newFakeIngestPushStream(fakeIngestPushStream{closeErr: wantErr})
		sink := NewIngestSink(&fakeIngestClient{stream: st}, "tenant-1", "src-1")
		if err := sink.Emit(ctx, model.MetricSample{Name: "m", Value: 1}); err != nil {
			t.Fatalf("Emit: %v", err)
		}
		if _, err := sink.CloseAndRecv(); !errors.Is(err, wantErr) {
			t.Fatalf("CloseAndRecv err = %v, want %v", err, wantErr)
		}
	})
}
