// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package amqp

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"testing"
	"time"

	goamqp "github.com/Azure/go-amqp"

	"github.com/olivaresai/olivares/connectors/internal/cloudevents"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p35ReceiverStub struct {
	msgs      []Message
	idx       int
	recvErr   error
	acceptErr error
	cancel    context.CancelFunc
	closed    bool
	accepted  int
}

func (r *p35ReceiverStub) Receive(ctx context.Context) (Message, error) {
	if r.idx < len(r.msgs) {
		m := r.msgs[r.idx]
		r.idx++
		return m, nil
	}
	if r.recvErr != nil {
		return Message{}, r.recvErr
	}
	if r.cancel != nil {
		r.cancel()
	}
	<-ctx.Done()
	return Message{}, ctx.Err()
}

func (r *p35ReceiverStub) Accept(_ context.Context, _ Message) error {
	r.accepted++
	return r.acceptErr
}

func (r *p35ReceiverStub) Close() { r.closed = true }

type p35SenderStub struct {
	sent    []OutMessage
	sendErr error
	closed  bool
}

func (s *p35SenderStub) Send(_ context.Context, msg OutMessage) error {
	if s.sendErr != nil {
		return s.sendErr
	}
	s.sent = append(s.sent, msg)
	return nil
}

func (s *p35SenderStub) Close() { s.closed = true }

type p35SinkStub struct {
	obs     []model.Observation
	emitErr error
}

func (s *p35SinkStub) Emit(_ context.Context, o model.Observation) error {
	if s.emitErr != nil {
		return s.emitErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestToNeutralAndIDToStringP35(t *testing.T) {
	t.Run("idToString variants", func(t *testing.T) {
		cases := []struct {
			name string
			in   any
			want string
		}{
			{name: "nil", in: nil, want: ""},
			{name: "string", in: "msg-42", want: "msg-42"},
			{name: "bytes", in: []byte("raw-id"), want: "raw-id"},
			{name: "uint64", in: uint64(9001), want: "9001"},
			{name: "int", in: 7, want: "7"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := idToString(tc.in); got != tc.want {
					t.Fatalf("idToString(%#v) = %q, want %q", tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("toNeutral copies only framing metadata and string app properties", func(t *testing.T) {
		to := "orders.q"
		subj := "order.placed"
		grp := "grp-1"
		raw := &goamqp.Message{
			Data: [][]byte{[]byte("sensitive-body-must-not-appear")},
			Properties: &goamqp.MessageProperties{
				To:        &to,
				Subject:   &subj,
				MessageID: uint64(123),
				UserID:    []byte("svc-orders"),
				GroupID:   &grp,
			},
			ApplicationProperties: map[string]any{
				"cloudEvents_source": "/apps/orders",
				"numeric_ignored":    42,
				"bool_ignored":       true,
			},
		}
		got := toNeutral(raw)
		if got.To != to || got.Subject != subj || got.MessageID != "123" || got.UserID != "svc-orders" || got.GroupID != grp {
			t.Fatalf("unexpected neutral metadata: %+v", got)
		}
		if len(got.AppProps) != 1 || got.AppProps["cloudEvents_source"] != "/apps/orders" {
			t.Fatalf("unexpected AppProps: %+v", got.AppProps)
		}
	})

	t.Run("toNeutral handles nil properties and empty app properties", func(t *testing.T) {
		got := toNeutral(&goamqp.Message{})
		if got.To != "" || got.Subject != "" || got.MessageID != "" || got.UserID != "" || got.GroupID != "" || got.AppProps != nil {
			t.Fatalf("expected zero Message, got %+v", got)
		}
	})
}

func TestConnOptionsAndRealClientNilSafetyP35(t *testing.T) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS13}

	cases := []struct {
		name string
		cfg  config
	}{
		{name: "anonymous flag with user", cfg: config{saslAnonymous: true, saslUser: "u", saslPass: "p", tls: tlsCfg}},
		{name: "empty user defaults anonymous", cfg: config{saslUser: "", tls: nil}},
		{name: "plain credentials", cfg: config{saslUser: "alice", saslPass: "secret", tls: tlsCfg}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := connOptions(tc.cfg)
			if opts == nil {
				t.Fatal("connOptions returned nil")
			}
			if opts.TLSConfig != tc.cfg.tls {
				t.Fatalf("TLSConfig mismatch: got %v, want %v", opts.TLSConfig, tc.cfg.tls)
			}
			if opts.SASLType == nil {
				t.Fatal("expected non-nil SASLType")
			}
		})
	}

	// Nil-safe lifecycle methods on realReceiver / realSender when unconnected.
	rr := &realReceiver{timeout: time.Second}
	if err := rr.Accept(context.Background(), Message{}); err != nil {
		t.Fatalf("Accept with nil last should return nil, got %v", err)
	}
	rr.Close()

	rs := &realSender{timeout: time.Second}
	rs.Close()
}

func TestSourceGatherAndLifecycleEdgeCasesP35(t *testing.T) {
	t.Run("descriptor and close", func(t *testing.T) {
		s := New()
		d := s.Descriptor()
		if d.Name != SourceName || d.Type != sdk.TypeSource || len(d.ConfigFields) == 0 {
			t.Fatalf("unexpected source descriptor: %+v", d)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("receiver factory error propagates", func(t *testing.T) {
		wantErr := errors.New("dial failed")
		s := New()
		s.newReceiver = func(config) (receiver, error) { return nil, wantErr }
		err := s.Gather(context.Background(), &p35SinkStub{})
		if !errors.Is(err, wantErr) {
			t.Fatalf("Gather err = %v, want %v", err, wantErr)
		}
	})

	t.Run("pre-canceled context returns immediately and closes receiver", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		stub := &p35ReceiverStub{}
		s := New()
		s.obs = &observer{namespaceRef: "ns"}
		s.newReceiver = func(config) (receiver, error) { return stub, nil }
		err := s.Gather(ctx, &p35SinkStub{})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Gather err = %v, want context.Canceled", err)
		}
		if !stub.closed {
			t.Fatal("expected receiver Close() to be called")
		}
	})

	t.Run("receive error and sink emit error propagate", func(t *testing.T) {
		recvErr := errors.New("link detached")
		s := New()
		s.obs = &observer{namespaceRef: "ns"}
		s.newReceiver = func(config) (receiver, error) {
			return &p35ReceiverStub{recvErr: recvErr}, nil
		}
		if err := s.Gather(context.Background(), &p35SinkStub{}); !errors.Is(err, recvErr) {
			t.Fatalf("Gather err = %v, want %v", err, recvErr)
		}

		emitErr := errors.New("sink full")
		s.newReceiver = func(config) (receiver, error) {
			return &p35ReceiverStub{msgs: []Message{{To: "q1"}}}, nil
		}
		if err := s.Gather(context.Background(), &p35SinkStub{emitErr: emitErr}); !errors.Is(err, emitErr) {
			t.Fatalf("Gather err = %v, want %v", err, emitErr)
		}
	})

	t.Run("accept error while ctx live is non-fatal", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		stub := &p35ReceiverStub{
			msgs:      []Message{{To: "q1", UserID: "u1"}},
			acceptErr: errors.New("transient settle error"),
			cancel:    cancel,
		}
		s := New()
		s.cfg = config{namespaceRef: "ns", observationAddress: "obs.q"}
		s.obs = &observer{namespaceRef: "ns"}
		s.newReceiver = func(config) (receiver, error) { return stub, nil }
		sink := &p35SinkStub{}
		err := s.Gather(ctx, sink)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled after non-fatal accept error, got %v", err)
		}
		if stub.accepted != 1 || len(sink.obs) != 2 {
			t.Fatalf("expected 1 accept and 2 observations, got accepted=%d obs=%d", stub.accepted, len(sink.obs))
		}
	})
}

func TestOutputLifecycleAndErrorsP35(t *testing.T) {
	t.Run("descriptor and notify before open", func(t *testing.T) {
		o := NewOutput()
		d := o.Descriptor()
		if d.Name != OutputName || d.Type != sdk.TypeOutput || len(d.ConfigFields) == 0 {
			t.Fatalf("unexpected output descriptor: %+v", d)
		}
		if err := o.Notify(context.Background(), sdk.Notification{Type: "finding.reported", Title: "t"}); err == nil {
			t.Fatal("expected error when Notify called before Open")
		}
	})

	t.Run("open sender factory error and close idempotency", func(t *testing.T) {
		wantErr := errors.New("sender attach failed")
		o := NewOutput()
		o.newSender = func(config) (sender, error) { return nil, wantErr }
		err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"addr":           "amqp+ssl://broker.example:5671",
			"egress_address": "egress.q",
		}})
		if !errors.Is(err, wantErr) {
			t.Fatalf("Open err = %v, want %v", err, wantErr)
		}

		stub := &p35SenderStub{sendErr: errors.New("broker timeout")}
		o.newSender = func(config) (sender, error) { return stub, nil }
		if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"addr":           "amqp://broker.example:5672",
			"egress_address": "egress.q",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := o.Notify(context.Background(), sdk.Notification{Type: "finding.reported", Title: "t"}); !errors.Is(err, stub.sendErr) {
			t.Fatalf("Notify err = %v, want %v", err, stub.sendErr)
		}
		if err := o.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if !stub.closed {
			t.Fatal("expected sender Close to be called")
		}
		// Second Close must be a safe no-op.
		if err := o.Close(context.Background()); err != nil {
			t.Fatalf("second Close: %v", err)
		}
	})
}

func TestObserverAttributionAndNewEventIDP35(t *testing.T) {
	obs := &observer{namespaceRef: "broker:5671"}
	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	t.Run("CloudEvents binary binding takes precedence over UserID", func(t *testing.T) {
		msg := Message{
			To:     "orders.events",
			UserID: "svc-fallback",
			AppProps: map[string]string{
				cloudevents.AMQPPrefix + "specversion": "1.0",
				cloudevents.AMQPPrefix + "id":          "evt-1",
				cloudevents.AMQPPrefix + "source":      "/apps/checkout",
				cloudevents.AMQPPrefix + "type":        "com.example.order",
			},
		}
		edges := obs.observeMessage(msg, "obs.mirror", at)
		if len(edges) != 2 {
			t.Fatalf("expected 2 edges, got %d", len(edges))
		}
		if edges[1].OriginRef != "/apps/checkout" || edges[1].ToolRef != "com.example.order" || edges[1].Confidence != model.ConfidenceApproximate {
			t.Fatalf("unexpected write edge: %+v", edges[1])
		}
	})

	t.Run("malformed CloudEvents props fall back to UserID", func(t *testing.T) {
		msg := Message{
			UserID: "svc-billing",
			AppProps: map[string]string{
				cloudevents.AMQPPrefix + "specversion": "9.9",
			},
		}
		edges := obs.observeMessage(msg, "obs.mirror", at)
		if len(edges) != 2 {
			t.Fatalf("expected 2 edges, got %d", len(edges))
		}
		if edges[0].ResourceRef != "obs.mirror" {
			t.Fatalf("expected fallback to obs.mirror, got %q", edges[0].ResourceRef)
		}
		if edges[1].OriginRef != "svc-billing" || edges[1].Confidence != model.ConfidenceAttributed {
			t.Fatalf("unexpected fallback write edge: %+v", edges[1])
		}
	})

	t.Run("recognizeCloudEvent rejects unrelated app props", func(t *testing.T) {
		if _, ok := recognizeCloudEvent(Message{AppProps: map[string]string{"foo": "bar"}}); ok {
			t.Fatal("expected false for non-CloudEvents AppProps")
		}
	})

	t.Run("newEventID produces unique 32-char hex strings", func(t *testing.T) {
		a, err := newEventID()
		if err != nil {
			t.Fatalf("newEventID: %v", err)
		}
		b, err := newEventID()
		if err != nil {
			t.Fatalf("newEventID: %v", err)
		}
		if len(a) != 32 || len(b) != 32 || a == b || strings.Trim(a, "0123456789abcdef") != "" {
			t.Fatalf("invalid event IDs: a=%q b=%q", a, b)
		}
	})
}
