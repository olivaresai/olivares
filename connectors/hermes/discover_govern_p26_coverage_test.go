// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package hermes

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func p26BoolPtr(v bool) *bool { return &v }

func TestDiscoverInstallsAndResolvedManagedDirP26(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", "")
	t.Setenv("HERMES_MANAGED_DIR", "")

	src := New()
	if got := src.resolvedManagedDir(); got != defaultManagedDir {
		t.Fatalf("resolvedManagedDir(default) = %q, want %q", got, defaultManagedDir)
	}
	t.Setenv("HERMES_MANAGED_DIR", "~/managed-env")
	if got := src.resolvedManagedDir(); got != filepath.Join(home, "managed-env") {
		t.Fatalf("resolvedManagedDir(env) = %q", got)
	}
	src.managedDir = "~/managed-cfg"
	if got := src.resolvedManagedDir(); got != filepath.Join(home, "managed-cfg") {
		t.Fatalf("resolvedManagedDir(explicit) = %q", got)
	}

	// Explicit configPath missing vs present.
	cfgPath := filepath.Join(home, "custom", "config.yaml")
	srcCfg := &Source{agentRef: "hermes", configPath: cfgPath}
	if got := srcCfg.discoverInstalls(); len(got) != 0 {
		t.Fatalf("expected nil installs for missing configPath, got %+v", got)
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatalf("mkdir custom: %v", err)
	}
	if err := os.WriteFile(cfgPath, []byte("terminal:\n  backend: docker\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if got := srcCfg.discoverInstalls(); len(got) != 1 || got[0].configPath != cfgPath || got[0].stateDir != filepath.Dir(cfgPath) {
		t.Fatalf("discoverInstalls(explicit configPath) = %+v", got)
	}

	// Explicit hermesHome missing vs present.
	homeDirOverride := filepath.Join(home, "override-home")
	srcHome := &Source{agentRef: "hermes", hermesHome: homeDirOverride}
	if got := srcHome.discoverInstalls(); len(got) != 0 {
		t.Fatalf("expected nil installs for missing hermesHome, got %+v", got)
	}
	if err := os.MkdirAll(homeDirOverride, 0o755); err != nil {
		t.Fatalf("mkdir override: %v", err)
	}
	if got := srcHome.discoverInstalls(); len(got) != 1 || got[0].stateDir != homeDirOverride {
		t.Fatalf("discoverInstalls(explicit hermesHome) = %+v", got)
	}

	// Default discovery: ~/.hermes + ~/.hermes/profiles/<name> + HERMES_HOME.
	defaultDir := filepath.Join(home, ".hermes")
	profDir := filepath.Join(defaultDir, "profiles", "work")
	envDir := filepath.Join(home, "env-hermes")
	for _, d := range []string{profDir, envDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	t.Setenv("HERMES_HOME", envDir)
	insts := New().discoverInstalls()
	if len(insts) != 3 {
		t.Fatalf("expected 3 discovered installs (env, default, profile), got %d: %+v", len(insts), insts)
	}
	if insts[2].profile != "work" || insts[2].agentRef != "hermes/work" {
		t.Fatalf("unexpected profile install: %+v", insts[2])
	}

	if !fileExists(cfgPath) || fileExists(defaultDir) {
		t.Fatal("unexpected fileExists result")
	}
	if !dirExists(defaultDir) || dirExists(cfgPath) {
		t.Fatal("unexpected dirExists result")
	}
	if got := expandHome("~/sub"); got != filepath.Join(home, "sub") {
		t.Fatalf("expandHome(~/sub) = %q", got)
	}
	if got := expandHome("/abs/path"); got != "/abs/path" {
		t.Fatalf("expandHome(/abs/path) = %q", got)
	}
}

func TestGovernHelpersAndFindingsP26(t *testing.T) {
	if !terminalUnsandboxed(terminalConfig{}) || !terminalUnsandboxed(terminalConfig{Backend: " LOCAL "}) {
		t.Fatal("expected empty/local backend to be unsandboxed")
	}
	if terminalUnsandboxed(terminalConfig{Backend: "docker"}) {
		t.Fatal("expected docker backend not to be unsandboxed")
	}

	if dockerWeakened(terminalConfig{Backend: "local", DockerRunAsHostUser: p26BoolPtr(true)}) {
		t.Fatal("non-docker backend should not be dockerWeakened")
	}
	if dockerWeakened(terminalConfig{Backend: "docker"}) {
		t.Fatal("hardened docker backend should not be dockerWeakened")
	}
	if !dockerWeakened(terminalConfig{Backend: "docker", DockerRunAsHostUser: p26BoolPtr(true)}) {
		t.Fatal("expected DockerRunAsHostUser to weaken docker")
	}
	if !dockerWeakened(terminalConfig{Backend: "docker", DockerMountCWDToWorkspace: p26BoolPtr(true)}) {
		t.Fatal("expected DockerMountCWDToWorkspace to weaken docker")
	}
	if !dockerWeakened(terminalConfig{Backend: "docker", DockerForwardEnv: stringList{"AWS_PROFILE"}}) {
		t.Fatal("expected DockerForwardEnv to weaken docker")
	}
	if !dockerWeakened(terminalConfig{Backend: "docker", DockerVolumes: stringList{"/var/run/docker.sock:/var/run/docker.sock"}}) {
		t.Fatal("expected DockerVolumes to weaken docker")
	}

	if !lazyInstallsEnabled(hermesConfig{}) {
		t.Fatal("expected lazyInstallsEnabled default true")
	}
	if lazyInstallsEnabled(hermesConfig{Security: securityConfig{AllowLazyInstalls: p26BoolPtr(false)}}) {
		t.Fatal("expected explicit false to disable lazy installs")
	}
	if lazyInstallsEnabled(hermesConfig{envValues: map[string]string{"HERMES_DISABLE_LAZY_INSTALLS": "true"}}) {
		t.Fatal("expected HERMES_DISABLE_LAZY_INSTALLS=true to disable lazy installs")
	}

	offenders := allowAllOffenders(hermesConfig{
		envValues: map[string]string{
			"GATEWAY_ALLOW_ALL_USERS":  "true",
			"MS_TEAMS_ALLOW_ALL_USERS": "1",
		},
	}, []string{"ms-teams", "slack"})
	if len(offenders) != 2 || offenders[0] != "gateway" || offenders[1] != "ms-teams" {
		t.Fatalf("allowAllOffenders = %v, want [gateway ms-teams]", offenders)
	}

	for _, h := range []string{"", "localhost", "127.0.0.1", "::1"} {
		if nonLoopbackHost(h) {
			t.Fatalf("nonLoopbackHost(%q) = true, want false", h)
		}
	}
	if !nonLoopbackHost("0.0.0.0") {
		t.Fatal("expected 0.0.0.0 to be non-loopback")
	}

	if apiServerExposed(hermesConfig{}) {
		t.Fatal("disabled api server should not be exposed")
	}
	if !apiServerExposed(hermesConfig{
		envValues: map[string]string{"API_SERVER_ENABLED": "true", "API_SERVER_HOST": "127.0.0.1"},
	}) {
		t.Fatal("enabled api server without key should be exposed")
	}
	if apiServerExposed(hermesConfig{
		envValues: map[string]string{"API_SERVER_ENABLED": "true", "API_SERVER_HOST": "127.0.0.1"},
		envKeys:   map[string]struct{}{"API_SERVER_KEY": {}},
	}) {
		t.Fatal("loopback keyed api server should not be exposed")
	}
	if !apiServerExposed(hermesConfig{
		envValues: map[string]string{"API_SERVER_ENABLED": "true", "API_SERVER_HOST": "0.0.0.0"},
		envKeys:   map[string]struct{}{"API_SERVER_KEY": {}},
	}) {
		t.Fatal("non-loopback keyed api server should be exposed")
	}

	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	src := &Source{now: func() time.Time { return at }}
	covAbsent := src.coverageFinding(hermesConfig{AgentRef: "hermes"})
	if covAbsent.Severity != model.SeverityMedium || findingRef(covAbsent) != "coverage" {
		t.Fatalf("unexpected coverageFinding(absent): %+v", covAbsent)
	}
	covPresent := src.coverageFinding(hermesConfig{
		AgentRef: "hermes",
		envKeys:  map[string]struct{}{"HERMES_LANGFUSE_PUBLIC_KEY": {}},
	})
	if covPresent.Severity != model.SeverityLow {
		t.Fatalf("unexpected coverageFinding(present): %+v", covPresent)
	}

	inv := src.inventoryFinding(hermesConfig{
		AgentRef:             "hermes",
		ManagedConfigPresent: true,
		stateFacts:           hermesStateFacts{Version: "0.18.0", SkillCount: 4},
	})
	if inv.Kind != "inventory" || findingRef(inv) != "inventory" {
		t.Fatalf("unexpected inventoryFinding: %+v", inv)
	}

	pf := finding("approvals.off", "hermes", model.SeverityHigh, "title", "detail", at)
	if findingRef(pf) != "approvals.off" || findingSortKey(pf) != "approvals.off\x00hermes/approvals.off" {
		t.Fatalf("unexpected findingRef/SortKey: ref=%q key=%q", findingRef(pf), findingSortKey(pf))
	}
	if findingRef(model.FindingReport{Kind: "other"}) != "" {
		t.Fatal("expected empty findingRef for unknown kind")
	}
}
