//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package aicontroltower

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

func TestNewReturnsDistinctNonNilInstancesP69(t *testing.T) {
	t.Parallel()

	first := New()
	second := New()
	if first == nil || second == nil {
		t.Fatal("New() returned nil Source")
	}
	d1 := first.Descriptor()
	d2 := second.Descriptor()
	if !reflect.DeepEqual(d1, d2) {
		t.Fatalf("Descriptor mismatch across instances: %+v vs %+v", d1, d2)
	}
	if !d1.Type.Valid() {
		t.Fatalf("Descriptor().Type %q is not valid", d1.Type)
	}
	if len(d1.ConfigFields) != 0 || len(d1.Surfaces) != 0 {
		t.Fatalf("expected stub descriptor to have no ConfigFields or Surfaces, got %+v", d1)
	}
}

func TestOpenRejectsPopulatedAndCanceledContextP69(t *testing.T) {
	t.Parallel()

	src := New()
	cfg := sdk.Config{Settings: map[string]string{
		"base_url": "https://fixture.invalid",
		"token":    "fixture-token",
	}}

	if err := src.Open(context.Background(), cfg); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Open(populated) err = %v, want %v", err, errRosterUnavailable)
	} else if !strings.Contains(err.Error(), "Business") {
		t.Fatalf("Open(populated) err = %q, want mention of Business", err.Error())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.Open(ctx, cfg); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Open(canceled) err = %v, want %v", err, errRosterUnavailable)
	}
}

func TestGatherAndSnapshotWithCanceledContextAndSinkP69(t *testing.T) {
	t.Parallel()

	src := New()
	sink := &p69RecordingSink{}

	if err := src.Gather(context.Background(), sink); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Gather(sink) err = %v, want %v", err, errRosterUnavailable)
	}
	if sink.count != 0 {
		t.Fatalf("Gather emitted %d observations on refusal, want 0", sink.count)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.Gather(ctx, sink); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Gather(canceled) err = %v, want %v", err, errRosterUnavailable)
	}

	graph, err := src.Snapshot(ctx)
	if !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Snapshot(canceled) err = %v, want %v", err, errRosterUnavailable)
	}
	if !reflect.DeepEqual(graph, identitysource.Graph{}) {
		t.Fatalf("Snapshot(canceled) returned non-zero graph: %+v", graph)
	}
}

func TestCloseIdempotentAcrossRepeatedAndCanceledCallsP69(t *testing.T) {
	t.Parallel()

	src := New()
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("initial Close() err = %v, want nil", err)
	}
	_ = src.Open(context.Background(), sdk.Config{})
	_ = src.Gather(context.Background(), nil)
	_, _ = src.Snapshot(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := range 3 {
		if err := src.Close(ctx); err != nil {
			t.Fatalf("Close() iteration %d err = %v, want nil", i, err)
		}
	}
}

func TestConcurrentSourceCallsDeterministicP69(t *testing.T) {
	t.Parallel()

	src := New()
	sink := &p69RecordingSink{}
	const workers = 8

	var wg sync.WaitGroup
	errs := make(chan error, workers*4)

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if d := src.Descriptor(); d.Name != Name {
				errs <- errors.New("unexpected descriptor name: " + d.Name)
			}
			if err := src.Open(context.Background(), sdk.Config{}); !errors.Is(err, errRosterUnavailable) {
				errs <- errors.New("unexpected Open error")
			}
			if err := src.Gather(context.Background(), sink); !errors.Is(err, errRosterUnavailable) {
				errs <- errors.New("unexpected Gather error")
			}
			if g, err := src.Snapshot(context.Background()); !errors.Is(err, errRosterUnavailable) || !reflect.DeepEqual(g, identitysource.Graph{}) {
				errs <- errors.New("unexpected Snapshot result")
			}
			if err := src.Close(context.Background()); err != nil {
				errs <- err
			}
		}()
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent worker failure: %v", err)
	}
	if sink.count != 0 {
		t.Fatalf("concurrent Gather emitted %d observations, want 0", sink.count)
	}
}
