// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/sdk/model"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

// recordingCore is the core's end of the push: it hands each metric name it receives to
// got, or ends the stream with refusal, delay after it was opened.
type recordingCore struct {
	pb.UnimplementedIngestServiceServer
	got     chan string
	refusal error
	delay   time.Duration
	deaf    atomic.Bool  // reads nothing from the streams opened while it is set
	streams atomic.Int32 // opened so far
}

func (c *recordingCore) Push(stream pb.IngestService_PushServer) error {
	c.streams.Add(1)
	if c.deaf.Load() {
		<-stream.Context().Done()
		return stream.Context().Err()
	}
	if c.refusal != nil {
		time.Sleep(c.delay)
		return c.refusal
	}
	for {
		env, err := stream.Recv()
		if err != nil {
			return err
		}
		c.got <- env.GetObservation().GetMetric().GetName()
	}
}

func serveCore(t *testing.T, addr string, core *recordingCore) (*grpc.Server, string) {
	t.Helper()
	var lis net.Listener
	var err error
	for range 50 { // the port of the core that just stopped may need a moment
		if lis, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("listen on %s: %v", addr, err)
	}
	gs := grpc.NewServer()
	pb.RegisterIngestServiceServer(gs, core)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)
	return gs, lis.Addr().String()
}

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return lis
}

func ingestSinkTo(t *testing.T, addr string) *IngestSink {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return NewIngestSink(pb.NewIngestServiceClient(conn), "tenant-1", "edge-1")
}

// A core that restarts ends the collector's stream. The same sink must deliver again
// once the core is back: the runtime keeps one sink per source for its whole life.
func TestIngestSinkDeliversAfterTheCoreRestarts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	core := &recordingCore{got: make(chan string, 256)}
	first, addr := serveCore(t, "127.0.0.1:0", core)
	sink := ingestSinkTo(t, addr)
	if err := sink.Emit(ctx, model.MetricSample{Name: "before", Value: 1}); err != nil {
		t.Fatalf("Emit before the restart: %v", err)
	}
	if name := <-core.got; name != "before" {
		t.Fatalf("the core received %q, want before", name)
	}

	// The second restart finds a stream that was opened after the first one.
	setFor(t, &pushServed, 20*time.Millisecond)
	for _, name := range []string{"after", "after the second"} {
		first.Stop()
		first, _ = serveCore(t, addr, core)
		deliver(ctx, t, sink, core, name)
		time.Sleep(2 * pushServed)
	}
}

// deliver emits name until the core has it. What was already written to a dead connection
// is lost with it, so the first observations after a restart may not arrive. One must, and
// none may fail.
func deliver(ctx context.Context, t *testing.T, sink *IngestSink, core *recordingCore, name string) {
	t.Helper()
	for {
		if err := sink.Emit(ctx, model.MetricSample{Name: name, Value: 1}); err != nil {
			t.Fatalf("Emit after the restart: %v", err)
		}
		select {
		case got := <-core.got:
			if got != name {
				t.Fatalf("the core received %q, want %q", got, name)
			}
			for len(core.got) > 0 {
				<-core.got
			}
			return
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("no observation reached the core after it restarted")
		}
	}
}

func setFor(t *testing.T, d *time.Duration, to time.Duration) {
	t.Helper()
	was := *d
	*d = to
	t.Cleanup(func() { *d = was })
}

// An observation gathered while the core is away waits for it instead of ending the source.
func TestIngestSinkWaitsForACoreThatIsAway(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	core := &recordingCore{got: make(chan string, 1)}
	gs, addr := serveCore(t, "127.0.0.1:0", core)
	gs.Stop()
	sink := ingestSinkTo(t, addr)
	done := make(chan error, 1)
	go func() { done <- sink.Emit(ctx, model.MetricSample{Name: "waited", Value: 1}) }()
	select {
	case err := <-done:
		t.Fatalf("Emit ended while the core was away: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	serveCore(t, addr, core)
	if err := <-done; err != nil {
		t.Fatalf("Emit once the core is back: %v", err)
	}
	if name := <-core.got; name != "waited" {
		t.Fatalf("the core received %q, want waited", name)
	}

	stopped, stop := context.WithCancel(context.Background())
	stop()
	if err := ingestSinkTo(t, "127.0.0.1:1").Emit(stopped, model.MetricSample{Name: "m", Value: 1}); err == nil {
		t.Fatal("Emit on a stopped collector did not end")
	}
}

// A refusal is told with the core's reason, not as the bare end of a stream.
func TestIngestSinkSaysWhyTheCoreRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	core := &recordingCore{refusal: status.Error(codes.PermissionDenied, "ingest:write is required")}
	_, addr := serveCore(t, "127.0.0.1:0", core)
	sink := ingestSinkTo(t, addr)
	var err error
	for err == nil && ctx.Err() == nil { // the refusal arrives after the first send
		err = sink.Emit(ctx, model.MetricSample{Name: "m", Value: 1})
		time.Sleep(10 * time.Millisecond)
	}
	if status.Code(err) != codes.PermissionDenied || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Emit = %v, want the core's PermissionDenied", err)
	}
}

// A core that is reachable and keeps refusing is reported and stays reported, also with
// Unavailable, which a core that went away looks like: every observation would otherwise be
// lost in silence.
func TestIngestSinkReportsACoreThatKeepsRefusing(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.PermissionDenied} {
		t.Run(code.String(), func(t *testing.T) {
			setFor(t, &pushVerdict, 10*time.Second) // however slow this host is, the refusal comes sooner
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, addr := serveCore(t, "127.0.0.1:0", &recordingCore{refusal: status.Error(code, "not now")})
			sink := ingestSinkTo(t, addr)
			emit := func() error {
				defer time.Sleep(20 * time.Millisecond)
				return sink.Emit(ctx, model.MetricSample{Name: "m", Value: 1})
			}
			err := emit()
			for err == nil { // the first stream's refusal arrives after its send; ctx ends the wait
				err = emit()
			}
			for range 4 { // the first report and three more
				if status.Code(err) != code || status.Convert(err).Message() != "not now" {
					t.Fatalf("Emit = %v, want the core's %s", err, code)
				}
				err = emit()
			}
		})
	}

	// A refusal that takes longer than an observation waits for it is reported by a later
	// one, and does not pass for a core that went away.
	t.Run("slowly", func(t *testing.T) {
		setFor(t, &pushVerdict, 5*time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, addr := serveCore(t, "127.0.0.1:0", &recordingCore{refusal: status.Error(codes.Unavailable, "not now"), delay: 60 * time.Millisecond})
		sink := ingestSinkTo(t, addr)
		for reported := 0; reported < 3; { // ctx ends the wait for a report that does not come
			if err := sink.Emit(ctx, model.MetricSample{Name: "m", Value: 1}); status.Code(err) == codes.Unavailable {
				reported++
			} else if err != nil {
				t.Fatalf("Emit = %v after %d reports, want the core's Unavailable", err, reported)
			}
			time.Sleep(120 * time.Millisecond)
		}
	})
}

// A webhook emits with the context of its request, which ends with the answer. The stream
// that such an observation opened must carry the ones after it.
func TestIngestSinkStreamOutlivesTheContextThatOpenedIt(t *testing.T) {
	core := &recordingCore{got: make(chan string, 1)}
	_, addr := serveCore(t, "127.0.0.1:0", core)
	sink := ingestSinkTo(t, addr)
	for _, name := range []string{"first", "second", "third", "fourth"} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := sink.Emit(ctx, model.MetricSample{Name: name, Value: 1}); err != nil {
			t.Fatalf("Emit of the %s, after the context of the one before ended: %v", name, err)
		}
		select {
		case got := <-core.got:
			if got != name {
				t.Fatalf("the core received %q, want %q", got, name)
			}
		case <-ctx.Done():
			t.Fatalf("the core did not receive the %s", name)
		}
		cancel()
		time.Sleep(50 * time.Millisecond) // a stream tied to that context has ended by now
	}
	if n := core.streams.Load(); n != 1 {
		t.Fatalf("the sink opened %d streams, want the one", n)
	}
}

// Receivers answer several requests at once, each with a context of its own.
func TestIngestSinkTakesObservationsOfSeveralRequestsAtOnce(t *testing.T) {
	const requests, each = 8, 25
	core := &recordingCore{got: make(chan string, requests*each)}
	_, addr := serveCore(t, "127.0.0.1:0", core)
	sink := ingestSinkTo(t, addr)
	var wg sync.WaitGroup
	for range requests {
		wg.Go(func() {
			for range each {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				if err := sink.Emit(ctx, model.MetricSample{Name: "m", Value: 1}); err != nil {
					t.Errorf("Emit = %v", err)
				}
				cancel()
			}
		})
	}
	wg.Wait()
	for n := range requests * each {
		select {
		case <-core.got:
		case <-time.After(30 * time.Second):
			t.Fatalf("the core received %d observations, want %d", n, requests*each)
		}
	}
}

// The context of an observation still ends its own wait, for a core that is away and for one
// that does not read, and the next observation is delivered.
func TestIngestSinkWaitEndsWithTheContextOfItsObservation(t *testing.T) {
	// abandon emits until an observation has to wait, and ends the context of that one.
	abandon := func(t *testing.T, sink *IngestSink) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		sent, done := make(chan struct{}, 1), make(chan error, 1)
		go func() {
			for {
				if err := sink.Emit(ctx, model.MetricSample{Name: strings.Repeat("m", 32<<10), Value: 1}); err != nil {
					done <- err
					return
				}
				sent <- struct{}{}
			}
		}()
		for waits := false; !waits; {
			select {
			case <-sent:
			case <-time.After(500 * time.Millisecond):
				waits = true
			}
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Emit = %v, want the end of its context", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Emit goes on waiting after its context ended")
		}
	}
	next := func(t *testing.T, sink *IngestSink, core *recordingCore) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := sink.Emit(ctx, model.MetricSample{Name: "next", Value: 1}); err != nil {
			t.Fatalf("Emit of the next observation: %v", err)
		}
		select {
		case got := <-core.got:
			if got != "next" {
				t.Fatalf("the core received %.20q, want next", got)
			}
		case <-ctx.Done():
			t.Fatal("the core did not receive the next observation")
		}
	}

	t.Run("a core that is away", func(t *testing.T) {
		core := &recordingCore{got: make(chan string, 1)}
		gs, addr := serveCore(t, "127.0.0.1:0", core)
		gs.Stop()
		sink := ingestSinkTo(t, addr)
		abandon(t, sink)
		serveCore(t, addr, core)
		next(t, sink, core)
	})
	t.Run("a core that does not read", func(t *testing.T) {
		core := &recordingCore{got: make(chan string, 1)}
		core.deaf.Store(true)
		_, addr := serveCore(t, "127.0.0.1:0", core)
		sink := ingestSinkTo(t, addr)
		abandon(t, sink)
		core.deaf.Store(false)
		next(t, sink, core)
	})
}
