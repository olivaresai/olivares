// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net"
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
	"github.com/olivaresai/olivares/core/auth"
)

// waitsForItsCaller is a scoped-grant engine whose read lasts until the call's context
// ends, the way a store read does when its caller cancels in the middle of it.
type waitsForItsCaller struct{ reading chan struct{} }

func (e waitsForItsCaller) Scoped(ctx context.Context, _ auth.Request) (auth.ScopedDecision, error) {
	e.reading <- struct{}{}
	<-ctx.Done()
	return auth.ScopedDecision{}, ctx.Err()
}

// on gRPC. A call its client cancels during the decision ended, on the server's
// side, as PermissionDenied with a recorded denial: the same closed answer REST gave as
// 403. The server's own answer for it is Canceled, and nothing is kept as a denial.
func TestAbandonedGRPCCallIsCanceledNotDenied(t *testing.T) {
	engine := waitsForItsCaller{reading: make(chan struct{})}
	recorder := new(recordedAuthorizations)
	h := newHarnessOpts(t, func(o *api.Options) {
		o.Authorizer = auth.NewAuthorizer(nil, auth.WithScopedGrants(engine))
		o.AuthorizationRecorder = recorder
	})
	// Setup and sign-in ask no scoped decision, so the engine is not entered before the call.
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "grpc-abandoned")

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// What the engine itself answered, seen outside every interceptor of its own.
	answered := make(chan codes.Code, 1)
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

	ctx, leave := context.WithCancel(metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+admin))
	go func() {
		<-engine.reading
		leave()
	}()
	_, err = apiv1.NewControlPlaneClient(conn).CreateAgent(ctx, &apiv1.CreateAgentRequest{Tenant: tenant.String(), Name: "a", Kind: "claude-code"})
	if status.Code(err) != codes.Canceled {
		t.Fatalf("the client's own view of its canceled call = %v, want Canceled", err)
	}
	select {
	case got := <-answered:
		if got != codes.Canceled {
			t.Errorf("the engine answered the abandoned call %s, want Canceled", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the engine never answered the abandoned call")
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	for _, r := range recorder.records {
		if r.Outcome == auth.EvidenceDeny {
			t.Errorf("the abandoned call was kept as a denied authorization of %s", r.Snapshot.Permission)
		}
	}
}

// refusesAsItsCallerLeaves is a policy overlay that reaches a refusal of agent:write, and
// reaches it while the call's client is canceling: it returns only once the cancellation
// has arrived on the server's side.
type refusesAsItsCallerLeaves struct {
	leave atomic.Pointer[func()]
}

func (p *refusesAsItsCallerLeaves) Evaluate(ctx context.Context, req auth.Request) (auth.Decision, error) {
	leave := p.leave.Load()
	if leave == nil || req.Permission != "agent:write" {
		return auth.Decision{Allow: true}, nil
	}
	(*leave)()
	<-ctx.Done()
	return auth.Decision{Allow: false, Reason: "not this person", Class: auth.ClassPolicy}, nil
}

// The gRPC twin of TestRefusalStaysARefusalWhenItsCallerLeaves. A refusal the engine
// reached stays PermissionDenied, and is kept in the authorization history, when the
// client cancels as it returns: the decision was made, and only a decision that was not
// is answered Canceled.
func TestGRPCRefusalStaysARefusalWhenItsCallerLeaves(t *testing.T) {
	policy := new(refusesAsItsCallerLeaves)
	recorder := new(recordedAuthorizations)
	h := newHarnessOpts(t, func(o *api.Options) {
		o.Authorizer = auth.NewAuthorizer(policy)
		o.AuthorizationRecorder = recorder
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "grpc-refused")
	client, _, answered := grpcEngine(t, h)

	ctx, cancel := context.WithCancel(metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+admin))
	defer cancel()
	leave := func() { cancel() }
	policy.leave.Store(&leave)
	_, err := client.CreateAgent(ctx, &apiv1.CreateAgentRequest{Tenant: tenant.String(), Name: "a", Kind: "claude-code"})
	if status.Code(err) != codes.Canceled {
		t.Fatalf("the client's own view of its canceled call = %v, want Canceled", err)
	}
	if got := engineAnswered(t, answered); got != codes.PermissionDenied {
		t.Errorf("a refusal whose caller left as it returned: the engine answered %s, want PermissionDenied", got)
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	kept := 0
	for _, r := range recorder.records {
		if r.Outcome == auth.EvidenceDeny && r.Snapshot.Permission == "agent:write" {
			kept++
		}
	}
	if kept != 1 {
		t.Errorf("the refusal of agent:write left %d records, want 1", kept)
	}
}
