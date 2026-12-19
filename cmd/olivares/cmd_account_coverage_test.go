// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestNewAccountCmdStructureCoverage(t *testing.T) {
	cmd := newAccountCmd()
	if cmd.Use != "account" {
		t.Fatalf("Use = %q, want %q", cmd.Use, "account")
	}
	if cmd.Annotations["changes_data"] != "read" {
		t.Fatalf("changes_data = %q, want %q", cmd.Annotations["changes_data"], "read")
	}

	cases := []struct {
		name        string
		changesData string
		wantFlags   []string
	}{
		{name: "show", changesData: "read"},
		{name: "password", changesData: "write", wantFlags: []string{"current-password-file", "password-file"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sub, _, err := cmd.Find([]string{tc.name})
			if err != nil || sub == nil || sub.Name() != tc.name {
				t.Fatalf("subcommand %q not found: sub=%v err=%v", tc.name, sub, err)
			}
			if sub.Annotations["changes_data"] != tc.changesData {
				t.Fatalf("subcommand %q changes_data = %q, want %q", tc.name, sub.Annotations["changes_data"], tc.changesData)
			}
			for _, flag := range tc.wantFlags {
				if sub.Flags().Lookup(flag) == nil {
					t.Errorf("subcommand %q missing flag --%s", tc.name, flag)
				}
			}
		})
	}
}

func TestNewAccountPasswordCmdStdinConflictCoverage(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{name: "both_missing_with_stdin_token", args: nil},
		{name: "current_stdin_with_stdin_token", args: []string{"--current-password-file", "-", "--password-file", "new.pw"}},
		{name: "new_stdin_with_stdin_token", args: []string{"--current-password-file", "cur.pw", "--password-file", "-"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flags := &authClientFlags{tokenFile: "-"}
			cmd := newAccountPasswordCmd(bootstrapClient{flags: flags, surface: "account", carriesSecret: true})
			cmd.SetIn(strings.NewReader(""))
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(tc.args)

			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected usage error, got nil")
			}
			if got := exitcode.From(err); got != exitcode.Usage {
				t.Fatalf("exitcode.From(err) = %d, want %d (%v)", got, exitcode.Usage, err)
			}
			if !strings.Contains(err.Error(), "cannot both read stdin") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestAccountPasswordsCoverage(t *testing.T) {
	dir := t.TempDir()
	curPath := filepath.Join(dir, "current.pw")
	nextPath := filepath.Join(dir, "next.pw")
	emptyPath := filepath.Join(dir, "empty.pw")
	if err := os.WriteFile(curPath, []byte("current-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nextPath, []byte("next-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(emptyPath, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name         string
		currentFile  string
		passwordFile string
		stdin        string
		wantCurrent  string
		wantNext     string
		wantErrSub   string
		wantCode     int
	}{
		{
			name:         "both_files_valid",
			currentFile:  curPath,
			passwordFile: nextPath,
			wantCurrent:  "current-secret",
			wantNext:     "next-secret",
		},
		{
			name:         "current_from_stdin_and_new_from_file",
			currentFile:  "-",
			passwordFile: nextPath,
			stdin:        "stdin-current\n",
			wantCurrent:  "stdin-current",
			wantNext:     "next-secret",
		},
		{
			name:         "current_from_file_and_new_from_stdin",
			currentFile:  curPath,
			passwordFile: "-",
			stdin:        "stdin-next\n",
			wantCurrent:  "current-secret",
			wantNext:     "stdin-next",
		},
		{
			name:         "both_stdin_rejected",
			currentFile:  "-",
			passwordFile: "-",
			wantErrSub:   "Both passwords cannot read stdin",
			wantCode:     exitcode.Usage,
		},
		{
			name:         "missing_files_non_interactive_rejected",
			currentFile:  "",
			passwordFile: "",
			wantErrSub:   "Use --current-password-file and --password-file",
			wantCode:     exitcode.Usage,
		},
		{
			name:         "empty_current_file_rejected",
			currentFile:  emptyPath,
			passwordFile: nextPath,
			wantErrSub:   "Enter your current and new passwords",
			wantCode:     exitcode.Usage,
		},
		{
			name:         "empty_new_file_rejected",
			currentFile:  curPath,
			passwordFile: emptyPath,
			wantErrSub:   "Enter your current and new passwords",
			wantCode:     exitcode.Usage,
		},
		{
			name:         "missing_current_file_returns_error",
			currentFile:  filepath.Join(dir, "does-not-exist.pw"),
			passwordFile: nextPath,
			wantErrSub:   "does-not-exist.pw",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.SetIn(strings.NewReader(tc.stdin))
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})

			gotCur, gotNext, err := accountPasswords(cmd, tc.currentFile, tc.passwordFile)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErrSub)
				}
				if tc.wantCode != 0 && exitcode.From(err) != tc.wantCode {
					t.Fatalf("exitcode.From(err) = %d, want %d", exitcode.From(err), tc.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotCur != tc.wantCurrent || gotNext != tc.wantNext {
				t.Fatalf("got (%q, %q), want (%q, %q)", gotCur, gotNext, tc.wantCurrent, tc.wantNext)
			}
		})
	}
}
