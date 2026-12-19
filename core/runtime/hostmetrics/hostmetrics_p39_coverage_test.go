//go:build linux

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hostmetrics

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseCPUAndCPUPercentP39(t *testing.T) {
	// 10 columns: columns 9 and 10 (guest, guest_nice) must be ignored.
	cpu, err := parseCPU("cpu  10 20 30 40 50 60 70 80 999 888\ncpu0 1 2 3 4 5\n")
	if err != nil {
		t.Fatalf("parseCPU(10 cols) error = %v", err)
	}
	wantTotal := uint64(10 + 20 + 30 + 40 + 50 + 60 + 70 + 80)
	wantIdle := uint64(40 + 50)
	if cpu.total != wantTotal || cpu.idle != wantIdle {
		t.Fatalf("parseCPU(10 cols) = %+v, want total=%d idle=%d", cpu, wantTotal, wantIdle)
	}

	// Minimum valid 5 columns (cpu + user nice system idle).
	minCPU, err := parseCPU("cpu 100 0 50 350")
	if err != nil || minCPU.total != 500 || minCPU.idle != 350 {
		t.Fatalf("parseCPU(5 cols) = (%+v, %v), want total=500 idle=350", minCPU, err)
	}

	for _, bad := range []string{
		"",
		"cpu0 1 2 3 4",
		"cpu 1 2 3",
		"cpu 1 2 bad 4",
		"cpu -1 2 3 4",
	} {
		if _, err := parseCPU(bad); err == nil {
			t.Errorf("parseCPU(%q) succeeded, want error", bad)
		}
	}

	// cpuPercent edge cases.
	if got := cpuPercent(cpuTimes{idle: 50, total: 100}, cpuTimes{idle: 50, total: 100}); got != 0 {
		t.Errorf("cpuPercent(zero delta) = %v, want 0", got)
	}
	if got := cpuPercent(cpuTimes{idle: 50, total: 100}, cpuTimes{idle: 40, total: 90}); got != 0 {
		t.Errorf("cpuPercent(total rollback) = %v, want 0", got)
	}
	if got := cpuPercent(cpuTimes{idle: 50, total: 100}, cpuTimes{idle: 40, total: 120}); got != 0 {
		t.Errorf("cpuPercent(idle rollback) = %v, want 0", got)
	}
	if got := cpuPercent(cpuTimes{idle: 100, total: 200}, cpuTimes{idle: 100, total: 300}); got != 100 {
		t.Errorf("cpuPercent(100%% busy) = %v, want 100", got)
	}
	if got := cpuPercent(cpuTimes{idle: 100, total: 200}, cpuTimes{idle: 200, total: 300}); got != 0 {
		t.Errorf("cpuPercent(100%% idle) = %v, want 0", got)
	}
}

func TestParseMemoryEdgeCasesP39(t *testing.T) {
	// SwapFree > SwapTotal must clamp SwapFree to SwapTotal (0 swap used).
	info := "IgnoredLineWithoutColon\nMemTotal: 2048 kB\nMemAvailable: 512 kB\nSwapTotal: 100 kB\nSwapFree: 250 kB\nBadNum: nope kB\n"
	mem, swap, err := parseMemory(info)
	if err != nil {
		t.Fatalf("parseMemory(clamped swap) error = %v", err)
	}
	if mem.TotalBytes != 2048<<10 || mem.AvailableBytes != 512<<10 || mem.UsedBytes != 1536<<10 {
		t.Fatalf("mem = %+v", mem)
	}
	if swap.TotalBytes != 100<<10 || swap.UsedBytes != 0 {
		t.Fatalf("swap = %+v, want total=%d used=0", swap, 100<<10)
	}

	// Host without swap keys yields zero swap.
	mem2, swap2, err := parseMemory("MemTotal: 1024 kB\nMemAvailable: 1024 kB\n")
	if err != nil || mem2.UsedBytes != 0 || swap2.TotalBytes != 0 || swap2.UsedBytes != 0 {
		t.Fatalf("parseMemory(no swap) = (%+v, %+v, %v)", mem2, swap2, err)
	}

	for _, bad := range []string{
		"",
		"MemTotal: 1000 kB\n",
		"MemAvailable: 500 kB\n",
		"MemTotal: 500 kB\nMemAvailable: 600 kB\n",
	} {
		if _, _, err := parseMemory(bad); err == nil {
			t.Errorf("parseMemory(%q) succeeded, want error", bad)
		}
	}
}

func TestParseMountinfoAndUnescapeMountP39(t *testing.T) {
	line := `42 1 8:1 / /mnt/a\040b\011c\134d rw,relatime shared:2 master:1 - xfs /dev/disk\0401 rw`
	mount, dev, typ, src, ok := parseMountinfo(line)
	if !ok || mount != "/mnt/a b\tc\\d" || dev != "8:1" || typ != "xfs" || src != "/dev/disk 1" {
		t.Fatalf("parseMountinfo = (%q, %q, %q, %q, %v)", mount, dev, typ, src, ok)
	}

	// Non-octal or short trailing escapes pass through literally.
	if got := unescapeMount(`/plain/path`); got != `/plain/path` {
		t.Errorf("unescapeMount(plain) = %q", got)
	}
	if got := unescapeMount(`/a\999\04`); got != `/a\999\04` {
		t.Errorf("unescapeMount(invalid octal) = %q", got)
	}

	for _, bad := range []string{
		"",
		"42 1 8:1 / /mnt rw",
		"42 1 8:1 / - ext4 /dev/sda1",
		"42 1 8:1 / /mnt - ext4",
	} {
		if _, _, _, _, ok := parseMountinfo(bad); ok {
			t.Errorf("parseMountinfo(%q) ok=true, want false", bad)
		}
	}
}

func TestLoadWriteHistoryAndRound2P39(t *testing.T) {
	if got := round2(12.345); got != 12.35 {
		t.Errorf("round2(12.345) = %v, want 12.35", got)
	}
	if got := round2(0); got != 0 {
		t.Errorf("round2(0) = %v, want 0", got)
	}

	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	// Missing file returns nil history and 0 lines.
	if h, lines := loadHistory(filepath.Join(dir, "missing.jsonl"), now); h != nil || lines != 0 {
		t.Fatalf("loadHistory(missing) = (%v, %d), want (nil, 0)", h, lines)
	}

	path := filepath.Join(dir, "hist.jsonl")
	samples := []Sample{
		{At: now.Add(-25 * time.Hour), CPUPercent: 10}, // expired
		{At: now.Add(-2 * time.Hour), CPUPercent: 20},  // kept
		{At: now.Add(-1 * time.Hour), CPUPercent: 30},  // kept
	}
	if err := writeHistory(path, samples); err != nil {
		t.Fatalf("writeHistory error = %v", err)
	}
	// Append a corrupt line to verify loadHistory skips it while counting lines.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{corrupt-json\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	loaded, lines := loadHistory(path, now)
	if lines != 4 || len(loaded) != 2 || loaded[0].CPUPercent != 20 || loaded[1].CPUPercent != 30 {
		t.Fatalf("loadHistory = (%+v, lines=%d), want 2 kept samples and 4 lines", loaded, lines)
	}
}

func TestMonitorPersistAndSessionFoldersCacheP39(t *testing.T) {
	dir := t.TempDir()
	histFile := filepath.Join(dir, "metrics.jsonl")
	sessRoot := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(filepath.Join(sessRoot, "s1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessRoot, "not-a-dir.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessRoot, "s1", "a.bin"), bytes.Repeat([]byte("a"), 8192), 0o600); err != nil {
		t.Fatal(err)
	}

	// Empty sessionRoot returns empty Folders.
	emptyRes := measureFolders(context.Background(), "", time.Now().UTC())
	if emptyRes.Root != "" || len(emptyRes.Folders) != 0 || emptyRes.Truncated {
		t.Fatalf("measureFolders(\"\") = %+v", emptyRes)
	}

	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	curTime := t0
	m := &Monitor{
		file:        "",
		sessionRoot: sessRoot,
		now:         func() time.Time { return curTime },
	}

	// persist with empty file is a no-op.
	if err := m.persist(Sample{At: t0}); err != nil {
		t.Fatalf("persist(empty file) error = %v", err)
	}

	// sessionFolders caches within FolderCacheTTL and refreshes once TTL elapses.
	first := m.sessionFolders(context.Background())
	if len(first.Folders) != 1 || first.Folders[0].Name != "s1" || !first.MeasuredAt.Equal(t0) {
		t.Fatalf("first sessionFolders = %+v", first)
	}
	if err := os.MkdirAll(filepath.Join(sessRoot, "s2"), 0o700); err != nil {
		t.Fatal(err)
	}
	curTime = t0.Add(FolderCacheTTL - time.Second)
	cached := m.sessionFolders(context.Background())
	if len(cached.Folders) != 1 || !cached.MeasuredAt.Equal(t0) {
		t.Fatalf("expected cached sessionFolders, got %+v", cached)
	}
	curTime = t0.Add(FolderCacheTTL + time.Second)
	refreshed := m.sessionFolders(context.Background())
	if len(refreshed.Folders) != 2 || !refreshed.MeasuredAt.Equal(curTime) {
		t.Fatalf("expected refreshed sessionFolders with 2 folders, got %+v", refreshed)
	}

	// persist compacts when lines+1 > 2*HistoryLen.
	m.file = histFile
	m.history = []Sample{{At: t0, CPUPercent: 5}, {At: t0.Add(time.Minute), CPUPercent: 15}}
	m.lines = 2 * HistoryLen
	if err := m.persist(m.history[1]); err != nil {
		t.Fatalf("persist(compact) error = %v", err)
	}
	if m.lines != len(m.history) {
		t.Fatalf("m.lines after compact = %d, want %d", m.lines, len(m.history))
	}
}
