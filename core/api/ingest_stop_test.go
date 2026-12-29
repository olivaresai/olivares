// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/secure"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
	sdkplugin "github.com/olivaresai/olivares/sdk/plugin"
	olv1 "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

// gatedPublisher holds each Ingest until the test lets it end, with the error it gives.
type gatedPublisher struct {
	entered chan struct{}
	end     chan error
}

func (p *gatedPublisher) Ingest(context.Context, string, string, sdkmodel.Observation) error {
	p.entered <- struct{}{}
	return <-p.end
}

// A stop of the server ends a collector's stream at once, between two observations, and the trailer
// says how many were taken: the one under way is finished and counted, the ones after it are not.
func TestIngestEndsAtAStopAndSaysHowManyItTook(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "stop")
	cr := h.do("POST", "/v1/users", admin, map[string]any{"email": "stop@acme.com", "password": "ingestpass123", "tenant": tenant.String(), "role": auth.RoleAdmin}, nil)
	if cr.code != http.StatusCreated {
		t.Fatalf("create user = %d %s", cr.code, cr.raw)
	}
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "stop@acme.com", "password": "ingestpass123"}, nil)
	if lr.code != http.StatusOK {
		t.Fatalf("login = %d %s", lr.code, lr.raw)
	}
	pub := &gatedPublisher{entered: make(chan struct{}, 16), end: make(chan error, 16)}
	var client olv1.IngestServiceClient // of the server that start began last
	start := func(token string) (*api.Server, *grpc.Server, olv1.IngestService_PushClient) {
		srv, err := api.New(api.Options{
			Store: h.st, Authenticator: h.authr, Authorizer: auth.NewAuthorizer(nil),
			Signer: h.signer, SetupToken: secure.NewSetupToken(filepath.Join(t.TempDir(), "s.token")),
			Version: "test", Ingest: pub,
		})
		if err != nil {
			t.Fatal(err)
		}
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		gs := srv.NewGRPCServer()
		go func() { _ = gs.Serve(lis) }()
		t.Cleanup(gs.Stop)
		conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		t.Cleanup(cancel)
		client = olv1.NewIngestServiceClient(conn)
		stream, err := client.Push(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token))
		if err != nil {
			t.Fatal(err)
		}
		return srv, gs, stream
	}
	obs, err := sdkplugin.ObservationToPB(sdkmodel.EdgeObservation{
		OriginRef: "claude", ResourceKind: "postgres.table", ResourceRef: "public.t",
		Mode: sdkmodel.ModeRead, Source: sdkmodel.SignalOTEL, ObservedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(stream olv1.IngestService_PushClient, n int) {
		for range n {
			if err := stream.Send(&olv1.IngestEnvelope{Tenant: tenant.String(), Source: "edge", Observation: obs}); err != nil {
				t.Fatal(err)
			}
		}
	}
	wantEnd := func(stream olv1.IngestService_PushClient, code codes.Code, taken ...string) {
		t.Helper()
		err := stream.RecvMsg(new(olv1.IngestSummary))
		if status.Code(err) != code {
			t.Fatalf("the stream ended with %v, want %s", err, code)
		}
		got := stream.Trailer().Get(sdkplugin.IngestTakenTrailer)
		if len(got) != len(taken) || len(got) == 1 && got[0] != taken[0] {
			t.Fatalf("the trailer says %v were taken, want %v", got, taken)
		}
	}
	token := lr.body["token"].(string)

	t.Run("a stop", func(t *testing.T) {
		srv, gs, stream := start(token)
		send(stream, 5)
		pub.end <- nil
		<-pub.entered // the first
		<-pub.entered // the second is under way
		srv.EndIngest()
		stopped := make(chan struct{})
		go func() { defer close(stopped); gs.GracefulStop() }()
		time.Sleep(50 * time.Millisecond)
		pub.end <- nil
		wantEnd(stream, codes.Unavailable, "2")
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
			t.Fatal("the graceful stop still waits for the collector's stream")
		}
	})
	t.Run("an observation that was only half taken", func(t *testing.T) {
		_, _, stream := start(token)
		send(stream, 2)
		pub.end <- nil
		pub.end <- errors.New("cut")
		<-pub.entered
		<-pub.entered
		if err := stream.RecvMsg(new(olv1.IngestSummary)); err == nil {
			t.Fatal("the failed observation did not end the stream")
		}
		if got := stream.Trailer().Get(sdkplugin.IngestTakenTrailer); len(got) != 0 {
			t.Fatalf("the trailer counts %v, and nobody knows that", got)
		}
	})
	t.Run("a stream that is refused", func(t *testing.T) {
		_, _, stream := start("not-a-token")
		wantEnd(stream, codes.Unauthenticated, "0")
	})
	// A machine that is retired: its token is revoked while its collector is connected and quiet.
	t.Run("a token that is revoked", func(t *testing.T) {
		t.Cleanup(api.SetStandingTimingForTest(20*time.Millisecond, time.Minute))
		issued := h.do("POST", "/v1/tokens", admin, map[string]any{"name": "edge", "tenant": tenant.String(), "role": auth.RoleAdmin}, nil)
		if issued.code != http.StatusCreated {
			t.Fatalf("issue a token = %d %s", issued.code, issued.raw)
		}
		_, _, stream := start(issued.body["token"].(string))
		send(stream, 1)
		pub.end <- nil
		<-pub.entered
		if r := h.do("DELETE", "/v1/tokens/"+issued.body["id"].(string), admin, nil, nil); r.code != http.StatusNoContent {
			t.Fatalf("revoke = %d %s", r.code, r.raw)
		}
		wantEnd(stream, codes.Unauthenticated, "1")
	})
	// Nothing of a collector that went away stays: the graceful stop waits for every handler.
	t.Run("collectors that went away", func(t *testing.T) {
		_, gs, stream := start(token)
		send(stream, 1)
		pub.end <- nil
		<-pub.entered
		for range 12 {
			ctx, leave := context.WithCancel(metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+token))
			gone, err := client.Push(ctx)
			if err != nil {
				t.Fatal(err)
			}
			send(gone, 1)
			pub.end <- nil
			<-pub.entered
			leave()
		}
		if _, err := stream.CloseAndRecv(); err != nil {
			t.Fatal(err)
		}
		stopped := make(chan struct{})
		go func() { defer close(stopped); gs.GracefulStop() }()
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
			t.Fatal("the server still waits for the stream of a collector that is gone")
		}
	})
}
