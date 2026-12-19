// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"encoding/json"
	"testing"
)

func TestQualifiedReleaseCoverage(t *testing.T) {
	cases := []struct {
		name   string
		driver string
		wantOK bool
	}{
		{name: "opencode embedded release exists", driver: DriverOpenCode, wantOK: true},
		{name: "gemini-cli embedded release exists", driver: DriverGemini, wantOK: true},
		{name: "codex has no embedded fallback", driver: DriverCodex, wantOK: false},
		{name: "unknown driver has no embedded fallback", driver: "does-not-exist", wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, ok := qualifiedRelease(tc.driver)
			if ok != tc.wantOK {
				t.Fatalf("qualifiedRelease(%q) ok = %v, want %v", tc.driver, ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if len(body) == 0 {
				t.Fatalf("qualifiedRelease(%q) returned empty body", tc.driver)
			}
			var meta map[string]any
			if err := json.Unmarshal(body, &meta); err != nil {
				t.Fatalf("qualifiedRelease(%q) body is not valid JSON: %v", tc.driver, err)
			}
			if tag, _ := meta["tag_name"].(string); tag == "" {
				t.Errorf("qualifiedRelease(%q) missing non-empty tag_name in %v", tc.driver, meta)
			}
		})
	}
}

func TestSupportedRangeCoverage(t *testing.T) {
	cases := []struct {
		name   string
		driver string
		wantOK bool
	}{
		{name: "opencode declares supported range and newest", driver: DriverOpenCode, wantOK: true},
		{name: "codex has no SupportedNewest cap", driver: DriverCodex, wantOK: false},
		{name: "unknown driver returns false", driver: "unknown-driver", wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			facts, newest, ok := supportedRange(tc.driver)
			if ok != tc.wantOK {
				t.Fatalf("supportedRange(%q) ok = %v, want %v", tc.driver, ok, tc.wantOK)
			}
			if !tc.wantOK {
				if newest != "" {
					t.Errorf("newest = %q, want empty when ok=false", newest)
				}
				return
			}
			if newest == "" || facts.SupportedBelow == "" || newest != facts.SupportedNewest {
				t.Errorf("supportedRange(%q) = (below=%q, newest=%q), want non-empty matching facts", tc.driver, facts.SupportedBelow, newest)
			}
		})
	}
}
