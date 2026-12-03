// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"sort"
	"testing"
)

// ⛔ A KEY OF `commandGroups` IS A CLAIM ABOUT A COMMAND THAT EXISTS, and until today one
// was false: `"enterprise": "release"`. There is no command called `enterprise` — `enterprise`
// is a FLAG of `upgrade` (`cmd_upgrade.go:119`). The assignment is done with
// `commandGroups[c.Name()]` over the REAL commands, so the entry never matched: it
// broke nothing, and that is why it sat there unseen.
//
// The damage is not the `GroupID` that does not get assigned: it is that the map reads as a census. Counted,
// it gives 38 «commands» when 37 exist, and that is the third different denominator this repo has
// for «how many commands does the CLI have» — next to the 24 registered at the root and the 143
// cobra verbs of the full tree. A public number cannot come out of a map that can
// lie silently.
//
// This test walks the REAL TREE, not the file: a regular expression over `Use:` also counts
// subcommands and does not distinguish a registered command from one declared and never added.
//
// THE MUTATION: add an invented key to the map. The test goes red.
func TestCadaGrupoDeAyudaNombraUnComandoQueExiste(t *testing.T) {
	t.Parallel()

	root := newRootCmd()
	reales := map[string]bool{}
	for _, c := range root.Commands() {
		reales[c.Name()] = true
	}
	if len(reales) < 5 {
		t.Fatalf("the command tree gave %d entries: the probe measures nothing and nothing is approved", len(reales))
	}

	var huerfanas []string
	for nombre := range commandGroups {
		if !reales[nombre] {
			huerfanas = append(huerfanas, nombre)
		}
	}
	sort.Strings(huerfanas)
	if len(huerfanas) > 0 {
		t.Fatalf("commandGroups names %d command(s) that do not exist at the root: %v — "+
			"the entry assigns no group and also inflates the CLI's command census",
			len(huerfanas), huerfanas)
	}
}
