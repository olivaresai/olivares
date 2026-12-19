//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package idp

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/connectors/identitysource"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p69RecordingSink struct {
	mu    sync.Mutex
	count int
}

func (s *p69RecordingSink) Emit(_ context.Context, _ model.Observation) error {
	s.mu.Lock()
	s.count++
	s.mu.Unlock()
	return nil
}

func TestDescriptorFieldsAndContractStabilityP69(t *testing.T) {
	t.Parallel()

	src := New()
	d1 := src.Descriptor()
	d2 := src.Descriptor()
	if !reflect.DeepEqual(d1, d2) {
		t.Fatalf("Descriptor() not stable across calls: %+v vs %+v", d1, d2)
	}
	if d1.Name != Name || Name != "olivares.idp" {
		t.Fatalf("Descriptor().Name = %q, want %q", d1.Name, Name)
	}
	if !d1.Type.Valid() || d1.Type != sdk.TypeSource {
		t.Fatalf("Descriptor().Type = %q, want valid %q", d1.Type, sdk.TypeSource)
	}
	if len(d1.ConfigFields) != 0 || len(d1.Surfaces) != 0 {
		t.Fatalf("expected empty ConfigFields and Surfaces on stub, got %+v", d1)
	}
}

func TestOpenRefusesConfiguredAndCanceledContextsP69(t *testing.T) {
	t.Parallel()

	src := New()
	cfg := sdk.Config{Settings: map[string]string{
		"base_url":     "https://idp.fixture.invalid",
		"access_token": "fixture-token",
	}}

	err := src.Open(context.Background(), cfg)
	if !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Open(configured) err = %v, want %v", err, errRosterUnavailable)
	}
	if !strings.Contains(err.Error(), "Business") {
		t.Fatalf("Open(configured) err = %q, want mention of Business", err.Error())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.Open(ctx, cfg); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Open(canceled) err = %v, want %v", err, errRosterUnavailable)
	}
}

func TestGatherNeverEmitsToSinkOnRefusalP69(t *testing.T) {
	t.Parallel()

	src := New()
	sink := &p69RecordingSink{}

	if err := src.Gather(context.Background(), sink); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Gather() err = %v, want %v", err, errRosterUnavailable)
	}
	if sink.count != 0 {
		t.Fatalf("Gather emitted %d observations, want 0", sink.count)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.Gather(ctx, sink); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Gather(canceled) err = %v, want %v", err, errRosterUnavailable)
	}
	if sink.count != 0 {
		t.Fatalf("Gather(canceled) emitted %d observations, want 0", sink.count)
	}
}

func TestSnapshotReturnsZeroGraphAcrossContextsP69(t *testing.T) {
	t.Parallel()

	src := New()
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{name: "background", ctx: context.Background()},
		{name: "canceled", ctx: canceledCtx},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph, err := src.Snapshot(tc.ctx)
			if !errors.Is(err, errRosterUnavailable) {
				t.Fatalf("Snapshot() err = %v, want %v", err, errRosterUnavailable)
			}
			if !reflect.DeepEqual(graph, identitysource.Graph{}) {
				t.Fatalf("Snapshot() returned non-zero graph: %+v", graph)
			}
		})
	}
}

func TestCloseIdempotentAndConcurrentSafeP69(t *testing.T) {
	t.Parallel()

	src := New()
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers*3)

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := src.Close(context.Background()); err != nil {
				errs <- err
			}
			if err := src.Open(context.Background(), sdk.Config{}); !errors.Is(err, errRosterUnavailable) {
				errs <- errors.New("unexpected Open result")
			}
			if _, err := src.Snapshot(context.Background()); !errors.Is(err, errRosterUnavailable) {
				errs <- errors.New("unexpected Snapshot result")
			}
		}()
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent call failed: %v", err)
	}
}
