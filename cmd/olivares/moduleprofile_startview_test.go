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

// The modules an engine started with are not the ones it runs: an administrator turns them on
// and off while it runs, and wiring decided by the start then never happens, or never stops.
// Boot keeps two views of the start, `running` and `profile`. Only the wiring that is built
// once and waits for a restart (bootBoundModules) reads the first, and only the registration
// of each module, which the live profile then takes over, reads the second. Everything else
// is bound at every start and asks the live profile at each use (liveProfile.Active).
func TestOnlyBootBoundWiringReadsTheModulesOfTheStart(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	files := token.NewFileSet()
	runningReads := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(files, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		reads, bad := startViewReads(files, file)
		runningReads += reads
		for _, use := range bad {
			t.Errorf("%s: this wiring is decided by the modules the engine started with. Bind it at every start and ask b.liveProfile.Active at each use, or add the module to bootBoundModules", use)
		}
	}
	if runningReads == 0 {
		t.Error("no file reads b.running: this test no longer looks at the start's view, so point it at what replaced it")
	}
}

// startModuleReads are the functions that may ask b.profile whether a module runs: each does
// its own part of the start, and what it starts then follows the live profile.
var startModuleReads = map[string]bool{
	"buildRuntime":           true, // registers each module as running or dormant
	"scheduleRetentionSweep": true, // the sweep of the start; its loop asks the live profile
}

// startViewReads counts the reads of b.running in file and names the uses of either view of
// the start that are not the boot-bound wiring's.
func startViewReads(files *token.FileSet, file *ast.File) (reads int, bad []string) {
	// view reports whether n is b.<name>, a view of the start held by the boot state.
	view := func(n ast.Expr, name string) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != name {
			return false
		}
		x, ok := sel.X.(*ast.Ident)
		return ok && x.Name == "b"
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		at := func(n ast.Node, what string) string {
			return files.Position(n.Pos()).String() + ": " + what + " in " + fn.Name.Name
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				// Boot takes the view once: b.running = b.set.running(b.profile).
				if len(n.Lhs) == 1 && view(n.Lhs[0], "running") {
					return false
				}
			case *ast.SelectorExpr:
				if view(n, "running") {
					bad = append(bad, at(n, "b.running"))
					return false
				}
				if view(n.X, "running") {
					reads++
					if n.Sel.Name != "eventing" && n.Sel.Name != "newWorkEventSink" {
						bad = append(bad, at(n, "b.running."+n.Sel.Name))
					}
					return false
				}
				if view(n.X, "profile") && n.Sel.Name == "Active" && !startModuleReads[fn.Name.Name] {
					bad = append(bad, at(n, "b.profile.Active"))
				}
			}
			return true
		})
	}
	return reads, bad
}

// The reader above finds each way back to the start's view, and accepts the wiring in use.
func TestStartViewReadsAreFound(t *testing.T) {
	const src = `package main
func (b *bootState) take()  { b.running = b.set.running(b.profile) }
func (b *bootState) bus()   { use(b.running.eventing, b.running.newWorkEventSink(), b.profile, b.liveProfile.Active("skills")) }
func (b *bootState) skill() { if b.running.skills != nil { bind() } }
func (b *bootState) all()   { bind(b.running) }
func (b *bootState) asks()  { if b.profile.Active("skills") { bind() } }
`
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "wiring.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	reads, bad := startViewReads(files, file)
	want := []string{"b.running.skills in skill", "b.running in all", "b.profile.Active in asks"}
	if reads != 3 || len(bad) != len(want) {
		t.Fatalf("reads = %d, uses found = %q, want 3 reads and %q", reads, bad, want)
	}
	for i := range want {
		if !strings.HasSuffix(bad[i], want[i]) {
			t.Errorf("use %d = %q, want %q", i, bad[i], want[i])
		}
	}
}
