// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package github

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/olivaresai/olivares/sdk/plugin"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

// pushedCore is the core's end of a collector's push.
type pushedCore struct {
	pb.UnimplementedIngestServiceServer
	got chan string
}

func (c *pushedCore) Push(stream pb.IngestService_PushServer) error {
	for {
		env, err := stream.Recv()
		if err != nil {
			return err
		}
		c.got <- env.GetSource()
	}
}

// In a collector, every delivery goes to the core on the same stream, and each ends with its
// own request.
func TestWebhookDeliveriesReachTheCoreOneAfterAnother(t *testing.T) {
	payload, err := os.ReadFile("testdata/push.json")
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	core := &pushedCore{got: make(chan string, 1)}
	gs := grpc.NewServer()
	pb.RegisterIngestServiceServer(gs, core)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	sink := plugin.NewIngestSink(pb.NewIngestServiceClient(conn), "tenant-1", "github-edge")
	receiver := httptest.NewServer(openSource(t).handleWebhook(sink))
	t.Cleanup(receiver.Close)

	for i := range 4 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, receiver.URL, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Hub-Signature-256", signPayload(payload, "test-secret"))
		req.Header.Set("X-GitHub-Event", "push")
		req.Header.Set("X-GitHub-Delivery", fmt.Sprintf("delivery-%d", i))
		resp, err := receiver.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("delivery %d was answered %d, want 200", i, resp.StatusCode)
		}
		select {
		case source := <-core.got:
			if source != "github-edge" {
				t.Fatalf("the core received an observation of %q, want github-edge", source)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("delivery %d did not reach the core", i)
		}
		time.Sleep(50 * time.Millisecond) // a stream tied to that request has ended by now
	}
}
