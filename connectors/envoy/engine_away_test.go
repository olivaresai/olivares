// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"context"
	"errors"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

// awaySink is an engine that takes nothing until it is back, like a server that a collector
// has lost.
type awaySink struct {
	capturingSink
	back chan struct{}
}

func (a *awaySink) Emit(ctx context.Context, o model.Observation) error {
	select {
	case <-a.back:
		return a.capturingSink.Emit(ctx, o)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Envoy holds a request until the filters answer. They answer while the engine is away, and
// what they observed arrives when it is back.
func TestFiltersDoNotWaitForTheEngine(t *testing.T) {
	src := New()
	if err := src.Open(t.Context(), sdk.Config{Settings: map[string]string{
		"listen_addr": "127.0.0.1:0", "services": "ext_authz,ext_proc",
	}}); err != nil {
		t.Fatalf("open: %v", err)
	}
	addr := src.lis.Addr().String()
	sink := &awaySink{back: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- src.Gather(ctx, sink) }()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	asked, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()

	verdict, err := authv3.NewAuthorizationClient(conn).Check(asked, &authv3.CheckRequest{
		Attributes: &authv3.AttributeContext{Request: &authv3.AttributeContext_Request{
			Http: &authv3.AttributeContext_HttpRequest{Host: "api.example.com", Method: "GET"},
		}},
	})
	if err != nil || verdict.GetOkResponse() == nil {
		t.Errorf("ext_authz while the engine was away: %v, %v, want an OK", verdict, err)
	}

	asked, stop = context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	stream, err := extprocv3.NewExternalProcessorClient(conn).Process(asked)
	if err == nil {
		err = stream.Send(&extprocv3.ProcessingRequest{Request: &extprocv3.ProcessingRequest_RequestHeaders{
			RequestHeaders: &extprocv3.HttpHeaders{Headers: &corev3.HeaderMap{Headers: []*corev3.HeaderValue{
				hdr(":authority", "models.example.com"), hdr(":method", "POST"),
			}}},
		}})
	}
	var phase *extprocv3.ProcessingResponse
	if err == nil {
		phase, err = stream.Recv()
	}
	if err != nil || phase.GetRequestHeaders() == nil {
		t.Errorf("ext_proc while the engine was away: %v, %v, want its answer to the request headers", phase, err)
	}
	stop() // ends the stream, as Envoy does with the transaction

	close(sink.back)
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("Gather: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Gather did not return")
	}
	var seen []string
	for _, e := range sink.edges() {
		seen = append(seen, e.ResourceRef)
	}
	if len(seen) != 2 || seen[0] != "api.example.com" || seen[1] != "models.example.com" {
		t.Errorf("observed %v, want both requests", seen)
	}
}
