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
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

type fakeExampleHost struct {
	log       *slog.Logger
	subErr    error
	subTypes  []event.Type
	subFn     event.Handler
	canceled  int
	published []event.Event
}

func (h *fakeExampleHost) Publish(_ context.Context, e event.Event) error {
	h.published = append(h.published, e)
	return nil
}

func (h *fakeExampleHost) Subscribe(types []event.Type, fn event.Handler) (func(), error) {
	h.subTypes = types
	h.subFn = fn
	if h.subErr != nil {
		return nil, h.subErr
	}
	return func() { h.canceled++ }, nil
}

func (h *fakeExampleHost) Logger() *slog.Logger { return h.log }
func (h *fakeExampleHost) Config() sdk.Config   { return sdk.Config{} }

type fakeExampleRegistry struct {
	desc model.EntityDescriptor
	err  error
}

func (r *fakeExampleRegistry) Register(d model.EntityDescriptor) error {
	r.desc = d
	return r.err
}
func (r *fakeExampleRegistry) Migrations(string, fs.FS) error { return nil }
func (r *fakeExampleRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *fakeExampleRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *fakeExampleRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestModuleDescriptorAndLifecycleCoverage(t *testing.T) {
	m := New()
	desc := m.Descriptor()
	if desc.Name != Name {
		t.Errorf("Descriptor().Name = %q, want %q", desc.Name, Name)
	}
	if desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Errorf("Descriptor() metadata = %+v", desc)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Errorf("Descriptor() missing title/description: %+v", desc)
	}
	if m.Count() != 0 {
		t.Errorf("initial Count() = %d, want 0", m.Count())
	}
	if err := m.Start(context.Background()); err != nil {
		t.Errorf("Start() = %v, want nil", err)
	}
	// Stop before Init (nil cancel) must be a safe no-op.
	if err := m.Stop(context.Background()); err != nil {
		t.Errorf("Stop() before Init = %v, want nil", err)
	}
}

func TestModuleInitAndOnEdgeCoverage(t *testing.T) {
	t.Run("subscribe error propagates", func(t *testing.T) {
		wantErr := errors.New("bus closed")
		host := &fakeExampleHost{subErr: wantErr}
		m := New()
		if err := m.Init(context.Background(), host); !errors.Is(err, wantErr) {
			t.Fatalf("Init() error = %v, want %v", err, wantErr)
		}
		if len(host.subTypes) != 1 || host.subTypes[0] != event.TypeEdgeObserved {
			t.Errorf("subscribed types = %v, want [%s]", host.subTypes, event.TypeEdgeObserved)
		}
	})

	t.Run("onEdge handles valid and non-edge events with and without logger", func(t *testing.T) {
		cases := []struct {
			name      string
			logger    *slog.Logger
			events    []event.Event
			wantCount int
		}{
			{
				name:   "non-edge event ignored",
				logger: nil,
				events: []event.Event{
					{Type: event.TypeCostSampled, Payload: "ignored"},
					{Type: event.TypeEdgeObserved, Payload: "wrong-payload"},
				},
				wantCount: 0,
			},
			{
				name:   "edge value without logger",
				logger: nil,
				events: []event.Event{
					{
						Type: event.TypeEdgeObserved,
						Payload: sdkmodel.EdgeObservation{
							ResourceRef: "public.orders",
							Mode:        sdkmodel.ModeRead,
						},
					},
				},
				wantCount: 1,
			},
			{
				name:   "edge pointer and value with logger",
				logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
				events: []event.Event{
					{
						Type: event.TypeEdgeObserved,
						Payload: &sdkmodel.EdgeObservation{
							ResourceRef: "public.users",
							Mode:        sdkmodel.ModeWrite,
						},
					},
					{
						Type: event.TypeEdgeObserved,
						Payload: sdkmodel.EdgeObservation{
							ResourceRef: "public.audit",
							Mode:        sdkmodel.ModeRead,
						},
					},
				},
				wantCount: 2,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				host := &fakeExampleHost{log: tc.logger}
				m := New()
				if err := m.Init(context.Background(), host); err != nil {
					t.Fatalf("Init() = %v", err)
				}
				for _, ev := range tc.events {
					if err := host.subFn(context.Background(), ev); err != nil {
						t.Fatalf("onEdge(%+v) = %v", ev, err)
					}
				}
				if got := m.Count(); got != tc.wantCount {
					t.Errorf("Count() = %d, want %d", got, tc.wantCount)
				}
				if err := m.Stop(context.Background()); err != nil {
					t.Fatalf("Stop() = %v", err)
				}
				if host.canceled != 1 {
					t.Errorf("cancel called %d times, want 1", host.canceled)
				}
			})
		}
	})
}

func TestModuleRegisterSchemaCoverage(t *testing.T) {
	t.Run("registers expected entity descriptor", func(t *testing.T) {
		reg := &fakeExampleRegistry{}
		if err := New().RegisterSchema(reg); err != nil {
			t.Fatalf("RegisterSchema() = %v", err)
		}
		if reg.desc.Kind != "example.observation" || reg.desc.Table != "example_observation" || !reg.desc.Audited {
			t.Errorf("unexpected descriptor: %+v", reg.desc)
		}
		if len(reg.desc.Fields) != 2 {
			t.Fatalf("field count = %d, want 2", len(reg.desc.Fields))
		}
		if reg.desc.Fields[0].Name != "resource" || !reg.desc.Fields[0].Indexed {
			t.Errorf("field[0] = %+v, want indexed resource", reg.desc.Fields[0])
		}
		if reg.desc.Fields[1].Name != "mode" || reg.desc.Fields[1].Indexed {
			t.Errorf("field[1] = %+v, want non-indexed mode", reg.desc.Fields[1])
		}
	})

	t.Run("propagates registration error", func(t *testing.T) {
		wantErr := errors.New("duplicate table")
		reg := &fakeExampleRegistry{err: wantErr}
		if err := New().RegisterSchema(reg); !errors.Is(err, wantErr) {
			t.Fatalf("RegisterSchema() error = %v, want %v", err, wantErr)
		}
	})
}
