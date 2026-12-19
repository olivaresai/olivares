// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"slices"
	"testing"
)

func TestLoadMetricsConfigTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		env       map[string]string
		wantNil   bool
		wantToken string
		wantCIDRs []string
	}{
		{
			name:    "empty environment returns nil",
			env:     map[string]string{},
			wantNil: true,
		},
		{
			name: "whitespace only returns nil",
			env: map[string]string{
				"OLIVARES_METRICS_TOKEN":         "   \t ",
				"OLIVARES_METRICS_ALLOWED_CIDRS": " ,  , ",
			},
			wantNil: true,
		},
		{
			name: "token only",
			env: map[string]string{
				"OLIVARES_METRICS_TOKEN": "  scrape-token-value  ",
			},
			wantToken: "scrape-token-value",
		},
		{
			name: "single CIDR only",
			env: map[string]string{
				"OLIVARES_METRICS_ALLOWED_CIDRS": "127.0.0.1/32",
			},
			wantCIDRs: []string{"127.0.0.1/32"},
		},
		{
			name: "multiple CIDRs trims whitespace and drops empties",
			env: map[string]string{
				"OLIVARES_METRICS_ALLOWED_CIDRS": " 127.0.0.1/32 , , 203.0.113.0/24 , ::1/128 ",
			},
			wantCIDRs: []string{"127.0.0.1/32", "203.0.113.0/24", "::1/128"},
		},
		{
			name: "token and CIDRs together",
			env: map[string]string{
				"OLIVARES_METRICS_TOKEN":         "metrics-bearer",
				"OLIVARES_METRICS_ALLOWED_CIDRS": "198.51.100.0/24, 127.0.0.1/32",
			},
			wantToken: "metrics-bearer",
			wantCIDRs: []string{"198.51.100.0/24", "127.0.0.1/32"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := loadMetricsConfig(func(k string) string { return tc.env[k] })
			if tc.wantNil {
				if got != nil {
					t.Fatalf("loadMetricsConfig = %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("loadMetricsConfig = nil, want non-nil")
			}
			if got.Token != tc.wantToken {
				t.Fatalf("Token = %q, want %q", got.Token, tc.wantToken)
			}
			if !slices.Equal(got.AllowedCIDRs, tc.wantCIDRs) {
				t.Fatalf("AllowedCIDRs = %v, want %v", got.AllowedCIDRs, tc.wantCIDRs)
			}
		})
	}
}
