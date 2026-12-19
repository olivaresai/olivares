// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestPositiveLimitSetCoverage(t *testing.T) {
	tests := []struct {
		name           string
		defaultVal     int
		input          string
		wantVal        int
		wantErr        bool
		wantErrContain string
		wantWarn       bool
	}{
		{
			name:       "positive decimal",
			defaultVal: 0,
			input:      "25",
			wantVal:    25,
		},
		{
			name:       "positive hex",
			defaultVal: 0,
			input:      "0x10",
			wantVal:    16,
		},
		{
			name:       "positive octal",
			defaultVal: 10,
			input:      "0o10",
			wantVal:    8,
		},
		{
			name:       "positive binary",
			defaultVal: 10,
			input:      "0b101",
			wantVal:    5,
		},
		{
			name:           "negative decimal refused",
			defaultVal:     0,
			input:          "-1",
			wantErr:        true,
			wantErrContain: "must be 1 or more",
		},
		{
			name:           "negative hex refused",
			defaultVal:     0,
			input:          "-0x1",
			wantErr:        true,
			wantErrContain: "must be 1 or more",
		},
		{
			name:           "negative binary refused",
			defaultVal:     0,
			input:          "-0b1",
			wantErr:        true,
			wantErrContain: "must be 1 or more",
		},
		{
			name:           "negative octal refused",
			defaultVal:     0,
			input:          "-0o1",
			wantErr:        true,
			wantErrContain: "must be 1 or more",
		},
		{
			name:       "explicit zero warns when default is zero",
			defaultVal: 0,
			input:      "0",
			wantVal:    0,
			wantWarn:   true,
		},
		{
			name:       "explicit zero silent when default is nonzero",
			defaultVal: 50,
			input:      "0",
			wantVal:    0,
			wantWarn:   false,
		},
		{
			name:    "non-numeric value delegates to pflag error",
			input:   "not-a-number",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got int
			var errBuf bytes.Buffer
			cmd := &cobra.Command{Use: "test"}
			cmd.SetErr(&errBuf)
			cmd.Flags().IntVar(&got, "limit", tc.defaultVal, "max items")
			enforcePositiveLimits(cmd)

			err := cmd.Flags().Set("limit", tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Set(%q) = nil, want error", tc.input)
				}
				if tc.wantErrContain != "" && !strings.Contains(err.Error(), tc.wantErrContain) {
					t.Fatalf("Set(%q) error = %q, want substring %q", tc.input, err.Error(), tc.wantErrContain)
				}
				return
			}
			if err != nil {
				t.Fatalf("Set(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.wantVal {
				t.Fatalf("limit = %d, want %d", got, tc.wantVal)
			}
			warned := strings.Contains(errBuf.String(), limitZeroWarning)
			if warned != tc.wantWarn {
				t.Fatalf("stderr warning = %v (stderr=%q), want %v", warned, errBuf.String(), tc.wantWarn)
			}
		})
	}
}

func TestEnforcePositiveLimitsWalkCoverage(t *testing.T) {
	var (
		rootLimit   int
		childLimit  int
		stringLimit string
		noLimitFlag string
	)
	root := &cobra.Command{Use: "root"}
	root.Flags().IntVar(&rootLimit, "limit", 0, "root limit")

	childInt := &cobra.Command{Use: "child-int"}
	childInt.Flags().IntVar(&childLimit, "limit", 20, "child limit")

	childStr := &cobra.Command{Use: "child-str"}
	childStr.Flags().StringVar(&stringLimit, "limit", "", "non-int limit")

	childOther := &cobra.Command{Use: "child-other"}
	childOther.Flags().StringVar(&noLimitFlag, "name", "", "unrelated")

	root.AddCommand(childInt, childStr, childOther)
	enforcePositiveLimits(root)

	if err := root.Flags().Set("limit", "-5"); err == nil {
		t.Fatal("root --limit -5 succeeded, want error")
	}
	if err := childInt.Flags().Set("limit", "-1"); err == nil {
		t.Fatal("child-int --limit -1 succeeded, want error")
	}
	if err := childStr.Flags().Set("limit", "-1"); err != nil {
		t.Fatalf("child-str --limit -1 should remain unwrapped string flag, got error: %v", err)
	}
	if stringLimit != "-1" {
		t.Fatalf("child-str limit = %q, want %q", stringLimit, "-1")
	}
	if childOther.Flags().Lookup("limit") != nil {
		t.Fatal("child-other unexpectedly gained a --limit flag")
	}
}
