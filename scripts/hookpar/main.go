// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// hookpar — a test that assigns to a PACKAGE VARIABLE inside a parallel scope
// cannot trust its own assertion: another test of the same package may have written
// that variable, and someone else's number looks exactly like your own.
//
// Replaces scripts/check-test-hook-parallelism.sh, which did the same with awk. The shell
// was not badly written: it was in the wrong layer, and that was shown by measuring. Three correct
// fixes in a row —line comment, /* */ block, multiline raw string— closed three
// cases and none closed the CLASS, because all three were of the same kind: rebuilding Go's
// lexical grammar by hand. Here nothing is rebuilt.
//
// The two approximations that disappear, and they are the ones that matter:
//
//	PARALLEL SCOPE. The shell used INDENTATION as a proxy: it kept the minimum indentation at
//	which it had seen a t.Parallel() and flagged assignments at an indentation >=. It works with
//	tabs and one brace per line, and fails as soon as someone writes in another style.
//	Here the scope is the real lexical nesting of the AST.
//
//	PACKAGE VARIABLE. The shell collected those declared with `:=` in the function and subtracted.
//	That confuses a local declared in an inner block, a parameter and a named return.
//	Here membership comes from the package's real declarations, and `=` versus `:=` is
//	a token, not a regular expression.
//
// CENSUS-SUBJECT: internal — its subject is the `.go` files of the tree. A tree without Go passes,
// and that is correct; what it CANNOT do is pass without having been able to read them: that is the third
// answer (COULD NOT CHECK, exit 2), never a green.
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type finding struct {
	file    string
	line    int
	varname string
	test    string
	reason  string
}

func main() {
	root := flag.String("raiz", ".", "root of the tree to inspect")
	flag.Parse()

	packages, err := listPackages(*root)
	if err != nil {
		// Third answer: could not check. NEVER a green.
		fmt.Fprintf(os.Stderr, "hookpar: ⛔ COULD NOT LOOK: %v\n", err)
		os.Exit(2)
	}
	if len(packages) == 0 {
		fmt.Println("hookpar: clean — the tree has no Go test files.")
		return
	}

	var all []finding
	nFiles := 0
	for _, dir := range packages {
		hs, n, err := reviewPackage(dir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "hookpar: ⛔ COULD NOT LOOK %s: %v\n", dir, err)
			os.Exit(2)
		}
		nFiles += n
		all = append(all, hs...)
	}

	sort.Slice(all, func(i, j int) bool {
		if all[i].file != all[j].file {
			return all[i].file < all[j].file
		}
		return all[i].line < all[j].line
	})

	if len(all) == 0 {
		fmt.Printf("hookpar: CLEAN — %d package(s), %d test file(s), 0 findings.\n",
			len(packages), nFiles)
		return
	}
	for _, h := range all {
		fmt.Fprintf(os.Stderr, "hookpar: ⛔ %s:%d — %s assigns package variable `%s` %s\n",
			h.file, h.line, h.test, h.varname, h.reason)
	}
	fmt.Fprintf(os.Stderr, "hookpar: %d finding(s) in %d package(s), %d test file(s).\n",
		len(all), len(packages), nFiles)
	os.Exit(1)
}

// listPackages returns the directories that contain any *_test.go.
func listPackages(root string) ([]string, error) {
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "testdata", "dist":
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			seen[filepath.Dir(p)] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	dirs := make([]string, 0, len(seen))
	for d := range seen {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	return dirs, nil
}

// reviewPackage parses ALL the .go files of the directory to know which names are package variables
// —that cannot be deduced from a single file— and then walks only the _test.go files.
func reviewPackage(dir string) ([]finding, int, error) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		files = append(files, filepath.Join(dir, e.Name()))
	}

	pkgVars := map[string]bool{}
	parsed := map[string]*ast.File{}
	for _, f := range files {
		a, err := parser.ParseFile(fset, f, nil, parser.SkipObjectResolution)
		if err != nil {
			// A file that does not parse is «could not check» for the WHOLE package: without it
			// I do not know which names belong to the package, so a green here would be invented.
			return nil, 0, fmt.Errorf("%s could not be parsed: %w", f, err)
		}
		parsed[f] = a
		for _, d := range a.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				continue
			}
			for _, s := range gd.Specs {
				vs, ok := s.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, n := range vs.Names {
					if n.Name != "_" {
						pkgVars[n.Name] = true
					}
				}
			}
		}
	}

	var hs []finding
	nTest := 0
	for f, a := range parsed {
		if !strings.HasSuffix(f, "_test.go") {
			continue
		}
		nTest++
		hs = append(hs, reviewFile(fset, f, a, pkgVars)...)
	}
	return hs, nTest, nil
}

// isParallel recognizes `x.Parallel()` — the receiver is checked by name because in a test it
// is ALWAYS the scope's *testing.T, and checking it with go/types would mean dragging in the
// whole dependency graph without changing a single verdict.
func isParallel(n ast.Node) bool {
	c, ok := n.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Parallel" || len(c.Args) != 0 {
		return false
	}
	_, ok = sel.X.(*ast.Ident)
	return ok
}

// bodyCallsParallel says whether THIS body calls t.Parallel() at its own level, without entering
// nested function literals: the t.Parallel() of a subtest marks the SUBTEST, not the parent.
func bodyCallsParallel(b *ast.BlockStmt) bool {
	if b == nil {
		return false
	}
	found := false
	var walk func(ast.Node) bool
	walk = func(n ast.Node) bool {
		if found {
			return false
		}
		if _, ok := n.(*ast.FuncLit); ok {
			return false // do not descend: another scope
		}
		if isParallel(n) {
			found = true
			return false
		}
		return true
	}
	ast.Inspect(b, walk)
	return found
}

// localsOf collects every name declared INSIDE the function: `:=`, body `var`, parameters,
// named returns, `range` variables and `type switch` bindings.
//
// ⛔ Why it is needed and why looking at the token of EACH assignment is not enough: a local declared with
// `:=` can be reassigned later with a bare `=`, and that `=` is syntactically identical to the one that
// overwrites the global. This hole was uncovered by the battery inherited from the previous gate
// (`TestParallelShadowsTheName`), which covered the case and my first battery did NOT — mine only had
// the `:=`, without the later reassignment. A battery of one's own weaker than the one it replaces is
// exactly the defect that a replacement must rule out before replacing anything.
//
// It is deliberately FLAT (it does not model blocks): if a name is declared at any point of the
// function, it is excluded throughout it. That can miss a pathological case —declaring a local `x`
// in an inner block and overwriting the global `x` outside it— and NEVER produces a false positive,
// which is the expensive error: a gate that shouts about correct work gets disabled.
func localsOf(fd *ast.FuncDecl) map[string]bool {
	loc := map[string]bool{}
	note := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok && id.Name != "_" {
			loc[id.Name] = true
		}
	}
	if fd.Type.Params != nil {
		for _, f := range fd.Type.Params.List {
			for _, n := range f.Names {
				note(n)
			}
		}
	}
	if fd.Type.Results != nil {
		for _, f := range fd.Type.Results.List {
			for _, n := range f.Names {
				note(n)
			}
		}
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.AssignStmt:
			if v.Tok == token.DEFINE {
				for _, l := range v.Lhs {
					note(l)
				}
			}
		case *ast.GenDecl:
			if v.Tok == token.VAR || v.Tok == token.CONST {
				for _, sp := range v.Specs {
					if vs, ok := sp.(*ast.ValueSpec); ok {
						for _, nm := range vs.Names {
							note(nm)
						}
					}
				}
			}
		case *ast.RangeStmt:
			note(v.Key)
			note(v.Value)
		case *ast.TypeSwitchStmt:
			if a, ok := v.Assign.(*ast.AssignStmt); ok {
				for _, l := range a.Lhs {
					note(l)
				}
			}
		case *ast.FuncLit:
			if v.Type.Params != nil {
				for _, f := range v.Type.Params.List {
					for _, nm := range f.Names {
						note(nm)
					}
				}
			}
		}
		return true
	})
	return loc
}

// reviewFile walks the `func TestXxx` and flags the assignments to package variables
// that fall INSIDE a parallel scope.
//
// The three cases that the previous gate documented, and which here come from nesting and not from
// indentation:
//
//	parallel parent + assignment at any later point ....... FINDING
//	assignment INSIDE a subtest that calls t.Parallel() .... FINDING
//	serial assignment + UNRELATED parallel subtest ......... clean
func reviewFile(fset *token.FileSet, path string, a *ast.File, pkgVars map[string]bool) []finding {
	var hs []finding
	for _, d := range a.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil || fd.Recv != nil {
			continue
		}
		if !strings.HasPrefix(fd.Name.Name, "Test") {
			continue
		}
		parentParallel := bodyCallsParallel(fd.Body)
		locals := localsOf(fd)
		hs = append(hs, traverse(fset, path, fd.Name.Name, fd.Body, pkgVars, locals, parentParallel)...)
	}
	return hs
}

// traverse walks a body knowing whether it is ALREADY in a parallel scope, and descends into
// function literals, marking each one according to whether it calls Parallel at its own level.
func traverse(fset *token.FileSet, path, test string, b *ast.BlockStmt, pkgVars, locals map[string]bool, parallel bool) []finding {
	var hs []finding
	var walk func(n ast.Node) bool
	walk = func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.FuncLit:
			// A literal inherits the parent's scope and may also make itself parallel.
			// Note: inheriting is correct — a goroutine inside a parallel test keeps
			// writing the same package variable.
			hs = append(hs, traverse(fset, path, test, v.Body, pkgVars, locals, parallel || bodyCallsParallel(v.Body))...)
			return false
		case *ast.AssignStmt:
			if !parallel {
				return true
			}
			// `:=` declares a LOCAL: it is never the package variable, by token and not by
			// heuristic. Only `=` (and the compound ones: `+=` also writes) can overwrite it.
			if v.Tok == token.DEFINE {
				return true
			}
			for _, l := range v.Lhs {
				id, ok := l.(*ast.Ident)
				if !ok || !pkgVars[id.Name] || locals[id.Name] {
					continue
				}
				hs = append(hs, finding{
					file:    path,
					line:    fset.Position(id.Pos()).Line,
					varname: id.Name,
					test:    test,
					reason:  "inside a parallel scope: another test in the package can overwrite it, causing the assertion to inspect unrelated data",
				})
			}
		}
		return true
	}
	ast.Inspect(b, walk)
	return hs
}
