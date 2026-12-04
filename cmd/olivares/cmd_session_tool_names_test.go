// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// TestSessionCommandsNameEveryToolOfTheTable: `session start --tool` and `session race
// --tools` accept every tool of the one tool table (driverConfigHome reads it), so their
// help and their usage errors name every one of them, a registry agent included.
func TestSessionCommandsNameEveryToolOfTheTable(t *testing.T) {
	keys := driverfacts.SessionKeys()
	if len(keys) < 2 {
		t.Fatalf("the tool table has %d session tools", len(keys))
	}
	_, unknown := (&agentClientConfig{}).toolProfile(context.Background(), io.Discard, "no-such-tool", "")
	if unknown == nil {
		t.Fatal("an unknown tool was accepted")
	}
	race, raceErr := runCLI(t, "session", "race", "--tools", "claude,no-such-tool", "--prompt", "-")
	if raceErr == nil {
		t.Fatalf("race accepted an unknown tool:\n%s", race)
	}
	texts := map[string]string{
		"session start --tool help": newSessionStartCmd().Flags().Lookup("tool").Usage,
		"unknown tool error":        unknown.Error(),
		"race --tools error":        raceErr.Error(),
	}
	for where, text := range texts {
		for _, key := range keys {
			if !strings.Contains(text, key) {
				t.Errorf("%s does not name %q: %q", where, key, text)
			}
		}
	}
}
