// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package debezium

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/kafkawire"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p32Consumer struct {
	batches [][]kafkawire.Record
	pollErr error
	closed  bool
	cancel  context.CancelFunc
	idx     int
}

func (c *p32Consumer) Topology(context.Context) (kafkawire.Topology, error) {
	return kafkawire.Topology{}, nil
}

func (c *p32Consumer) Poll(ctx context.Context) ([]kafkawire.Record, error) {
	if c.pollErr != nil {
		return nil, c.pollErr
	}
	if c.idx < len(c.batches) {
		b := c.batches[c.idx]
		c.idx++
		return b, nil
	}
	if c.cancel != nil {
		c.cancel()
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (c *p32Consumer) Close() { c.closed = true }

type p32Sink struct {
	edges []model.EdgeObservation
	errAt int
	err   error
}

func (s *p32Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil && len(s.edges) == s.errAt {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestDescriptorAndConfigHelpersP32(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name {
		t.Fatalf("Descriptor.Name = %q, want %q", d.Name, Name)
	}
	if d.Version == "" || d.APIVersion != sdk.APIVersion || d.Type != sdk.TypeSource {
		t.Fatalf("Descriptor metadata invalid: %+v", d)
	}
	if len(d.ConfigFields) < 10 {
		t.Fatalf("Descriptor.ConfigFields len = %d, want >= 10", len(d.ConfigFields))
	}
	var foundBrokers, foundTopics, foundSecretPass bool
	for _, f := range d.ConfigFields {
		switch f.Key {
		case "brokers":
			foundBrokers = f.Required
		case "topics":
			foundTopics = f.Required
		case "sasl_password":
			foundSecretPass = f.Secret
		}
	}
	if !foundBrokers || !foundTopics || !foundSecretPass {
		t.Fatalf("missing expected descriptor fields: brokers=%v topics=%v sasl_password.secret=%v", foundBrokers, foundTopics, foundSecretPass)
	}

	if got := clusterRef(config{}); got != "" {
		t.Errorf("clusterRef(empty) = %q, want empty", got)
	}
	if got := clusterRef(config{brokers: []string{"k1:9092", "k2:9092"}}); got != "k1:9092" {
		t.Errorf("clusterRef(non-empty) = %q, want k1:9092", got)
	}

	csvCases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"   ", nil},
		{"a", []string{"a"}},
		{" a , , b , c ", []string{"a", "b", "c"}},
	}
	for _, tc := range csvCases {
		got := splitCSV(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("splitCSV(%q) = %v, want %v", tc.in, got, tc.want)
			continue
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Errorf("splitCSV(%q)[%d] = %q, want %q", tc.in, i, got[i], tc.want[i])
			}
		}
	}
}

func TestOpenDefaultsSaslAndCloseP32(t *testing.T) {
	validMechs := []string{"", "plain", "PLAIN", " scram-sha-256 ", "SCRAM-SHA-512"}
	for _, mech := range validMechs {
		s := New()
		err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"brokers":        "k1:9092, k2:9092",
			"topics":         "db.public.orders, db.public.users",
			"sasl_mechanism": mech,
		}})
		if err != nil {
			t.Fatalf("Open(sasl_mechanism=%q): %v", mech, err)
		}
		if s.cfg.group != "olivares-debezium-observer" {
			t.Errorf("default group = %q", s.cfg.group)
		}
		if s.cfg.timeout != 30*time.Second {
			t.Errorf("default timeout = %v, want 30s", s.cfg.timeout)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	}

	s := &Source{} // nil newConsumer should be filled by Open
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"brokers":                  "k1:9092",
		"topics":                   "t1",
		"group":                    "custom-group",
		"timeout":                  "15s",
		"tls":                      "true",
		"tls_insecure_skip_verify": "true",
		"otel_messaging":           "true",
	}}); err != nil {
		t.Fatalf("Open custom settings: %v", err)
	}
	if s.cfg.group != "custom-group" || s.cfg.timeout != 15*time.Second || !s.cfg.tls.enable || !s.cfg.tls.skipVerify || !s.cfg.otel {
		t.Fatalf("unexpected resolved config: %+v", s.cfg)
	}
	if s.newConsumer == nil {
		t.Fatal("Open should initialize default newConsumer when nil")
	}

	// Whitespace/commas-only brokers should be rejected.
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
		"brokers": " , , ",
		"topics":  "t1",
	}}); err == nil {
		t.Fatal("Open with blank brokers CSV should error")
	}
}

func TestDefaultConsumerFactoryInvalidTLSP32(t *testing.T) {
	_, err := defaultConsumerFactory(config{
		brokers: []string{"127.0.0.1:9092"},
		topics:  []string{"t1"},
		group:   "g1",
		tls: tlsConfig{
			enable: true,
			caFile: filepath.Join(t.TempDir(), "missing-ca.pem"),
		},
	})
	if err == nil {
		t.Fatal("defaultConsumerFactory with missing CA file should error")
	}
}

func TestGatherErrorsSkipAndCloseP32(t *testing.T) {
	// 1. Factory error propagates.
	wantFactoryErr := errors.New("dial failed")
	s1 := New()
	s1.newConsumer = func(config) (kafkawire.Consumer, error) { return nil, wantFactoryErr }
	if err := s1.Gather(context.Background(), &p32Sink{}); !errors.Is(err, wantFactoryErr) {
		t.Fatalf("Gather factory err = %v, want %v", err, wantFactoryErr)
	}

	// 2. Pre-canceled context returns context.Canceled and closes consumer.
	fc2 := &p32Consumer{}
	s2 := New()
	s2.newConsumer = func(config) (kafkawire.Consumer, error) { return fc2, nil }
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if err := s2.Gather(ctx2, &p32Sink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather pre-canceled = %v, want context.Canceled", err)
	}
	if !fc2.closed {
		t.Error("consumer not closed on pre-canceled Gather")
	}

	// 3. Poll error propagates and closes consumer.
	wantPollErr := errors.New("broker disconnected")
	fc3 := &p32Consumer{pollErr: wantPollErr}
	s3 := New()
	s3.newConsumer = func(config) (kafkawire.Consumer, error) { return fc3, nil }
	if err := s3.Gather(context.Background(), &p32Sink{}); !errors.Is(err, wantPollErr) {
		t.Fatalf("Gather poll err = %v, want %v", err, wantPollErr)
	}
	if !fc3.closed {
		t.Error("consumer not closed on Poll error")
	}

	// 4. Sink emit error propagates and closes consumer.
	wantEmitErr := errors.New("sink rejected")
	snapEvent := `{"op":"r","source":{"connector":"postgresql","name":"srv","db":"app","schema":"public","table":"items"}}`
	msgEvent := `{"op":"m","source":{"connector":"postgresql","name":"srv","db":"app"}}`
	fc4 := &p32Consumer{
		batches: [][]kafkawire.Record{{
			{Topic: "t", Value: []byte(msgEvent)},  // op "m" -> 0 edges, skipped
			{Topic: "t", Value: []byte(snapEvent)}, // 1 edge -> triggers emit error
		}},
	}
	s4 := New()
	s4.newConsumer = func(config) (kafkawire.Consumer, error) { return fc4, nil }
	if err := s4.Gather(context.Background(), &p32Sink{errAt: 0, err: wantEmitErr}); !errors.Is(err, wantEmitErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantEmitErr)
	}
	if !fc4.closed {
		t.Error("consumer not closed on sink error")
	}

	// 5. Snapshot read emits ModeRead edge and skips non-envelope records.
	ctx5, cancel5 := context.WithCancel(context.Background())
	defer cancel5()
	fc5 := &p32Consumer{
		cancel: cancel5,
		batches: [][]kafkawire.Record{{
			{Topic: "t", Value: []byte("not-json")},
			{Topic: "t", Value: []byte(msgEvent)},
			{Topic: "t", Value: []byte(snapEvent)},
		}},
	}
	s5 := New()
	s5.newConsumer = func(config) (kafkawire.Consumer, error) { return fc5, nil }
	sink5 := &p32Sink{}
	if err := s5.Gather(ctx5, sink5); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather stream end = %v, want context.Canceled", err)
	}
	if len(sink5.edges) != 1 || sink5.edges[0].Mode != model.ModeRead || sink5.edges[0].ResourceRef != "app.public.items" {
		t.Fatalf("unexpected edges: %+v", sink5.edges)
	}
	if !fc5.closed {
		t.Error("consumer not closed on normal cancellation")
	}
}
