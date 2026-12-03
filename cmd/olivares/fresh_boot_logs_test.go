// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/runtime"
)

func TestFreshInstallLogsNoWarningsAcrossJobIntervals(t *testing.T) {
	for _, name := range []string{"OLIVARES_SOURCES_CONFIG", "OLIVARES_AGENT_GATEWAY_CONFIG", "OLIVARES_HOOK_PEP_CONFIG", "OLIVARES_COMMUNICATION_ACTIVATION", envSessionTokenFile, envSessionRuntimeWIF, haLabelGateEnv, haLabelPublishEnv} {
		t.Setenv(name, "")
	}
	const interval = 50 * time.Millisecond
	t.Setenv(gitpublishSweepIntervalEnv, interval.String())
	t.Setenv(workOutboxPumpIntervalEnv, interval.String())
	logs := &loopLog{}
	logger := slog.New(logs)
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", Version: version, Logger: logger, ApplyModuleProfile: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	// Git publication runs on a fresh installation (a developer's pull request is a
	// journey of every edition); with no target approved it publishes nothing, and its
	// sweep, run at the short interval above, must log nothing either.
	if got := moduleStatus(eng, "olivares.gitpublish"); got != runtime.StatusRunning {
		t.Fatalf("unconfigured gitpublish = %s, want running", got)
	}
	setup, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	code, _, raw := doDemoViewJSON(t, eng.api.Handler(), http.MethodPost, "/v1/setup", "", "", map[string]any{
		"token": setup, "email": "admin@example.test", "password": "fresh-install-test-password",
	})
	if code != http.StatusCreated {
		t.Fatalf("setup = %d: %s", code, raw)
	}
	// Keep one-time key backup and security posture notices, but catch job
	// failures even when the scheduler ran before first-admin setup finished.
	logs.mu.Lock()
	for _, r := range logs.recs {
		if strings.Contains(r.msg, "SQLite single-node") {
			t.Logf("level=%s msg=%q %v", r.level, r.msg, r.attrs)
		}
		if r.level >= slog.LevelWarn && (strings.Contains(r.msg, "SQLite single-node") || strings.Contains(r.msg, "gitpublish") || strings.Contains(r.msg, "runtime: periodic job")) {
			t.Errorf("level=%s msg=%q %v", r.level, r.msg, r.attrs)
		}
	}
	logs.recs = nil
	logs.mu.Unlock()
	// Reset only the pump's INFO-log throttle so each real pump pass has an
	// observable completion. No work is injected and the pump is never called here.
	for pass := 1; pass <= 2; pass++ {
		eng.communicationPump.mu.Lock()
		eng.communicationPump.lastReason = ""
		eng.communicationPump.mu.Unlock()
		deadline := time.After(5 * time.Second)
		tick := time.NewTicker(5 * time.Millisecond)
		for {
			logs.mu.Lock()
			completed := 0
			for _, r := range logs.recs {
				if r.msg == "sessions-work-outbox: K3 lane verdict" {
					completed++
				}
			}
			logs.mu.Unlock()
			if completed >= pass {
				break
			}
			select {
			case <-deadline:
				tick.Stop()
				t.Fatalf("scheduled pump did not complete pass %d", pass)
			case <-tick.C:
			}
		}
		tick.Stop()
	}
	logs.mu.Lock()
	defer logs.mu.Unlock()
	t.Logf("observed two completed pump passes after setup (interval %s)", interval)
	for _, r := range logs.recs {
		if r.level >= slog.LevelWarn {
			t.Errorf("level=%s msg=%q %v", r.level, r.msg, r.attrs)
		}
	}
}

// A fresh install on a host without Git: gitpublish is on by default and runs the git on
// the engine's PATH, so the boot says once that publication is unavailable and goes on. The
// prerequisite is written down where a person installs from (INSTALL.md) and in the release notes.
func TestFreshInstallWithoutGitWarnsOnceAndStillBoots(t *testing.T) {
	for _, name := range []string{"OLIVARES_SOURCES_CONFIG", "OLIVARES_AGENT_GATEWAY_CONFIG", "OLIVARES_HOOK_PEP_CONFIG", "OLIVARES_COMMUNICATION_ACTIVATION", envSessionTokenFile, envSessionRuntimeWIF, haLabelGateEnv, haLabelPublishEnv} {
		t.Setenv(name, "")
	}
	defer func(saved func(string) (string, error)) { gitpublishLookPath = saved }(gitpublishLookPath)
	gitpublishLookPath = func(string) (string, error) { return "", errors.New(`exec: "git": executable file not found in $PATH`) }
	logs := &loopLog{}
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", Version: version, Logger: slog.New(logs), ApplyModuleProfile: true})
	if err != nil {
		t.Fatalf("a host without git did not boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if got := moduleStatus(eng, "olivares.gitpublish"); got != runtime.StatusRunning {
		t.Errorf("gitpublish without git = %s, want running (it refuses every publication)", got)
	}
	logs.mu.Lock()
	defer logs.mu.Unlock()
	var warned []loopRecord
	for _, r := range logs.recs {
		if r.level >= slog.LevelWarn && strings.Contains(r.msg, "gitpublish") {
			warned = append(warned, r)
		}
	}
	if len(warned) != 1 {
		t.Fatalf("a boot without git logged %d gitpublish warnings, want 1: %v", len(warned), warned)
	}
	if got, _ := warned[0].attrs["err"].(error); got == nil || !strings.Contains(got.Error(), "git executable") {
		t.Errorf("the warning's err = %v, want it to name the missing git executable", warned[0].attrs["err"])
	}
	for file, want := range map[string]string{
		"INSTALL.md":   "## Prerequisite: Git",
		"CHANGELOG.md": "logs one `gitpublish` warning at every boot",
	} {
		doc, err := os.ReadFile(filepath.Join("..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(doc), want) {
			t.Errorf("%s does not say that Git is a prerequisite (no %q)", file, want)
		}
	}
}
