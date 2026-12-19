// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hostmetrics

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRound2P16(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in   float64
		want float64
	}{
		{in: 0, want: 0},
		{in: 12.344, want: 12.34},
		{in: 12.345, want: 12.35},
		{in: 99.999, want: 100},
		{in: -1.236, want: -1.24},
	}
	for _, tc := range cases {
		if got := round2(tc.in); got != tc.want {
			t.Fatalf("round2(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestLoadAndWriteHistoryP16(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	t.Run("missing file returns empty", func(t *testing.T) {
		t.Parallel()
		samples, lines := loadHistory(filepath.Join(t.TempDir(), "absent.jsonl"), now)
		if len(samples) != 0 || lines != 0 {
			t.Fatalf("got (%d samples, %d lines), want (0, 0)", len(samples), lines)
		}
	})

	t.Run("filters corrupt and expired lines", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "history.jsonl")
		oldSample := Sample{At: now.Add(-25 * time.Hour), CPUPercent: 10}
		exactCutoff := Sample{At: now.Add(-24 * time.Hour), CPUPercent: 20}
		fresh1 := Sample{At: now.Add(-2 * time.Hour), CPUPercent: 30, Load1: 1.5, MemoryUsedBytes: 1024}
		fresh2 := Sample{At: now.Add(-1 * time.Minute), CPUPercent: 45, SwapUsedBytes: 512}

		var b strings.Builder
		for _, s := range []Sample{oldSample, exactCutoff, fresh1} {
			raw, err := json.Marshal(s)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			b.Write(raw)
			b.WriteByte('\n')
		}
		b.WriteString("{not-valid-json\n")
		rawFresh2, err := json.Marshal(fresh2)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		b.Write(rawFresh2)
		b.WriteByte('\n')

		if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
			t.Fatalf("write file: %v", err)
		}

		got, lines := loadHistory(path, now)
		if lines != 5 {
			t.Fatalf("lines = %d, want 5", lines)
		}
		if len(got) != 2 || got[0].CPUPercent != 30 || got[1].CPUPercent != 45 {
			t.Fatalf("unexpected loaded samples: %+v", got)
		}
	})

	t.Run("caps loaded history at HistoryLen", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "full.jsonl")
		total := HistoryLen + 10
		samples := make([]Sample, 0, total)
		for i := 0; i < total; i++ {
			samples = append(samples, Sample{
				At:         now.Add(-time.Duration(total-i) * time.Second),
				CPUPercent: float64(i),
			})
		}
		if err := writeHistory(path, samples); err != nil {
			t.Fatalf("writeHistory: %v", err)
		}
		got, lines := loadHistory(path, now)
		if lines != total {
			t.Fatalf("lines = %d, want %d", lines, total)
		}
		if len(got) != HistoryLen {
			t.Fatalf("len(got) = %d, want %d", len(got), HistoryLen)
		}
		if got[0].CPUPercent != 10 || got[len(got)-1].CPUPercent != float64(total-1) {
			t.Fatalf("kept range [%v..%v], want [10..%d]", got[0].CPUPercent, got[len(got)-1].CPUPercent, total-1)
		}
	})
}

func TestMonitorPersistCompactionAndNoFileP16(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	// Empty file path is a no-op.
	mNoFile := &Monitor{now: func() time.Time { return now }}
	if err := mNoFile.persist(Sample{At: now, CPUPercent: 5}); err != nil {
		t.Fatalf("persist with empty file path failed: %v", err)
	}

	// Normal append then compaction when lines+1 > 2*HistoryLen.
	path := filepath.Join(t.TempDir(), "metrics.jsonl")
	m := &Monitor{
		file: path,
		now:  func() time.Time { return now },
	}
	s1 := Sample{At: now.Add(-2 * time.Minute), CPUPercent: 12.5}
	m.history = append(m.history, s1)
	if err := m.persist(s1); err != nil {
		t.Fatalf("persist append failed: %v", err)
	}
	if m.lines != 1 {
		t.Fatalf("m.lines = %d, want 1", m.lines)
	}

	// Simulate file reaching compaction threshold.
	s2 := Sample{At: now.Add(-1 * time.Minute), CPUPercent: 22.5}
	m.history = append(m.history, s2)
	m.lines = 2 * HistoryLen
	if err := m.persist(s2); err != nil {
		t.Fatalf("persist compaction failed: %v", err)
	}
	if m.lines != 2 {
		t.Fatalf("m.lines after compaction = %d, want 2", m.lines)
	}
	loaded, lines := loadHistory(path, now)
	if lines != 2 || len(loaded) != 2 || loaded[1].CPUPercent != 22.5 {
		t.Fatalf("reloaded compacted history = (%+v, lines=%d)", loaded, lines)
	}
}

func TestMonitorSessionFoldersCacheAndRunCancelP16(t *testing.T) {
	t.Parallel()

	current := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	m := New("", root, nil)
	m.now = func() time.Time { return current }

	first := m.sessionFolders(context.Background())
	if first.Root != root || !first.MeasuredAt.Equal(current) {
		t.Fatalf("first sessionFolders = %+v", first)
	}

	// Advance less than FolderCacheTTL: cached value must be returned.
	current = current.Add(FolderCacheTTL - time.Second)
	cached := m.sessionFolders(context.Background())
	if !cached.MeasuredAt.Equal(first.MeasuredAt) {
		t.Fatalf("expected cached MeasuredAt %v, got %v", first.MeasuredAt, cached.MeasuredAt)
	}

	// Advance past FolderCacheTTL: fresh measurement must occur.
	current = first.MeasuredAt.Add(FolderCacheTTL)
	refreshed := m.sessionFolders(context.Background())
	if !refreshed.MeasuredAt.Equal(current) {
		t.Fatalf("expected refreshed MeasuredAt %v, got %v", current, refreshed.MeasuredAt)
	}

	// Run with an already-canceled context returns promptly.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.Run(ctx)
}
