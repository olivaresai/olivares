// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claude

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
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

// A session waits for its exporter and a tool call for its hook. Both are answered while the
// engine is away, and what they reported arrives when it is back.
func TestExporterAndHookDoNotWaitForTheEngine(t *testing.T) {
	s := New()
	if err := s.Open(t.Context(), sdk.Config{Settings: map[string]string{
		cfgEnableGRPC: "false", cfgEnableHTTP: "true", cfgHTTPAddr: "127.0.0.1:0",
		cfgEnforcement: `{"rules":[{"tool":"Bash","decision":"deny","reason":"no shell here"}]}`,
	}}); err != nil {
		t.Fatalf("open: %v", err)
	}
	base := "http://" + s.httpLis.Addr().String()
	sink := &awaySink{back: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Gather(ctx, sink) }()

	client := &http.Client{Timeout: 10 * time.Second}
	post := func(path, contentType string, body []byte) string {
		resp, err := client.Post(base+path, contentType, bytes.NewReader(body))
		if err != nil {
			t.Errorf("%s was not answered while the engine was away: %v", path, err)
			return ""
		}
		defer func() { _ = resp.Body.Close() }()
		answer, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Errorf("%s answered %d %q (%v), want 200", path, resp.StatusCode, answer, err)
		}
		return string(answer)
	}

	const requests = 3000
	records := make([]*logspb.LogRecord, requests)
	for i := range records {
		records[i] = logRecord(evtAPIRequest, testTime.Add(time.Duration(i)*time.Millisecond),
			kvStr(attrModel, "claude-opus-4-8"), kvDouble(attrCostUSD, 0.05), kvInt(attrInputTokens, 900))
	}
	batch, err := proto.Marshal(exportLogs([]*commonpb.KeyValue{kvStr(attrSessionID, "sess-away")}, records...))
	if err != nil {
		t.Fatal(err)
	}
	post("/v1/logs", "application/x-protobuf", batch)
	if answer := post("/hooks", "application/json", []byte(
		`{"session_id":"sess-away","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls"}}`,
	)); !strings.Contains(answer, `"deny"`) {
		t.Errorf("the hook was answered %q, want its deny", answer)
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
	var gates int
	for _, f := range sink.findings() {
		switch f.Kind {
		case findingKindEnforcement:
			gates++
		case "self_audit":
			if strings.Contains(f.Title, "lost") {
				t.Errorf("a loss was reported although everything fitted: %q", f.Title)
			}
		}
	}
	if gates != 1 {
		t.Errorf("%d enforcement findings arrived, want 1", gates)
	}
}
