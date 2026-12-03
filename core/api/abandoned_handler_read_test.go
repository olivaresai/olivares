// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// handlerRead is a store whose tenant read can be made to end as a test says. The read a
// handler makes for its own answer is the last one of its request, so a test counts the
// reads of a whole request first and arms that one.
type handlerRead struct {
	store.Store
	reads atomic.Int64
	at    atomic.Int64
	ends  atomic.Pointer[func(context.Context) error]
}

func (s *handlerRead) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if n := s.reads.Add(1); n == s.at.Load() {
		if ends := s.ends.Load(); ends != nil {
			if err := (*ends)(ctx); err != nil {
				return err
			}
		}
	}
	return s.Store.View(ctx, tenant, fn)
}

// whole counts the tenant reads of one request served to its end.
func (s *handlerRead) whole(t *testing.T, serve func()) int64 {
	t.Helper()
	s.ends.Store(nil)
	s.reads.Store(0)
	serve()
	n := s.reads.Load()
	if n == 0 {
		t.Fatal("the request made no tenant read: there is no handler read to end")
	}
	return n
}

// arm makes the last of a request's n reads end as ends says.
func (s *handlerRead) arm(n int64, ends func(context.Context) error) {
	s.at.Store(n)
	s.ends.Store(&ends)
	s.reads.Store(0)
}

// The ways a handler's read ends with an error that names a cancellation or a deadline
// while the request's own caller is still there. None of them is the caller leaving.
var readsTheServerEnded = []struct {
	name     string
	ends     func(context.Context) error
	rest     int
	restCode string
	grpc     codes.Code
}{
	{"a canceled error from a dependency, the caller still there",
		func(context.Context) error { return fmt.Errorf("agents: %w", context.Canceled) },
		http.StatusInternalServerError, "internal", codes.Internal},
	{"a child context the server canceled",
		func(ctx context.Context) error {
			child, cancel := context.WithCancel(ctx)
			cancel()
			return fmt.Errorf("agents: %w", child.Err())
		},
		http.StatusInternalServerError, "internal", codes.Internal},
	{"a deadline of the server's own",
		func(ctx context.Context) error {
			child, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
			defer cancel()
			return fmt.Errorf("agents: %w", child.Err())
		},
		http.StatusInternalServerError, "internal", codes.Internal},
	{"a store that is down and says canceled, the caller still there",
		func(context.Context) error { return fmt.Errorf("%w: %w", store.ErrStoreUnavailable, context.Canceled) },
		http.StatusServiceUnavailable, "store_unavailable", codes.Unavailable},
}

func handlerReadHarness(t *testing.T) (*harness, *handlerRead, *aboveInfo, string, model.TenantID) {
	t.Helper()
	reads := new(handlerRead)
	h, logs := abandonHarness(t, func(o *api.Options) {
		reads.Store = o.Store
		o.Store = reads
	})
	admin := h.adminLogin()
	return h, reads, logs, admin, h.createOrg(admin, "handler-read")
}

// Finding 2 of the review of, on REST. A handler's read that ends in a cancellation
// is answered 408 request_abandoned only when the request's own caller left. An error
// that says "canceled" under a caller who is still there is the server's or a
// dependency's: it keeps the server-failure answer and its line in the log. Until this
// change the answer was chosen from the error's type alone, and all of these were 408.
func TestHandlerReadIsAbandonedOnlyWhenItsCallerLeft(t *testing.T) {
	h, reads, logs, admin, tenant := handlerReadHarness(t)
	hdr := tenantHdr(tenant)
	n := reads.whole(t, func() {
		if r := h.do("GET", "/v1/agents", admin, nil, hdr); r.code != http.StatusOK {
			t.Fatalf("list agents = %d %s", r.code, r.raw)
		}
	})
	logs.take()

	for _, tc := range readsTheServerEnded {
		reads.arm(n, tc.ends)
		r := h.do("GET", "/v1/agents", admin, nil, hdr)
		if r.code != tc.rest || !strings.Contains(r.raw, `"`+tc.restCode+`"`) {
			t.Errorf("%s: %d %s, want %d %s", tc.name, r.code, strings.TrimSpace(r.raw), tc.rest, tc.restCode)
		}
		if got := logs.take(); len(got) == 0 {
			t.Errorf("%s: a read the server ended logged nothing above INFO", tc.name)
		}
	}

	// The caller leaves during the read, and the read ends with the request.
	for name, wrap := range map[string]func(error) error{
		"the caller left": func(err error) error { return fmt.Errorf("agents: %w", err) },
		"the caller left and the store says unavailable": func(err error) error { return fmt.Errorf("%w: %w", store.ErrStoreUnavailable, err) },
	} {
		caller := authtest.Staying(context.Background())
		reads.arm(n, func(ctx context.Context) error {
			caller.Close()
			return wrap(ctx.Err())
		})
		r := h.serveWithin(caller, "GET", "/v1/agents", admin, nil, hdr)
		if !caller.Left() {
			t.Fatalf("%s: the handler's read was not reached (%d %s)", name, r.code, r.raw)
		}
		if r.code != http.StatusRequestTimeout || !strings.Contains(r.raw, `"request_abandoned"`) {
			t.Errorf("%s: %d %s, want 408 request_abandoned", name, r.code, strings.TrimSpace(r.raw))
		}
		if got := logs.take(); len(got) > 0 {
			t.Errorf("%s: logged above INFO: %s", name, strings.Join(got, " | "))
		}
	}
}

// The server's own Shutdown ends the requests in flight, and names itself as the cause. A
// handler's read it cuts is not a request its caller abandoned: over a real connection,
// the request is answered as the server's failure.
func TestHandlerReadCutByShutdownIsNotAnAbandonedRequest(t *testing.T) {
	h, reads, _, admin, tenant := handlerReadHarness(t)
	n := reads.whole(t, func() {
		if r := h.do("GET", "/v1/agents", admin, nil, tenantHdr(tenant)); r.code != http.StatusOK {
			t.Fatalf("list agents = %d %s", r.code, r.raw)
		}
	})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := h.srv.NewHTTPServer(lis.Addr().String())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() { _ = srv.Close() })

	reading := make(chan struct{}, 1)
	reads.arm(n, func(ctx context.Context) error {
		reading <- struct{}{}
		<-ctx.Done()
		return fmt.Errorf("agents: %w", ctx.Err())
	})
	type answer struct {
		code int
		body string
		err  error
	}
	answered := make(chan answer, 1)
	go func() {
		req, _ := http.NewRequest("GET", "http://"+lis.Addr().String()+"/v1/agents", nil)
		req.Header.Set("Authorization", "Bearer "+admin)
		req.Header.Set("X-Olivares-Tenant", tenant.String())
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			answered <- answer{err: err}
			return
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		answered <- answer{code: res.StatusCode, body: string(body)}
	}()
	select {
	case <-reading:
	case <-time.After(10 * time.Second):
		t.Fatal("the request never reached its handler's read")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown = %v", err)
	}
	select {
	case a := <-answered:
		if a.err != nil {
			t.Fatalf("the request in flight at Shutdown got no answer: %v", a.err)
		}
		if a.code != http.StatusInternalServerError || strings.Contains(a.body, "request_abandoned") {
			t.Errorf("a handler's read cut by Shutdown = %d %s, want the server's 500, not an abandoned request", a.code, strings.TrimSpace(a.body))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the request in flight at Shutdown was never answered")
	}
}

// grpcEngine serves the engine's gRPC surface on a real connection. answered carries what
// the engine itself answered each call, seen outside every interceptor of its own.
func grpcEngine(t *testing.T, h *harness) (apiv1.ControlPlaneClient, *grpc.Server, chan codes.Code) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	answered := make(chan codes.Code, 8)
	gs := h.srv.NewGRPCServer(grpc.ChainUnaryInterceptor(
		func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			resp, err := handler(ctx, req)
			answered <- status.Code(err)
			return resp, err
		}))
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return apiv1.NewControlPlaneClient(conn), gs, answered
}

func engineAnswered(t *testing.T, answered chan codes.Code) codes.Code {
	t.Helper()
	select {
	case got := <-answered:
		return got
	case <-time.After(10 * time.Second):
		t.Fatal("the engine never answered the call")
		return codes.Unknown
	}
}

// Finding 2 on gRPC, the same four cases and the stop. A handler's read that ends in a
// cancellation is Canceled only when the call's own client canceled it; under a client
// that is still there it stays the server's failure. The arm this pull request first
// added answered Canceled for every error that named a cancellation.
func TestGRPCHandlerReadIsCanceledOnlyWhenItsCallerLeft(t *testing.T) {
	h, reads, _, admin, tenant := handlerReadHarness(t)
	client, gs, answered := grpcEngine(t, h)
	authed := func(ctx context.Context) context.Context {
		return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+admin)
	}
	list := func(ctx context.Context) error {
		_, err := client.ListAgents(authed(ctx), &apiv1.ListAgentsRequest{Tenant: tenant.String()})
		return err
	}
	n := reads.whole(t, func() {
		if err := list(t.Context()); err != nil {
			t.Fatalf("list agents = %v", err)
		}
	})
	engineAnswered(t, answered)

	for _, tc := range readsTheServerEnded {
		reads.arm(n, tc.ends)
		if got := status.Code(list(t.Context())); got != tc.grpc {
			t.Errorf("%s: the client read %s, want %s", tc.name, got, tc.grpc)
		}
		if got := engineAnswered(t, answered); got != tc.grpc {
			t.Errorf("%s: the engine answered %s, want %s", tc.name, got, tc.grpc)
		}
	}

	// waits ends the read when the call's context ends, as a store read does.
	reading := make(chan struct{}, 1)
	waits := func(ctx context.Context) error {
		reading <- struct{}{}
		<-ctx.Done()
		return fmt.Errorf("agents: %w", ctx.Err())
	}

	// The client cancels during the handler's read.
	reads.arm(n, waits)
	ctx, leave := context.WithCancel(t.Context())
	go func() {
		<-reading
		leave()
	}()
	if got := status.Code(list(ctx)); got != codes.Canceled {
		t.Errorf("the caller left: the client's own view = %s, want Canceled", got)
	}
	if got := engineAnswered(t, answered); got != codes.Canceled {
		t.Errorf("the caller left: the engine answered %s, want Canceled", got)
	}

	// The call's own deadline passes during the read. Two timers hold that deadline, the
	// client's and the one gRPC gives the call on the server, and which ends the call's
	// context is a race between them: the server's own ends it as a deadline (Internal,
	// as before), the client's reset arrives as a cancellation (Canceled, the caller gave
	// up). Both were measured (jobs CGF7-wip1 and CGF7-wip2); neither is any other answer.
	reads.arm(n, waits)
	timed, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if got := status.Code(list(timed)); got != codes.DeadlineExceeded && got != codes.Internal && got != codes.Canceled {
		t.Errorf("the call's deadline: the client read %s, want its own DeadlineExceeded or the engine's answer", got)
	}
	<-reading
	if got := engineAnswered(t, answered); got != codes.Internal && got != codes.Canceled {
		t.Errorf("the call's deadline: the engine answered %s, want Internal (its own timer) or Canceled (the client's reset)", got)
	}

	// The engine stops its gRPC server with GracefulStop, which ends no call: one in
	// flight is read to its end and answered as it is.
	release := make(chan struct{})
	reads.arm(n, func(ctx context.Context) error {
		reading <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return fmt.Errorf("agents: %w", ctx.Err())
		}
	})
	done := make(chan error, 1)
	go func() { done <- list(t.Context()) }()
	<-reading
	stopped := make(chan struct{})
	go func() { gs.GracefulStop(); close(stopped) }()
	time.Sleep(200 * time.Millisecond) // long enough for a stop that ended the call to be seen
	close(release)
	if err := <-done; err != nil {
		t.Errorf("a call in flight at GracefulStop = %v, want its answer", err)
	}
	if got := engineAnswered(t, answered); got != codes.OK {
		t.Errorf("a call in flight at GracefulStop: the engine answered %s, want OK", got)
	}
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("GracefulStop did not return after its last call ended")
	}
}
