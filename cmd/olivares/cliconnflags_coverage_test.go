// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"

	"github.com/spf13/pflag"
)

func TestHideConnectionFlags(t *testing.T) {
	cases := []struct {
		name        string
		register    []string
		wantHidden  []string
		wantVisible []string
	}{
		{
			name:        "hides all connection flags and preserves non-connection flags",
			register:    append(append([]string(nil), connectionFlags...), "output", "verbose"),
			wantHidden:  connectionFlags,
			wantVisible: []string{"output", "verbose"},
		},
		{
			name:        "hides subset of present connection flags without failing on absent ones",
			register:    []string{"server", "timeout", "limit"},
			wantHidden:  []string{"server", "timeout"},
			wantVisible: []string{"limit"},
		},
		{
			name:        "empty flag set is a safe no-op",
			register:    nil,
			wantHidden:  nil,
			wantVisible: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
			for _, name := range tc.register {
				fs.String(name, "", "test flag")
			}

			hideConnectionFlags(fs)

			for _, name := range tc.wantHidden {
				f := fs.Lookup(name)
				if f == nil {
					t.Fatalf("expected flag %q to exist", name)
				}
				if !f.Hidden {
					t.Fatalf("expected connection flag %q to be hidden", name)
				}
			}
			for _, name := range tc.wantVisible {
				f := fs.Lookup(name)
				if f == nil {
					t.Fatalf("expected flag %q to exist", name)
				}
				if f.Hidden {
					t.Fatalf("expected non-connection flag %q to remain visible", name)
				}
			}
		})
	}
}

func TestShowConnectionFlags(t *testing.T) {
	cases := []struct {
		name        string
		register    []string
		preHide     []string
		wantVisible []string
		wantHidden  []string
	}{
		{
			name:        "shows all connection flags except deprecated token",
			register:    append(append([]string(nil), connectionFlags...), "internal-debug"),
			preHide:     append(append([]string(nil), connectionFlags...), "internal-debug"),
			wantVisible: []string{"server", "tenant", "token-file", "ca-cert", "pin-sha256", "insecure", "timeout", "allow-cleartext"},
			wantHidden:  []string{"token", "internal-debug"},
		},
		{
			name:        "handles partial flag set with token remaining hidden",
			register:    []string{"server", "token", "ca-cert"},
			preHide:     []string{"server", "token", "ca-cert"},
			wantVisible: []string{"server", "ca-cert"},
			wantHidden:  []string{"token"},
		},
		{
			name:     "empty flag set is a safe no-op",
			register: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
			for _, name := range tc.register {
				fs.String(name, "", "test flag")
			}
			for _, name := range tc.preHide {
				if err := fs.MarkHidden(name); err != nil {
					t.Fatalf("MarkHidden(%q): %v", name, err)
				}
			}

			showConnectionFlags(fs)

			for _, name := range tc.wantVisible {
				f := fs.Lookup(name)
				if f == nil {
					t.Fatalf("expected flag %q to exist", name)
				}
				if f.Hidden {
					t.Fatalf("expected flag %q to be visible", name)
				}
			}
			for _, name := range tc.wantHidden {
				f := fs.Lookup(name)
				if f == nil {
					t.Fatalf("expected flag %q to exist", name)
				}
				if !f.Hidden {
					t.Fatalf("expected flag %q to remain hidden", name)
				}
			}
		})
	}
}

func TestConnectionFlagsRoster(t *testing.T) {
	want := []string{"server", "tenant", "token", "token-file", "ca-cert", "pin-sha256", "insecure", "timeout", "allow-cleartext"}
	if len(connectionFlags) != len(want) {
		t.Fatalf("len(connectionFlags) = %d, want %d", len(connectionFlags), len(want))
	}
	seen := make(map[string]bool, len(connectionFlags))
	for i, name := range want {
		if connectionFlags[i] != name {
			t.Fatalf("connectionFlags[%d] = %q, want %q", i, connectionFlags[i], name)
		}
		if seen[name] {
			t.Fatalf("duplicate connection flag %q", name)
		}
		seen[name] = true
	}
}
