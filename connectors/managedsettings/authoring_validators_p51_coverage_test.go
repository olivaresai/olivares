// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package managedsettings

import (
	"reflect"
	"strings"
	"testing"
)

func TestValidateS327P51(t *testing.T) {
	if got := validateS327(managedSettings{}); len(got) != 0 {
		t.Fatalf("nil sandbox should have 0 issues, got %v", got)
	}
	if got := validateS327(managedSettings{Sandbox: &msSandbox{}}); len(got) != 0 {
		t.Fatalf("nil credentials should have 0 issues, got %v", got)
	}

	valid := managedSettings{
		Sandbox: &msSandbox{
			Credentials: &msSandboxCredentials{
				Files: []msCredentialFileRule{
					{Path: "~/.aws/credentials", Mode: "deny"},
				},
				EnvVars: []msCredentialEnvRule{
					{Name: "AWS_SECRET_ACCESS_KEY", Mode: "deny"},
					{Name: "GITHUB_TOKEN", Mode: "mask"},
				},
			},
		},
	}
	if got := validateS327(valid); len(got) != 0 {
		t.Fatalf("valid sandbox.credentials should have 0 issues, got %v", got)
	}

	invalid := managedSettings{
		Sandbox: &msSandbox{
			Credentials: &msSandboxCredentials{
				Files: []msCredentialFileRule{
					{Path: "   ", Mode: "mask"},
				},
				EnvVars: []msCredentialEnvRule{
					{Name: "", Mode: "allow"},
				},
			},
		},
	}
	issues := validateS327(invalid)
	if len(issues) != 4 {
		t.Fatalf("expected 4 issues for invalid credentials, got %d: %v", len(issues), issues)
	}
}

func TestValidate2026AndS268P51(t *testing.T) {
	ok2026 := managedSettings{
		SkillOverrides: map[string]string{
			"deploy": SkillOff,
			"review": SkillUserInvocableOnly,
			"search": SkillNameOnly,
			"helper": SkillOn,
		},
		PolicyHelper: &msPolicyHelper{Path: "/usr/local/bin/policy-helper"},
	}
	if got := validate2026(ok2026); len(got) != 0 {
		t.Fatalf("valid 2026 keys should have 0 issues, got %v", got)
	}

	bad2026 := managedSettings{
		SkillOverrides: map[string]string{
			"  ":     SkillOff,
			"deploy": "disabled",
		},
		PolicyHelper: &msPolicyHelper{Path: "   "},
	}
	issues2026 := validate2026(bad2026)
	if len(issues2026) != 3 {
		t.Fatalf("expected 3 issues from validate2026, got %d: %v", len(issues2026), issues2026)
	}

	okModels := managedSettings{
		AvailableModels:        []string{"claude-sonnet-4-6"},
		EnforceAvailableModels: true,
	}
	if got := validateS268(okModels); len(got) != 0 {
		t.Fatalf("valid model governance should have 0 issues, got %v", got)
	}

	badModels := managedSettings{
		AvailableModels: []string{"claude-sonnet-4-6", "  "},
	}
	if got := validateS268(badModels); len(got) != 1 || !strings.Contains(got[0], "availableModels[1]") {
		t.Fatalf("expected empty availableModels[1] issue, got %v", got)
	}

	hollowEnforce := managedSettings{
		EnforceAvailableModels: true,
	}
	if got := validateS268(hollowEnforce); len(got) != 1 || !strings.Contains(got[0], "enforceAvailableModels") {
		t.Fatalf("expected hollow enforceAvailableModels issue, got %v", got)
	}
}

func TestValidateRequiredVersionsAndCompareP51(t *testing.T) {
	if got := validateRequiredVersions("", ""); len(got) != 0 {
		t.Fatalf("empty versions should have 0 issues, got %v", got)
	}
	if got := validateRequiredVersions("2.1.100", "2.1.200"); len(got) != 0 {
		t.Fatalf("valid version range should have 0 issues, got %v", got)
	}
	if got := validateRequiredVersions("2.1.100", "2.1.100"); len(got) != 0 {
		t.Fatalf("equal min/max should have 0 issues, got %v", got)
	}
	if got := validateRequiredVersions("v2.1.0", "2.2"); len(got) != 1 {
		t.Fatalf("expected 1 issue for bad min version, got %v", got)
	}
	if got := validateRequiredVersions("2.2.0", "2.1.9"); len(got) != 1 || !strings.Contains(got[0], "ABOVE") {
		t.Fatalf("expected min > max issue, got %v", got)
	}

	cases := []struct {
		a, b string
		want int
	}{
		{"2.1", "2.1.0", 0},
		{"2.1.1", "2.1.0", 1},
		{"2.1.9", "2.1.10", -1},
		{"3.0", "2.99.99", 1},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestInvalidAllowGlobAndTrimmedNonEmptyP51(t *testing.T) {
	cases := []struct {
		rule    string
		wantBad bool
	}{
		{"Read", false},
		{"Bash(git status)", false},
		{"mcp__github__get_*", false},
		{"mcp__github__list_*(org=acme)", false},
		{"Bash*", true},
		{"mcp__github*", true},
		{"mcp____*", true},
		{"mcp__git*__read", true},
	}
	for _, tc := range cases {
		bad, why := invalidAllowGlob(tc.rule)
		if bad != tc.wantBad {
			t.Errorf("invalidAllowGlob(%q) = (%v, %q), want bad=%v", tc.rule, bad, why, tc.wantBad)
		}
		if bad && why == "" {
			t.Errorf("invalidAllowGlob(%q) returned bad=true with empty reason", tc.rule)
		}
	}

	if got := trimmedNonEmpty(nil); got != nil {
		t.Fatalf("trimmedNonEmpty(nil) = %#v, want nil", got)
	}
	if got := trimmedNonEmpty([]string{" ", "\t"}); got != nil {
		t.Fatalf("trimmedNonEmpty(blank) = %#v, want nil", got)
	}
	if got := trimmedNonEmpty([]string{" a ", "", "b\n"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("trimmedNonEmpty = %#v, want [a b]", got)
	}
}
