// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/metrics"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
	olv1 "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

type fakeServerStream struct {
	grpc.ServerStream
	ctx    context.Context
	header metadata.MD
}

func (f *fakeServerStream) Context() context.Context { return f.ctx }
func (f *fakeServerStream) SetHeader(md metadata.MD) error {
	f.header = metadata.Join(f.header, md)
	return nil
}
func (f *fakeServerStream) RecvMsg(any) error { return nil }

func TestGRPCRecovererUnaryAndStream(t *testing.T) {
	s := &Server{}

	resp, err := s.grpcRecovererUnaryInterceptor(
		context.Background(),
		nil,
		&grpc.UnaryServerInfo{FullMethod: "/olivares.api.v1.ControlPlane/GetServerInfo"},
		func(context.Context, any) (any, error) {
			panic("boom-unary")
		},
	)
	if resp != nil {
		t.Fatalf("unary panic resp = %v, want nil", resp)
	}
	if status.Code(err) != codes.Internal {
		t.Fatalf("unary panic code = %v (%v), want Internal", status.Code(err), err)
	}

	err = s.grpcRecovererStreamInterceptor(
		nil,
		&fakeServerStream{ctx: context.Background()},
		&grpc.StreamServerInfo{FullMethod: "/olivares.v1.IngestService/Push"},
		func(any, grpc.ServerStream) error {
			panic("boom-stream")
		},
	)
	if status.Code(err) != codes.Internal {
		t.Fatalf("stream panic code = %v (%v), want Internal", status.Code(err), err)
	}
}

func TestGRPCRestoreMaintenanceUnaryAndStream(t *testing.T) {
	jobs := newDRJobTracker()
	job := jobs.create(drJobRestore, "restore test")
	jobs.update(job.ID, func(j *drJob) {
		j.Status = drJobRunning
	})
	ds := &drService{
		jobs:           jobs,
		maintenanceJob: job.ID,
	}
	ds.restartRequired.Store(true)

	// Construct a Server with nil store/authenticator to prove restoreMaintenance
	// rejects RPCs before authentication or handlers can touch a closed store.
	s := &Server{
		drSvc:  ds,
		ingest: noopObservationPublisher{},
	}
	s.initMetrics(metrics.New("test", time.Now()))

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := s.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// 1. Unary application RPC is refused with Unavailable + retry-after header.
	var hdr metadata.MD
	_, err = apiv1.NewControlPlaneClient(conn).GetServerInfo(ctx, &apiv1.Empty{}, grpc.Header(&hdr))
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("unary GetServerInfo during restore maintenance = %v, want Unavailable", err)
	}
	if !strings.Contains(err.Error(), "restore_restart_required") {
		t.Fatalf("unary error = %q, want restore_restart_required", err.Error())
	}
	if vals := hdr.Get("retry-after"); len(vals) == 0 || vals[0] != "30" {
		t.Fatalf("unary retry-after header = %v, want [30]", vals)
	}

	// 2. Streaming application RPC is refused at stream start.
	stream, err := olv1.NewIngestServiceClient(conn).Push(ctx)
	if err == nil {
		_, err = stream.CloseAndRecv()
	}
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("stream Push during restore maintenance = %v, want Unavailable", err)
	}
	if !strings.Contains(err.Error(), "restore_restart_required") {
		t.Fatalf("stream error = %q, want restore_restart_required", err.Error())
	}

	// 3. Health service remains reachable during restore maintenance.
	hresp, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil || hresp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("health check during restore maintenance = (%v, %v), want SERVING", hresp, err)
	}

	// 4. Mid-stream RecvMsg fails closed if restore maintenance flips on after stream creation.
	ds.restartRequired.Store(false)
	fs := &fakeServerStream{ctx: context.Background()}
	err = s.grpcRestoreMaintenanceStreamInterceptor(
		nil,
		fs,
		&grpc.StreamServerInfo{FullMethod: "/olivares.v1.IngestService/Push"},
		func(_ any, ss grpc.ServerStream) error {
			ds.restartRequired.Store(true)
			return ss.RecvMsg(nil)
		},
	)
	if status.Code(err) != codes.Unavailable || !strings.Contains(err.Error(), "restore_restart_required") {
		t.Fatalf("mid-stream RecvMsg after restore maintenance = %v, want Unavailable restore_restart_required", err)
	}
}

type noopObservationPublisher struct{}

func (noopObservationPublisher) Ingest(context.Context, string, string, sdkmodel.Observation) error {
	return nil
}
