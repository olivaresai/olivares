// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package amqp

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/cloudevents"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p68AMQPReceiver struct {
	msgs      []Message
	idx       int
	acceptErr error
	closed    bool
	cancel    context.CancelFunc
}

func (r *p68AMQPReceiver) Receive(ctx context.Context) (Message, error) {
	if r.idx < len(r.msgs) {
		m := r.msgs[r.idx]
		r.idx++
		return m, nil
	}
	if r.cancel != nil {
		r.cancel()
	}
	<-ctx.Done()
	return Message{}, ctx.Err()
}

func (r *p68AMQPReceiver) Accept(_ context.Context, _ Message) error {
	return r.acceptErr
}

func (r *p68AMQPReceiver) Close() {
	r.closed = true
}

type p68AMQPSender struct {
	sent    []OutMessage
	sendErr error
	closed  int
}

func (s *p68AMQPSender) Send(_ context.Context, msg OutMessage) error {
	if s.sendErr != nil {
		return s.sendErr
	}
	s.sent = append(s.sent, msg)
	return nil
}

func (s *p68AMQPSender) Close() {
	s.closed++
}

type p68AMQPSink struct {
	obs     []model.Observation
	emitErr error
}

func (s *p68AMQPSink) Emit(_ context.Context, o model.Observation) error {
	if s.emitErr != nil {
		return s.emitErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestLoadConfigValidationAndSanitizationP68(t *testing.T) {
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{"addr": "   "}}); err == nil {
		t.Fatal("blank addr should return error")
	}
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{"addr": "https://broker.example.com"}}); err == nil {
		t.Fatal("non-amqp scheme should return error")
	}

	c, err := loadConfig(sdk.Config{Settings: map[string]string{
		"addr": "amqp+ssl://user:supersecret@broker.example.com:5671/vhost",
	}})
	if err != nil {
		t.Fatalf("loadConfig amqp+ssl: %v", err)
	}
	if strings.Contains(c.namespaceRef, "supersecret") {
		t.Fatalf("namespaceRef leaked credentials: %q", c.namespaceRef)
	}
	if c.egressSource != "/olivares/olivares" {
		t.Fatalf("default egressSource = %q, want /olivares/olivares", c.egressSource)
	}
	if c.timeout != defaultTimeout {
		t.Fatalf("default timeout = %v, want %v", c.timeout, defaultTimeout)
	}
}

func TestObserveMessageCloudEventAndUserIDPriorityP68(t *testing.T) {
	obs := &observer{namespaceRef: "broker.example:5671"}
	at := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	// CloudEvents binary binding takes priority over UserID.
	ceMsg := Message{
		To:     "orders.topic",
		UserID: "svc-fallback",
		AppProps: map[string]string{
			cloudevents.AMQPPrefix + "specversion": "1.0",
			cloudevents.AMQPPrefix + "id":          "id-1",
			cloudevents.AMQPPrefix + "source":      "/services/orders",
			cloudevents.AMQPPrefix + "type":        "com.example.order.placed",
		},
	}
	edges := obs.observeMessage(ceMsg, "obs.mirror", at)
	if len(edges) != 2 {
		t.Fatalf("got %d edges, want 2", len(edges))
	}
	if edges[0].OriginKind != kindNamespace || edges[0].ResourceRef != "orders.topic" || edges[0].Mode != model.ModeUnknown {
		t.Fatalf("topology edge unexpected: %+v", edges[0])
	}
	if edges[1].OriginKind != kindIdentity || edges[1].OriginRef != "/services/orders" || edges[1].ToolRef != "com.example.order.placed" || edges[1].Confidence != model.ConfidenceApproximate {
		t.Fatalf("producer edge unexpected: %+v", edges[1])
	}

	// Fallback to UserID when no CloudEvents headers exist, and fallback To -> observedAddress.
	userEdges := obs.observeMessage(Message{UserID: "auth-user"}, "obs.mirror", at)
	if len(userEdges) != 2 || userEdges[0].ResourceRef != "obs.mirror" || userEdges[1].OriginRef != "auth-user" || userEdges[1].Confidence != model.ConfidenceAttributed {
		t.Fatalf("user-id fallback edges unexpected: %+v", userEdges)
	}

	// Incomplete CloudEvents props without UserID yields only topology edge.
	badCE := Message{AppProps: map[string]string{cloudevents.AMQPPrefix + "id": "only-id"}}
	if got := obs.observeMessage(badCE, "obs.mirror", at); len(got) != 1 {
		t.Fatalf("incomplete CloudEvents produced %d edges, want 1", len(got))
	}
}

func TestSourceGatherEmitErrorAndAcceptFailureP68(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"addr": "amqp://broker:5672"}}); err == nil {
		t.Fatal("Open without observation_address should fail")
	}

	// Factory error propagates from Gather.
	sFail := New()
	sFail.newReceiver = func(config) (receiver, error) { return nil, errors.New("dial boom") }
	if err := sFail.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"addr":                "amqp://broker:5672",
		"observation_address": "obs.q",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := sFail.Gather(context.Background(), &p68AMQPSink{}); err == nil || !strings.Contains(err.Error(), "dial boom") {
		t.Fatalf("Gather factory error = %v, want dial boom", err)
	}

	// Sink Emit error aborts Gather and closes receiver.
	frEmit := &p68AMQPReceiver{msgs: []Message{{To: "q1"}}}
	sEmit := New()
	sEmit.newReceiver = func(config) (receiver, error) { return frEmit, nil }
	_ = sEmit.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"addr":                "amqp://broker:5672",
		"observation_address": "obs.q",
	}})
	if err := sEmit.Gather(context.Background(), &p68AMQPSink{emitErr: errors.New("sink full")}); err == nil || !strings.Contains(err.Error(), "sink full") {
		t.Fatalf("Gather sink error = %v, want sink full", err)
	}
	if !frEmit.closed {
		t.Fatal("expected receiver to be closed on sink error")
	}

	// Non-fatal Accept error continues until context cancel.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frAcc := &p68AMQPReceiver{
		msgs:      []Message{{To: "q1"}, {To: "q2"}},
		acceptErr: errors.New("settle glitch"),
		cancel:    cancel,
	}
	sAcc := New()
	sAcc.newReceiver = func(config) (receiver, error) { return frAcc, nil }
	_ = sAcc.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"addr":                "amqp://broker:5672",
		"observation_address": "obs.q",
	}})
	sink := &p68AMQPSink{}
	if err := sAcc.Gather(ctx, sink); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather after accept glitch = %v, want context.Canceled", err)
	}
	if len(sink.obs) != 2 || !frAcc.closed {
		t.Fatalf("expected 2 observations and closed receiver; got %d, closed=%v", len(sink.obs), frAcc.closed)
	}
	if err := sAcc.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOutputStructuredAndBinaryEgressP68(t *testing.T) {
	o := NewOutput()
	if err := o.Notify(context.Background(), sdk.Notification{Type: "finding.reported", Title: "t"}); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Fatalf("Notify before Open = %v, want not open", err)
	}
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{"addr": "amqp://b:5672"}}); err == nil {
		t.Fatal("Output.Open without egress_address should fail")
	}

	fs := &p68AMQPSender{}
	o.newSender = func(config) (sender, error) { return fs, nil }
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"addr":           "amqp://b:5672",
		"egress_address": "events.out",
		"egress_source":  "/custom/source",
	}}); err != nil {
		t.Fatalf("Open structured: %v", err)
	}
	if err := o.Notify(context.Background(), sdk.Notification{Type: "finding.reported", Title: "Structured"}); err != nil {
		t.Fatalf("Notify structured: %v", err)
	}
	if len(fs.sent) != 1 || fs.sent[0].ContentType != cloudevents.ContentTypeStructured || fs.sent[0].AppProps != nil {
		t.Fatalf("structured OutMessage unexpected: %+v", fs.sent)
	}

	// Switch to binary mode and verify Close idempotency.
	oBin := NewOutput()
	fsBin := &p68AMQPSender{}
	oBin.newSender = func(config) (sender, error) { return fsBin, nil }
	if err := oBin.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"addr":           "amqp://b:5672",
		"egress_address": "events.bin",
		"binary_egress":  "true",
	}}); err != nil {
		t.Fatalf("Open binary: %v", err)
	}
	if err := oBin.Notify(context.Background(), sdk.Notification{Type: "finding.reported", Title: "Binary"}); err != nil {
		t.Fatalf("Notify binary: %v", err)
	}
	if len(fsBin.sent) != 1 || fsBin.sent[0].AppProps[cloudevents.AMQPPrefix+"specversion"] != "1.0" {
		t.Fatalf("binary OutMessage unexpected: %+v", fsBin.sent)
	}
	if err := oBin.Close(context.Background()); err != nil {
		t.Fatalf("Close 1: %v", err)
	}
	if err := oBin.Close(context.Background()); err != nil {
		t.Fatalf("Close 2: %v", err)
	}
	if fsBin.closed != 1 {
		t.Fatalf("sender Close called %d times, want 1", fsBin.closed)
	}
}

func TestNewEventIDUniquenessAndDescriptorsP68(t *testing.T) {
	id1, err := newEventID()
	if err != nil {
		t.Fatalf("newEventID 1: %v", err)
	}
	id2, err := newEventID()
	if err != nil {
		t.Fatalf("newEventID 2: %v", err)
	}
	if len(id1) != 32 || id1 == id2 {
		t.Fatalf("unexpected event IDs: %q vs %q", id1, id2)
	}
	if _, err := hex.DecodeString(id1); err != nil {
		t.Fatalf("event ID not valid hex: %v", err)
	}

	sd := New().Descriptor()
	od := NewOutput().Descriptor()
	if sd.Name != SourceName || sd.Type != sdk.TypeSource || len(sd.ConfigFields) == 0 {
		t.Fatalf("Source Descriptor unexpected: %+v", sd)
	}
	if od.Name != OutputName || od.Type != sdk.TypeOutput || len(od.ConfigFields) == 0 {
		t.Fatalf("Output Descriptor unexpected: %+v", od)
	}
}
