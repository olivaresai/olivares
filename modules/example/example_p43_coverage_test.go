// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package example

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"reflect"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

type p43FakeHost struct {
	logger        *slog.Logger
	cfg           sdk.Config
	subTypes      []event.Type
	subHandler    event.Handler
	subErr        error
	cancelCalls   int
	publishCalled int
}

var _ sdk.Host = (*p43FakeHost)(nil)

func (h *p43FakeHost) Publish(context.Context, event.Event) error {
	h.publishCalled++
	return nil
}

func (h *p43FakeHost) Subscribe(types []event.Type, handler event.Handler) (func(), error) {
	h.subTypes = append([]event.Type(nil), types...)
	h.subHandler = handler
	if h.subErr != nil {
		return nil, h.subErr
	}
	return func() { h.cancelCalls++ }, nil
}

func (h *p43FakeHost) Logger() *slog.Logger { return h.logger }
func (h *p43FakeHost) Config() sdk.Config   { return h.cfg }

type p43SchemaRegistry struct {
	entities []model.EntityDescriptor
	err      error
}

var _ store.ExtensionRegistry = (*p43SchemaRegistry)(nil)

func (r *p43SchemaRegistry) Register(d model.EntityDescriptor) error {
	if r.err != nil {
		return r.err
	}
	r.entities = append(r.entities, d)
	return nil
}

func (*p43SchemaRegistry) Migrations(string, fs.FS) error { return nil }
func (*p43SchemaRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (*p43SchemaRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (*p43SchemaRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestModuleDescriptorAndDefaultsP43(t *testing.T) {
	t.Parallel()
	m := New()
	desc := m.Descriptor()
	if desc.Name != Name || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
	if m.Count() != 0 {
		t.Fatalf("initial Count() = %d, want 0", m.Count())
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatalf("Stop before Init: %v", err)
	}
}

func TestModuleInitSubscribesAndPropagatesErrorP43(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	subErr := errors.New("bus unavailable")
	failHost := &p43FakeHost{subErr: subErr}
	mFail := New()
	if err := mFail.Init(ctx, failHost); !errors.Is(err, subErr) {
		t.Fatalf("Init err = %v, want %v", err, subErr)
	}
	if mFail.cancel != nil {
		t.Fatal("expected nil cancel after failed Init")
	}

	okHost := &p43FakeHost{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	mOK := New()
	if err := mOK.Init(ctx, okHost); err != nil {
		t.Fatalf("Init: %v", err)
	}
	wantTypes := []event.Type{event.TypeEdgeObserved}
	if !reflect.DeepEqual(okHost.subTypes, wantTypes) {
		t.Fatalf("subscribed types = %v, want %v", okHost.subTypes, wantTypes)
	}
	if okHost.subHandler == nil || mOK.cancel == nil {
		t.Fatal("expected non-nil handler and cancel func")
	}
}

func TestModuleOnEdgeFiltersNonEdgeAndCountsValidP43(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := New()
	m.log = slog.New(slog.NewTextHandler(io.Discard, nil))

	if err := m.onEdge(ctx, event.Event{Type: event.TypeCostSampled, Payload: sdkmodel.CostSample{}}); err != nil {
		t.Fatalf("non-edge event err: %v", err)
	}
	if err := m.onEdge(ctx, event.Event{Type: event.TypeEdgeObserved, Payload: "malformed"}); err != nil {
		t.Fatalf("malformed edge payload err: %v", err)
	}
	if m.Count() != 0 {
		t.Fatalf("Count() after ignored events = %d, want 0", m.Count())
	}

	valEdge := sdkmodel.EdgeObservation{ResourceRef: "public.orders", Mode: sdkmodel.ModeRead}
	if err := m.onEdge(ctx, event.Event{Type: event.TypeEdgeObserved, Payload: valEdge}); err != nil {
		t.Fatalf("value edge err: %v", err)
	}
	ptrEdge := &sdkmodel.EdgeObservation{ResourceRef: "public.users", Mode: sdkmodel.ModeReadWrite}
	m.log = nil // verify nil-logger safety as well
	if err := m.onEdge(ctx, event.Event{Type: event.TypeEdgeObserved, Payload: ptrEdge}); err != nil {
		t.Fatalf("pointer edge err: %v", err)
	}
	if m.Count() != 2 {
		t.Fatalf("Count() = %d, want 2", m.Count())
	}
}

func TestModuleOnEdgeConcurrentCountingP43(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := New()
	ev := event.Event{
		Type:    event.TypeEdgeObserved,
		Payload: sdkmodel.EdgeObservation{ResourceRef: "public.events", Mode: sdkmodel.ModeRead},
	}

	const workers = 8
	const perWorker = 25
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for range perWorker {
				_ = m.onEdge(ctx, ev)
				_ = m.Count()
			}
		}()
	}
	wg.Wait()
	if got := m.Count(); got != workers*perWorker {
		t.Fatalf("concurrent Count() = %d, want %d", got, workers*perWorker)
	}
}

func TestModuleStopCancelsAndRegisterSchemaP43(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	host := &p43FakeHost{}
	m := New()
	if err := m.Init(ctx, host); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if host.cancelCalls != 1 {
		t.Fatalf("cancelCalls = %d, want 1", host.cancelCalls)
	}

	reg := &p43SchemaRegistry{}
	if err := m.RegisterSchema(reg); err != nil {
		t.Fatalf("RegisterSchema: %v", err)
	}
	if len(reg.entities) != 1 {
		t.Fatalf("registered %d entities, want 1", len(reg.entities))
	}
	ent := reg.entities[0]
	if ent.Kind != "example.observation" || ent.Table != "example_observation" || !ent.Audited || len(ent.Fields) != 2 {
		t.Fatalf("unexpected entity descriptor: %+v", ent)
	}
	if !ent.Fields[0].Indexed || ent.Fields[1].Indexed {
		t.Fatalf("unexpected field indexing: %+v", ent.Fields)
	}

	boom := errors.New("schema fail")
	if err := m.RegisterSchema(&p43SchemaRegistry{err: boom}); !errors.Is(err, boom) {
		t.Fatalf("RegisterSchema err = %v, want %v", err, boom)
	}
}
