// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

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

// IngestTakenTrailer is the trailer of a Push in which the core says how many observations of that
// stream it took, in the order they were sent, however the stream ended. A stream without it ended
// where nobody counts: the connection was cut, the core was killed, or it is of a version before
// the trailer.
const IngestTakenTrailer = "olivares-ingest-taken"

// keptBytes is how much of what it sent an IngestSink keeps, in bytes on the wire, for a core that
// ends the stream before it took it. It is more than the two ends of a connection normally hold. A
// variable so tests can shrink it.
var keptBytes = 4 << 20

// IngestSink is the collector-side sdk.Sink: every observation a locally-run
// SourceConnector emits is streamed to the remote core's IngestService over the
// already-dialed (gRPC+mTLS, bearer-authenticated) client. Because it satisfies
// sdk.Sink, the engine's runtime drives a collector's sources through the SAME
// gatherLoop, scheduler and failure isolation as a single-node deployment — B is
// the substrate of C. One sink owns one Push stream at a time, opened lazily on first Emit. The
// stream is the sink's, not that Emit's: a webhook emits with the context of its request,
// which ends with the answer. CloseAndRecv ends the stream, and so does closing the client's
// connection. A stream the core ended is dropped, and the next Emit opens another: a core
// that restarts does not leave the collector mute.
//
// The core confirms observations only when the stream ends, and then says how many it took. So the
// sink keeps the last ones it sent (keptBytes), and when the core stops, or cannot take the stream
// now, it sends again those the core did not take, in order, before any new one. When a stream ends
// without a count, nobody knows what the core took: the sink does not send that again, because a
// cost that counts twice is worse than a line in the log that says how many may be missing.
type IngestSink struct {
	client pb.IngestServiceClient
	tenant string
	source string

	// turn is held by the one call that uses the stream: a receiver emits from each of its
	// requests at once, and a stream takes one Send at a time. It guards what follows.
	turn     chan struct{}
	stream   *pushStream
	ended    bool                 // the core ended a stream of this sink before
	kept     []*pb.IngestEnvelope // in order: the last ones the stream carries, then what it does not yet
	keptSize int                  // of kept, on the wire
	inHand   *pb.IngestEnvelope   // the one of the Emit under way

	// resending ends the goroutine that sends what is kept while no Emit comes; nil without one.
	// resendAgain asks it for another round.
	resendMu    sync.Mutex
	resending   context.CancelFunc
	resendAgain bool
}

// pushStream is one open Push. The core answers a push only by ending it, so every stream is
// watched.
type pushStream struct {
	pb.IngestService_PushClient
	cancel context.CancelFunc
	over   chan struct{} // closed when the stream has ended
	doubt  bool          // the core ended the stream before this one: it may refuse this one too
	sent   int           // observations written on this stream
	held   int           // the last of those, which the sink still keeps: the first ones of kept

	// Once over is closed.
	summary *pb.IngestSummary
	err     error
	taken   int // how many of sent the core took, if counted
	counted bool
	lived   time.Duration
}

// watch reads the core's answer as soon as there is one, and then calls ended.
func (st *pushStream) watch(ended func()) {
	opened := time.Now()
	go func() {
		summary := new(pb.IngestSummary)
		st.err = st.RecvMsg(summary)
		st.summary, st.lived = summary, time.Since(opened)
		if st.err == nil {
			st.taken, st.counted = int(summary.GetAccepted()), true //nolint:gosec // a count of one stream
		} else if v := st.Trailer().Get(IngestTakenTrailer); len(v) == 1 {
			if n, err := strconv.ParseUint(v[0], 10, 31); err == nil {
				st.taken, st.counted = int(n), true
			}
		}
		close(st.over)
		ended()
	}()
}

// finish half-closes the stream and waits for its end.
func (st *pushStream) finish() {
	_ = st.CloseSend() // its error is the end of the stream, which the answer explains
	<-st.over
}

// accepted reports whether the core took the stream that just ended. A sink's first stream gets the
// benefit of the doubt.
func (st *pushStream) accepted() bool {
	return !st.doubt || st.taken > 0 || st.lived >= pushServed
}

var (
	// pushVerdict is how long the first observation on a stream that may be refused waits for that.
	pushVerdict = time.Second
	// pushServed is how long such a stream must have been open to count as accepted.
	pushServed = 10 * time.Second
	// resendRetry is how long the sink waits before it sends again to a core that cannot take it.
	resendRetry = 5 * time.Second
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
// observation is sent on a new one, after those that the core did not take. ctx ends the wait
// of this observation and leaves the ones after it alone.
//
// A core that answers and refuses is reported with its own status, which is fatal to the
// current Gather run, per the Sink contract. A refusal arrives after the send it answers,
// so on a sink's first stream the Emit after it reports it; after a stream that the core ended,
// the next one waits a moment for the refusal, so a core that keeps refusing keeps being reported
// (one slower than that moment, by the next Emit). That includes Unavailable, which a core also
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
	s.kept, s.keptSize = append(s.kept, env), s.keptSize+proto.Size(env)
	s.inHand = env
	err = s.flush(ctx)
	s.inHand = nil
	if err != nil {
		// Its caller knows that this one was not sent, and may emit it again. The ones before it are
		// the sink's to send.
		if last := len(s.kept) - 1; last >= 0 && s.kept[last] == env && (s.stream == nil || s.stream.held <= last) {
			s.kept, s.keptSize = s.kept[:last], s.keptSize-proto.Size(env)
		}
		if s.stream == nil && len(s.kept) > 0 {
			s.resend()
		}
	}
	return err
}

// flush sends what is kept and not yet sent, on the open stream or on new ones.
func (s *IngestSink) flush(ctx context.Context) error {
	for s.stream != nil || len(s.kept) > 0 {
		st, reused, err := s.ensureStream(ctx)
		if err != nil {
			return err
		}
		if err = s.send(ctx, st); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if status.Code(err) != codes.Unavailable || !st.accepted() || !reused && st.taken == 0 {
			return err // a refusal, or a core that is not there yet
		}
	}
	return nil
}

// send writes on st what is kept and not yet sent. A stream that ended is dropped.
func (s *IngestSink) send(ctx context.Context, st *pushStream) error {
	fresh := st.sent == 0
	// Send waits for a core that does not read, and only the end of the stream ends that wait.
	release := context.AfterFunc(ctx, st.cancel)
	var err error
	select {
	case <-st.over:
		err = io.EOF
	default:
	}
	for err == nil && st.held < len(s.kept) {
		if err = st.Send(s.kept[st.held]); err == nil {
			st.sent++
			st.held++
			s.trim(st)
		}
	}
	if !release() {
		s.drop(st)
		return ctx.Err()
	}
	if err == nil && fresh && st.doubt {
		verdict := time.NewTimer(pushVerdict)
		defer verdict.Stop()
		select {
		case <-st.over:
			err = io.EOF
		case <-ctx.Done(): // sent, and nobody waits for the verdict any more
			return ctx.Err()
		case <-verdict.C:
		}
	}
	if err == nil {
		return nil
	}
	// The core ended the stream. Send says only that; the reason is in its status.
	st.finish()
	if st.err != nil {
		err = st.err
	}
	s.drop(st)
	return err
}

// trim lets go of the oldest ones that st carries while the sink keeps more than it may.
func (s *IngestSink) trim(st *pushStream) {
	n := 0
	for ; s.keptSize > keptBytes && n < st.held; n++ {
		s.keptSize -= proto.Size(s.kept[n])
		s.kept[n] = nil
	}
	s.kept, st.held = s.kept[n:], st.held-n
}

// drop forgets a stream that ended, or that its caller canceled, so that the next observation opens
// another. Of what it carried, only what the core certainly did not take stays kept.
func (s *IngestSink) drop(st *pushStream) {
	st.cancel()
	<-st.over
	s.stream, s.ended = nil, s.ended || st.err != nil
	missing := max(0, st.sent-st.taken) // of those it carried
	again := 0                          // the last of them, which are sent again
	told := 0                           // the one in hand, when its Emit returns the refusal
	if st.held > 0 && s.kept[st.held-1] == s.inHand {
		told = 1
	}
	switch {
	case !st.counted:
		if st.accepted() {
			told = 0
		}
		if st.held > told {
			slog.Warn("ingest: the stream to the core ended without a count of what the core took; some of the last observations sent may be missing, at most the number given here, and they are not sent again because they could count twice",
				"source", s.source, "observations", st.held-told, "error", st.err)
		}
	case st.err != nil && status.Code(st.err) != codes.Unavailable:
		if missing > told {
			slog.Warn("ingest: the core refused the stream; the observations sent on it after those it took are not stored",
				"source", s.source, "observations", missing-told, "error", st.err)
		}
	default:
		again = min(missing, st.held)
		if lost := missing - again; lost > 0 {
			slog.Warn("ingest: the core did not take all it was sent, and the oldest of those observations are no longer kept; they are missing",
				"source", s.source, "observations", lost, "kept_bytes", keptBytes)
		}
	}
	for _, env := range s.kept[:st.held-again] {
		s.keptSize -= proto.Size(env)
	}
	s.kept = append([]*pb.IngestEnvelope(nil), s.kept[st.held-again:]...)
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
	st = &pushStream{IngestService_PushClient: push, cancel: cancel, over: make(chan struct{}), doubt: s.ended}
	st.watch(func() {
		// A source that is quiet now has no Emit that would send again what the core did not take.
		if st.counted && status.Code(st.err) == codes.Unavailable {
			s.resend()
		}
	})
	s.stream = st
	return st, false, nil
}

// resend sends what is kept without waiting for the next Emit. One goroutine does it.
func (s *IngestSink) resend() {
	s.resendMu.Lock()
	defer s.resendMu.Unlock()
	if s.resending != nil {
		s.resendAgain = true
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.resending = cancel
	go func() {
		defer cancel()
		for s.flushKept(ctx) {
		}
	}()
}

// flushKept takes the turn for one flush and reports whether another round is due: after a wait,
// when the core cannot take the stream now, or at once, when a stream ended meanwhile. If not, the
// goroutine of resend is over.
func (s *IngestSink) flushKept(ctx context.Context) bool {
	var err error
	select {
	case s.turn <- struct{}{}:
		err = s.flush(ctx)
		<-s.turn
	case <-ctx.Done():
	}
	if status.Code(err) == codes.Unavailable { // else it is sent or refused, or the connection is closed
		select {
		case <-time.After(resendRetry):
		case <-ctx.Done():
		}
	}
	s.resendMu.Lock()
	defer s.resendMu.Unlock()
	again := ctx.Err() == nil && (s.resendAgain || status.Code(err) == codes.Unavailable)
	s.resendAgain = false
	if !again {
		s.resending = nil
	}
	return again
}

// CloseAndRecv half-closes the stream and waits for the core's summary, after an Emit that
// is still under way. What an unclosed stream still carries is lost with its connection. It is a
// no-op if Emit was never called.
func (s *IngestSink) CloseAndRecv() (uint64, error) {
	s.resendMu.Lock()
	if s.resending != nil {
		s.resending() // it holds the turn while the core is away
	}
	s.resendMu.Unlock()
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	st := s.stream
	if st != nil {
		st.finish()
		s.drop(st)
	}
	if n := len(s.kept); n > 0 {
		slog.Warn("ingest: the source is closed before the core took its last observations; they are missing",
			"source", s.source, "observations", n)
		s.kept, s.keptSize = nil, 0
	}
	switch {
	case st == nil:
		return 0, nil
	case st.err != nil:
		return 0, st.err
	}
	return st.summary.GetAccepted(), nil
}
