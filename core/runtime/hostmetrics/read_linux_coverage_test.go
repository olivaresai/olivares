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

func TestParseCPUCoverage(t *testing.T) {
	cases := []struct {
		name      string
		stat      string
		wantTotal uint64
		wantIdle  uint64
		wantErr   bool
	}{
		{
			name:      "minimum five fields without iowait",
			stat:      "cpu 10 20 30 40\n",
			wantTotal: 100,
			wantIdle:  40,
		},
		{
			name:      "ignores guest and guest_nice beyond column 8",
			stat:      "cpu 10 20 30 40 50 60 70 80 900 1000\ncpu0 1 2 3 4 5\n",
			wantTotal: 360,
			wantIdle:  90,
		},
		{
			name:    "rejects non-aggregate cpu0 header",
			stat:    "cpu0 10 20 30 40 50\n",
			wantErr: true,
		},
		{
			name:    "rejects fewer than five fields",
			stat:    "cpu 10 20 30\n",
			wantErr: true,
		},
		{
			name:    "rejects non-numeric jiffy field",
			stat:    "cpu 10 bad 30 40 50\n",
			wantErr: true,
		},
		{
			name:    "rejects empty stat input",
			stat:    "",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCPU(tc.stat)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseCPU(%q) = %+v, want error", tc.stat, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseCPU(%q) unexpected err: %v", tc.stat, err)
			}
			if got.total != tc.wantTotal || got.idle != tc.wantIdle {
				t.Errorf("parseCPU() = %+v, want {idle:%d total:%d}", got, tc.wantIdle, tc.wantTotal)
			}
		})
	}
}

func TestCPUPercentCoverage(t *testing.T) {
	cases := []struct {
		name string
		prev cpuTimes
		cur  cpuTimes
		want float64
	}{
		{name: "100 percent busy", prev: cpuTimes{idle: 100, total: 200}, cur: cpuTimes{idle: 100, total: 300}, want: 100},
		{name: "0 percent busy", prev: cpuTimes{idle: 100, total: 200}, cur: cpuTimes{idle: 200, total: 300}, want: 0},
		{name: "25 percent busy", prev: cpuTimes{idle: 100, total: 200}, cur: cpuTimes{idle: 175, total: 300}, want: 25},
		{name: "zero delta returns 0", prev: cpuTimes{idle: 100, total: 200}, cur: cpuTimes{idle: 100, total: 200}, want: 0},
		{name: "total regression returns 0", prev: cpuTimes{idle: 100, total: 300}, cur: cpuTimes{idle: 100, total: 200}, want: 0},
		{name: "idle regression returns 0", prev: cpuTimes{idle: 150, total: 200}, cur: cpuTimes{idle: 100, total: 300}, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cpuPercent(tc.prev, tc.cur); got != tc.want {
				t.Errorf("cpuPercent(%+v, %+v) = %v, want %v", tc.prev, tc.cur, got, tc.want)
			}
		})
	}
}

func TestParseMemoryCoverage(t *testing.T) {
	cases := []struct {
		name     string
		info     string
		wantMem  Memory
		wantSwap Swap
		wantErr  bool
	}{
		{
			name:     "valid memory without swap lines",
			info:     "MemTotal: 2048 kB\nMemAvailable: 512 kB\n",
			wantMem:  Memory{TotalBytes: 2048 << 10, UsedBytes: 1536 << 10, AvailableBytes: 512 << 10},
			wantSwap: Swap{},
		},
		{
			name:     "swapFree exceeding swapTotal clamps used swap to zero",
			info:     "MemTotal: 1000 kB\nMemAvailable: 500 kB\nSwapTotal: 100 kB\nSwapFree: 250 kB\n",
			wantMem:  Memory{TotalBytes: 1000 << 10, UsedBytes: 500 << 10, AvailableBytes: 500 << 10},
			wantSwap: Swap{TotalBytes: 100 << 10, UsedBytes: 0},
		},
		{
			name:     "ignores malformed and non-numeric lines",
			info:     "malformed line without colon\nNoise: notanumber kB\nMemTotal: 400 kB\nMemAvailable: 100 kB\n",
			wantMem:  Memory{TotalBytes: 400 << 10, UsedBytes: 300 << 10, AvailableBytes: 100 << 10},
			wantSwap: Swap{},
		},
		{
			name:    "available exceeding total refused",
			info:    "MemTotal: 500 kB\nMemAvailable: 600 kB\n",
			wantErr: true,
		},
		{
			name:    "missing MemTotal refused",
			info:    "MemAvailable: 500 kB\n",
			wantErr: true,
		},
		{
			name:    "missing MemAvailable refused",
			info:    "MemTotal: 500 kB\n",
			wantErr: true,
		},
		{
			name:    "empty meminfo refused",
			info:    "",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mem, swap, err := parseMemory(tc.info)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseMemory() = (%+v, %+v), want error", mem, swap)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMemory() unexpected err: %v", err)
			}
			if mem != tc.wantMem || swap != tc.wantSwap {
				t.Errorf("parseMemory() = (%+v, %+v), want (%+v, %+v)", mem, swap, tc.wantMem, tc.wantSwap)
			}
		})
	}
}

func TestParseMountinfoAndUnescapeCoverage(t *testing.T) {
	mountCases := []struct {
		name      string
		line      string
		wantMount string
		wantDev   string
		wantTyp   string
		wantSrc   string
		wantOK    bool
	}{
		{
			name:      "standard line with optional tags and escapes",
			line:      `42 1 259:2 / /mnt/data\040vol rw,relatime shared:1 master:2 - xfs /dev/nvme\040disk rw`,
			wantMount: "/mnt/data vol",
			wantDev:   "259:2",
			wantTyp:   "xfs",
			wantSrc:   "/dev/nvme disk",
			wantOK:    true,
		},
		{
			name:   "missing dash separator",
			line:   `42 1 259:2 / /mnt/data rw ext4 /dev/sda1 rw`,
			wantOK: false,
		},
		{
			name:   "too few left fields",
			line:   `42 1 259:2 / - ext4 /dev/sda1 rw`,
			wantOK: false,
		},
		{
			name:   "too few right fields",
			line:   `42 1 259:2 / /mnt/data rw - ext4`,
			wantOK: false,
		},
		{
			name:   "empty line",
			line:   "",
			wantOK: false,
		},
	}

	for _, tc := range mountCases {
		t.Run(tc.name, func(t *testing.T) {
			mount, dev, typ, src, ok := parseMountinfo(tc.line)
			if ok != tc.wantOK {
				t.Fatalf("parseMountinfo() ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && (mount != tc.wantMount || dev != tc.wantDev || typ != tc.wantTyp || src != tc.wantSrc) {
				t.Errorf("parseMountinfo() = (%q, %q, %q, %q), want (%q, %q, %q, %q)",
					mount, dev, typ, src, tc.wantMount, tc.wantDev, tc.wantTyp, tc.wantSrc)
			}
		})
	}

	unescapeCases := []struct {
		in   string
		want string
	}{
		{"/var/lib/olivares", "/var/lib/olivares"},
		{`/mnt/a\040b\011c\012d\134e`, "/mnt/a b\tc\nd\\e"},
		{`/mnt/invalid\999octal`, `/mnt/invalid\999octal`},
		{`/mnt/short\04`, `/mnt/short\04`},
		{`/mnt/trailing\`, `/mnt/trailing\`},
	}
	for _, tc := range unescapeCases {
		if got := unescapeMount(tc.in); got != tc.want {
			t.Errorf("unescapeMount(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMeasureFoldersEdgeCasesCoverage(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

	empty := measureFolders(context.Background(), "", now)
	if empty.Root != "" || !empty.MeasuredAt.Equal(now) || len(empty.Folders) != 0 || empty.Truncated {
		t.Fatalf("empty root = %+v", empty)
	}

	root := t.TempDir()
	outside := t.TempDir()
	bigOutside := filepath.Join(outside, "big.bin")
	if err := os.WriteFile(bigOutside, bytes.Repeat([]byte("a"), 256<<10), 0o600); err != nil {
		t.Fatal(err)
	}

	// Regular file directly under root must be ignored; symlink inside session dir must not be followed.
	if err := os.WriteFile(filepath.Join(root, "top-level.txt"), bytes.Repeat([]byte("z"), 64<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	sessDir := filepath.Join(root, "sess-symlink")
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bigOutside, filepath.Join(sessDir, "link.bin")); err != nil {
		t.Fatal(err)
	}

	got := measureFolders(context.Background(), root, now)
	if len(got.Folders) != 1 || got.Folders[0].Name != "sess-symlink" {
		t.Fatalf("folders = %+v, want only sess-symlink", got.Folders)
	}
	if got.Folders[0].Bytes >= 128<<10 {
		t.Errorf("symlink target appears to have been counted: bytes=%d", got.Folders[0].Bytes)
	}
}
