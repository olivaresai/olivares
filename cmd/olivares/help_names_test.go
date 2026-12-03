// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// TestHelpNamesTheToolsAndTheEditionsOfThisRelease holds the help to the names a person reads
// everywhere else in the product: Google's tool is Antigravity, Cursor CLI is one of
// the official tools, a refusal or a build is described with Olivares AI Engineer as well as
// Olivares AI Business (exit code 9 answers both), and no group of shipped commands is headed
// «Beta». The commands over module routes keep the one stability marker the API stability
// contract gives them: their options may still change.
func TestHelpNamesTheToolsAndTheEditionsOfThisRelease(t *testing.T) {
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--help"})
	if _, err := root.ExecuteC(); err != nil {
		t.Fatalf("--help: %v", err)
	}
	help := out.String()

	t.Run("the root help names the official tools", func(t *testing.T) {
		for _, name := range []string{"Claude Code", "Codex", "Antigravity", "Grok Build", "OpenCode", "Cursor CLI"} {
			if !strings.Contains(strings.ReplaceAll(root.Long, "\n", " "), name) {
				t.Errorf("the root help does not name %s:\n%s", name, root.Long)
			}
		}
		if strings.Contains(root.Long, "Gemini CLI") {
			t.Errorf("the root help names Gemini CLI, not Antigravity, as Google's tool:\n%s", root.Long)
		}
	})

	t.Run("no group of shipped commands is headed Beta", func(t *testing.T) {
		for _, g := range root.Groups() {
			if strings.Contains(strings.ToLower(g.Title), "beta") {
				t.Errorf("help group %q is headed %q", g.ID, g.Title)
			}
		}
		if strings.Contains(help, "Beta") {
			t.Errorf("the root help says Beta:\n%s", help)
		}
		if !strings.Contains(help, "Modules (their options may still change):") {
			t.Errorf("the module commands lost their stability marker:\n%s", help)
		}
	})

	t.Run("publishing is listed with the stable commands", func(t *testing.T) {
		// CHANGELOG and reference/api-stability: /v1/m/gitpublish is stable.
		if got := commandGroups["gitpublish"]; got != "manage" {
			t.Errorf("gitpublish is in group %q, not manage", got)
		}
	})

	t.Run("exit code 9 and version name Engineer and Business", func(t *testing.T) {
		exitCodes := strings.ReplaceAll(newExitCodesTopic().Long, "\n     ", " ")
		if !strings.Contains(exitCodes, "9  a feature of Olivares AI Engineer or Olivares AI Business") {
			t.Errorf("exit code 9 does not name both paid editions:\n%s", exitCodes)
		}
		version := strings.ReplaceAll(newVersionCmd().Long, "\n", " ")
		for _, name := range []string{"Olivares AI Engineer", "Olivares AI Business"} {
			if !strings.Contains(version, name) {
				t.Errorf("version help does not name %s:\n%s", name, version)
			}
		}
	})

	t.Run("session start names the tools in the order it tries them", func(t *testing.T) {
		start, _, err := root.Find([]string{"session", "start"})
		if err != nil {
			t.Fatalf("session start: %v", err)
		}
		long := strings.ReplaceAll(start.Long, "\n", " ")
		var names []string
		for _, key := range driverfacts.SessionKeys() {
			facts, _ := driverfacts.Lookup(key)
			names = append(names, facts.Name)
		}
		if want := "order: " + strings.Join(names, ", ") + ","; !strings.Contains(long, want) {
			t.Errorf("session start help does not list the tools in the order it tries them (%s):\n%s", want, start.Long)
		}
	})
}
