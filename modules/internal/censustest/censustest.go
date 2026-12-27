// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package censustest reads a module's mounted mutations, its tests and its
// removal call sites, so that a module's legal-hold census fails when a new
// route or a new removal appears without a classification.
package censustest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

// MutatingRoutes returns "METHOD /pattern" for every POST, PUT, PATCH and
// DELETE the module publishes, with the /v1/m/<prefix> stem removed.
func MutatingRoutes(t *testing.T, module api.Module, stem string) map[string]bool {
	t.Helper()
	routes := map[string]bool{}
	doc := api.ModuleOpenAPIDocument([]api.Module{module})
	paths, _ := doc["paths"].(map[string]any)
	for path, item := range paths {
		pattern, ok := strings.CutPrefix(path, stem)
		if !ok {
			continue
		}
		ops, _ := item.(map[string]any)
		for method := range ops {
			switch m := strings.ToUpper(method); m {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				routes[m+" "+pattern] = true
			}
		}
	}
	return routes
}

// TestFuncs returns the Test functions of the package in the current directory.
func TestFuncs(t *testing.T) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for _, file := range parseDir(t, true) {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") {
				names[fn.Name.Name] = true
			}
		}
	}
	return names
}

// CallSites returns "function call" for every call of one of the named
// methods or functions in the non-test source of the package in the current
// directory, for example "handleSummarize Update". The receiver is not part of
// the key: a method name is the unit a person classifies.
func CallSites(t *testing.T, calls ...string) map[string]bool {
	t.Helper()
	sites := map[string]bool{}
	for site := range CallCounts(t, calls...) {
		sites[site] = true
	}
	return sites
}

// CallCounts returns the keys of CallSites, each with the number of calls it stands for.
func CallCounts(t *testing.T, calls ...string) map[string]int {
	t.Helper()
	want := map[string]bool{}
	for _, c := range calls {
		want[c] = true
	}
	counts := map[string]int{}
	for _, file := range parseDir(t, false) {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := ""
				switch f := call.Fun.(type) {
				case *ast.SelectorExpr:
					name = f.Sel.Name
				case *ast.Ident:
					name = f.Name
				}
				if want[name] {
					counts[fn.Name.Name+" "+name]++
				}
				return true
			})
		}
	}
	return counts
}

// Diff returns the sorted keys of a that are not in b.
func Diff(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func parseDir(t *testing.T, tests bool) []*ast.File {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") != tests {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}
