// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openclaw

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDeepMergeP52(t *testing.T) {
	dst := map[string]any{
		"a": 1,
		"nested": map[string]any{
			"keep":     "yes",
			"override": "old",
		},
		"replaceMap": map[string]any{"x": 1},
	}
	src := map[string]any{
		"b": 2,
		"nested": map[string]any{
			"override": "new",
			"added":    true,
		},
		"replaceMap": "scalar",
	}

	deepMerge(dst, src)

	if dst["a"] != 1 || dst["b"] != 2 || dst["replaceMap"] != "scalar" {
		t.Fatalf("unexpected top-level merge result: %+v", dst)
	}
	nested, ok := dst["nested"].(map[string]any)
	if !ok {
		t.Fatalf("nested is %T, want map[string]any", dst["nested"])
	}
	if nested["keep"] != "yes" || nested["override"] != "new" || nested["added"] != true {
		t.Fatalf("unexpected nested merge result: %+v", nested)
	}
}

func TestCountSkillDirP52(t *testing.T) {
	missingCount, missingNames := countSkillDir(filepath.Join(t.TempDir(), "absent"))
	if missingCount != 0 || len(missingNames) != 0 {
		t.Fatalf("missing dir = (%d, %v), want (0, nil)", missingCount, missingNames)
	}

	// Regular file is not a skill dir.
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if c, _ := countSkillDir(filePath); c != 0 {
		t.Fatalf("file count = %d, want 0", c)
	}

	// Single skill directory containing SKILL.md directly.
	singleDir := filepath.Join(t.TempDir(), "my-skill")
	if err := os.MkdirAll(singleDir, 0o700); err != nil {
		t.Fatalf("mkdir singleDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(singleDir, "SKILL.md"), []byte("# skill"), 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	c, names := countSkillDir(singleDir)
	if c != 1 || !reflect.DeepEqual(names, []string{"my-skill"}) {
		t.Fatalf("single skill dir = (%d, %v), want (1, [my-skill])", c, names)
	}

	// Parent directory containing multiple skill subdirs and one non-skill subdir.
	root := t.TempDir()
	for _, sub := range []string{"zeta", "alpha"} {
		d := filepath.Join(root, sub)
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("# "+sub), 0o600); err != nil {
			t.Fatalf("write %s SKILL.md: %v", sub, err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "ignored-no-manifest"), 0o700); err != nil {
		t.Fatalf("mkdir ignored: %v", err)
	}
	c, names = countSkillDir(root)
	if c != 2 || !reflect.DeepEqual(names, []string{"alpha", "zeta"}) {
		t.Fatalf("multi skill dir = (%d, %v), want (2, [alpha zeta])", c, names)
	}
}

func TestDetectAgentsMDAndLegacyEraP52(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	stateDir := t.TempDir()
	cfg := clawConfig{StateDir: stateDir}
	if cfg.detectAgentsMD() {
		t.Fatalf("detectAgentsMD(absent) = true, want false")
	}
	if cfg.detectLegacyEra() {
		t.Fatalf("detectLegacyEra(clean) = true, want false")
	}

	wsDir := filepath.Join(stateDir, "workspace")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "AGENTS.md"), []byte("# instructions"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	if !cfg.detectAgentsMD() {
		t.Fatalf("detectAgentsMD(workspace) = false, want true")
	}

	if !(clawConfig{Legacy: true}).detectLegacyEra() {
		t.Fatalf("detectLegacyEra(Legacy=true) = false, want true")
	}
	if err := os.WriteFile(filepath.Join(stateDir, legacyConfigFileName), []byte("{}"), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	if !cfg.detectLegacyEra() {
		t.Fatalf("detectLegacyEra(legacy file) = false, want true")
	}
}

func TestReadStateEnvKeySetAndAddDotenvKeysP52(t *testing.T) {
	if got := readStateEnvKeySet(""); len(got) != 0 {
		t.Fatalf("readStateEnvKeySet(empty) = %v, want empty", got)
	}

	stateDir := t.TempDir()
	dotenv := "\n# comment line\nexport OPENAI_API_KEY=placeholder\nANTHROPIC_API_KEY = placeholder\nNO_EQUALS_LINE\n=emptykey\n"
	if err := os.WriteFile(filepath.Join(stateDir, ".env"), []byte(dotenv), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	keys := readStateEnvKeySet(stateDir)
	if len(keys) != 2 {
		t.Fatalf("readStateEnvKeySet len = %d, want 2 (%v)", len(keys), keys)
	}
	if _, ok := keys["OPENAI_API_KEY"]; !ok {
		t.Errorf("missing OPENAI_API_KEY")
	}
	if _, ok := keys["ANTHROPIC_API_KEY"]; !ok {
		t.Errorf("missing ANTHROPIC_API_KEY")
	}

	// Missing path is a no-op.
	extra := map[string]struct{}{}
	addDotenvKeys(extra, filepath.Join(stateDir, "missing.env"))
	if len(extra) != 0 {
		t.Fatalf("addDotenvKeys(missing) = %v, want empty", extra)
	}
}
