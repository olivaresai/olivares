// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// A collector's stream ends while an HTTP answer still uses the time of the stop: the collector has
// to hear what arrived before the budget is over and its stream is cut. No t.Parallel:
// waitAndShutdownFrom installs process signal handlers.
func TestAStopEndsTheCollectorsStreamsBesideAHeldRequest(t *testing.T) {
	over := make(chan struct{})
	entered := make(chan struct{})
	srv := grpc.NewServer()
	srv.RegisterService(&grpc.ServiceDesc{
		ServiceName: "olivares.test.Held", HandlerType: (*any)(nil),
		Streams: []grpc.StreamDesc{{StreamName: heldStreamDesc.StreamName, ClientStreams: true,
			Handler: func(any, grpc.ServerStream) error {
				close(entered)
				<-over
				return status.Error(codes.Unavailable, "stopping")
			}}},
	}, struct{}{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Stop()
	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	streamCtx, cancelStream := context.WithTimeout(context.Background(), shutdownDrainBudget/2)
	defer cancelStream()
	stream, err := conn.NewStream(streamCtx, &heldStreamDesc, "/olivares.test.Held/Push")
	if err != nil {
		t.Fatal(err)
	}
	<-entered

	asked, release := make(chan struct{}), make(chan struct{})
	httpSrv := &http.Server{ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(asked)
		<-release
	})}
	httpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = httpSrv.Serve(httpLn) }()
	go func() {
		if resp, err := http.Get("http://" + httpLn.Addr().String()); err == nil { //nolint:noctx // ends with the server
			_ = resp.Body.Close()
		}
	}()
	<-asked

	ctx, stop := context.WithCancel(context.Background())
	returned := make(chan error, 1)
	go func() {
		returned <- waitAndShutdownFrom(ctx, httpSrv, srv, nil, nil, nil, nil, nil, nil, nil, make(chan error), slog.New(slog.DiscardHandler), nil, func() { close(over) })
	}()
	stop()
	err = stream.RecvMsg(new(emptypb.Empty))
	if status.Code(err) != codes.Unavailable || status.Convert(err).Message() != "stopping" {
		t.Errorf("the collector's stream ended with %v while the request was held, want the server's own answer", err)
	}
	close(release)
	if err := <-returned; err != nil {
		t.Fatalf("waitAndShutdownFrom: %v", err)
	}
}
