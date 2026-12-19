// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestCPUFloorWantsHelpCoverage(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{name: "nil args", args: nil, want: false},
		{name: "empty args", args: []string{}, want: false},
		{name: "leading --help", args: []string{"--help"}, want: true},
		{name: "leading -h", args: []string{"-h"}, want: true},
		{name: "leading --help with trailing args", args: []string{"--help", "x86-64-v2"}, want: true},
		{name: "program --help not intercepted", args: []string{"x86-64-v2", "/bin/echo", "--help"}, want: false},
		{name: "program -h not intercepted", args: []string{"x86-64-v2", "/bin/echo", "-h"}, want: false},
		{name: "other flag", args: []string{"--version"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cpuFloorWantsHelp(tc.args); got != tc.want {
				t.Errorf("cpuFloorWantsHelp(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestNewCPUFloorCmdCoverage(t *testing.T) {
	t.Run("command metadata", func(t *testing.T) {
		cmd := newCPUFloorCmd()
		if !cmd.Hidden {
			t.Error("expected __cpu-floor to be hidden")
		}
		if !cmd.DisableFlagParsing {
			t.Error("expected __cpu-floor to disable flag parsing")
		}
		if got := cmd.Annotations["changes_data"]; got != "read" {
			t.Errorf("changes_data annotation = %q, want %q", got, "read")
		}
	})

	cases := []struct {
		name       string
		args       []string
		wantErr    bool
		wantCode   int
		wantOutSub string
		wantErrSub string
	}{
		{
			name:       "long help flag",
			args:       []string{"--help"},
			wantErr:    false,
			wantOutSub: "__cpu-floor",
		},
		{
			name:       "short help flag",
			args:       []string{"-h"},
			wantErr:    false,
			wantOutSub: "__cpu-floor",
		},
		{
			name:       "missing all args",
			args:       []string{},
			wantErr:    true,
			wantErrSub: "requires at least 2 arg",
		},
		{
			name:       "missing program arg",
			args:       []string{"x86-64-v2"},
			wantErr:    true,
			wantErrSub: "requires at least 2 arg",
		},
		{
			name:       "unknown CPU level returns usage exit code",
			args:       []string{"x86-64-v99", "/nonexistent"},
			wantErr:    true,
			wantCode:   exitcode.Usage,
			wantErrSub: "unknown CPU level",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newCPUFloorCmd()
			var out, errBuf bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&errBuf)
			cmd.SetArgs(tc.args)

			err := cmd.Execute()
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("Execute(%v) unexpected error: %v", tc.args, err)
				}
				if tc.wantOutSub != "" && !strings.Contains(out.String(), tc.wantOutSub) {
					t.Errorf("stdout = %q, want substring %q", out.String(), tc.wantOutSub)
				}
				return
			}
			if err == nil {
				t.Fatalf("Execute(%v) = nil, want error", tc.args)
			}
			if tc.wantCode != 0 && exitcode.From(err) != tc.wantCode {
				t.Errorf("exitcode.From(err) = %d, want %d (err=%v)", exitcode.From(err), tc.wantCode, err)
			}
			if tc.wantErrSub != "" && !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Errorf("err = %q, want substring %q", err.Error(), tc.wantErrSub)
			}
		})
	}
}
