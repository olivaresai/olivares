// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"errors"
	"io"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

// This file is the collector-side transport glue for the distributed
// collector→core push plane (CB-1 option C, ARCHITECTURE.md). It reuses the same
// sealed-Observation wire codec as the SourceService plugin path (convert.go), so
// a collector that PUSHES and a plugin the host PULLS speak the identical
// observation contract — there is no second wire shape and no raw-payload path.
// The CORE-side Push server (auth + per-stream authorization + lift onto the bus)
// lives in the AGPL engine (core/api), next to the rest of the gRPC surface; this
// Apache package owns only the wire codec and the client Sink.

// ObservationToPB encodes a sealed model.Observation onto the wire oneof. It is
// the exported entry point the collector's Sink and the engine's ingest server
// use; the codec itself lives in convert.go so all wire encoding is reviewed in
// one place.
func ObservationToPB(obs model.Observation) (*pb.Observation, error) { return observationToPB(obs) }

// ObservationFromPB decodes a wire Observation back to a sealed model.Observation.
// An empty/unknown oneof is a contract error, never a silently dropped fact.
func ObservationFromPB(o *pb.Observation) (model.Observation, error) { return observationFromPB(o) }

// IngestSink is the collector-side sdk.Sink: every observation a locally-run
// SourceConnector emits is streamed to the remote core's IngestService over the
// already-dialed (gRPC+mTLS, bearer-authenticated) client. Because it satisfies
// sdk.Sink, the engine's runtime drives a collector's sources through the SAME
// gatherLoop, scheduler and failure isolation as a single-node deployment — B is
// the substrate of C. One sink owns one Push stream, opened lazily on first Emit. The
// stream is the sink's, not that Emit's: a webhook emits with the context of its request,
// which ends with the answer. CloseAndRecv ends the stream, and so does closing the client's
// connection. A stream the core ended is dropped, and the next Emit opens another: a core
// that restarts does not leave the collector mute.
type IngestSink struct {
	client pb.IngestServiceClient
	tenant string
	source string

	// turn is held by the one call that uses the stream: a receiver emits from each of its
	// requests at once, and a stream takes one Send at a time.
	turn   chan struct{}
	stream *pushStream
	ended  bool // a stream of this sink ended before
}

// pushStream is one open Push. The core answers a push only by ending it, so a stream
// opened after another one ended is watched: it may end the same way.
type pushStream struct {
	pb.IngestService_PushClient
	cancel context.CancelFunc
	over   chan struct{} // closed when a watched stream ends; nil on the sink's first one

	// Of a watched stream, once over is closed.
	summary *pb.IngestSummary
	err     error
	lived   time.Duration
}

// watch reads the core's answer as soon as there is one.
func (st *pushStream) watch() {
	st.over = make(chan struct{})
	opened := time.Now()
	go func() {
		summary := new(pb.IngestSummary)
		st.err = st.RecvMsg(summary)
		st.summary, st.lived = summary, time.Since(opened)
		close(st.over)
	}()
}

// finish half-closes the stream and returns the core's answer.
func (st *pushStream) finish() (*pb.IngestSummary, error) {
	if st.over == nil {
		return st.CloseAndRecv()
	}
	_ = st.CloseSend() // its error is the end of the stream, which the answer explains
	<-st.over
	return st.summary, st.err
}

var (
	// pushVerdict is how long the first observation on a watched stream waits for a refusal.
	pushVerdict = time.Second
	// pushServed is how long a watched stream must have been open to count as accepted.
	pushServed = 10 * time.Second
)

var _ sdk.Sink = (*IngestSink)(nil)

// NewIngestSink builds a push Sink for (tenant, source) over an already-connected
// IngestService client. The collector constructs one per registered source via
// the runtime's sink factory.
func NewIngestSink(client pb.IngestServiceClient, tenant, source string) *IngestSink {
	return &IngestSink{client: client, tenant: tenant, source: source, turn: make(chan struct{}, 1)}
}

// Emit streams one observation to the core. It blocks on the underlying stream's
// flow control, and while the core cannot be reached (backpressure is intentional,
// mirroring the in-process bus). When the core went away under an open stream, the
// observation is sent once more on a new one. ctx ends the wait of this observation and
// leaves the ones after it alone.
//
// A core that answers and refuses is reported with its own status, which is fatal to the
// current Gather run, per the Sink contract. A refusal arrives after the send it answers,
// so on a sink's first stream the Emit after it reports it; from then on each new stream
// waits a moment for the refusal, so a core that keeps refusing keeps being reported (one
// slower than that moment, by the next Emit). That includes Unavailable, which a core also
// answers while it restores a backup or stands by: only a stream that the core had accepted
// is taken for one whose core went away.
func (s *IngestSink) Emit(ctx context.Context, obs model.Observation) error {
	msg, err := ObservationToPB(obs)
	if err != nil {
		return err
	}
	select {
	case s.turn <- struct{}{}:
		defer func() { <-s.turn }()
	case <-ctx.Done():
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	env := &pb.IngestEnvelope{Tenant: s.tenant, Source: s.source, Observation: msg}
	st, reused, err := s.send(ctx, env)
	if reused && status.Code(err) == codes.Unavailable && ctx.Err() == nil && st.accepted() {
		_, _, err = s.send(ctx, env)
	}
	return err
}

// accepted reports whether the core took the stream that just ended. Nothing says so for a
// sink's first stream, which gets the benefit of the doubt.
func (st *pushStream) accepted() bool {
	return st.over == nil || st.lived >= pushServed
}

// send writes env on the open stream, or on a new one, and says which. A stream that
// ended is dropped.
func (s *IngestSink) send(ctx context.Context, env *pb.IngestEnvelope) (st *pushStream, reused bool, err error) {
	st, reused, err = s.ensureStream(ctx)
	if err != nil {
		return st, reused, err
	}
	// Send waits for a core that does not read, and only the end of the stream ends that wait.
	release := context.AfterFunc(ctx, st.cancel)
	err = st.Send(env)
	if !release() {
		s.drop(st)
		return st, reused, ctx.Err()
	}
	if err == nil && !reused && st.over != nil {
		verdict := time.NewTimer(pushVerdict)
		defer verdict.Stop()
		select {
		case <-st.over:
			err = io.EOF
		case <-ctx.Done(): // sent, and nobody waits for the verdict any more
			return st, reused, ctx.Err()
		case <-verdict.C:
		}
	}
	if err == nil {
		return st, reused, nil
	}
	if st.over != nil || errors.Is(err, io.EOF) {
		// The core ended the stream. Send says only that; the reason is in its status.
		if _, reason := st.finish(); reason != nil {
			err = reason
		}
	}
	s.drop(st)
	return st, reused, err
}

// drop forgets a stream that ended, so that the next observation opens another.
func (s *IngestSink) drop(st *pushStream) {
	st.cancel()
	s.stream, s.ended = nil, true
}

func (s *IngestSink) ensureStream(ctx context.Context) (st *pushStream, reused bool, err error) {
	if s.stream != nil {
		return s.stream, true, nil
	}
	own, cancel := context.WithCancel(context.WithoutCancel(ctx))
	release := context.AfterFunc(ctx, cancel) // while it opens, which waits for a core that is away
	push, err := s.client.Push(own, grpc.WaitForReady(true))
	if !release() {
		err = ctx.Err()
	}
	if err != nil {
		cancel()
		return nil, false, err
	}
	st = &pushStream{IngestService_PushClient: push, cancel: cancel}
	if s.ended {
		st.watch()
	}
	s.stream = st
	return st, false, nil
}

// CloseAndRecv half-closes the stream and waits for the core's summary, after an Emit that
// is still under way. An unclosed stream is still safe (the core lifted every observation as
// it arrived). It is a no-op if Emit was never called.
func (s *IngestSink) CloseAndRecv() (uint64, error) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	st := s.stream
	s.stream = nil
	if st == nil {
		return 0, nil
	}
	defer st.cancel()
	sum, err := st.finish()
	if err != nil {
		return 0, err
	}
	return sum.GetAccepted(), nil
}
