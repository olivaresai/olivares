// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"strings"
	"testing"
)

// Check Cobra's command tree as well as its visible help: a hidden command
// still handles requests and has its own help and completion.
func TestReachCommandExistsOnlyInBuildsThatCarryIt(t *testing.T) {
	root := newRootCmd()
	want := !exportedTree()
	for _, cmd := range root.Commands() {
		if cmd.Name() == "reach" {
			if !want || cmd.Hidden || cmd.Annotations["changes_data"] != "read" {
				t.Fatalf("unexpected reach command: exported=%v hidden=%v", !want, cmd.Hidden)
			}
			return
		}
	}
	if want {
		t.Fatal("licensed source tree is missing the reach command")
	}
	if cmd, rest, err := root.Find([]string{"reach"}); err == nil && (cmd != root || len(rest) != 1 || rest[0] != "reach") {
		t.Fatalf("Community consumed reach as a command: command=%q remaining=%v", cmd.CommandPath(), rest)
	}
	usage := root.UsageString()
	for _, line := range strings.Split(usage, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "reach" {
			t.Fatalf("Community help lists the reach command: %q", line)
		}
	}
	for _, reference := range []string{"olivares reach", "`reach`", "'reach'", "\"reach\"", "the reach command"} {
		if strings.Contains(usage, reference) {
			t.Fatalf("Community help refers to the reach command as %q", reference)
		}
	}
}
