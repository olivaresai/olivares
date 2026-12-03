// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/emptypb"
)

// heldStreamDesc is a client stream that, like IngestService.Push (core/api/ingest.go),
// receives until its client closes it. A connected collector never closes it on its own.
var heldStreamDesc = grpc.StreamDesc{StreamName: "Push", ClientStreams: true}

// TestWaitAndShutdownBoundsAnOpenGRPCStream holds: gRPC's GracefulStop waits for
// every open stream, so a collector's open ingest stream kept `serve stop` waiting
// forever, and the store and the last audit checkpoint were never closed. The stop now
// gives gRPC what is left of shutdownDrainBudget, then stops it. No t.Parallel:
// waitAndShutdown installs process signal handlers.
func TestWaitAndShutdownBoundsAnOpenGRPCStream(t *testing.T) {
	entered := make(chan struct{})
	var once sync.Once
	srv := grpc.NewServer()
	srv.RegisterService(&grpc.ServiceDesc{
		ServiceName: "olivares.test.Held",
		HandlerType: (*any)(nil),
		Streams: []grpc.StreamDesc{{
			StreamName:    heldStreamDesc.StreamName,
			ClientStreams: true,
			Handler: func(_ any, stream grpc.ServerStream) error {
				once.Do(func() { close(entered) })
				for {
					if err := stream.RecvMsg(new(emptypb.Empty)); err != nil {
						if errors.Is(err, io.EOF) {
							return stream.SendMsg(new(emptypb.Empty))
						}
						return err
					}
				}
			},
		}},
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
	streamCtx, closeStream := context.WithCancel(context.Background())
	defer closeStream() // a hung stop is released when the test ends
	stream, err := conn.NewStream(streamCtx, &heldStreamDesc, "/olivares.test.Held/Push")
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SendMsg(new(emptypb.Empty)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the held stream never reached its handler")
	}

	ctx, stop := context.WithCancel(context.Background())
	returned := make(chan error, 1)
	start := time.Now()
	go func() {
		returned <- waitAndShutdown(ctx, &http.Server{}, srv, nil, nil, nil, nil, nil, nil, nil, make(chan error), slog.New(slog.DiscardHandler))
	}()
	stop()
	select {
	case err := <-returned:
		if err != nil {
			t.Fatalf("waitAndShutdown: %v", err)
		}
		if elapsed := time.Since(start); elapsed > shutdownDrainBudget+time.Second {
			t.Fatalf("waitAndShutdown returned after %s, beyond the %s drain budget", elapsed, shutdownDrainBudget)
		}
	case <-time.After(shutdownDrainBudget + 5*time.Second):
		t.Fatalf("waitAndShutdown still waits %s after the stop on a gRPC stream its client never closes", shutdownDrainBudget+5*time.Second)
	}
	// The stream was ended by the stop, not by its client.
	if err := stream.RecvMsg(new(emptypb.Empty)); err == nil {
		t.Fatal("the held stream is still open after the stop")
	}
}
