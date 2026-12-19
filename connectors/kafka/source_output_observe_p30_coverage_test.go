// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kafka

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/cloudevents"
	"github.com/olivaresai/olivares/connectors/internal/kafkawire"
	"github.com/olivaresai/olivares/connectors/internal/schemaregistry"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p30Sink struct {
	items []model.Observation
	err   error
}

func (s *p30Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.items = append(s.items, obs)
	return nil
}

type p30FakeConsumer struct {
	topo    kafkawire.Topology
	topoErr error
	batches [][]kafkawire.Record
	pollErr error
	idx     int
	closed  bool
}

func (f *p30FakeConsumer) Topology(_ context.Context) (kafkawire.Topology, error) {
	if f.topoErr != nil {
		return kafkawire.Topology{}, f.topoErr
	}
	return f.topo, nil
}

func (f *p30FakeConsumer) Poll(ctx context.Context) ([]kafkawire.Record, error) {
	if f.pollErr != nil {
		return nil, f.pollErr
	}
	if f.idx < len(f.batches) {
		b := f.batches[f.idx]
		f.idx++
		return b, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (f *p30FakeConsumer) Close() { f.closed = true }

type p30ProducedMsg struct {
	topic   string
	key     []byte
	value   []byte
	headers map[string][]byte
}

type p30FakeProducer struct {
	msgs   []p30ProducedMsg
	err    error
	closed bool
}

func (f *p30FakeProducer) Produce(_ context.Context, topic string, key, value []byte, headers map[string][]byte) error {
	if f.err != nil {
		return f.err
	}
	f.msgs = append(f.msgs, p30ProducedMsg{
		topic:   topic,
		key:     key,
		value:   value,
		headers: headers,
	})
	return nil
}

func (f *p30FakeProducer) Close() { f.closed = true }

func TestSourceDescriptorOpenCloseP30(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != SourceName || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if len(desc.ConfigFields) == 0 {
		t.Fatal("expected non-empty ConfigFields")
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("Open without brokers succeeded, want error")
	}

	err := src.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"brokers":             "broker1:9092,broker2:9092",
			"cluster_ref":         "prod-kafka",
			"schema_registry_url": "http://127.0.0.1:8081",
		},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if src.obs == nil || src.obs.clusterRef != "prod-kafka" || src.obs.sr == nil {
		t.Fatalf("unexpected observer after Open: %+v", src.obs)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestSourceGatherTopologyAndRecordsP30(t *testing.T) {
	srSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/schemas/ids/42":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"schemaType":"AVRO","subject":"orders-value","version":1,"schema":"{\"type\":\"record\",\"name\":\"OrderCreated\",\"namespace\":\"acme.orders\",\"fields\":[]}"}`))
		case "/schemas/ids/42/versions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"subject":"orders-value","version":1}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srSrv.Close()

	confluentVal := make([]byte, 9)
	confluentVal[0] = 0x00
	binary.BigEndian.PutUint32(confluentVal[1:5], 42)
	copy(confluentVal[5:], []byte("data"))

	var guid [16]byte
	for i := range guid {
		guid[i] = byte(i + 1)
	}

	cons := &p30FakeConsumer{
		topo: kafkawire.Topology{
			Topics: []string{"orders"},
			Groups: []kafkawire.GroupInfo{{Group: "billing-cg", Topics: []string{"orders"}, Members: 2}},
		},
		batches: [][]kafkawire.Record{
			{
				{
					Topic: "orders",
					Headers: map[string][]byte{
						cloudevents.KafkaPrefix + "id":          []byte("evt-1"),
						cloudevents.KafkaPrefix + "specversion": []byte("1.0"),
						cloudevents.KafkaPrefix + "source":      []byte("/svc/checkout"),
						cloudevents.KafkaPrefix + "type":        []byte("com.acme.order.placed"),
					},
					Value: confluentVal,
				},
				{
					Topic: "audit",
					Headers: map[string][]byte{
						"x-schema-guid": guid[:],
					},
					Value: []byte(`{"specversion":"1.0","id":"evt-2","source":"/svc/audit","type":"com.acme.audit.logged"}`),
				},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	src := New()
	src.newConsumer = func(config) (kafkawire.Consumer, error) { return cons, nil }
	if err := src.Open(ctx, sdk.Config{
		Settings: map[string]string{
			"brokers":                     "localhost:9092",
			"cluster_ref":                 "cluster-a",
			"topology_scan":               "true",
			"schema_registry_url":         srSrv.URL,
			"schema_registry_guid_header": "x-schema-guid",
		},
	}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	sink := &p30Sink{}
	cons.pollErr = nil
	// Cancel as soon as second Poll is reached by using a custom wrapper.
	origCons := cons
	pollCalls := 0
	src.newConsumer = func(config) (kafkawire.Consumer, error) {
		return &p30CancelAfterBatchesConsumer{
			inner:  origCons,
			cancel: cancel,
			calls:  &pollCalls,
		}, nil
	}

	err := src.Gather(ctx, sink)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather error = %v, want context.Canceled", err)
	}
	if !origCons.closed {
		t.Error("expected consumer Close to be called")
	}

	var sawRead, sawCEWrite, sawContract bool
	for _, obs := range sink.items {
		edge, ok := obs.(model.EdgeObservation)
		if !ok {
			continue
		}
		if edge.OriginKind == kindGroup && edge.OriginRef == "billing-cg" && edge.Mode == model.ModeRead {
			sawRead = true
		}
		if edge.OriginKind == "identity" && edge.OriginRef == "/svc/checkout" && edge.Mode == model.ModeWrite {
			sawCEWrite = true
		}
		if edge.ResourceKind == kindContract && edge.OriginRef == "orders" && edge.ResourceRef == "orders-value" {
			sawContract = true
		}
	}
	if !sawRead || !sawCEWrite || !sawContract {
		t.Fatalf("missing expected edges: read=%v ceWrite=%v contract=%v (total=%d)", sawRead, sawCEWrite, sawContract, len(sink.items))
	}
}

type p30CancelAfterBatchesConsumer struct {
	inner  *p30FakeConsumer
	cancel context.CancelFunc
	calls  *int
}

func (c *p30CancelAfterBatchesConsumer) Topology(ctx context.Context) (kafkawire.Topology, error) {
	return c.inner.Topology(ctx)
}

func (c *p30CancelAfterBatchesConsumer) Poll(ctx context.Context) ([]kafkawire.Record, error) {
	*c.calls++
	if *c.calls > len(c.inner.batches) {
		c.cancel()
		return nil, ctx.Err()
	}
	return c.inner.Poll(ctx)
}

func (c *p30CancelAfterBatchesConsumer) Close() { c.inner.Close() }

func TestSourceGatherErrorsP30(t *testing.T) {
	t.Run("consumer factory error", func(t *testing.T) {
		wantErr := errors.New("dial failed")
		src := New()
		src.newConsumer = func(config) (kafkawire.Consumer, error) { return nil, wantErr }
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"brokers": "b:9092"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := src.Gather(context.Background(), &p30Sink{}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather error = %v, want %v", err, wantErr)
		}
	})

	t.Run("topology error emits health finding then poll error returns", func(t *testing.T) {
		pollErr := errors.New("poll broken")
		cons := &p30FakeConsumer{
			topoErr: errors.New("admin timeout"),
			pollErr: pollErr,
		}
		src := New()
		src.newConsumer = func(config) (kafkawire.Consumer, error) { return cons, nil }
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"brokers": "b:9092", "topology_scan": "true"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p30Sink{}
		err := src.Gather(context.Background(), sink)
		if !errors.Is(err, pollErr) {
			t.Fatalf("Gather error = %v, want %v", err, pollErr)
		}
		if len(sink.items) != 1 {
			t.Fatalf("expected 1 health finding, got %d", len(sink.items))
		}
		finding, ok := sink.items[0].(model.FindingReport)
		if !ok || finding.Kind != "health" || finding.DetailHash == "" {
			t.Fatalf("unexpected finding: %+v", sink.items[0])
		}
	})
}

func TestOutputDescriptorOpenNotifyCloseP30(t *testing.T) {
	out := NewOutput()
	desc := out.Descriptor()
	if desc.Name != OutputName || desc.Type != sdk.TypeOutput {
		t.Fatalf("unexpected output descriptor: %+v", desc)
	}

	if err := out.Notify(context.Background(), sdk.Notification{Title: "hello"}); err == nil {
		t.Fatal("Notify before Open succeeded, want error")
	}

	if err := out.Open(context.Background(), sdk.Config{Settings: map[string]string{"brokers": "b:9092"}}); err == nil {
		t.Fatal("Open without egress_topic succeeded, want error")
	}

	prodErr := errors.New("producer init failed")
	out.newProducer = func(config) (kafkawire.Producer, error) { return nil, prodErr }
	if err := out.Open(context.Background(), sdk.Config{Settings: map[string]string{"brokers": "b:9092", "egress_topic": "out"}}); !errors.Is(err, prodErr) {
		t.Fatalf("Open error = %v, want %v", err, prodErr)
	}

	t.Run("structured mode", func(t *testing.T) {
		fp := &p30FakeProducer{}
		o := NewOutput()
		o.newProducer = func(config) (kafkawire.Producer, error) { return fp, nil }
		if err := o.Open(context.Background(), sdk.Config{
			Settings: map[string]string{
				"brokers":       "b:9092",
				"egress_topic":  "olivares-events",
				"egress_source": "/olivares/test",
				"binary_egress": "false",
			},
		}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		n := sdk.Notification{
			Type:     "finding.reported",
			Title:    "Policy drift",
			Body:     "details",
			Severity: model.SeverityHigh,
			Time:     time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC),
		}
		if err := o.Notify(context.Background(), n); err != nil {
			t.Fatalf("Notify: %v", err)
		}
		if len(fp.msgs) != 1 {
			t.Fatalf("produced %d messages, want 1", len(fp.msgs))
		}
		msg := fp.msgs[0]
		if msg.topic != "olivares-events" {
			t.Errorf("topic = %q, want olivares-events", msg.topic)
		}
		if string(msg.headers["content-type"]) != cloudevents.ContentTypeStructured {
			t.Errorf("content-type = %q", string(msg.headers["content-type"]))
		}
		var parsed map[string]any
		if err := json.Unmarshal(msg.value, &parsed); err != nil {
			t.Fatalf("structured payload invalid JSON: %v", err)
		}
		if parsed["source"] != "/olivares/test" {
			t.Errorf("source = %v, want /olivares/test", parsed["source"])
		}
		if err := o.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if !fp.closed {
			t.Error("expected producer to be closed")
		}
		if err := o.Close(context.Background()); err != nil {
			t.Fatalf("second Close: %v", err)
		}
	})

	t.Run("binary mode", func(t *testing.T) {
		fp := &p30FakeProducer{}
		o := NewOutput()
		o.newProducer = func(config) (kafkawire.Producer, error) { return fp, nil }
		if err := o.Open(context.Background(), sdk.Config{
			Settings: map[string]string{
				"brokers":       "b:9092",
				"egress_topic":  "olivares-bin",
				"egress_source": "/olivares/bin",
				"binary_egress": "true",
			},
		}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := o.Notify(context.Background(), sdk.Notification{Type: "finding.reported", Title: "Alert"}); err != nil {
			t.Fatalf("Notify: %v", err)
		}
		if len(fp.msgs) != 1 {
			t.Fatalf("produced %d messages, want 1", len(fp.msgs))
		}
		if got := string(fp.msgs[0].headers[cloudevents.KafkaPrefix+"source"]); got != "/olivares/bin" {
			t.Errorf("ce_source = %q, want /olivares/bin", got)
		}
	})
}

func TestObserveHelpersP30(t *testing.T) {
	if buildRegistryClient(config{}) != nil {
		t.Error("buildRegistryClient with empty URL should return nil")
	}
	if buildRegistryClient(config{registryURL: "http://127.0.0.1:8081", registryUser: "u", registryPass: "p"}) == nil {
		t.Error("buildRegistryClient with URL should return non-nil client")
	}

	id1, err := newEventID()
	if err != nil || len(id1) != 32 {
		t.Fatalf("newEventID() = (%q, %v), want 32-char hex", id1, err)
	}
	id2, err := newEventID()
	if err != nil || id1 == id2 {
		t.Fatalf("expected distinct event IDs, got %q and %q (err=%v)", id1, id2, err)
	}

	if !looksStructuredCE(kafkawire.Record{Headers: map[string][]byte{"content-type": []byte("application/cloudevents+json")}}) {
		t.Error("expected looksStructuredCE true for content-type header")
	}
	if !looksStructuredCE(kafkawire.Record{Value: []byte(` {"specversion":"1.0"} `)}) {
		t.Error("expected looksStructuredCE true for JSON with specversion")
	}
	if looksStructuredCE(kafkawire.Record{Value: []byte(`{"hello":"world"}`)}) {
		t.Error("expected looksStructuredCE false for plain JSON")
	}

	ev, ok := recognizeCloudEvent(kafkawire.Record{
		Headers: map[string][]byte{
			cloudevents.KafkaPrefix + "specversion": []byte("1.0"),
			cloudevents.KafkaPrefix + "id":          []byte("id-9"),
			cloudevents.KafkaPrefix + "source":      []byte("/src"),
			cloudevents.KafkaPrefix + "type":        []byte("t.v1"),
		},
	})
	if !ok || ev.Source != "/src" || ev.Type != "t.v1" {
		t.Fatalf("recognizeCloudEvent binary = (%+v, %v)", ev, ok)
	}

	if _, ok := recognizeCloudEvent(kafkawire.Record{Value: []byte("not-json")}); ok {
		t.Error("recognizeCloudEvent on plain bytes returned true")
	}

	if _, ok := schemaRef(kafkawire.Record{Value: []byte("plain")}, ""); ok {
		t.Error("schemaRef on plain bytes returned true")
	}
	ref, ok := schemaRef(kafkawire.Record{Value: []byte{0x00, 0x00, 0x00, 0x00, 0x07, 'x'}}, "")
	if !ok || ref.HasGUID || ref.IntID != 7 || ref.String() != "id:7" {
		t.Fatalf("schemaRef confluent = (%+v, %v)", ref, ok)
	}

	hf := healthFinding("cluster-x", "scan failed", errors.New("secret-err"))
	if hf.Kind != "health" || hf.SubjectRef != "cluster-x" || strings.Contains(hf.DetailHash, "secret-err") {
		t.Fatalf("unexpected healthFinding: %+v", hf)
	}

	var _ = schemaregistry.Reference(ref)
}
