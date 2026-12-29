// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/sdk/model"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

// streamPlan is what a scriptedCore does with one stream: it takes so many observations, waits for
// end, and ends the stream with err, with or without the count.
type streamPlan struct {
	take    int
	end     chan struct{} // nil: at once
	err     error
	noCount bool
}

// scriptedCore follows one plan for each stream, in order, and takes everything from the ones after.
type scriptedCore struct {
	pb.UnimplementedIngestServiceServer
	mu    sync.Mutex
	plans []streamPlan
	took  []string
	opens int
}

func (c *scriptedCore) Push(stream pb.IngestService_PushServer) error {
	c.mu.Lock()
	plan := streamPlan{take: -1}
	if c.opens < len(c.plans) {
		plan = c.plans[c.opens]
	}
	c.opens++
	c.mu.Unlock()
	taken := 0
	for ; taken != plan.take; taken++ {
		env, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return stream.SendAndClose(&pb.IngestSummary{Accepted: uint64(taken)}) //nolint:gosec // small
		}
		if err != nil {
			return err
		}
		c.mu.Lock()
		c.took = append(c.took, env.GetObservation().GetMetric().GetName())
		c.mu.Unlock()
	}
	if plan.end != nil {
		<-plan.end
	}
	if !plan.noCount {
		stream.SetTrailer(metadata.Pairs(IngestTakenTrailer, strconv.Itoa(taken)))
	}
	return plan.err
}

func (c *scriptedCore) names() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.took...)
}

// waitFor waits until the core has n observations, and a moment more for one too many.
func (c *scriptedCore) waitFor(t *testing.T, n int) []string {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); len(c.names()) < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the core has %v, want %d observations", c.names(), n)
		}
	}
	time.Sleep(100 * time.Millisecond)
	return c.names()
}

func serveScripted(t *testing.T, plans ...streamPlan) (*scriptedCore, *IngestSink) {
	t.Helper()
	core := &scriptedCore{plans: plans}
	gs := grpc.NewServer()
	pb.RegisterIngestServiceServer(gs, core)
	lis := listenLocal(t)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)
	return core, ingestSinkTo(t, lis.Addr().String())
}

func emitNumbered(t *testing.T, sink *IngestSink, from, to int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for n := from; n <= to; n++ {
		if err := sink.Emit(ctx, model.MetricSample{Name: strconv.Itoa(n), Value: 1}); err != nil {
			t.Fatalf("Emit of %d: %v", n, err)
		}
	}
}

func numbered(from, to int) string {
	var s []string
	for n := from; n <= to; n++ {
		s = append(s, strconv.Itoa(n))
	}
	return strings.Join(s, " ")
}

// captureLog gives what the sink logs during the test.
func captureLog(t *testing.T) func() string {
	t.Helper()
	was := slog.Default()
	out := &lockedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })
	return out.String
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A core that stops says how many observations it took. Those under way are sent again, in order
// and before the new ones, and none arrives twice.
func TestIngestSinkSendsAgainWhatAStoppingCoreDidNotTake(t *testing.T) {
	log := captureLog(t)
	stop := make(chan struct{})
	core, sink := serveScripted(t, streamPlan{take: 4, end: stop, err: status.Error(codes.Unavailable, "stopping")})
	emitNumbered(t, sink, 1, 10)
	close(stop)
	emitNumbered(t, sink, 11, 20)
	if got := strings.Join(core.waitFor(t, 20), " "); got != numbered(1, 20) {
		t.Fatalf("the core has %s\nwant         %s", got, numbered(1, 20))
	}
	if strings.Contains(log(), "missing") {
		t.Fatalf("the log says that observations are missing:\n%s", log())
	}
}

// The source may have nothing more to say after the stop.
func TestIngestSinkSendsAgainForASourceThatIsQuiet(t *testing.T) {
	stop := make(chan struct{})
	core, sink := serveScripted(t, streamPlan{take: 1, end: stop, err: status.Error(codes.Unavailable, "stopping")})
	emitNumbered(t, sink, 1, 5)
	close(stop)
	if got := strings.Join(core.waitFor(t, 5), " "); got != numbered(1, 5) {
		t.Fatalf("the core has %s, want %s", got, numbered(1, 5))
	}
}

// The core that comes back may stand by or restore a backup for a while. What is kept waits.
func TestIngestSinkKeepsTheRestOverACoreThatCannotTakeItYet(t *testing.T) {
	setFor(t, &resendRetry, 20*time.Millisecond)
	stop := make(chan struct{})
	notNow := streamPlan{err: status.Error(codes.Unavailable, "standing by")}
	core, sink := serveScripted(t,
		streamPlan{take: 2, end: stop, err: status.Error(codes.Unavailable, "stopping")}, notNow, notNow, notNow)
	emitNumbered(t, sink, 1, 6)
	close(stop)
	if got := strings.Join(core.waitFor(t, 6), " "); got != numbered(1, 6) {
		t.Fatalf("the core has %s, want %s", got, numbered(1, 6))
	}
}

// Without a count nobody knows what the core took: nothing is sent twice, and the log has the
// number. A core of a version before the count ends every stream like this.
func TestIngestSinkDoesNotGuessWithoutTheCount(t *testing.T) {
	log := captureLog(t)
	stop := make(chan struct{})
	core, sink := serveScripted(t, streamPlan{take: 4, end: stop, err: status.Error(codes.Unavailable, "gone"), noCount: true})
	emitNumbered(t, sink, 1, 10)
	close(stop)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		select {
		case <-sink.stream.over:
		default:
			if time.Now().Before(deadline) {
				continue
			}
			t.Fatal("the stream did not end")
		}
		break
	}
	emitNumbered(t, sink, 11, 12)
	if got, want := strings.Join(core.waitFor(t, 6), " "), "1 2 3 4 11 12"; got != want {
		t.Fatalf("the core has %s, want %s", got, want)
	}
	if !strings.Contains(log(), "may be missing") || !strings.Contains(log(), "observations=10") {
		t.Fatalf("the log does not say how many may be missing:\n%s", log())
	}
}

// An observation that the core refuses is not sent again, or it would stop its source for good.
func TestIngestSinkDoesNotSendARefusedObservationAgain(t *testing.T) {
	log := captureLog(t)
	refuse := make(chan struct{})
	core, sink := serveScripted(t, streamPlan{take: 2, end: refuse, err: status.Error(codes.InvalidArgument, "cannot be decoded")})
	emitNumbered(t, sink, 1, 5)
	close(refuse)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var err error
	for err == nil && ctx.Err() == nil {
		err = sink.Emit(ctx, model.MetricSample{Name: "x", Value: 1})
	}
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("Emit = %v, want the core's InvalidArgument", err)
	}
	emitNumbered(t, sink, 6, 7)
	if got, want := strings.Join(core.waitFor(t, 4), " "), "1 2 6 7"; got != want {
		t.Fatalf("the core has %s, want %s", got, want)
	}
	if !strings.Contains(log(), "are not stored") {
		t.Fatalf("the log does not say that observations are not stored:\n%s", log())
	}
}

// What is kept has a limit in bytes. What is beyond it when the core stops is missing, with its
// exact number in the log.
func TestIngestSinkSaysHowManyItNoLongerKeeps(t *testing.T) {
	log := captureLog(t)
	was := keptBytes
	t.Cleanup(func() { keptBytes = was })
	stop := make(chan struct{})
	core, sink := serveScripted(t, streamPlan{take: 1, end: stop, err: status.Error(codes.Unavailable, "stopping")})
	emitNumbered(t, sink, 1, 1)
	keptBytes = 3 * sink.keptSize
	emitNumbered(t, sink, 2, 9)
	if len(sink.kept) != 3 || sink.keptSize > keptBytes {
		t.Fatalf("the sink keeps %d observations in %d bytes, want 3 in at most %d", len(sink.kept), sink.keptSize, keptBytes)
	}
	close(stop)
	if got, want := strings.Join(core.waitFor(t, 4), " "), "1 7 8 9"; got != want {
		t.Fatalf("the core has %s, want %s", got, want)
	}
	if !strings.Contains(log(), "they are missing") || !strings.Contains(log(), "observations=5") {
		t.Fatalf("the log does not say that 5 are missing:\n%s", log())
	}
}

// A sink that is closed while the core is away does not wait for it, and says what it did not
// deliver.
func TestIngestSinkCloseDoesNotWaitForACoreThatIsAway(t *testing.T) {
	setFor(t, &resendRetry, 20*time.Millisecond)
	log := captureLog(t)
	stop := make(chan struct{})
	plans := []streamPlan{{take: 1, end: stop, err: status.Error(codes.Unavailable, "stopping")}}
	for range 1000 {
		plans = append(plans, streamPlan{err: status.Error(codes.Unavailable, "standing by")})
	}
	core, sink := serveScripted(t, plans...)
	emitNumbered(t, sink, 1, 4)
	close(stop)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		core.mu.Lock()
		opens := core.opens
		core.mu.Unlock()
		if opens > 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the sink did not try again")
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = sink.CloseAndRecv() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("CloseAndRecv waits for a core that cannot take anything")
	}
	if !strings.Contains(log(), fmt.Sprintf("observations=%d", 3)) {
		t.Fatalf("the log does not say that 3 were not delivered:\n%s", log())
	}
}
