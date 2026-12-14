// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// What a person reaches is not in Community: the Community export withholds the file that
// builds the full `olivares reach` command (newReachCmd), so the exported binary has no reach
// command. The export's own
// selection (scripts/export-public.sh --manifest) is asked, not a copy of its rules, so a
// placement row that a merge sets back to Community fails here. In the exported tree no
// shipped file may declare the command.
func TestTheCommunityExportWithholdsTheReachCommand(t *testing.T) {
	if carriesWithheldModules() {
		t.Skip("the licensed build composes the commercial overlay; what the Community export withholds is asked " +
			"in the development tree and in the exported tree")
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var holders []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "newReachCmd" {
				holders = append(holders, "cmd/olivares/"+e.Name())
			}
		}
	}
	if exportedTree() {
		if len(holders) > 0 {
			t.Fatalf("the Community export ships %v, which builds the full reach command; what a person reaches is placed above Community", holders)
		}
		return
	}
	if len(holders) == 0 {
		t.Fatal("no file of cmd/olivares declares newReachCmd: the reach command moved, update this test")
	}
	shipped := exportShips(t)
	for _, file := range holders {
		if shipped[file] {
			t.Errorf("the Community export ships %s, which builds the full reach command: .github/ci/edition-paths.tsv must place it at engineer", file)
		}
	}
	if !shipped["cmd/olivares/edition_reach_cmd.go"] {
		t.Error("the Community export does not ship cmd/olivares/edition_reach_cmd.go, the optional command registration list")
	}
}
