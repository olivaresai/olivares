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

type stubUnavailableSource struct {
	openErr     error
	snapshotErr error
	openCalls   int
	lastCfg     sdk.Config
	snapCalls   int
}

func (s *stubUnavailableSource) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: "olivares.stub", Type: sdk.TypeSource}
}

func (s *stubUnavailableSource) Open(_ context.Context, cfg sdk.Config) error {
	s.openCalls++
	s.lastCfg = cfg
	return s.openErr
}

func (s *stubUnavailableSource) Gather(context.Context, sdk.Sink) error { return nil }

func (s *stubUnavailableSource) Close(context.Context) error { return nil }

func (s *stubUnavailableSource) Snapshot(context.Context) (identitysource.Graph, error) {
	s.snapCalls++
	return identitysource.Graph{}, s.snapshotErr
}

func TestAssertUnavailablePassesForBusinessRefusal(t *testing.T) {
	var created []*stubUnavailableSource
	AssertUnavailable(t, func() Source {
		s := &stubUnavailableSource{
			snapshotErr: errors.New("inventory requires Business edition"),
		}
		created = append(created, s)
		return s
	})

	if len(created) != 2 {
		t.Fatalf("expected 2 subtest instances (offline + configured), got %d", len(created))
	}
	if created[0].openCalls != 0 {
		t.Errorf("offline subtest called Open %d times, want 0", created[0].openCalls)
	}
	if created[0].snapCalls != 1 {
		t.Errorf("offline subtest called Snapshot %d times, want 1", created[0].snapCalls)
	}
	if created[1].openCalls != 1 {
		t.Errorf("configured subtest called Open %d times, want 1", created[1].openCalls)
	}
	if created[1].lastCfg.Get("base_url") != "https://fixture.invalid" {
		t.Errorf("configured subtest base_url = %q, want fixture URL", created[1].lastCfg.Get("base_url"))
	}
	if created[1].snapCalls != 1 {
		t.Errorf("configured subtest called Snapshot %d times, want 1", created[1].snapCalls)
	}
}

func TestAssertUnavailableAcceptsBusinessErrorOnOpen(t *testing.T) {
	AssertUnavailable(t, func() Source {
		return &stubUnavailableSource{
			openErr:     errors.New("connector requires Business edition"),
			snapshotErr: errors.New("inventory requires Business edition"),
		}
	})
}
