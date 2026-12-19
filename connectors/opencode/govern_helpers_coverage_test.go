// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package opencode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestGovernStringHelpers_Coverage(t *testing.T) {
	if got := dirOf(""); got != "" {
		t.Fatalf("dirOf(\"\") = %q, want empty", got)
	}
	if got := dirOf("/tmp/proj/opencode.json"); got != "/tmp/proj" {
		t.Fatalf("dirOf() = %q, want /tmp/proj", got)
	}

	keys := sortedStringKeys(map[string]string{"zeta": "1", "alpha": "2", "mid": "3"})
	if len(keys) != 3 || keys[0] != "alpha" || keys[1] != "mid" || keys[2] != "zeta" {
		t.Fatalf("sortedStringKeys() = %v", keys)
	}

	raw := "  gpt-5  "
	if got := pointerString(nil); got != "" {
		t.Fatalf("pointerString(nil) = %q, want empty", got)
	}
	if got := pointerString(&raw); got != "gpt-5" {
		t.Fatalf("pointerString() = %q, want gpt-5", got)
	}

	if got := firstNonEmpty("", "", "second", "third"); got != "second" {
		t.Fatalf("firstNonEmpty() = %q, want second", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty() = %q, want empty", got)
	}

	if boolStr(true) != "true" || boolStr(false) != "false" {
		t.Fatalf("boolStr unexpected values")
	}

	if permissionActionGated(nil, "bash") {
		t.Fatalf("permissionActionGated(nil, bash) = true, want false")
	}
}

func TestSafeResourceRef_Coverage(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		wantSub   string
		forbidSub string
	}{
		{
			name:    "plain_name_cleaned",
			in:      "  local-mcp-server  ",
			wantSub: "local-mcp-server",
		},
		{
			name:      "url_with_userinfo_sanitized",
			in:        "https://user:secretpass@mcp.example.test/sse?token=abc",
			wantSub:   "mcp.example.test",
			forbidSub: "secretpass",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := safeResourceRef(tc.in)
			if !strings.Contains(got, tc.wantSub) {
				t.Errorf("safeResourceRef(%q) = %q, want substring %q", tc.in, got, tc.wantSub)
			}
			if tc.forbidSub != "" && strings.Contains(got, tc.forbidSub) {
				t.Errorf("safeResourceRef(%q) = %q, leaked forbidden %q", tc.in, got, tc.forbidSub)
			}
		})
	}
}

func TestManagedConfigDirsAndDetect_Coverage(t *testing.T) {
	emptyDir := t.TempDir()
	jsonDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(jsonDir, "opencode.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write opencode.json: %v", err)
	}
	jsoncDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(jsoncDir, "opencode.jsonc"), []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write opencode.jsonc: %v", err)
	}
	dirNamedFile := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirNamedFile, "opencode.json"), 0o700); err != nil {
		t.Fatalf("mkdir opencode.json: %v", err)
	}

	tests := []struct {
		name        string
		dir         string
		wantPresent bool
		wantSuffix  string
	}{
		{name: "empty_dir_not_present", dir: emptyDir, wantPresent: false},
		{name: "directory_named_opencode_json_ignored", dir: dirNamedFile, wantPresent: false},
		{name: "opencode_json_detected", dir: jsonDir, wantPresent: true, wantSuffix: "opencode.json"},
		{name: "opencode_jsonc_detected", dir: jsoncDir, wantPresent: true, wantSuffix: "opencode.jsonc"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OPENCODE_TEST_MANAGED_CONFIG_DIR", tc.dir)
			dirs := managedConfigDirs()
			if len(dirs) != 1 || dirs[0] != tc.dir {
				t.Fatalf("managedConfigDirs() = %v, want [%s]", dirs, tc.dir)
			}
			got := detectManagedConfig()
			if got.present != tc.wantPresent {
				t.Fatalf("detectManagedConfig().present = %v, want %v", got.present, tc.wantPresent)
			}
			if tc.wantSuffix != "" && !strings.HasSuffix(got.path, tc.wantSuffix) {
				t.Fatalf("detectManagedConfig().path = %q, want suffix %q", got.path, tc.wantSuffix)
			}
		})
	}
}

func TestInstructionFilePresent_Coverage(t *testing.T) {
	emptyDir := t.TempDir()

	agentsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(agentsDir, "AGENTS.md"), []byte("# agents"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	claudeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(claudeDir, "CLAUDE.md"), []byte("# claude"), 0o600); err != nil {
		t.Fatalf("write CLAUDE.md: %v", err)
	}

	dirAsFile := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirAsFile, "AGENTS.md"), 0o700); err != nil {
		t.Fatalf("mkdir AGENTS.md: %v", err)
	}

	tests := []struct {
		name        string
		projectPath string
		want        bool
	}{
		{name: "empty_path", projectPath: "", want: false},
		{name: "no_instruction_files", projectPath: filepath.Join(emptyDir, "opencode.json"), want: false},
		{name: "agents_md_present", projectPath: filepath.Join(agentsDir, "opencode.json"), want: true},
		{name: "claude_md_present", projectPath: filepath.Join(claudeDir, "opencode.json"), want: true},
		{name: "directory_named_agents_md_ignored", projectPath: filepath.Join(dirAsFile, "opencode.json"), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := instructionFilePresent(tc.projectPath); got != tc.want {
				t.Fatalf("instructionFilePresent(%q) = %v, want %v", tc.projectPath, got, tc.want)
			}
		})
	}
}

func TestInvalidConfigAndCoverageFinding_Coverage(t *testing.T) {
	fixedNow := time.Date(2026, 7, 8, 9, 0, 0, 0, time.UTC)
	src := &Source{
		agentRef: "opencode.agent",
		now:      func() time.Time { return fixedNow },
	}

	inv := src.invalidConfigFinding(scopeProject)
	if inv.Kind != "posture" || inv.Severity != model.SeverityMedium || inv.SubjectKind != subjectPosture || inv.SubjectRef != "config.invalid.project" {
		t.Fatalf("unexpected invalidConfigFinding: %+v", inv)
	}
	if !inv.OccurredAt.Equal(fixedNow) || inv.DetailHash == "" {
		t.Fatalf("invalidConfigFinding missing timestamp or hash: %+v", inv)
	}

	otelOff := src.coverageFinding(config{})
	if otelOff.Kind != "coverage" || otelOff.Severity != model.SeverityMedium || otelOff.SubjectKind != subjectCoverage {
		t.Fatalf("unexpected coverageFinding (off): %+v", otelOff)
	}

	tr := true
	otelOn := src.coverageFinding(config{Experimental: &experimentalConfig{OpenTelemetry: &tr}})
	if otelOn.Kind != "coverage" || otelOn.Severity != model.SeverityInfo || otelOn.SubjectRef != "opencode.agent" {
		t.Fatalf("unexpected coverageFinding (on): %+v", otelOn)
	}
}
