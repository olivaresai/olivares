// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"slices"
	"strings"
	"testing"
)

func init() {
	cursorNodeProbeExtraEnv = forwardTestEchoLauncherEnv
}

func forwardTestEchoLauncherEnv(env []string) []string {
	if envValue(env, "OLIVARES_TEST_ECHO_LAUNCHER") != "1" {
		return nil
	}
	var extra []string
	for _, entry := range env {
		if strings.HasPrefix(entry, "OLIVARES_TEST_") {
			extra = append(extra, entry)
		}
	}
	return extra
}

func TestBuildCursorNodeProbeEnvProductionPosture(t *testing.T) {
	prev := cursorNodeProbeExtraEnv
	t.Cleanup(func() { cursorNodeProbeExtraEnv = prev })

	t.Run("production nil hook drops OLIVARES_TEST_* variables", func(t *testing.T) {
		cursorNodeProbeExtraEnv = nil
		got := buildCursorNodeProbeEnv([]string{
			"OLIVARES_TEST_ECHO_LAUNCHER=1",
			"OLIVARES_TEST_NODE_PROBE=1",
			"OLIVARES_TEST_NODE_REJECT_FLAGS=--disable-sigusr1",
			"HOME=/tmp/test-home",
			"UNRELATED_SECRET=do-not-forward",
		})
		want := []string{"PATH=" + copilotNPMPath, "HOME=/tmp/test-home"}
		if !slices.Equal(got, want) {
			t.Fatalf("buildCursorNodeProbeEnv = %q, want %q", got, want)
		}
	})

	t.Run("test hook forwards OLIVARES_TEST_* only when echo launcher is enabled", func(t *testing.T) {
		cursorNodeProbeExtraEnv = forwardTestEchoLauncherEnv

		enabled := buildCursorNodeProbeEnv([]string{
			"OLIVARES_TEST_ECHO_LAUNCHER=1",
			"OLIVARES_TEST_NODE_PROBE=1",
			"HOME=/tmp/test-home",
			"UNRELATED=drop",
		})
		wantEnabled := []string{
			"OLIVARES_TEST_ECHO_LAUNCHER=1",
			"OLIVARES_TEST_NODE_PROBE=1",
			"PATH=" + copilotNPMPath,
			"HOME=/tmp/test-home",
		}
		if !slices.Equal(enabled, wantEnabled) {
			t.Fatalf("enabled env = %q, want %q", enabled, wantEnabled)
		}

		disabled := buildCursorNodeProbeEnv([]string{
			"OLIVARES_TEST_ECHO_LAUNCHER=0",
			"OLIVARES_TEST_NODE_PROBE=1",
			"HOME=/tmp/bad\nhome",
		})
		wantDisabled := []string{"PATH=" + copilotNPMPath}
		if !slices.Equal(disabled, wantDisabled) {
			t.Fatalf("disabled env = %q, want %q", disabled, wantDisabled)
		}
	})
}
