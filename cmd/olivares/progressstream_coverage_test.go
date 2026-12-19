// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
)

func TestProgressStreamCoverage(t *testing.T) {
	cases := []struct {
		name       string
		setup      func(cmd *cobra.Command) error
		wantStderr bool
	}{
		{
			name:       "no output flags defaults to stdout",
			setup:      func(*cobra.Command) error { return nil },
			wantStderr: false,
		},
		{
			name: "output flag default text uses stdout",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().StringP("output", "o", "text", "")
				return nil
			},
			wantStderr: false,
		},
		{
			name: "output flag json routes progress to stderr",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().StringP("output", "o", "text", "")
				return cmd.Flags().Set("output", "json")
			},
			wantStderr: true,
		},
		{
			name: "output flag unknown format stays on stdout",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().StringP("output", "o", "text", "")
				return cmd.Flags().Set("output", "yaml")
			},
			wantStderr: false,
		},
		{
			name: "deprecated format flag set to json routes to stderr",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().String("format", "text", "")
				return cmd.Flags().Set("format", "json")
			},
			wantStderr: true,
		},
		{
			name: "deprecated format flag set to text uses stdout",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().String("format", "text", "")
				return cmd.Flags().Set("format", "text")
			},
			wantStderr: false,
		},
		{
			name: "deprecated json bool flag true routes to stderr",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().Bool("json", false, "")
				return cmd.Flags().Set("json", "true")
			},
			wantStderr: true,
		},
		{
			name: "deprecated json bool flag false uses stdout",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().Bool("json", false, "")
				return cmd.Flags().Set("json", "false")
			},
			wantStderr: false,
		},
		{
			name: "unreadable output flag falls back to stdout",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().Int("output", 1, "")
				return nil
			},
			wantStderr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var outBuf, errBuf bytes.Buffer
			cmd := &cobra.Command{Use: "probe"}
			cmd.SetOut(&outBuf)
			cmd.SetErr(&errBuf)
			if err := tc.setup(cmd); err != nil {
				t.Fatalf("setup failed: %v", err)
			}

			got := progressStream(cmd)
			want := cmd.OutOrStdout()
			if tc.wantStderr {
				want = cmd.ErrOrStderr()
			}
			if got != want {
				t.Fatalf("progressStream() returned %T (stderr=%v), want stderr=%v", got, got == cmd.ErrOrStderr(), tc.wantStderr)
			}
		})
	}
}
