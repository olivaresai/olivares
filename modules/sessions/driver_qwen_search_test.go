// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// Under the SELinux policy Qwen Code's bundled ripgrep is refused at every search (N-TOOL-PROGRAM-RUN), and with the
// dontaudit that hid it gone, every search left a denial in the audit log. A Qwen Code session there is told to
// search with the rg on its PATH, which is the engine's pinned ripgrep, by a system defaults file of its run.
func TestQwenCodeUnderTheSELinuxPolicySearchesWithThePinnedRipgrep(t *testing.T) {
	labeledHost(t, "var_t", true)
	old := qwenHostSystemDefaults
	qwenHostSystemDefaults = filepath.Join(t.TempDir(), "absent.json")
	t.Cleanup(func() { qwenHostSystemDefaults = old })

	rgDir := t.TempDir()
	program := []byte("#!/bin/sh\n")
	if err := os.WriteFile(filepath.Join(rgDir, "rg"), program, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(program)
	data := t.TempDir()
	m := New(WithOpenCodeSearchDir(rgDir, hex.EncodeToString(sum[:])), WithClaudeHookPEP(data, "/usr/bin/olivares"))
	launch := func(driver string) (LaunchSpec, error) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		spec := LaunchSpec{Confinement: &confine.Policy{}, Env: []EnvVar{{Name: "PATH", Value: "/usr/bin"}}}
		p := CreateRunParams{ProviderHome: &ProviderHomeSnapshot{Driver: driver}}
		if err := m.prepareToolSearch(p, &spec); err != nil {
			return spec, err
		}
		return spec, m.prepareQwenSearch(ctx, p, &spec, "run-q")
	}

	spec, err := launch(providerDriverQwenCode)
	if err != nil {
		t.Fatal(err)
	}
	if path, _ := specEnvValue(spec, "PATH"); path != rgDir+string(os.PathListSeparator)+"/usr/bin" {
		t.Fatalf("Qwen Code PATH = %q, want the pinned ripgrep's folder first", path)
	}
	path, ok := specEnvValue(spec, envQwenSystemDefaults)
	if !ok || filepath.Dir(path) != filepath.Join(data, "run", "run-q") {
		t.Fatalf("%s = %q %v, want a file of the run's folder", envQwenSystemDefaults, path, ok)
	}
	var defaults struct {
		Tools map[string]any `json:"tools"`
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &defaults) != nil || defaults.Tools["useBuiltinRipgrep"] != false {
		t.Fatalf("the run's Qwen Code defaults = %q %v, want tools.useBuiltinRipgrep false", raw, err)
	}
	if !slices.Contains(spec.Confinement.ReadOnly, path) || !slices.Contains(spec.Confinement.ReadOnly, rgDir) {
		t.Fatalf("a confined Qwen Code cannot read its defaults or run the pinned ripgrep: %+v", spec.Confinement.ReadOnly)
	}

	// Another tool gets no Qwen Code settings.
	if spec, _ := launch(providerDriverClaude); envNamed(spec.Env, envQwenSystemDefaults) {
		t.Fatalf("a Claude Code launch was given Qwen Code's defaults: %+v", spec.Env)
	}
	// A host with Qwen Code system defaults of its own keeps them: the session's file would replace them.
	qwenHostSystemDefaults = path
	if spec, _ := launch(providerDriverQwenCode); envNamed(spec.Env, envQwenSystemDefaults) {
		t.Fatalf("a host's own Qwen Code defaults were replaced: %+v", spec.Env)
	}
}

// Where SELinux does not enforce, nothing refuses the bundled ripgrep: Qwen Code keeps its own settings.
func TestQwenCodeWithoutTheSELinuxPolicyKeepsItsOwnSearch(t *testing.T) {
	m := New(WithClaudeHookPEP(t.TempDir(), "/usr/bin/olivares"))
	old := selinuxEnforceFile
	selinuxEnforceFile = filepath.Join(t.TempDir(), "absent")
	t.Cleanup(func() { selinuxEnforceFile = old })
	spec := LaunchSpec{Confinement: &confine.Policy{}}
	if err := m.prepareQwenSearch(context.Background(), CreateRunParams{ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverQwenCode}}, &spec, "run-q"); err != nil {
		t.Fatal(err)
	}
	if envNamed(spec.Env, envQwenSystemDefaults) {
		t.Fatalf("Qwen Code got search settings on a host without SELinux: %+v", spec.Env)
	}
}
