// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestShellQuoteCoverage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain path", in: "/usr/local/bin/olivares", want: "/usr/local/bin/olivares"},
		{name: "empty string", in: "", want: "''"},
		{name: "contains space", in: "/opt/my dir/olivares", want: "'/opt/my dir/olivares'"},
		{name: "contains tab", in: "/opt/a\tb/olivares", want: "'/opt/a\tb/olivares'"},
		{name: "contains single quote", in: "/opt/o'hare/olivares", want: `'/opt/o'\''hare/olivares'`},
		{name: "contains double quote", in: `/opt/"quoted"/olivares`, want: `'/opt/"quoted"/olivares'`},
		{name: "contains backslash", in: `/opt/a\b/olivares`, want: `'/opt/a\b/olivares'`},
		{name: "contains dollar", in: "/opt/$HOME/olivares", want: "'/opt/$HOME/olivares'"},
		{name: "contains ampersand", in: "/srv/a&b", want: "'/srv/a&b'"},
		{name: "contains semicolon", in: "/srv/a;b", want: "'/srv/a;b'"},
		{name: "contains pipe", in: "/srv/a|b", want: "'/srv/a|b'"},
		{name: "contains parentheses", in: "/srv/a(b)", want: "'/srv/a(b)'"},
		{name: "contains redirections", in: "/srv/<a>", want: "'/srv/<a>'"},
		{name: "contains patterns", in: "/srv/a*?", want: "'/srv/a*?'"},
		{name: "contains hash", in: "/srv/#a", want: "'/srv/#a'"},
		{name: "contains backtick", in: "/srv/`a`", want: "'/srv/`a`'"},
		{name: "contains line break", in: "/srv/a\nb", want: "'/srv/a\nb'"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shellQuote(tc.in); got != tc.want {
				t.Fatalf("shellQuote(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestGenerateUpgradeTimerCoverage(t *testing.T) {
	binDir := t.TempDir()
	fakeBin := filepath.Join(binDir, "olivares")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	dataDir := t.TempDir()

	tests := []struct {
		name           string
		opts           upgradeOptions
		outputFormat   string
		setScheduleFlg bool
		writeToDir     bool
		wantAction     string
		wantSchedule   string
		wantProtocol   string
		wantContain    []string
		wantAbsent     []string
	}{
		{
			name: "community printed text",
			opts: upgradeOptions{
				target:        fakeBin,
				dataDir:       dataDir,
				channel:       "stable",
				timerSchedule: "Sun *-*-* 03:00:00",
			},
			wantContain: []string{
				"# ---- /etc/systemd/system/olivares-upgrade.service ----",
				"# ---- /etc/systemd/system/olivares-upgrade.timer ----",
				"OnCalendar=Sun *-*-* 03:00:00",
				"upgrade --channel stable --if-eligible --yes",
			},
			wantAbsent: []string{
				"EnvironmentFile=",
				"--enterprise",
				"CONNECTED UNIT",
			},
		},
		{
			name: "community written json omits download_protocol",
			opts: upgradeOptions{
				target:        fakeBin,
				dataDir:       dataDir,
				channel:       "security",
				timerSchedule: "Mon *-*-* 04:00:00",
			},
			outputFormat: "json",
			writeToDir:   true,
			wantAction:   upgradeTimerActionWrote,
			wantSchedule: "Mon *-*-* 04:00:00",
			wantProtocol: "",
		},
		{
			name: "enterprise non-connect adds EnvironmentFile and defaults protocol",
			opts: upgradeOptions{
				target:        fakeBin,
				dataDir:       dataDir,
				channel:       "stable",
				timerSchedule: "Sun *-*-* 03:00:00",
				enterprise:    true,
			},
			wantContain: []string{
				"EnvironmentFile=-/etc/olivares/upgrade.env",
				"--enterprise --download-protocol release-v1",
				"OLIVARES_UPGRADE_TOKEN=<token>",
			},
			wantAbsent: []string{"--connect", "CONNECTED UNIT"},
		},
		{
			name: "enterprise connect uses daily default schedule and no EnvironmentFile",
			opts: upgradeOptions{
				target:           fakeBin,
				dataDir:          dataDir,
				channel:          "stable",
				timerSchedule:    "Sun *-*-* 03:00:00",
				enterprise:       true,
				connect:          true,
				downloadProtocol: "legacy",
				endpoint:         "https://licenses.example.invalid",
				license:          "/etc/olivares/my license.json",
				pubkey:           "/etc/olivares/ota.pub",
			},
			outputFormat: "json",
			wantAction:   upgradeTimerActionPrinted,
			wantSchedule: connectedTimerDefaultSchedule,
			wantProtocol: "legacy",
			wantContain: []string{
				"--enterprise --download-protocol legacy --connect",
				"--endpoint https://licenses.example.invalid",
				"--license '/etc/olivares/my license.json'",
				"--pubkey /etc/olivares/ota.pub",
			},
		},
		{
			name: "enterprise connect honors explicit timer-schedule flag",
			opts: upgradeOptions{
				target:        fakeBin,
				dataDir:       dataDir,
				channel:       "stable",
				timerSchedule: "*-*-* 01:30:00",
				enterprise:    true,
				connect:       true,
			},
			outputFormat:   "json",
			setScheduleFlg: true,
			wantAction:     upgradeTimerActionPrinted,
			wantSchedule:   "*-*-* 01:30:00",
			wantProtocol:   downloadProtocolReleaseV1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			if tc.writeToDir {
				opts.timerDir = filepath.Join(t.TempDir(), "units")
			}
			cmd := &cobra.Command{Use: "upgrade"}
			var out bytes.Buffer
			cmd.SetOut(&out)
			if tc.outputFormat != "" {
				cmd.Flags().String("output", tc.outputFormat, "")
			}
			if tc.setScheduleFlg {
				cmd.Flags().String("timer-schedule", "", "")
				if err := cmd.Flags().Set("timer-schedule", opts.timerSchedule); err != nil {
					t.Fatalf("set timer-schedule flag: %v", err)
				}
			}

			if err := generateUpgradeTimer(cmd, &opts); err != nil {
				t.Fatalf("generateUpgradeTimer() error = %v", err)
			}

			if tc.outputFormat == "json" {
				var res upgradeTimerResult
				if err := json.Unmarshal(out.Bytes(), &res); err != nil {
					t.Fatalf("unmarshal json output: %v\nraw: %s", err, out.String())
				}
				if res.Action != tc.wantAction {
					t.Errorf("action = %q, want %q", res.Action, tc.wantAction)
				}
				if res.Schedule != tc.wantSchedule {
					t.Errorf("schedule = %q, want %q", res.Schedule, tc.wantSchedule)
				}
				if res.DownloadProtocol != tc.wantProtocol {
					t.Errorf("download_protocol = %q, want %q", res.DownloadProtocol, tc.wantProtocol)
				}
				if tc.wantProtocol == "" && strings.Contains(out.String(), `"download_protocol"`) {
					t.Errorf("community JSON unexpectedly emitted download_protocol:\n%s", out.String())
				}
				if tc.writeToDir {
					spBytes, err := os.ReadFile(res.ServicePath)
					if err != nil {
						t.Fatalf("read service unit: %v", err)
					}
					if string(spBytes) != res.ServiceUnit {
						t.Errorf("service unit file does not match JSON service_unit")
					}
					tpBytes, err := os.ReadFile(res.TimerPath)
					if err != nil {
						t.Fatalf("read timer unit: %v", err)
					}
					if string(tpBytes) != res.TimerUnit {
						t.Errorf("timer unit file does not match JSON timer_unit")
					}
				}
				for _, sub := range tc.wantContain {
					if !strings.Contains(res.ExecStart, sub) && !strings.Contains(res.ServiceUnit, sub) && !strings.Contains(res.TimerUnit, sub) {
						t.Errorf("result missing %q\nexec_start: %s", sub, res.ExecStart)
					}
				}
				return
			}

			got := out.String()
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
