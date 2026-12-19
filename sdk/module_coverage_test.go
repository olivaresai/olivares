// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

type modCovSub struct {
	types    []event.Type
	handler  event.Handler
	canceled bool
}

type modCovHost struct {
	cfg        sdk.Config
	logger     *slog.Logger
	subs       []*modCovSub
	published  []event.Event
	publishErr error
	subErr     error
}

func (h *modCovHost) Publish(ctx context.Context, e event.Event) error {
	if h.publishErr != nil {
		return h.publishErr
	}
	h.published = append(h.published, e)
	for _, s := range h.subs {
		if s.canceled {
			continue
		}
		if len(s.types) == 0 || slices.Contains(s.types, e.Type) {
			_ = s.handler(ctx, e)
		}
	}
	return nil
}

func (h *modCovHost) Subscribe(types []event.Type, handler event.Handler) (func(), error) {
	if h.subErr != nil {
		return nil, h.subErr
	}
	sub := &modCovSub{
		types:   slices.Clone(types),
		handler: handler,
	}
	h.subs = append(h.subs, sub)
	return func() { sub.canceled = true }, nil
}

func (h *modCovHost) Logger() *slog.Logger {
	return h.logger
}

func (h *modCovHost) Config() sdk.Config {
	return h.cfg
}

type modCovModule struct {
	desc        sdk.Descriptor
	subTypes    []event.Type
	host        sdk.Host
	cancelSub   func()
	received    []event.Event
	startErr    error
	stopErr     error
	started     bool
	stopped     bool
	seenSetting string
}

func (m *modCovModule) Descriptor() sdk.Descriptor { return m.desc }

func (m *modCovModule) Init(_ context.Context, host sdk.Host) error {
	m.host = host
	m.seenSetting = host.Config().Get("mode")
	if host.Logger() == nil {
		return errors.New("nil host logger")
	}
	cancel, err := host.Subscribe(m.subTypes, func(_ context.Context, e event.Event) error {
		m.received = append(m.received, e)
		return nil
	})
	if err != nil {
		return err
	}
	m.cancelSub = cancel
	return nil
}

func (m *modCovModule) Start(_ context.Context) error {
	if m.startErr != nil {
		return m.startErr
	}
	m.started = true
	return nil
}

func (m *modCovModule) Stop(_ context.Context) error {
	if m.cancelSub != nil {
		m.cancelSub()
	}
	m.stopped = true
	return m.stopErr
}

func TestModuleAndHostLifecycleTableCoverage(t *testing.T) {
	subSentinel := errors.New("bus closed")
	startSentinel := errors.New("worker failed")
	stopSentinel := errors.New("drain timeout")

	cases := []struct {
		name           string
		subTypes       []event.Type
		publishEvents  []event.Event
		subErr         error
		startErr       error
		stopErr        error
		wantReceived   int
		wantInitErr    error
		wantStartErr   error
		wantStopErr    error
		wantConfigMode string
	}{
		{
			name:     "filtered subscription receives only matching events",
			subTypes: []event.Type{event.TypeEdgeObserved},
			publishEvents: []event.Event{
				{ID: "1", Type: event.TypeEdgeObserved, Tenant: "t1"},
				{ID: "2", Type: event.TypeCostSampled, Tenant: "t1"},
				{ID: "3", Type: event.TypeEdgeObserved, Tenant: "t1"},
			},
			wantReceived:   2,
			wantConfigMode: "enforce",
		},
		{
			name:     "wildcard nil subscription receives all events",
			subTypes: nil,
			publishEvents: []event.Event{
				{ID: "1", Type: event.TypeEdgeObserved, Tenant: "t1"},
				{ID: "2", Type: event.TypeFindingReported, Tenant: "t1"},
			},
			wantReceived:   2,
			wantConfigMode: "enforce",
		},
		{
			name:           "subscribe error fails Init",
			subTypes:       []event.Type{event.TypeMetricSampled},
			subErr:         subSentinel,
			wantInitErr:    subSentinel,
			wantConfigMode: "enforce",
		},
		{
			name:           "start error propagates",
			subTypes:       []event.Type{event.TypeFindingReported},
			startErr:       startSentinel,
			wantStartErr:   startSentinel,
			wantConfigMode: "enforce",
		},
		{
			name:           "stop error propagates after unsubscribing",
			subTypes:       []event.Type{event.TypeCostSampled},
			stopErr:        stopSentinel,
			wantStopErr:    stopSentinel,
			wantConfigMode: "enforce",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := &modCovHost{
				cfg:    sdk.Config{Settings: map[string]string{"mode": "enforce"}},
				logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
				subErr: tc.subErr,
			}
			var _ sdk.Host = host

			mod := &modCovModule{
				desc: sdk.Descriptor{
					Name:       "olivares.sample-module",
					Version:    "1.0.0",
					APIVersion: sdk.APIVersion,
					Type:       sdk.TypeModule,
				},
				subTypes: tc.subTypes,
				startErr: tc.startErr,
				stopErr:  tc.stopErr,
			}
			var _ sdk.Module = mod

			if mod.Descriptor().Type != sdk.TypeModule {
				t.Fatalf("Descriptor().Type = %q, want %q", mod.Descriptor().Type, sdk.TypeModule)
			}

			ctx := context.Background()
			err := mod.Init(ctx, host)
			if mod.seenSetting != tc.wantConfigMode {
				t.Fatalf("seenSetting = %q, want %q", mod.seenSetting, tc.wantConfigMode)
			}
			if tc.wantInitErr != nil {
				if !errors.Is(err, tc.wantInitErr) {
					t.Fatalf("Init() err = %v, want %v", err, tc.wantInitErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Init() unexpected err: %v", err)
			}

			err = mod.Start(ctx)
			if tc.wantStartErr != nil {
				if !errors.Is(err, tc.wantStartErr) {
					t.Fatalf("Start() err = %v, want %v", err, tc.wantStartErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Start() unexpected err: %v", err)
			}

			for _, ev := range tc.publishEvents {
				if err := host.Publish(ctx, ev); err != nil {
					t.Fatalf("Publish(%s) unexpected err: %v", ev.ID, err)
				}
			}
			if len(mod.received) != tc.wantReceived {
				t.Fatalf("received = %d, want %d", len(mod.received), tc.wantReceived)
			}

			err = mod.Stop(ctx)
			if tc.wantStopErr != nil {
				if !errors.Is(err, tc.wantStopErr) {
					t.Fatalf("Stop() err = %v, want %v", err, tc.wantStopErr)
				}
			} else if err != nil {
				t.Fatalf("Stop() unexpected err: %v", err)
			}

			// Events published after Stop must not reach the canceled subscription.
			before := len(mod.received)
			if err := host.Publish(ctx, event.Event{ID: "after-stop", Type: event.TypeEdgeObserved}); err != nil {
				t.Fatalf("Publish after Stop unexpected err: %v", err)
			}
			if len(mod.received) != before {
				t.Fatalf("received after Stop = %d, want %d", len(mod.received), before)
			}
		})
	}
}
