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

func TestRound2P35(t *testing.T) {
	cases := []struct {
		in, want float64
	}{
		{0, 0},
		{12.344, 12.34},
		{12.345, 12.35},
		{99.999, 100},
		{-0.126, -0.13},
	}
	for _, tc := range cases {
		if got := round2(tc.in); got != tc.want {
			t.Errorf("round2(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestWriteAndLoadHistoryFilteringP35(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "absent.jsonl")
	if hist, lines := loadHistory(missing, time.Now()); hist != nil || lines != 0 {
		t.Fatalf("loadHistory(missing) = (%v, %d), want (nil, 0)", hist, lines)
	}

	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(dir, "history.jsonl")

	oldSample := Sample{At: now.Add(-25 * time.Hour), CPUPercent: 10, Load1: 0.5}
	recent1 := Sample{At: now.Add(-2 * time.Hour), CPUPercent: 25.5, Load1: 1.2, MemoryUsedBytes: 1024, SwapUsedBytes: 64}
	recent2 := Sample{At: now.Add(-1 * time.Minute), CPUPercent: 40.25, Load1: 2.0, MemoryUsedBytes: 2048, SwapUsedBytes: 128}

	lineOld, _ := json.Marshal(oldSample)
	line1, _ := json.Marshal(recent1)
	line2, _ := json.Marshal(recent2)
	raw := strings.Join([]string{
		string(lineOld),
		"{corrupt json line",
		string(line1),
		"",
		string(line2),
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write history file: %v", err)
	}

	got, lines := loadHistory(path, now)
	if lines != 5 {
		t.Fatalf("lines = %d, want 5", lines)
	}
	if len(got) != 2 || !got[0].At.Equal(recent1.At) || !got[1].At.Equal(recent2.At) {
		t.Fatalf("loaded samples = %+v, want [%+v, %+v]", got, recent1, recent2)
	}

	// Overwrite cleanly with writeHistory and verify reload.
	if err := writeHistory(path, []Sample{recent2}); err != nil {
		t.Fatalf("writeHistory: %v", err)
	}
	got2, lines2 := loadHistory(path, now)
	if lines2 != 1 || len(got2) != 1 || got2[0].MemoryUsedBytes != 2048 {
		t.Fatalf("after writeHistory = (%+v, %d)", got2, lines2)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("temporary file %s.tmp should not remain after writeHistory", path)
	}
}

func TestLoadHistoryTrimsToHistoryLenP35(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "many.jsonl")
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	total := HistoryLen + 15
	samples := make([]Sample, total)
	for i := range samples {
		samples[i] = Sample{
			At:         now.Add(-time.Duration(total-i) * time.Second),
			CPUPercent: float64(i),
		}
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
	if got[0].CPUPercent != 15 || got[len(got)-1].CPUPercent != float64(total-1) {
		t.Fatalf("unexpected retained window: first=%v last=%v", got[0].CPUPercent, got[len(got)-1].CPUPercent)
	}
}

func TestPersistAppendAndCompactionP35(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	// Empty file path is a no-op.
	mNoFile := &Monitor{now: func() time.Time { return now }}
	if err := mNoFile.persist(Sample{At: now}); err != nil {
		t.Fatalf("persist with empty file: %v", err)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "persist.jsonl")
	m := &Monitor{
		file: path,
		now:  func() time.Time { return now },
	}
	s1 := Sample{At: now.Add(-time.Minute), CPUPercent: 11.5}
	s2 := Sample{At: now, CPUPercent: 22.5}
	m.history = []Sample{s1}
	if err := m.persist(s1); err != nil {
		t.Fatalf("persist append 1: %v", err)
	}
	if m.lines != 1 {
		t.Fatalf("lines after append = %d, want 1", m.lines)
	}

	// Simulate reaching the compaction threshold (2*HistoryLen).
	m.lines = 2 * HistoryLen
	m.history = []Sample{s1, s2}
	if err := m.persist(s2); err != nil {
		t.Fatalf("persist compact: %v", err)
	}
	if m.lines != 2 {
		t.Fatalf("lines after compaction = %d, want 2", m.lines)
	}
	reloaded, lines := loadHistory(path, now.Add(time.Second))
	if lines != 2 || len(reloaded) != 2 || reloaded[1].CPUPercent != 22.5 {
		t.Fatalf("reloaded after compaction = (%+v, %d)", reloaded, lines)
	}
}

func TestMonitorNewAndSessionFoldersCacheTTLP35(t *testing.T) {
	dir := t.TempDir()
	histPath := filepath.Join(dir, "h.jsonl")
	now := time.Now().UTC().Truncate(time.Second)
	seed := []Sample{{At: now.Add(-5 * time.Minute), CPUPercent: 33.3, Load1: 0.75}}
	if err := writeHistory(histPath, seed); err != nil {
		t.Fatalf("seed writeHistory: %v", err)
	}

	m := New(histPath, "", nil)
	if m.log == nil {
		t.Fatalf("New with nil logger should install default logger")
	}
	if len(m.history) != 1 || m.history[0].CPUPercent != 33.3 {
		t.Fatalf("New loaded history = %+v, want 1 seeded sample", m.history)
	}

	// Verify sessionFolders serves cached measurement within FolderCacheTTL and refreshes after.
	baseTime := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	curTime := baseTime
	m.now = func() time.Time { return curTime }
	cached := Folders{
		Root:       "/cached-root",
		MeasuredAt: baseTime,
		TotalBytes: 4096,
		Folders:    []Folder{{Name: "sess-a", Bytes: 4096}},
	}
	m.folders = cached

	curTime = baseTime.Add(FolderCacheTTL - time.Second)
	got := m.sessionFolders(context.Background())
	if got.Root != "/cached-root" || got.TotalBytes != 4096 {
		t.Fatalf("expected cached folders within TTL, got %+v", got)
	}

	// Past TTL, cache expires and re-measures sessionRoot ("").
	curTime = baseTime.Add(FolderCacheTTL + time.Second)
	gotExpired := m.sessionFolders(context.Background())
	if gotExpired.Root == "/cached-root" {
		t.Fatalf("expected expired cache to refresh, still got %+v", gotExpired)
	}
}
