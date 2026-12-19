// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestNewPlaceInstallManifestCmdMetadataCoverage(t *testing.T) {
	cmd := newPlaceInstallManifestCmd()
	if cmd.Use != "__place-install-manifest STAGE TARGET" {
		t.Fatalf("Use = %q, want %q", cmd.Use, "__place-install-manifest STAGE TARGET")
	}
	if !cmd.Hidden {
		t.Fatal("expected command to be Hidden")
	}
	if cmd.Annotations["changes_data"] != "write" {
		t.Fatalf("changes_data = %q, want %q", cmd.Annotations["changes_data"], "write")
	}
}

func TestNewPlaceInstallManifestCmdArgsAndRootGuardCoverage(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		skipIfRoot bool
		wantCode   int
		wantSub    string
	}{
		{
			name:    "zero_args_rejected",
			args:    nil,
			wantSub: "accepts 2 arg(s)",
		},
		{
			name:    "one_arg_rejected",
			args:    []string{"/tmp/stage"},
			wantSub: "accepts 2 arg(s)",
		},
		{
			name:    "three_args_rejected",
			args:    []string{"/tmp/stage", "/tmp/target", "extra"},
			wantSub: "accepts 2 arg(s)",
		},
		{
			name:       "non_root_refused_with_usage_exit_code",
			args:       []string{"/tmp/stage", "/tmp/target"},
			skipIfRoot: true,
			wantCode:   exitcode.Usage,
			wantSub:    "__place-install-manifest runs as root",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skipIfRoot && os.Geteuid() == 0 {
				t.Skip("running as root; non-root guard is not triggered")
			}
			cmd := newPlaceInstallManifestCmd()
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(tc.args)

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected error for args %v, got nil", tc.args)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
			if tc.wantCode != 0 && exitcode.From(err) != tc.wantCode {
				t.Fatalf("exitcode.From(err) = %d, want %d", exitcode.From(err), tc.wantCode)
			}
		})
	}
}
