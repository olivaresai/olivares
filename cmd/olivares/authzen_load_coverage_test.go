// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

func TestAzEnvTrueCoverage(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "empty", raw: "", want: false},
		{name: "zero", raw: "0", want: false},
		{name: "false", raw: "false", want: false},
		{name: "yes is not true", raw: "yes", want: false},
		{name: "one", raw: "1", want: true},
		{name: "one with whitespace", raw: " 1 \t", want: true},
		{name: "lowercase true", raw: "true", want: true},
		{name: "uppercase TRUE", raw: "TRUE", want: true},
		{name: "mixed case True with spaces", raw: "  True ", want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := azEnvTrue(tc.raw); got != tc.want {
				t.Errorf("azEnvTrue(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestLoadAuthZenConfigCoverage(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want *api.AuthZenConfig
	}{
		{
			name: "unset env returns nil",
			env:  map[string]string{},
			want: nil,
		},
		{
			name: "false flags and empty commas return nil",
			env: map[string]string{
				"OLIVARES_AUTHZEN_DISABLED":        "false",
				"OLIVARES_AUTHZEN_SEARCH_DISABLED": "0",
				"OLIVARES_AUTHZEN_EXPORT_DISABLED": "no",
				"OLIVARES_AUTHZEN_ALLOWED_CIDRS":   " , , ",
			},
			want: nil,
		},
		{
			name: "surface disabled only",
			env: map[string]string{
				"OLIVARES_AUTHZEN_DISABLED": "true",
			},
			want: &api.AuthZenConfig{Disabled: true},
		},
		{
			name: "search disabled only",
			env: map[string]string{
				"OLIVARES_AUTHZEN_SEARCH_DISABLED": "1",
			},
			want: &api.AuthZenConfig{SearchDisabled: true},
		},
		{
			name: "export disabled only",
			env: map[string]string{
				"OLIVARES_AUTHZEN_EXPORT_DISABLED": "TRUE",
			},
			want: &api.AuthZenConfig{ExportDisabled: true},
		},
		{
			name: "allowed CIDRs trimmed and empty entries skipped",
			env: map[string]string{
				"OLIVARES_AUTHZEN_ALLOWED_CIDRS": " 10.0.0.0/8 , , 192.168.1.0/24 , ",
			},
			want: &api.AuthZenConfig{
				AllowedCIDRs: []string{"10.0.0.0/8", "192.168.1.0/24"},
			},
		},
		{
			name: "all controls combined",
			env: map[string]string{
				"OLIVARES_AUTHZEN_DISABLED":        "1",
				"OLIVARES_AUTHZEN_SEARCH_DISABLED": "true",
				"OLIVARES_AUTHZEN_EXPORT_DISABLED": "True",
				"OLIVARES_AUTHZEN_ALLOWED_CIDRS":   "127.0.0.1/32,::1/128",
			},
			want: &api.AuthZenConfig{
				Disabled:       true,
				SearchDisabled: true,
				ExportDisabled: true,
				AllowedCIDRs:   []string{"127.0.0.1/32", "::1/128"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := loadAuthZenConfig(func(k string) string { return tc.env[k] })
			if tc.want == nil {
				if got != nil {
					t.Fatalf("loadAuthZenConfig = %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("loadAuthZenConfig = nil, want %+v", tc.want)
			}
			if got.Disabled != tc.want.Disabled ||
				got.SearchDisabled != tc.want.SearchDisabled ||
				got.ExportDisabled != tc.want.ExportDisabled ||
				!slices.Equal(got.AllowedCIDRs, tc.want.AllowedCIDRs) {
				t.Errorf("loadAuthZenConfig = %+v, want %+v", got, tc.want)
			}
		})
	}
}
