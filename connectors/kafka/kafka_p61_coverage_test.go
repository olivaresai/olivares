// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kafka

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/cloudevents"
	"github.com/olivaresai/olivares/connectors/internal/kafkawire"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p61Consumer struct {
	topo     kafkawire.Topology
	topoErr  error
	batches  [][]kafkawire.Record
	pollErr  error
	pollIdx  int
	closed   bool
	onPolled func()
}

func (c *p61Consumer) Topology(context.Context) (kafkawire.Topology, error) {
	return c.topo, c.topoErr
}

func (c *p61Consumer) Poll(ctx context.Context) ([]kafkawire.Record, error) {
	if c.pollIdx < len(c.batches) {
		b := c.batches[c.pollIdx]
		c.pollIdx++
		return b, nil
	}
	if c.onPolled != nil {
		c.onPolled()
	}
	if c.pollErr != nil {
		return nil, c.pollErr
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (c *p61Consumer) Close() { c.closed = true }

type p61Producer struct {
	topic   string
	key     []byte
	value   []byte
	headers map[string][]byte
	err     error
	closed  bool
}

func (p *p61Producer) Produce(_ context.Context, topic string, key, value []byte, headers map[string][]byte) error {
	if p.err != nil {
		return p.err
	}
	p.topic, p.key, p.value, p.headers = topic, key, value, headers
	return nil
}

func (p *p61Producer) Close() { p.closed = true }

type p61Sink struct {
	obs []model.Observation
	err error
}

func (s *p61Sink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestLoadConfigDefaultsAndValidationP61(t *testing.T) {
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{"brokers": " , , "}}); err == nil {
		t.Fatal("expected error for blank brokers")
	}
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{
		"brokers":        "b1:9092",
		"sasl_mechanism": "gssapi",
	}}); err == nil {
		t.Fatal("expected error for unsupported sasl_mechanism")
	}

	for _, mech := range []string{"", "PLAIN", " scram-sha-256 ", "SCRAM-SHA-512"} {
		c, err := loadConfig(sdk.Config{Settings: map[string]string{
			"brokers":             "b1:9092, b2:9092",
			"topics":              "t1, , t2",
			"sasl_mechanism":      mech,
			"sasl_user":           "svc-user",
			"sasl_password":       "svc-pass",
			"schema_registry_url": "https://sr.example.com///",
		}})
		if err != nil {
			t.Fatalf("loadConfig(%q) failed: %v", mech, err)
		}
		if c.clusterRef != "b1:9092" || c.group != "olivares-observer" || c.egressSource != "/olivares/olivares" {
			t.Fatalf("unexpected defaults: %+v", c)
		}
		if c.registryURL != "https://sr.example.com" {
			t.Errorf("registryURL trailing slashes not trimmed: %q", c.registryURL)
		}
		wc := c.wireConfig()
		if len(wc.Brokers) != 2 || len(wc.Topics) != 2 || wc.SASLUser != "svc-user" {
			t.Fatalf("unexpected wireConfig: %+v", wc)
		}
	}

	if got := splitCSV("   "); got != nil {
		t.Fatalf("splitCSV whitespace = %v, want nil", got)
	}

	sd := New().Descriptor()
	od := NewOutput().Descriptor()
	if sd.Name != SourceName || sd.Type != sdk.TypeSource || len(sd.ConfigFields) == 0 {
		t.Fatalf("unexpected Source descriptor: %+v", sd)
	}
	if od.Name != OutputName || od.Type != sdk.TypeOutput || len(od.ConfigFields) == 0 {
		t.Fatalf("unexpected Output descriptor: %+v", od)
	}
}

func TestBasicAuthAndHashErrP61(t *testing.T) {
	if fn := basicAuth("", "secret"); fn != nil {
		t.Fatal("expected nil basicAuth func when user is empty")
	}
	fn := basicAuth("alice", "s3cr3t")
	if fn == nil {
		t.Fatal("expected non-nil basicAuth func")
	}
	req, err := http.NewRequest(http.MethodGet, "https://sr.example.com/subjects", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	fn(req)
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cr3t"))
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization = %q, want %q", got, want)
	}

	hNil := hashErr(nil)
	hErr := hashErr(errors.New("broker timeout"))
	if hNil == "" || hErr == "" || hNil == hErr {
		t.Fatalf("unexpected hashErr values: nil=%q err=%q", hNil, hErr)
	}

	if cli := buildRegistryClient(config{}); cli != nil {
		t.Fatal("expected nil registry client when URL is empty")
	}
	if cli := buildRegistryClient(config{registryURL: "https://sr.example.com", registryUser: "u", registryPass: "p"}); cli == nil {
		t.Fatal("expected non-nil registry client when URL is set")
	}
}

func TestObserverTopologyAndCloudEventBindingsP61(t *testing.T) {
	obs := &observer{clusterRef: "fallback-cluster"}
	at := time.Date(2026, 7, 2, 9, 0, 0, 0, time.UTC)

	edges := obs.observeTopology(kafkawire.Topology{
		Topics: []string{"payments", "ledger"},
		Groups: []kafkawire.GroupInfo{{Group: "risk-cg", Topics: []string{"payments"}}},
	}, at)
	if len(edges) != 4 {
		t.Fatalf("expected 4 topology edges, got %d", len(edges))
	}
	if edges[0].OriginRef != "fallback-cluster" {
		t.Errorf("expected fallback clusterRef, got %q", edges[0].OriginRef)
	}

	// Binary CloudEvent missing required ce_id is rejected; adding ce_id succeeds.
	binMissingID := kafkawire.Record{
		Topic: "payments",
		Headers: map[string][]byte{
			cloudevents.KafkaPrefix + "specversion": []byte("1.0"),
			cloudevents.KafkaPrefix + "source":      []byte("/svc/billing"),
			cloudevents.KafkaPrefix + "type":        []byte("com.example.Paid"),
		},
	}
	if _, ok := recognizeCloudEvent(binMissingID); ok {
		t.Fatal("expected binary CE without ce_id to be rejected")
	}
	binMissingID.Headers[cloudevents.KafkaPrefix+"id"] = []byte("evt-paid-1")
	if ev, ok := recognizeCloudEvent(binMissingID); !ok || ev.Source != "/svc/billing" {
		t.Fatalf("binary CE with ce_id failed: ok=%v ev=%+v", ok, ev)
	}

	// Structured CloudEvent detected by JSON specversion sniffing (no content-type header).
	structRec := kafkawire.Record{
		Topic: "payments",
		Value: []byte(`{"specversion":"1.0","id":"123","source":"/svc/invoicing","type":"com.example.Issued","data":{"amount":10}}`),
	}
	if !looksStructuredCE(structRec) {
		t.Fatal("expected looksStructuredCE to detect JSON specversion")
	}
	recEdges := obs.observeRecord(context.Background(), structRec, at)
	if len(recEdges) != 2 || recEdges[1].OriginRef != "/svc/invoicing" || recEdges[1].Mode != model.ModeWrite {
		t.Fatalf("unexpected structured CE edges: %+v", recEdges)
	}

	// Plain JSON without specversion must not be treated as a CloudEvent.
	plainRec := kafkawire.Record{Topic: "payments", Value: []byte(`{"hello":"world"}`)}
	if looksStructuredCE(plainRec) {
		t.Fatal("plain JSON should not look like a structured CloudEvent")
	}
	if _, ok := recognizeCloudEvent(plainRec); ok {
		t.Fatal("plain JSON should not be recognized as CloudEvent")
	}

	hm := headersToStrings(map[string][]byte{"k1": []byte("v1")})
	if hm["k1"] != "v1" {
		t.Fatalf("headersToStrings = %v", hm)
	}
}

func TestSourceGatherErrorsAndTopologyFailureP61(t *testing.T) {
	// newConsumer error surfaces directly.
	dialErr := errors.New("dial refused")
	sDial := New()
	sDial.newConsumer = func(config) (kafkawire.Consumer, error) { return nil, dialErr }
	if err := sDial.Open(context.Background(), sdk.Config{Settings: map[string]string{"brokers": "b:9092"}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := sDial.Gather(context.Background(), &p61Sink{}); !errors.Is(err, dialErr) {
		t.Fatalf("expected dial error, got %v", err)
	}

	// Topology failure emits a health finding and continues to Poll; Poll error is returned.
	pollErr := errors.New("poll broken")
	fc := &p61Consumer{
		topoErr: errors.New("metadata timeout"),
		pollErr: pollErr,
	}
	s := New()
	s.newConsumer = func(config) (kafkawire.Consumer, error) { return fc, nil }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"brokers": "b:9092", "topology_scan": "true"}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &p61Sink{}
	if err := s.Gather(context.Background(), sink); !errors.Is(err, pollErr) {
		t.Fatalf("expected pollErr, got %v", err)
	}
	if !fc.closed {
		t.Fatal("expected consumer to be closed on Gather return")
	}
	if len(sink.obs) != 1 {
		t.Fatalf("expected 1 health finding, got %d", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.Kind != "health" || f.Severity != model.SeverityMedium || strings.Contains(f.Title, "metadata timeout") {
		t.Fatalf("unexpected health finding: %+v", sink.obs[0])
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Source.Close: %v", err)
	}

	// Sink emit error stops Gather immediately.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fc2 := &p61Consumer{
		batches:  [][]kafkawire.Record{{{Topic: "t1"}}},
		onPolled: cancel,
	}
	s2 := New()
	s2.newConsumer = func(config) (kafkawire.Consumer, error) { return fc2, nil }
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"brokers": "b:9092", "topology_scan": "false"}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	emitErr := errors.New("sink failed")
	if err := s2.Gather(ctx, &p61Sink{err: emitErr}); !errors.Is(err, emitErr) {
		t.Fatalf("expected sink emit error, got %v", err)
	}
}

func TestOutputLifecycleAndBinaryStructuredEgressP61(t *testing.T) {
	o := NewOutput()
	if err := o.Notify(context.Background(), sdk.Notification{Type: "finding.reported", Title: "x"}); err == nil {
		t.Fatal("expected error calling Notify before Open")
	}
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{"brokers": "b:9092"}}); err == nil {
		t.Fatal("expected error when egress_topic is missing")
	}

	prodErr := errors.New("producer dial failed")
	oErr := NewOutput()
	oErr.newProducer = func(config) (kafkawire.Producer, error) { return nil, prodErr }
	if err := oErr.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"brokers":      "b:9092",
		"egress_topic": "out.events",
	}}); !errors.Is(err, prodErr) {
		t.Fatalf("expected producer error, got %v", err)
	}

	fp := &p61Producer{}
	oBin := NewOutput()
	oBin.newProducer = func(config) (kafkawire.Producer, error) { return fp, nil }
	if err := oBin.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"brokers":       "b:9092",
		"egress_topic":  "out.events",
		"egress_source": "/custom/source",
		"binary_egress": "true",
	}}); err != nil {
		t.Fatalf("Open binary output: %v", err)
	}
	if err := oBin.Notify(context.Background(), sdk.Notification{Type: "finding.reported", Title: "alert", Severity: model.SeverityHigh}); err != nil {
		t.Fatalf("Notify binary: %v", err)
	}
	if fp.topic != "out.events" || string(fp.headers["ce_source"]) != "/custom/source" {
		t.Fatalf("unexpected binary egress output: topic=%q headers=%v", fp.topic, fp.headers)
	}
	if err := oBin.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !fp.closed {
		t.Fatal("expected producer Close to be called")
	}
	// Second Close is a safe no-op.
	if err := oBin.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	id1, err := newEventID()
	if err != nil || len(id1) != 32 {
		t.Fatalf("newEventID #1 = (%q, %v)", id1, err)
	}
	id2, err := newEventID()
	if err != nil || id1 == id2 {
		t.Fatalf("newEventID #2 = (%q, %v), collision with %q", id2, err, id1)
	}
}
