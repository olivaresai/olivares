// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strings"
	"testing"
)

// CENSUS. A handler that writes its own refusal (badRequest, forbidden and their siblings)
// bypasses writeError, so the message it passes is what the client reads. That message must
// be one the code chose: a fixed sentence, a fixed sentinel's text, or the public text of an
// error that is public by construction (refusalText, sentinelText). It must never be an
// error's text, which carries whatever failed under it.
//
// The census reads every non-test file of this package and every call of a refusal writer,
// and fails on a message argument that calls Error() on anything but a package sentinel
// declared from a literal, or that formats an error into the text.
func TestDirectRefusalsSendAChosenMessage(t *testing.T) {
	// The writer and the index of its message argument.
	writers := map[string]int{
		"badRequest":            2,
		"forbidden":             2,
		"writeAPIError":         3,
		"writeGitHostDiffError": 4,
		"writeOAuthError":       3,
		"ErrorBody":             1,
		"status.Error":          1,
		"status.Errorf":         1,
		"http.Error":            1,
	}
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, f)
	}
	fixed := fixedSentinels(files)
	calls := 0
	var findings []string
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := refusalWriterName(call.Fun)
			at, ok := writers[name]
			if !ok || len(call.Args) <= at {
				return true
			}
			calls++
			args := call.Args[at : at+1]
			if name == "status.Errorf" {
				args = call.Args[at:]
			}
			for _, arg := range args {
				if why := errorTextIn(arg, fixed); why != "" {
					findings = append(findings, fset.Position(call.Pos()).String()+": "+name+" sends "+why)
				}
			}
			return true
		})
	}
	if calls < 100 {
		t.Fatalf("found %d refusal writer calls: the census read the wrong thing", calls)
	}
	sort.Strings(findings)
	for _, finding := range findings {
		t.Error(finding)
	}
}

// refusalWriterName is the name a census entry uses for a call's function: a method's or a
// function's name, or pkg.Func for status and http.
func refusalWriterName(fun ast.Expr) string {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		if x, ok := f.X.(*ast.Ident); ok && (x.Name == "status" || x.Name == "http") {
			return x.Name + "." + f.Sel.Name
		}
		return f.Sel.Name
	}
	return ""
}

// fixedSentinels is every package-level variable declared from a literal sentence:
// errors.New("…") or publicError("…"). Its Error() is that sentence.
func fixedSentinels(files []*ast.File) map[string]bool {
	fixed := map[string]bool{}
	for _, f := range files {
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					call, ok := vs.Values[i].(*ast.CallExpr)
					if !ok || len(call.Args) != 1 {
						continue
					}
					if _, lit := call.Args[0].(*ast.BasicLit); !lit {
						continue
					}
					switch fn := call.Fun.(type) {
					case *ast.SelectorExpr:
						if x, ok := fn.X.(*ast.Ident); ok && x.Name == "errors" && fn.Sel.Name == "New" {
							fixed[name.Name] = true
						}
					case *ast.Ident:
						if fn.Name == "publicError" {
							fixed[name.Name] = true
						}
					}
				}
			}
		}
	}
	return fixed
}

// errorTextIn says how expr puts an error's text into a message, or "" when it does not.
func errorTextIn(expr ast.Expr, fixed map[string]bool) string {
	why := ""
	ast.Inspect(expr, func(n ast.Node) bool {
		if why != "" {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if sel.Sel.Name == "Error" && len(call.Args) == 0 {
				if x, ok := sel.X.(*ast.Ident); ok && fixed[x.Name] {
					return false // a sentinel declared from a literal sentence
				}
				why = "the text of an error (" + refusalExprName(sel.X) + ".Error())"
				return false
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "fmt" && (sel.Sel.Name == "Sprintf" || sel.Sel.Name == "Errorf" || sel.Sel.Name == "Sprint") {
				for _, arg := range call.Args {
					if id, ok := arg.(*ast.Ident); ok && strings.Contains(strings.ToLower(id.Name), "err") {
						why = "an error formatted into the text (" + id.Name + ")"
						return false
					}
				}
			}
		}
		return true
	})
	return why
}

func refusalExprName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return refusalExprName(v.X) + "." + v.Sel.Name
	case *ast.CallExpr:
		return refusalExprName(v.Fun) + "(…)"
	}
	return "…"
}
