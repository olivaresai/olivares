// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package nats

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p62FakeClient struct {
	batches [][]Msg
	err     error
	idx     int
	closed  bool
}

func (f *p62FakeClient) Next(ctx context.Context, _ int) ([]Msg, error) {
	if f.idx < len(f.batches) {
		b := f.batches[f.idx]
		f.idx++
		return b, nil
	}
	if f.err != nil {
		return nil, f.err
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (f *p62FakeClient) Close() error {
	f.closed = true
	return nil
}

type p62CollectSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *p62CollectSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

type p62TimeoutErr struct{}

func (p62TimeoutErr) Error() string   { return "i/o timeout" }
func (p62TimeoutErr) Timeout() bool   { return true }
func (p62TimeoutErr) Temporary() bool { return true }

func TestLoadConfigAndHostPortP62(t *testing.T) {
	// Missing required fields.
	if _, err := loadConfig(sdk.Config{}); err == nil {
		t.Error("expected error when servers is missing")
	}
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{"servers": "nats://a:4222"}}); err == nil {
		t.Error("expected error when stream is missing")
	}
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{"servers": "nats://a:4222", "stream": "ORDERS"}}); err == nil {
		t.Error("expected error when consumer is missing")
	}

	// Valid config with natss:// forces TLS and applies defaults for non-positive batch/expires.
	cfg, err := loadConfig(sdk.Config{Settings: map[string]string{
		"servers":  " natss://broker1:4222 , , nats://broker2 ",
		"stream":   "ORDERS",
		"consumer": "obs-c1",
		"batch":    "0",
		"expires":  "-1s",
	}})
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if len(cfg.servers) != 2 || cfg.streamRef != "ORDERS" || cfg.batch != defaultBatch || cfg.expires != defaultExpires || cfg.tls == nil {
		t.Fatalf("unexpected resolved config: %+v", cfg)
	}

	// hostPort cases.
	hpCases := []struct {
		in      string
		wantHP  string
		wantTLS bool
		wantErr bool
	}{
		{"broker.local", "broker.local:4222", false, false},
		{"nats://broker.local:5222", "broker.local:5222", false, false},
		{"natss://secure.local", "secure.local:4222", true, false},
		{"tls://secure.local:4443", "secure.local:4443", true, false},
		{"nats://", "", false, true},
	}
	for _, tc := range hpCases {
		hp, tlsFlag, err := hostPort(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("hostPort(%q) expected error", tc.in)
			}
			continue
		}
		if err != nil || hp != tc.wantHP || tlsFlag != tc.wantTLS {
			t.Errorf("hostPort(%q) = (%q, %v, %v), want (%q, %v, nil)", tc.in, hp, tlsFlag, err, tc.wantHP, tc.wantTLS)
		}
	}

	if got := splitCSV("  "); got != nil {
		t.Errorf("splitCSV blank = %v, want nil", got)
	}
}

func TestWireParsersAndFramingP62(t *testing.T) {
	for _, code := range []string{"404", "408", "409", "100", "503"} {
		if !isStatusCode(code) {
			t.Errorf("isStatusCode(%q) = false, want true", code)
		}
	}
	if isStatusCode("200") || isStatusCode("") {
		t.Error("unexpected true from isStatusCode")
	}

	v, a := parseControlLine("msg orders.new 1 5\r\n")
	if v != "MSG" || a != "orders.new 1 5" {
		t.Errorf("parseControlLine = (%q, %q)", v, a)
	}
	v, a = parseControlLine("PING\r\n")
	if v != "PING" || a != "" {
		t.Errorf("parseControlLine PING = (%q, %q)", v, a)
	}

	// parseMsgArgs valid & invalid.
	subj, rep, n, err := parseMsgArgs("orders.new 1 _INBOX.1 5")
	if err != nil || subj != "orders.new" || rep != "_INBOX.1" || n != 5 {
		t.Errorf("parseMsgArgs 4-tok = (%q, %q, %d, %v)", subj, rep, n, err)
	}
	if _, _, _, err := parseMsgArgs("bad"); err == nil {
		t.Error("expected error for malformed MSG args")
	}
	if _, _, _, err := parseMsgArgs("s 1 notanint"); err == nil {
		t.Error("expected error for non-integer MSG size")
	}

	// parseHMsgArgs valid & invalid.
	subj, rep, hl, tl, err := parseHMsgArgs("orders.new 1 _INBOX.2 12 17")
	if err != nil || subj != "orders.new" || rep != "_INBOX.2" || hl != 12 || tl != 17 {
		t.Errorf("parseHMsgArgs 5-tok = (%q, %q, %d, %d, %v)", subj, rep, hl, tl, err)
	}
	if _, _, _, _, err := parseHMsgArgs("s 1 20 10"); err == nil {
		t.Error("expected error when hdrLen > totalLen")
	}
	if _, _, _, _, err := parseHMsgArgs("s 1"); err == nil {
		t.Error("expected error for malformed HMSG args")
	}

	// readMsg and readHMsg with headers + status.
	m, err := readMsg(bufio.NewReader(strings.NewReader("hello\r\n")), "a.b 1 5")
	if err != nil || m.Subject != "a.b" || string(m.Data) != "hello" {
		t.Errorf("readMsg = (%+v, %v)", m, err)
	}
	hdr := "NATS/1.0 408 Request Timeout\r\nX-Test: val\r\n\r\n"
	hm, err := readHMsg(bufio.NewReader(strings.NewReader(hdr+"body\r\n")), "a.b 1 "+
		"45 49")
	if err != nil || hm.Status != "408" || hm.Header["X-Test"] != "val" || string(hm.Data) != "body" {
		t.Errorf("readHMsg = (%+v, %v)", hm, err)
	}
}

func TestHandshakeHelpersAndPipeNextP62(t *testing.T) {
	// readInfo valid & errors.
	info, err := readInfo(bufio.NewReader(strings.NewReader(`INFO {"tls_required":true,"headers":true}` + "\r\n")))
	if err != nil || !info.TLSRequired || !info.Headers {
		t.Fatalf("readInfo = (%+v, %v)", info, err)
	}
	if _, err := readInfo(bufio.NewReader(strings.NewReader("PING\r\n"))); err == nil {
		t.Error("readInfo should fail on non-INFO line")
	}
	if _, err := readInfo(bufio.NewReader(strings.NewReader("INFO {bad\r\n"))); err == nil {
		t.Error("readInfo should fail on invalid JSON")
	}

	// awaitPong valid, -ERR, and exhausted.
	if err := awaitPong(bufio.NewReader(strings.NewReader("+OK\r\nPING\r\nPONG\r\n"))); err != nil {
		t.Errorf("awaitPong valid: %v", err)
	}
	if err := awaitPong(bufio.NewReader(strings.NewReader("-ERR 'Authorization Violation'\r\n"))); err == nil {
		t.Error("awaitPong should fail on -ERR")
	}

	inbox, err := newInbox()
	if err != nil || !strings.HasPrefix(inbox, "_INBOX.") || len(inbox) != len("_INBOX.")+24 {
		t.Errorf("newInbox = (%q, %v)", inbox, err)
	}
	if !isTimeout(p62TimeoutErr{}) || isTimeout(errors.New("other")) {
		t.Error("isTimeout mismatch")
	}

	// In-memory net.Pipe test of natsConn.Next handling PING, MSG, and 408 status termination.
	cSide, sSide := net.Pipe()
	defer cSide.Close()
	defer sSide.Close()

	nc := &natsConn{
		cfg:     config{expires: 2 * time.Second},
		conn:    cSide,
		r:       bufio.NewReader(cSide),
		inbox:   "_INBOX.test",
		apiSubj: "$JS.API.CONSUMER.MSG.NEXT.S.C",
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		sr := bufio.NewReader(sSide)
		_, _ = sr.ReadString('\n') // PUB line
		_, _ = sr.ReadString('\n') // JSON body
		_, _ = sSide.Write([]byte("PING\r\n"))
		_, _ = sr.ReadString('\n') // PONG from client
		_, _ = sSide.Write([]byte("MSG orders.created 1 2\r\nok\r\n"))
		hdr := "NATS/1.0 408 Request Timeout\r\n\r\n"
		_, _ = sSide.Write([]byte("HMSG _INBOX.test 1 32 32\r\n" + hdr + "\r\n"))
	}()

	msgs, err := nc.Next(context.Background(), 4)
	<-done
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Subject != "orders.created" || string(msgs[0].Data) != "ok" {
		t.Fatalf("Next msgs = %+v", msgs)
	}
	if err := nc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := nc.Next(context.Background(), 1); err == nil {
		t.Error("Next on closed conn should fail")
	}
}

func TestObserveCloudEventsAndSubjectsP62(t *testing.T) {
	obs := &observer{streamRef: "ORDERS", consumerRef: "obs-1"}
	at := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	// Status frame or empty subject yields no edges.
	if edges := obs.observeMsg(Msg{Subject: "a.b", Status: "408"}, at); len(edges) != 0 {
		t.Errorf("status frame should emit 0 edges, got %d", len(edges))
	}
	if edges := obs.observeMsg(Msg{}, at); len(edges) != 0 {
		t.Errorf("empty subject should emit 0 edges, got %d", len(edges))
	}

	// Binary CloudEvent with datacontenttype split out.
	attrs, ct := splitContentType(map[string]string{
		"specversion":     "1.0",
		"id":              "evt-1",
		"source":          "svc://billing",
		"type":            "invoice.paid",
		"datacontenttype": "application/json",
	})
	if ct != "application/json" {
		t.Errorf("contentType = %q", ct)
	}
	if _, exists := attrs["datacontenttype"]; exists {
		t.Error("datacontenttype should be stripped from attrs")
	}

	binMsg := Msg{
		Subject: "orders.billing.paid",
		Header: map[string]string{
			"specversion":     "1.0",
			"id":              "evt-1",
			"source":          "svc://billing",
			"type":            "invoice.paid",
			"datacontenttype": "application/json",
		},
	}
	edges := obs.observeMsg(binMsg, at)
	// 1 stream->subject + 2 parent edges (orders.billing, orders) + 1 CE producer write edge = 4.
	if len(edges) != 4 {
		t.Fatalf("binary CE edges = %d, want 4", len(edges))
	}
	last := edges[len(edges)-1]
	if last.OriginRef != "svc://billing" || last.ToolRef != "invoice.paid" || last.Mode != model.ModeWrite {
		t.Errorf("unexpected CE edge: %+v", last)
	}

	// Structured CloudEvent JSON payload.
	structMsg := Msg{
		Subject: "events",
		Data:    []byte(`{"specversion":"1.0","id":"2","source":"svc://checkout","type":"order.placed","data":{"secret":"never-emitted"}}`),
	}
	edges = obs.observeMsg(structMsg, at)
	if len(edges) != 2 || edges[1].OriginRef != "svc://checkout" {
		t.Fatalf("structured CE edges = %+v", edges)
	}
	if looksStructuredCE([]byte(`plain text`)) {
		t.Error("plain text should not look like structured CE")
	}
}

func TestSourceGatherLifecycleP62(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	fake := &p62FakeClient{
		batches: [][]Msg{
			{{Subject: "orders.created"}},
		},
	}
	s := New()
	s.newClient = func(config) (jsClient, error) { return fake, nil }
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"servers":  "nats://localhost:4222",
		"stream":   "ORDERS",
		"consumer": "obs-p62",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p62CollectSink{}
	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()
	err := s.Gather(ctx, sink)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather err = %v, want context.Canceled", err)
	}
	if !fake.closed {
		t.Error("Gather must close jsClient on return")
	}
	// 1 attach edge + 1 stream->subject + 1 parent (orders->orders.created) = 3.
	if len(sink.edges) != 3 {
		t.Errorf("emitted edges = %d, want 3", len(sink.edges))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}
