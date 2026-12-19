// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codexmanagedconfig

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func TestIsAbsPath_Coverage(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "unix_absolute", path: "/etc/codex/requirements.toml", want: true},
		{name: "unix_root", path: "/", want: true},
		{name: "windows_unc", path: `\\fileserver\share\requirements.toml`, want: true},
		{name: "windows_drive_backslash", path: `C:\ProgramData\OpenAI\Codex\requirements.toml`, want: true},
		{name: "windows_drive_slash", path: `D:/codex/managed_config.toml`, want: true},
		{name: "empty", path: "", want: false},
		{name: "relative_file", path: "requirements.toml", want: false},
		{name: "relative_dot", path: "./etc/codex/requirements.toml", want: false},
		{name: "windows_drive_no_sep", path: "C:requirements.toml", want: false},
		{name: "windows_drive_short", path: "C:", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isAbsPath(tc.path); got != tc.want {
				t.Fatalf("isAbsPath(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestLoadConfig_Coverage(t *testing.T) {
	tests := []struct {
		name         string
		settings     map[string]string
		wantErrSub   string
		wantReqPath  string
		wantMgdPath  string
		wantScope    string
		wantExpected bool
	}{
		{
			name:        "defaults_when_empty",
			settings:    map[string]string{},
			wantReqPath: defaultRequirementsPath,
			wantMgdPath: defaultManagedConfigPath,
		},
		{
			name: "custom_unix_paths_and_scope",
			settings: map[string]string{
				cfgRequirementsPath:  " /opt/codex/requirements.toml ",
				cfgManagedConfigPath: " /opt/codex/managed_config.toml ",
				cfgScope:             " host-alpha ",
			},
			wantReqPath: "/opt/codex/requirements.toml",
			wantMgdPath: "/opt/codex/managed_config.toml",
			wantScope:   "host-alpha",
		},
		{
			name: "windows_paths_accepted_cross_platform",
			settings: map[string]string{
				cfgRequirementsPath:  `C:\ProgramData\OpenAI\Codex\requirements.toml`,
				cfgManagedConfigPath: `\\corp\codex\managed_config.toml`,
				cfgScope:             "win-fleet",
			},
			wantReqPath: `C:\ProgramData\OpenAI\Codex\requirements.toml`,
			wantMgdPath: `\\corp\codex\managed_config.toml`,
			wantScope:   "win-fleet",
		},
		{
			name: "valid_expected_policy_json",
			settings: map[string]string{
				cfgExpectedPolicy: `{}`,
				cfgScope:          "governed-host",
			},
			wantReqPath:  defaultRequirementsPath,
			wantMgdPath:  defaultManagedConfigPath,
			wantScope:    "governed-host",
			wantExpected: true,
		},
		{
			name: "relative_requirements_path_rejected",
			settings: map[string]string{
				cfgRequirementsPath: "etc/codex/requirements.toml",
			},
			wantErrSub: "requirements_path must be absolute",
		},
		{
			name: "relative_managed_config_path_rejected",
			settings: map[string]string{
				cfgManagedConfigPath: "managed_config.toml",
			},
			wantErrSub: "managed_config_path must be absolute",
		},
		{
			name: "malformed_expected_policy_rejected",
			settings: map[string]string{
				cfgExpectedPolicy: `{not-json`,
			},
			wantErrSub: "invalid expected_policy",
		},
		{
			name: "unknown_field_in_expected_policy_rejected",
			settings: map[string]string{
				cfgExpectedPolicy: `{"unexpected_key":true}`,
			},
			wantErrSub: "invalid expected_policy",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(sdk.Config{Settings: tc.settings})
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.requirementsPath != tc.wantReqPath {
				t.Errorf("requirementsPath = %q, want %q", got.requirementsPath, tc.wantReqPath)
			}
			if got.managedConfigPath != tc.wantMgdPath {
				t.Errorf("managedConfigPath = %q, want %q", got.managedConfigPath, tc.wantMgdPath)
			}
			if tc.wantScope != "" && got.scope != tc.wantScope {
				t.Errorf("scope = %q, want %q", got.scope, tc.wantScope)
			}
			if tc.wantScope == "" && got.scope == "" {
				t.Errorf("expected non-empty default scope")
			}
			if (got.expected != nil) != tc.wantExpected {
				t.Errorf("expected != nil is %v, want %v", got.expected != nil, tc.wantExpected)
			}
		})
	}
}

func TestRequirementsPrecedenceAndPreview_Coverage(t *testing.T) {
	first := RequirementsPrecedence()
	if len(first) != 3 {
		t.Fatalf("len(RequirementsPrecedence()) = %d, want 3", len(first))
	}
	if first[0] != TierCloudManaged || first[1] != TierMDMRequirements || first[2] != TierSystemRequirements {
		t.Fatalf("unexpected precedence order: %v", first)
	}
	first[0] = "mutated"
	second := RequirementsPrecedence()
	if second[0] != TierCloudManaged {
		t.Fatalf("RequirementsPrecedence() returned aliased slice: got %q", second[0])
	}

	lines := PrecedencePreview()
	if len(lines) < 5 {
		t.Fatalf("len(PrecedencePreview()) = %d, want >= 5", len(lines))
	}
	var combined strings.Builder
	for _, line := range lines {
		if line.Scope == "" || line.Note == "" {
			t.Errorf("empty scope or note in DryRunLine: %+v", line)
		}
		combined.WriteString(line.Note)
		combined.WriteByte('\n')
	}
	allNotes := combined.String()
	for _, token := range []string{MDMDomain, MDMConfigKey, MDMRequirementsKey, SystemRequirementsPathUnix} {
		if !strings.Contains(allNotes, token) {
			t.Errorf("PrecedencePreview() missing expected token %q", token)
		}
	}
}
