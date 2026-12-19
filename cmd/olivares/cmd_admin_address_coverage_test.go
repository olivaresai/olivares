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

func TestOrDefaultPortCoverage(t *testing.T) {
	cases := []struct {
		name string
		port int
		want int
	}{
		{name: "zero falls back to default console port", port: 0, want: defaultConsolePort},
		{name: "standard https port preserved", port: 443, want: 443},
		{name: "custom port preserved", port: 9443, want: 9443},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := orDefaultPort(tc.port); got != tc.want {
				t.Errorf("orDefaultPort(%d) = %d, want %d", tc.port, got, tc.want)
			}
		})
	}
}

func TestOrNoneCoverage(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty string becomes none", in: "", want: "none"},
		{name: "url preserved", in: "https://console.example.com:8443", want: "https://console.example.com:8443"},
		{name: "whitespace preserved", in: " ", want: " "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := orNone(tc.in); got != tc.want {
				t.Errorf("orNone(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestAdminAddressCmdValidationCoverage(t *testing.T) {
	t.Run("command metadata and flags", func(t *testing.T) {
		cmd := adminAddressCmd()
		if got := cmd.Annotations["changes_data"]; got != "write" {
			t.Errorf("changes_data annotation = %q, want %q", got, "write")
		}
		for _, name := range []string{"port", "revert-certificate", "yes", "data-dir", "actor", "reason"} {
			if cmd.Flags().Lookup(name) == nil {
				t.Errorf("expected flag --%s to be registered", name)
			}
		}
	})

	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantErrSub string
	}{
		{
			name:       "negative port rejected",
			args:       []string{"--port", "-1", "--yes"},
			wantCode:   exitcode.Usage,
			wantErrSub: "is not a port",
		},
		{
			name:       "port above 65535 rejected",
			args:       []string{"--port", "65536", "--yes"},
			wantCode:   exitcode.Usage,
			wantErrSub: "is not a port",
		},
		{
			name:       "port change requires --yes",
			args:       []string{"--port", "9443"},
			wantCode:   exitcode.Usage,
			wantErrSub: "pass --yes",
		},
		{
			name:       "port reset to 0 requires --yes",
			args:       []string{"--port", "0"},
			wantCode:   exitcode.Usage,
			wantErrSub: "pass --yes",
		},
		{
			name:       "revert certificate requires --yes",
			args:       []string{"--revert-certificate"},
			wantCode:   exitcode.Usage,
			wantErrSub: "pass --yes",
		},
		{
			name:       "unexpected positional argument rejected",
			args:       []string{"extra"},
			wantErrSub: `unknown command "extra"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := adminAddressCmd()
			var out, errBuf bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&errBuf)
			cmd.SetArgs(tc.args)

			err := cmd.Execute()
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
