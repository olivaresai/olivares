// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsParallelAndBodyCallsParallelP55(t *testing.T) {
	t.Parallel()

	parseExpr := func(src string) ast.Expr {
		t.Helper()
		e, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatalf("ParseExpr(%q): %v", src, err)
		}
		return e
	}

	if !isParallel(parseExpr("t.Parallel()")) {
		t.Error("expected t.Parallel() to match isParallel")
	}
	if !isParallel(parseExpr("sub.Parallel()")) {
		t.Error("expected sub.Parallel() to match isParallel")
	}
	if isParallel(parseExpr("t.Parallel(1)")) {
		t.Error("t.Parallel(1) with args should not match")
	}
	if isParallel(parseExpr("t.Helper()")) {
		t.Error("t.Helper() should not match")
	}
	if isParallel(parseExpr("getT().Parallel()")) {
		t.Error("non-ident receiver should not match")
	}

	if bodyCallsParallel(nil) {
		t.Error("nil block should not call parallel")
	}

	fset := token.NewFileSet()
	src := `package p
func subtestOnly(t any) {
	_ = func() {
		t.Parallel()
	}
}
func directInIf(t any) {
	if true {
		t.Parallel()
	}
}
`
	f, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if bodyCallsParallel(f.Decls[0].(*ast.FuncDecl).Body) {
		t.Error("nested FuncLit t.Parallel() must not mark parent body parallel")
	}
	if !bodyCallsParallel(f.Decls[1].(*ast.FuncDecl).Body) {
		t.Error("if-nested t.Parallel() must mark parent body parallel")
	}
}

func TestLocalsOfAllDeclarationFormsP55(t *testing.T) {
	t.Parallel()

	src := `package p
func sample(paramA int, _ int) (namedRet string) {
	shortDef := 1
	var bodyVar int
	const bodyConst = 2
	for rk, rv := range []int{1} {
		_, _ = rk, rv
	}
	var iface any
	switch sw := iface.(type) {
	case int:
		_ = sw
	}
	fn := func(litParam string) { _ = litParam }
	_, _, _, _ = shortDef, bodyVar, bodyConst, fn
	return ""
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "loc.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	locs := localsOf(f.Decls[0].(*ast.FuncDecl))
	for _, want := range []string{"paramA", "namedRet", "shortDef", "bodyVar", "bodyConst", "rk", "rv", "sw", "litParam", "iface", "fn"} {
		if !locs[want] {
			t.Errorf("localsOf missing %q", want)
		}
	}
	if locs["_"] {
		t.Error("localsOf must not include blank identifier _")
	}
}

func TestReviewFileNonTestAndReceiverIgnoredP55(t *testing.T) {
	t.Parallel()

	src := `package p

type S struct{}

func helper(t any) {
	t.Parallel()
	pkgVar = "ignored because not Test*"
}

func (S) TestMethod(t any) {
	t.Parallel()
	pkgVar = "ignored because receiver"
}

func TestReal(t any) {
	t.Parallel()
	pkgVar = "flagged"
	otherVar += 1
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "a_test.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	pkgVars := map[string]bool{"pkgVar": true, "otherVar": true}
	hs := reviewFile(fset, "a_test.go", f, pkgVars)
	if len(hs) != 2 {
		t.Fatalf("expected 2 findings, got %+v", hs)
	}
	if hs[0].test != "TestReal" || hs[0].varname != "pkgVar" || hs[1].varname != "otherVar" {
		t.Errorf("unexpected findings: %+v", hs)
	}
	if hs[0].line <= 0 || hs[1].line <= hs[0].line {
		t.Errorf("unexpected line numbers: %+v", hs)
	}
}

func TestListPackagesSkipsIgnoredDirsP55(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, rel := range []string{
		".git/g_test.go",
		"node_modules/n_test.go",
		"vendor/v_test.go",
		"testdata/t_test.go",
		"dist/d_test.go",
		"pkgB/b_test.go",
		"pkgA/a_test.go",
		"pkgNoTests/main.go",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	dirs, err := listPackages(root)
	if err != nil {
		t.Fatalf("listPackages: %v", err)
	}
	wantA := filepath.Join(root, "pkgA")
	wantB := filepath.Join(root, "pkgB")
	if len(dirs) != 2 || dirs[0] != wantA || dirs[1] != wantB {
		t.Fatalf("listPackages = %v, want [%s %s]", dirs, wantA, wantB)
	}

	emptyDirs, err := listPackages(t.TempDir())
	if err != nil || len(emptyDirs) != 0 {
		t.Fatalf("empty listPackages = %v, %v", emptyDirs, err)
	}
}

func TestReviewPackageMultiFileAndVarDeclP55(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	files := map[string]string{
		"vars1.go": `package p
var (
	groupedA string
	_        int
)
`,
		"vars2.go": `package p
var singleB int
`,
		"check_test.go": `package p
import "testing"
func TestGrouped(t *testing.T) {
	t.Parallel()
	groupedA = "x"
	singleB = 2
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	hs, n, err := reviewPackage(dir)
	if err != nil {
		t.Fatalf("reviewPackage: %v", err)
	}
	if n != 1 || names(hs) != "groupedA,singleB" {
		t.Fatalf("n=%d names=%q, want 1 and groupedA,singleB", n, names(hs))
	}

	if _, _, err := reviewPackage(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("expected error for missing directory")
	}

	brokenDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(brokenDir, "broken.go"), []byte("package p\nvar ( broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reviewPackage(brokenDir); err == nil || !strings.Contains(err.Error(), "could not be parsed") {
		t.Errorf("expected parse error for broken non-test file, got %v", err)
	}
}
