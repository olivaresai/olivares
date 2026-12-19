// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/runtime/hostmetrics"
)

func TestHostBytesCoverage(t *testing.T) {
	tests := []struct {
		name string
		n    uint64
		want string
	}{
		{name: "zero", n: 0, want: "0 B"},
		{name: "single byte", n: 1, want: "1 B"},
		{name: "just under KiB", n: 1023, want: "1023 B"},
		{name: "exact KiB", n: 1024, want: "1.0 KiB"},
		{name: "fractional KiB", n: 1536, want: "1.5 KiB"},
		{name: "exact MiB", n: 1024 * 1024, want: "1.0 MiB"},
		{name: "exact GiB", n: 1024 * 1024 * 1024, want: "1.0 GiB"},
		{name: "exact TiB", n: 1 << 40, want: "1.0 TiB"},
		{name: "exact PiB", n: 1 << 50, want: "1.0 PiB"},
		{name: "exact EiB", n: 1 << 60, want: "1.0 EiB"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := hostBytes(tc.n); got != tc.want {
				t.Fatalf("hostBytes(%d) = %q, want %q", tc.n, got, tc.want)
			}
		})
	}
}

func TestWriteHostStatusCoverage(t *testing.T) {
	twelveFolders := make([]hostmetrics.Folder, 12)
	for i := range twelveFolders {
		twelveFolders[i] = hostmetrics.Folder{
			Name:  fmt.Sprintf("session-%02d", i+1),
			Bytes: uint64(i+1) * 1024,
		}
	}

	tests := []struct {
		name        string
		status      hostmetrics.Status
		wantContain []string
		wantAbsent  []string
	}{
		{
			name: "populated status without truncation",
			status: hostmetrics.Status{
				CPUPercent: 42.5,
				Load:       hostmetrics.Load{One: 1.25, Five: 0.75, Fifteen: 0.50},
				Memory:     hostmetrics.Memory{UsedBytes: 2 << 30, TotalBytes: 8 << 30},
				Swap:       hostmetrics.Swap{UsedBytes: 512 << 20, TotalBytes: 2 << 30},
				Filesystems: []hostmetrics.Filesystem{
					{Mount: "/", Type: "ext4", UsedBytes: 10 << 30, TotalBytes: 100 << 30},
				},
				SessionFolders: hostmetrics.Folders{
					TotalBytes: 3072,
					Folders: []hostmetrics.Folder{
						{Name: "alpha", Bytes: 2048},
						{Name: "beta", Bytes: 1024},
					},
				},
			},
			wantContain: []string{
				"CPU: 42.5%  Load: 1.25 0.75 0.50",
				"Memory: 2.0 GiB of 8.0 GiB used",
				"Swap: 512.0 MiB of 2.0 GiB used",
				"  / (ext4): 10.0 GiB of 100.0 GiB used",
				"Session folders: 2, 3.0 KiB\n",
				"  alpha: 2.0 KiB",
				"  beta: 1.0 KiB",
			},
			wantAbsent: []string{"at least: the measurement hit its bound"},
		},
		{
			name: "truncated and capped at ten folders",
			status: hostmetrics.Status{
				SessionFolders: hostmetrics.Folders{
					TotalBytes: 78 * 1024,
					Folders:    twelveFolders,
					Truncated:  true,
				},
			},
			wantContain: []string{
				"Session folders: 12, 78.0 KiB (at least: the measurement hit its bound)",
				"  session-01: 1.0 KiB",
				"  session-10: 10.0 KiB",
			},
			wantAbsent: []string{
				"  session-11:",
				"  session-12:",
			},
		},
		{
			name: "empty filesystems and control chars sanitized",
			status: hostmetrics.Status{
				Filesystems: []hostmetrics.Filesystem{
					{Mount: "/mnt/bad\x1b[31mname", Type: "xfs", UsedBytes: 500, TotalBytes: 1000},
				},
				SessionFolders: hostmetrics.Folders{
					Folders: []hostmetrics.Folder{
						{Name: "dir\nwith\rctrl", Bytes: 64},
					},
				},
			},
			wantContain: []string{
				"Filesystems:\n",
				"500 B of 1000 B used",
				"64 B",
			},
			wantAbsent: []string{"\x1b[31m", "\x07"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := writeHostStatus(&buf, tc.status); err != nil {
				t.Fatalf("writeHostStatus() error = %v", err)
			}
			got := buf.String()
			for _, sub := range tc.wantContain {
				if !strings.Contains(got, sub) {
					t.Errorf("output missing %q\nfull output:\n%s", sub, got)
				}
			}
			for _, sub := range tc.wantAbsent {
				if strings.Contains(got, sub) {
					t.Errorf("output unexpectedly contained %q\nfull output:\n%s", sub, got)
				}
			}
		})
	}
}

func TestNewHostMetricsCoverage(t *testing.T) {
	tests := []struct {
		name    string
		dataDir string
	}{
		{name: "empty data dir", dataDir: ""},
		{name: "whitespace data dir", dataDir: "   \t  "},
		{name: "valid temp data dir", dataDir: t.TempDir()},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mon := newHostMetrics(tc.dataDir, slog.Default())
			if mon == nil {
				t.Fatalf("newHostMetrics(%q) returned nil", tc.dataDir)
			}
		})
	}
}

func TestNewHostCmdCoverage(t *testing.T) {
	cmd := newHostCmd()
	if cmd.Use != "host" {
		t.Fatalf("Use = %q, want %q", cmd.Use, "host")
	}
	if cmd.Annotations["changes_data"] != "read" {
		t.Fatalf("changes_data annotation = %q, want %q", cmd.Annotations["changes_data"], "read")
	}
	sub, _, err := cmd.Find([]string{"status"})
	if err != nil {
		t.Fatalf("Find(status) error = %v", err)
	}
	if sub == nil || sub.Use != "status" {
		t.Fatalf("expected status subcommand, got %v", sub)
	}
	if sub.Args == nil {
		t.Fatal("status subcommand should enforce cobra.NoArgs")
	}
	if err := sub.Args(sub, []string{"unexpected"}); err == nil {
		t.Fatal("status subcommand accepted unexpected positional argument")
	}
}
