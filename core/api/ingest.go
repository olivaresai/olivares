// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"io"
	"strconv"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
	sdkplugin "github.com/olivaresai/olivares/sdk/plugin"
	olv1 "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

// ObservationPublisher lifts a single pushed observation onto the engine's event
// bus. The runtime implements it (its Ingest method); the API's IngestService
// authorizes the push, then calls it. It stays an interface so core/api does not
// import core/runtime (the composition root wires the concrete runtime in).
type ObservationPublisher interface {
	Ingest(ctx context.Context, tenant, source string, obs sdkmodel.Observation) error
}

// ingestService implements the collector→core IngestService (CB-1 option C,
// ARCHITECTURE.md). It rides the SAME hardened gRPC server as the ControlPlane service:
// TLS — mutual TLS when the operator sets --grpc-client-ca, the secure default for
// a remote collector (docs/SECURITY-HARDENING.md) — plus the bearer-auth stream interceptor and
// the shared authorize path. Push is the genuine server→core push the SDK did not
// expose before: the collector streams observations and the core lifts each onto
// the bus exactly as an in-process source's Sink would.
type ingestService struct {
	olv1.UnimplementedIngestServiceServer
	s   *Server
	pub ObservationPublisher
}

// Push receives a collector's observation stream. It authorizes ingest:write for
// each envelope's tenant ONCE per stream (memoized: a collector pushing thousands
// of observations for one tenant pays a single authorization), decodes the sealed
// observation, and lifts it onto the bus the moment it arrives. The bearer
// principal was authenticated by the stream interceptor; the collector's mTLS
// client certificate was verified by the transport.
//
// However the stream ends, its trailer says how many observations were taken
// (grpcIngestTakenInterceptor), so the collector knows which of those under way it has to send
// again. A stop of this server ends the stream (EndIngest) between two observations.
func (g *ingestService) Push(stream olv1.IngestService_PushServer) error {
	ctx := stream.Context()
	// tenant ref -> resolved canonical tenant, memoized after the first authorize.
	authorized := map[string]model.TenantID{}
	taken := ingestTakenFrom(ctx)
	next, done := receiveIngest(stream, g.s.ingestOver)
	defer done()
	for {
		env, err := next()
		if errors.Is(err, errIngestOver) {
			return status.Error(codes.Unavailable, "ingest: the server is stopping")
		}
		if errors.Is(err, io.EOF) {
			return stream.SendAndClose(&olv1.IngestSummary{Accepted: taken.count})
		}
		if err != nil {
			return err
		}
		ref := env.GetTenant()
		tenant, ok := authorized[ref]
		if !ok {
			_, t, aerr := g.s.grpcAuthorize(ctx, auth.PermIngestWrite, ref)
			if aerr != nil {
				return grpcErrorFor(ctx, aerr)
			}
			tenant = t
			authorized[ref] = t
		}
		obs, derr := sdkplugin.ObservationFromPB(env.GetObservation())
		if derr != nil {
			g.s.mIngestRej.Inc() // OBS-06: rejected after authorize (decode failure)
			// The decoder's text is the SDK's, not a sentence chosen for the caller.
			if g.s.log != nil {
				g.s.log.Debug("api: ingest observation refused", "err", derr)
			}
			return status.Error(codes.InvalidArgument, "ingest: the observation could not be decoded")
		}
		start := time.Now()
		if ierr := g.pub.Ingest(ctx, tenant.String(), env.GetSource(), obs); ierr != nil {
			g.s.mIngestRej.Inc() // OBS-06: rejected after authorize (publish/backpressure failure)
			taken.unsure = true  // some of the bus's subscribers may have it
			return grpcErrorFor(ctx, ierr)
		}
		g.s.mIngestDur.Observe(time.Since(start).Seconds()) // OBS-06: ingest-latency SLI (rises under backpressure)
		g.s.mIngestObs.Inc(string(obs.ObservationType()))   // OBS-06: ingest throughput by kind
		taken.count++
	}
}

// ingestTaken counts what a Push took. unsure says that the count is not the whole truth.
type ingestTaken struct {
	count  uint64
	unsure bool
}

type ingestTakenKey struct{}

func ingestTakenFrom(ctx context.Context) *ingestTaken {
	if t, ok := ctx.Value(ingestTakenKey{}).(*ingestTaken); ok {
		return t
	}
	return new(ingestTaken)
}

// grpcIngestTakenInterceptor says in the trailer of each Push how many observations it took. It is
// the outermost, so a stream that another interceptor refuses says that it took none: a standby or
// a restore does not cost the collector what it sent meanwhile.
func (s *Server) grpcIngestTakenInterceptor(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	if info.FullMethod != olv1.IngestService_Push_FullMethodName {
		return handler(srv, ss)
	}
	taken := new(ingestTaken)
	err := handler(srv, &wrappedServerStream{ServerStream: ss, ctx: context.WithValue(ss.Context(), ingestTakenKey{}, taken)})
	if !taken.unsure {
		ss.SetTrailer(metadata.Pairs(sdkplugin.IngestTakenTrailer, strconv.FormatUint(taken.count, 10)))
	}
	return err
}

// errIngestOver is receiveIngest's answer once this server ends its ingest streams.
var errIngestOver = errors.New("ingest: the server is stopping")

// receiveIngest answers a function that returns the stream's next envelope, or errIngestOver as
// soon as over is closed, or the end of the stream's context: its collector is gone, or its
// credential was withdrawn (standing_watch.go). An envelope that arrives at that moment is not
// returned: it is not counted, so the collector sends it again. done is called when no more
// envelopes are wanted.
func receiveIngest(stream olv1.IngestService_PushServer, over <-chan struct{}) (next func() (*olv1.IngestEnvelope, error), done func()) {
	type received struct {
		env *olv1.IngestEnvelope
		err error
	}
	ctx, arrived, quit := stream.Context(), make(chan received), make(chan struct{})
	go func() { // its last Recv ends with the stream, when Push has returned
		for {
			env, err := stream.Recv()
			select {
			case arrived <- received{env, err}:
			case <-quit:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	ended := func() error {
		select {
		case <-over:
			return errIngestOver
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		default:
			return nil
		}
	}
	return func() (*olv1.IngestEnvelope, error) {
		if err := ended(); err != nil {
			return nil, err
		}
		select {
		case r := <-arrived:
			return r.env, r.err
		case <-over:
		case <-ctx.Done():
		}
		return nil, ended()
	}, func() { close(quit) }
}

// EndIngest ends every collector's stream, and each that is still opened: a collector never ends
// its own, so the graceful stop of the gRPC server would wait for it until its time is up and then
// cut it, with observations under way that nobody counts.
func (s *Server) EndIngest() {
	s.endIngest.Do(func() { close(s.ingestOver) })
}

// wrappedServerStream lets a stream interceptor replace the stream's context (the
// gRPC ServerStream.Context is otherwise read-only), so the authenticated
// principal reaches the handler exactly as the unary interceptor delivers it.
type wrappedServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (w *wrappedServerStream) Context() context.Context { return w.ctx }
