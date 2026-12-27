// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cowork

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

// awaySink is an engine that takes nothing until it is back, like a server that a collector
// has lost.
type awaySink struct {
	fakeSink
	back chan struct{}
}

func (a *awaySink) Emit(ctx context.Context, o model.Observation) error {
	select {
	case <-a.back:
		return a.fakeSink.Emit(ctx, o)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// A session waits for its exporter. It is answered while the engine is away, and what it
// reported arrives when the engine is back.
func TestExporterDoesNotWaitForTheEngine(t *testing.T) {
	s := New()
	if err := s.Open(t.Context(), sdk.Config{Settings: map[string]string{
		cfgEnableHTTP: "true", cfgHTTPAddr: "127.0.0.1:0",
	}}); err != nil {
		t.Fatalf("open: %v", err)
	}
	base := "http://" + s.httpLis.Addr().String()
	sink := &awaySink{back: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Gather(ctx, sink) }()

	const requests = 3000
	records := make([]*logspb.LogRecord, requests)
	for i := range records {
		records[i] = logRecord(evtAPIRequest, testTime.Add(time.Duration(i)*time.Millisecond),
			kvStr(attrModel, "claude-opus-4-8"), kvDouble(attrCostUSD, 0.05), kvInt(attrInputTokens, 900))
	}
	batch, err := proto.Marshal(exportLogs(coworkRes(), records...))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Post(base+"/v1/logs", "application/x-protobuf", bytes.NewReader(batch))
	if err != nil {
		t.Errorf("the exporter was not answered while the engine was away: %v", err)
	} else {
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("the exporter was answered %d, want 200", resp.StatusCode)
		}
	}

	close(sink.back)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Gather: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Gather did not return")
	}
	if n := len(sink.costs()); n != requests {
		t.Errorf("%d cost samples arrived, want %d", n, requests)
	}
}
