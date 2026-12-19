//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package infisical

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

func TestDescriptorContractAndNameConstantP69(t *testing.T) {
	t.Parallel()

	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || Name != "olivares.infisical" {
		t.Fatalf("Descriptor().Name = %q, want %q", desc.Name, Name)
	}
	if !desc.Type.Valid() || desc.Type != sdk.TypeSource {
		t.Fatalf("Descriptor().Type = %q, want valid %q", desc.Type, sdk.TypeSource)
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor().APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
	if len(desc.ConfigFields) != 0 || len(desc.Surfaces) != 0 {
		t.Fatalf("expected no ConfigFields or Surfaces on stub, got %+v", desc)
	}
}

func TestOpenRefusesSettingsAndCanceledContextP69(t *testing.T) {
	t.Parallel()

	src := New()
	cfg := sdk.Config{Settings: map[string]string{
		"base_url": "https://infisical.fixture.invalid",
		"token":    "fixture-token",
		"org_id":   "fixture-org",
	}}

	err := src.Open(context.Background(), cfg)
	if !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Open(settings) err = %v, want %v", err, errRosterUnavailable)
	}
	if !strings.Contains(err.Error(), "Business") {
		t.Fatalf("Open(settings) err = %q, want mention of Business", err.Error())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.Open(ctx, cfg); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Open(canceled) err = %v, want %v", err, errRosterUnavailable)
	}
}

func TestGatherRefusesWithoutEmittingToSinkP69(t *testing.T) {
	t.Parallel()

	src := New()
	sink := &p69RecordingSink{}

	if err := src.Gather(context.Background(), sink); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Gather() err = %v, want %v", err, errRosterUnavailable)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.Gather(ctx, sink); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Gather(canceled) err = %v, want %v", err, errRosterUnavailable)
	}
	if sink.count != 0 {
		t.Fatalf("Gather emitted %d observations, want 0", sink.count)
	}
}

func TestSnapshotZeroGraphAndErrorIdentityP69(t *testing.T) {
	t.Parallel()

	src := New()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	for _, c := range []context.Context{context.Background(), ctx} {
		graph, err := src.Snapshot(c)
		if !errors.Is(err, errRosterUnavailable) {
			t.Fatalf("Snapshot() err = %v, want %v", err, errRosterUnavailable)
		}
		if !reflect.DeepEqual(graph, identitysource.Graph{}) {
			t.Fatalf("Snapshot() returned non-zero graph: %+v", graph)
		}
	}
}

func TestConcurrentLifecycleAndRepeatedCloseP69(t *testing.T) {
	t.Parallel()

	src := New()
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers*4)

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if d := src.Descriptor(); d.Name != Name {
				errs <- errors.New("unexpected descriptor name")
			}
			if err := src.Open(context.Background(), sdk.Config{}); !errors.Is(err, errRosterUnavailable) {
				errs <- errors.New("unexpected Open error")
			}
			if err := src.Gather(context.Background(), nil); !errors.Is(err, errRosterUnavailable) {
				errs <- errors.New("unexpected Gather error")
			}
			if err := src.Close(context.Background()); err != nil {
				errs <- err
			}
		}()
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent lifecycle failure: %v", err)
	}
}
