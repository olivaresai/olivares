//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package identitytest

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/connectors/identitysource"
	"github.com/olivaresai/olivares/sdk"
)

type p69StubSource struct {
	openErr     error
	snapshotErr error
	openCalls   int
	gatherCalls int
	closeCalls  int
	snapCalls   int
	openCtx     context.Context
	snapCtx     context.Context
	openCfg     sdk.Config
}

func (s *p69StubSource) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: "olivares.p69-stub", Version: "0.1.0", APIVersion: sdk.APIVersion, Type: sdk.TypeSource}
}

func (s *p69StubSource) Open(ctx context.Context, cfg sdk.Config) error {
	s.openCalls++
	s.openCtx = ctx
	s.openCfg = cfg
	return s.openErr
}

func (s *p69StubSource) Gather(context.Context, sdk.Sink) error {
	s.gatherCalls++
	return nil
}

func (s *p69StubSource) Close(context.Context) error {
	s.closeCalls++
	return nil
}

func (s *p69StubSource) Snapshot(ctx context.Context) (identitysource.Graph, error) {
	s.snapCalls++
	s.snapCtx = ctx
	return identitysource.Graph{}, s.snapshotErr
}

func TestAssertUnavailablePassesAllFixtureConfigKeysP69(t *testing.T) {
	var instances []*p69StubSource
	AssertUnavailable(t, func() Source {
		s := &p69StubSource{
			openErr:     errors.New("directory inventory requires Business"),
			snapshotErr: errors.New("directory inventory requires Business"),
		}
		instances = append(instances, s)
		return s
	})

	if len(instances) != 2 {
		t.Fatalf("expected 2 instances, got %d", len(instances))
	}
	wantSettings := map[string]string{
		"path":         "testdata",
		"entries_file": "testdata/entries.json",
		"base_url":     "https://fixture.invalid",
		"token":        "fixture-token",
		"admin_key":    "fix" + "ture-admin",
		"access_token": "fixture-token",
		"org_id":       "fixture-org",
	}
	got := instances[1].openCfg.Settings
	if len(got) != len(wantSettings) {
		t.Fatalf("configured Settings len = %d, want %d: %+v", len(got), len(wantSettings), got)
	}
	for k, want := range wantSettings {
		if got[k] != want {
			t.Errorf("Settings[%q] = %q, want %q", k, got[k], want)
		}
	}
}

func TestAssertUnavailablePassesNonNilBackgroundContextsP69(t *testing.T) {
	var instances []*p69StubSource
	AssertUnavailable(t, func() Source {
		s := &p69StubSource{
			snapshotErr: errors.New("requires Business"),
		}
		instances = append(instances, s)
		return s
	})

	if len(instances) != 2 {
		t.Fatalf("expected 2 instances, got %d", len(instances))
	}
	if instances[0].snapCtx == nil {
		t.Fatal("offline Snapshot ctx is nil, want non-nil context")
	}
	if err := instances[0].snapCtx.Err(); err != nil {
		t.Fatalf("offline Snapshot ctx err = %v, want nil", err)
	}
	if instances[1].openCtx == nil {
		t.Fatal("configured Open ctx is nil, want non-nil context")
	}
	if err := instances[1].openCtx.Err(); err != nil {
		t.Fatalf("configured Open ctx err = %v, want nil", err)
	}
	if instances[1].snapCtx == nil {
		t.Fatal("configured Snapshot ctx is nil, want non-nil context")
	}
	if err := instances[1].snapCtx.Err(); err != nil {
		t.Fatalf("configured Snapshot ctx err = %v, want nil", err)
	}
}

func TestAssertUnavailableInvokesFactoryFreshPerSubtestP69(t *testing.T) {
	var instances []*p69StubSource
	AssertUnavailable(t, func() Source {
		s := &p69StubSource{
			snapshotErr: errors.New("Business edition required"),
		}
		instances = append(instances, s)
		return s
	})

	if len(instances) != 2 {
		t.Fatalf("expected 2 factory invocations, got %d", len(instances))
	}
	if instances[0] == instances[1] {
		t.Fatal("expected distinct Source instances for offline and configured subtests")
	}
}

func TestAssertUnavailableAcceptsNilOpenErrorWhenSnapshotRefusesP69(t *testing.T) {
	var instances []*p69StubSource
	AssertUnavailable(t, func() Source {
		s := &p69StubSource{
			openErr:     nil,
			snapshotErr: errors.New("roster requires Business"),
		}
		instances = append(instances, s)
		return s
	})

	if len(instances) != 2 {
		t.Fatalf("expected 2 instances, got %d", len(instances))
	}
	if instances[1].openCalls != 1 || instances[1].snapCalls != 1 {
		t.Fatalf("configured calls = (open=%d, snap=%d), want (1, 1)", instances[1].openCalls, instances[1].snapCalls)
	}
}

func TestAssertUnavailableDoesNotCallGatherOrCloseP69(t *testing.T) {
	var instances []*p69StubSource
	AssertUnavailable(t, func() Source {
		s := &p69StubSource{
			openErr:     errors.New("requires Business"),
			snapshotErr: errors.New("requires Business"),
		}
		instances = append(instances, s)
		return s
	})

	for i, inst := range instances {
		if inst.gatherCalls != 0 {
			t.Errorf("instance[%d] Gather called %d times, want 0", i, inst.gatherCalls)
		}
		if inst.closeCalls != 0 {
			t.Errorf("instance[%d] Close called %d times, want 0", i, inst.closeCalls)
		}
	}
}
