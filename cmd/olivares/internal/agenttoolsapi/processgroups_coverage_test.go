// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTrackAndUntrackGroupCoverage(t *testing.T) {
	t.Run("trackGroup initializes map, stores, overwrites, and untrackGroup removes", func(t *testing.T) {
		m := &Module{}
		if m.groups != nil {
			t.Fatal("expected nil groups map initially")
		}

		// Untracking on a nil map must be a safe no-op.
		m.untrackGroup(42001)

		m.trackGroup(42001, "ollama")
		m.trackGroup(42002, "model-server")
		if len(m.groups) != 2 {
			t.Fatalf("len(m.groups) = %d, want 2", len(m.groups))
		}
		if m.groups[42001] != "ollama" || m.groups[42002] != "model-server" {
			t.Errorf("unexpected groups map: %v", m.groups)
		}

		// Overwrite existing pgid label.
		m.trackGroup(42001, "ollama-restarted")
		if m.groups[42001] != "ollama-restarted" {
			t.Errorf("m.groups[42001] = %q, want %q", m.groups[42001], "ollama-restarted")
		}

		// Untrack missing pgid leaves others intact.
		m.untrackGroup(99999)
		if len(m.groups) != 2 {
			t.Fatalf("len(m.groups) after missing untrack = %d, want 2", len(m.groups))
		}

		// Untrack tracked pgids.
		m.untrackGroup(42001)
		if _, exists := m.groups[42001]; exists {
			t.Error("pgid 42001 still present after untrackGroup")
		}
		m.untrackGroup(42002)
		if len(m.groups) != 0 {
			t.Errorf("len(m.groups) = %d, want 0", len(m.groups))
		}
	})
}

func TestKillGroupsEmptyAndUnreachableCoverage(t *testing.T) {
	cases := []struct {
		name   string
		groups map[int]string
	}{
		{
			name:   "nil groups map returns empty slice",
			groups: nil,
		},
		{
			name:   "empty groups map returns empty slice",
			groups: map[int]string{},
		},
		{
			name:   "non-existent high pgid returns empty slice",
			groups: map[int]string{2147483000: "ghost-server"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &Module{groups: tc.groups}
			if got := m.killGroups(); len(got) != 0 {
				t.Errorf("killGroups() = %v, want empty", got)
			}
		})
	}
}

func TestCloseWithinCoverage(t *testing.T) {
	t.Run("completes cleanly before deadline", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		m := &Module{ctx: ctx, cancel: cancel}

		boundCtx, boundCancel := context.WithTimeout(context.Background(), time.Second)
		defer boundCancel()
		if err := m.CloseWithin(boundCtx); err != nil {
			t.Fatalf("CloseWithin() = %v, want nil", err)
		}
		select {
		case <-ctx.Done():
		default:
			t.Fatal("expected module context to be canceled by CloseWithin")
		}
	})

	t.Run("returns deadline error when wg outlasts bound", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		m := &Module{ctx: ctx, cancel: cancel}
		m.wg.Add(1)
		defer m.wg.Done()

		boundCtx, boundCancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer boundCancel()
		err := m.CloseWithin(boundCtx)
		if err == nil {
			t.Fatal("CloseWithin() = nil, want deadline error")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("CloseWithin() = %v, want context.DeadlineExceeded", err)
		}
		if !strings.Contains(err.Error(), "stop bound") {
			t.Errorf("CloseWithin() = %q, want substring %q", err.Error(), "stop bound")
		}
	})
}
