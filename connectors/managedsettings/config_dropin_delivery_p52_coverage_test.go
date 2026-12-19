// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package managedsettings

import (
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func TestDescriptorAndLoadConfigP52(t *testing.T) {
	d := descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) != 4 {
		t.Fatalf("unexpected descriptor: name=%q type=%v fields=%d", d.Name, d.Type, len(d.ConfigFields))
	}

	// Default config resolves defaultLinuxPath and sibling managed-settings.d.
	def, err := loadConfig(sdk.Config{Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("loadConfig(default) error: %v", err)
	}
	if def.configPath != defaultLinuxPath {
		t.Fatalf("def.configPath = %q, want %q", def.configPath, defaultLinuxPath)
	}
	wantDropin := filepath.Join(filepath.Dir(defaultLinuxPath), dropinDirName)
	if def.dropinDir != wantDropin {
		t.Fatalf("def.dropinDir = %q, want %q", def.dropinDir, wantDropin)
	}
	if def.scope == "" || def.expected != nil {
		t.Fatalf("unexpected default scope/expected: scope=%q expected=%v", def.scope, def.expected)
	}

	// Relative path rejected.
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgConfigPath: "relative/managed-settings.json",
	}}); err == nil {
		t.Fatalf("loadConfig(relative path) succeeded, want error")
	}

	// Unknown field in expected_policy fails loud.
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgConfigPath:     "/etc/claude-code/managed-settings.json",
		cfgExpectedPolicy: `{"unknown_field": true}`,
	}}); err == nil {
		t.Fatalf("loadConfig(unknown expected_policy field) succeeded, want error")
	}

	// Valid expected_policy, custom scope, and custom dropin_dir.
	custom, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgConfigPath:     "/opt/policy/managed-settings.json",
		cfgScope:          "fleet-eu-1",
		cfgDropinDir:      "/opt/policy/custom.d",
		cfgExpectedPolicy: `{"allow_managed_mcp_servers_only": true}`,
	}})
	if err != nil {
		t.Fatalf("loadConfig(custom) error: %v", err)
	}
	if custom.scope != "fleet-eu-1" || custom.dropinDir != "/opt/policy/custom.d" || custom.expected == nil || !custom.expected.AllowManagedMCPServersOnly {
		t.Fatalf("unexpected custom config: %+v", custom)
	}
}

func TestIsAbsPathAndFirstNonEmptyP52(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/etc/claude-code/managed-settings.json", true},
		{`C:\Program Files\ClaudeCode\managed-settings.json`, true},
		{"D:/policy/managed-settings.json", true},
		{`\\fileserver\share\managed-settings.json`, true},
		{"relative/path.json", false},
		{"C:", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isAbsPath(tc.path); got != tc.want {
			t.Errorf("isAbsPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}

	if got := firstNonEmpty("primary", "fallback"); got != "primary" {
		t.Fatalf("firstNonEmpty(primary) = %q, want primary", got)
	}
	if got := firstNonEmpty("", "fallback"); got != "fallback" {
		t.Fatalf("firstNonEmpty(empty) = %q, want fallback", got)
	}
}

func TestIsTruthyEnvP52(t *testing.T) {
	falseVals := []string{"", "   ", "0", "false", "FALSE", "no", "No", "off", " OFF "}
	for _, v := range falseVals {
		if isTruthyEnv(v) {
			t.Errorf("isTruthyEnv(%q) = true, want false", v)
		}
	}
	trueVals := []string{"1", "true", "TRUE", "yes", "on", "unexpected-fail-closed"}
	for _, v := range trueVals {
		if !isTruthyEnv(v) {
			t.Errorf("isTruthyEnv(%q) = false, want true", v)
		}
	}
}

func TestCanonicalJSONP52(t *testing.T) {
	a := map[string]any{"b": 2, "a": 1}
	b := map[string]any{"a": 1, "b": 2}
	ca := canonicalJSON(a)
	cb := canonicalJSON(b)
	if ca == "" || ca != cb {
		t.Fatalf("canonicalJSON mismatch: %q vs %q", ca, cb)
	}
	if got := canonicalJSON([]any{"x", 1}); got != `["x",1]` {
		t.Fatalf("canonicalJSON(slice) = %q, want [\"x\",1]", got)
	}
	if got := canonicalJSON(make(chan int)); got != "" {
		t.Fatalf("canonicalJSON(chan) = %q, want empty", got)
	}
}
