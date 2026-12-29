// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestDROutcomeCoverage(t *testing.T) {
	tests := []struct {
		name   string
		at     string
		status string
		errMsg string
		want   string
	}{
		{
			name:   "empty timestamp returns none yet",
			at:     "",
			status: "ok",
			errMsg: "ignored",
			want:   "none yet",
		},
		{
			name:   "timestamp and status without error",
			at:     "2026-12-01T03:00:00Z",
			status: "ok",
			want:   "2026-12-01T03:00:00Z ok",
		},
		{
			name:   "timestamp status and error message",
			at:     "2026-12-01T03:00:00Z",
			status: "failed",
			errMsg: "disk full",
			want:   "2026-12-01T03:00:00Z failed: disk full",
		},
		{
			name:   "control characters are stripped by termSafe",
			at:     "2026-12-01T03:00:00Z",
			status: "failed",
			errMsg: "bad\x1b[31merr",
			want:   termSafe("2026-12-01T03:00:00Z failed: bad\x1b[31merr"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := drOutcome(tc.at, tc.status, tc.errMsg); got != tc.want {
				t.Fatalf("drOutcome(%q, %q, %q) = %q, want %q", tc.at, tc.status, tc.errMsg, got, tc.want)
			}
		})
	}
}

func TestWriteDRStatusCoverage(t *testing.T) {
	tests := []struct {
		name        string
		status      drStatus
		wantContain []string
		wantAbsent  []string
	}{
		{
			name: "enabled with retention, verify cron, and offsite target",
			status: drStatus{
				Enabled:          true,
				Cron:             "0 3 * * *",
				RetainDays:       30,
				NextRun:          "2026-12-15T03:00:00Z",
				LastRun:          "2026-12-14T03:00:00Z",
				LastRunStatus:    "ok",
				VerifyCron:       "0 4 * * 0",
				LastVerify:       "2026-12-13T04:00:00Z",
				LastVerifyStatus: "ok",
				SameDisk:         false,
			},
			wantContain: []string{
				"Backups: 0 3 * * * (UTC), kept 30 days; next 2026-12-15T03:00:00Z",
				"Last backup: 2026-12-14T03:00:00Z ok",
				"Restore test: 0 4 * * 0 (UTC); last 2026-12-13T04:00:00Z ok",
			},
			wantAbsent: []string{"Same disk:"},
		},
		{
			name: "a backup and restore test failed with unknown_content name each path and what to do",
			status: drStatus{
				LastRun:                  "2026-12-14T02:00:00Z",
				LastRunStatus:            "failed",
				LastRunFailureReason:     "unknown_content",
				LastRunUnknownContent:    []string{"/var/lib/olivares/stray-notes.txt"},
				VerifyCron:               "0 3 * * 0",
				LastVerify:               "2026-12-14T03:00:00Z",
				LastVerifyStatus:         "failed",
				LastVerifyFailureReason:  "unknown_content",
				LastVerifyUnknownContent: []string{"/var/lib/olivares/stray-notes.txt", "/var/lib/olivares/old-exports"},
			},
			wantContain: []string{
				"Last backup: 2026-12-14T02:00:00Z failed",
				"The bundle does not carry /var/lib/olivares/stray-notes.txt of the data directory",
				"OLIVARES_DR_LEAVE_OUT=stray-notes.txt in the environment",
				"Restore test: 0 3 * * 0 (UTC); last 2026-12-14T03:00:00Z failed",
				"OLIVARES_DR_LEAVE_OUT=stray-notes.txt,old-exports",
			},
		},
		{
			name: "enabled without retention or next run and same disk warning",
			status: drStatus{
				Enabled:       true,
				Cron:          "0 2 * * *",
				RetainDays:    0,
				LastRun:       "2026-12-14T02:00:00Z",
				LastRunStatus: "failed",
				LastRunError:  "permission denied",
				SameDisk:      true,
			},
			wantContain: []string{
				"Backups: 0 2 * * * (UTC), every bundle kept; next -",
				"Last backup: 2026-12-14T02:00:00Z failed: permission denied",
				"Restore test: off",
				"Same disk: the backups are on the engine's data disk, so losing that disk loses them.",
				"olivares dr push --in <bundle> --offsite-bucket <bucket>",
			},
		},
		{
			name: "a new server says why no restore test has run",
			status: drStatus{
				Enabled:    true,
				Cron:       "0 2 * * *",
				RetainDays: 30,
				VerifyCron: "0 3 * * 0",
			},
			wantContain: []string{
				"Last backup: none yet",
				"Restore test: 0 3 * * 0 (UTC); last none yet: there is nothing to test until the first scheduled backup has run\n",
			},
		},
		{
			name: "backups disabled and no prior runs",
			status: drStatus{
				Enabled:  false,
				Cron:     "0 3 * * *",
				SameDisk: false,
			},
			wantContain: []string{
				"Backups: off",
				"Last backup: none yet",
				"Restore test: off",
			},
			wantAbsent: []string{"Same disk:"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := writeDRStatus(&buf, tc.status); err != nil {
				t.Fatalf("writeDRStatus() error = %v", err)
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

func TestDRStatusCmdCoverage(t *testing.T) {
	cmd := drStatusCmd()
	if cmd.Use != "status" {
		t.Fatalf("Use = %q, want %q", cmd.Use, "status")
	}
	if cmd.Annotations["changes_data"] != "read" {
		t.Fatalf("changes_data annotation = %q, want %q", cmd.Annotations["changes_data"], "read")
	}
	if cmd.Args == nil {
		t.Fatal("drStatusCmd should enforce cobra.NoArgs")
	}
	if err := cmd.Args(cmd, []string{"extra"}); err == nil {
		t.Fatal("drStatusCmd accepted unexpected positional argument")
	}
	if cmd.PersistentFlags().Lookup("server") == nil {
		t.Fatal("drStatusCmd missing persistent --server flag")
	}
}
