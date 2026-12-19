//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package aicontroltower

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/connectors/identitysource"
	"github.com/olivaresai/olivares/sdk"
)

func TestRosterUnavailableDescriptorCoverage(t *testing.T) {
	t.Parallel()

	src := New()
	if src == nil {
		t.Fatal("New() returned nil")
	}
	desc := src.Descriptor()
	if desc.Name != Name || Name != "olivares.ai-control-tower" {
		t.Fatalf("Descriptor().Name = %q, want %q", desc.Name, Name)
	}
	if desc.Version != "0.1.0" {
		t.Fatalf("Descriptor().Version = %q, want 0.1.0", desc.Version)
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor().APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
	if desc.Type != sdk.TypeSource {
		t.Fatalf("Descriptor().Type = %q, want %q", desc.Type, sdk.TypeSource)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("Descriptor() missing title or description: %+v", desc)
	}
}

func TestRosterUnavailableLifecycleCoverage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	src := New()

	if err := src.Open(ctx, sdk.Config{}); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Open() err = %v, want %v", err, errRosterUnavailable)
	}
	if err := src.Gather(ctx, nil); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Gather() err = %v, want %v", err, errRosterUnavailable)
	}
	if err := src.Close(ctx); err != nil {
		t.Fatalf("Close() err = %v, want nil", err)
	}
	graph, err := src.Snapshot(ctx)
	if !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Snapshot() err = %v, want %v", err, errRosterUnavailable)
	}
	if len(graph.Identities) != 0 || len(graph.Collections) != 0 || len(graph.Memberships) != 0 {
		t.Fatalf("Snapshot() returned non-empty graph: %+v", graph)
	}
	var _ sdk.SourceConnector = src
	var _ identitysource.GraphProvider = src
}
