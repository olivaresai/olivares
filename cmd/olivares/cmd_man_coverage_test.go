// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

func TestNewManCmdCoverage(t *testing.T) {
	t.Run("metadata and annotations", func(t *testing.T) {
		cmd := newManCmd()
		if cmd.Use != "__man DIR" {
			t.Fatalf("Use = %q, want %q", cmd.Use, "__man DIR")
		}
		if !cmd.Hidden {
			t.Fatal("Hidden = false, want true")
		}
		if got := cmd.Annotations["changes_data"]; got != "read" {
			t.Fatalf("Annotations[changes_data] = %q, want %q", got, "read")
		}
		if cmd.Short == "" || cmd.Long == "" || cmd.Example == "" {
			t.Fatalf("expected non-empty Short/Long/Example, got (%q, %q, %q)", cmd.Short, cmd.Long, cmd.Example)
		}
	})

	t.Run("argument validation", func(t *testing.T) {
		cmd := newManCmd()
		cases := []struct {
			name    string
			args    []string
			wantErr bool
		}{
			{name: "no args rejected", args: nil, wantErr: true},
			{name: "one arg accepted", args: []string{"out"}, wantErr: false},
			{name: "two args rejected", args: []string{"a", "b"}, wantErr: true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := cmd.Args(cmd, tc.args)
				if tc.wantErr && err == nil {
					t.Fatalf("Args(%v) = nil, want error", tc.args)
				}
				if !tc.wantErr && err != nil {
					t.Fatalf("Args(%v) unexpected error: %v", tc.args, err)
				}
			})
		}
	})

	t.Run("RunE generates man pages for visible commands only", func(t *testing.T) {
		root := &cobra.Command{
			Use:   "olivares",
			Short: "Olivares AI CLI",
		}
		visible := &cobra.Command{
			Use:   "status",
			Short: "Show engine status",
			Run:   func(*cobra.Command, []string) {},
		}
		hidden := &cobra.Command{
			Use:    "secret",
			Short:  "Hidden helper",
			Hidden: true,
			Run:    func(*cobra.Command, []string) {},
		}
		manCmd := newManCmd()
		root.AddCommand(visible, hidden, manCmd)

		outDir := t.TempDir()
		if err := manCmd.RunE(manCmd, []string{outDir}); err != nil {
			t.Fatalf("RunE() unexpected error: %v", err)
		}
		if !root.DisableAutoGenTag {
			t.Fatal("root.DisableAutoGenTag = false, want true")
		}
		for _, expected := range []string{"olivares.1", "olivares-status.1"} {
			info, err := os.Stat(filepath.Join(outDir, expected))
			if err != nil {
				t.Fatalf("expected man page %s: %v", expected, err)
			}
			if info.Size() == 0 {
				t.Fatalf("man page %s is empty", expected)
			}
		}
		for _, skipped := range []string{"olivares-secret.1", "olivares-__man.1"} {
			if _, err := os.Stat(filepath.Join(outDir, skipped)); !os.IsNotExist(err) {
				t.Fatalf("expected hidden command page %s to be skipped, stat err = %v", skipped, err)
			}
		}
	})
}
