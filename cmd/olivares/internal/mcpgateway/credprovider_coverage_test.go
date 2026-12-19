// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package mcpgateway

import (
	"errors"
	"strings"
	"testing"
)

func TestAddonRefusalCoverage(t *testing.T) {
	causeSentinel := errors.New("entitlement missing")

	tests := []struct {
		name         string
		addon        string
		operation    string
		cause        error
		wantContains []string
		wantAbsent   []string
	}{
		{
			name:      "empty addon and empty operation uses generic subject",
			addon:     "",
			operation: "",
			cause:     causeSentinel,
			wantContains: []string{
				ErrAddonRequired.Error(),
				"a commercial add-on is required to mint the upstream credential; the request was NOT sent",
				causeSentinel.Error(),
			},
			wantAbsent: []string{" for "},
		},
		{
			name:      "named addon without operation quotes addon name",
			addon:     "enterprise-auth",
			operation: "",
			cause:     causeSentinel,
			wantContains: []string{
				`the "enterprise-auth" add-on is required to mint the upstream credential; the request was NOT sent`,
				causeSentinel.Error(),
			},
			wantAbsent: []string{"a commercial add-on", " for "},
		},
		{
			name:      "empty addon with operation names operation",
			addon:     "",
			operation: "token exchange",
			cause:     causeSentinel,
			wantContains: []string{
				"a commercial add-on for token exchange is required to mint the upstream credential; the request was NOT sent",
				causeSentinel.Error(),
			},
		},
		{
			name:      "named addon and operation includes both",
			addon:     "mcp-exchange",
			operation: "upstream credential minting",
			cause:     causeSentinel,
			wantContains: []string{
				`the "mcp-exchange" add-on for upstream credential minting is required to mint the upstream credential; the request was NOT sent`,
				causeSentinel.Error(),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := addonRefusal(tc.addon, tc.operation, tc.cause)
			if err == nil {
				t.Fatal("addonRefusal returned nil")
			}
			if !errors.Is(err, ErrAddonRequired) {
				t.Fatalf("errors.Is(err, ErrAddonRequired) = false, want true")
			}
			if !errors.Is(err, tc.cause) {
				t.Fatalf("errors.Is(err, cause) = false, want true")
			}
			msg := err.Error()
			for _, want := range tc.wantContains {
				if !strings.Contains(msg, want) {
					t.Fatalf("error %q missing expected substring %q", msg, want)
				}
			}
			for _, absent := range tc.wantAbsent {
				if strings.Contains(msg, absent) {
					t.Fatalf("error %q unexpectedly contains %q", msg, absent)
				}
			}
		})
	}
}
