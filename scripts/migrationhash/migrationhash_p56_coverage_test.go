// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestBuiltinShadowDetectionP56(t *testing.T) {
	if !builtinShadow(&declaration{key: "pkg/file.go#len", method: false}) {
		t.Error("expected package-level len to be detected as builtin shadow")
	}
	if !builtinShadow(&declaration{key: "pkg/file.go#min", method: false}) {
		t.Error("expected package-level min to be detected as builtin shadow")
	}
	if builtinShadow(&declaration{key: "pkg/file.go#T.len", method: true}) {
		t.Error("expected method named len not to be flagged as builtin shadow")
	}
	if builtinShadow(&declaration{key: "pkg/file.go#customHelper", method: false}) {
		t.Error("expected non-builtin identifier not to be flagged as builtin shadow")
	}
}

func TestAssignedObjectUnwrappingP56(t *testing.T) {
	obj := ast.NewObj(ast.Var, "x")
	ident := &ast.Ident{Name: "x", Obj: obj}

	cases := []ast.Expr{
		ident,
		&ast.SelectorExpr{X: ident, Sel: ast.NewIdent("Field")},
		&ast.IndexExpr{X: ident, Index: &ast.BasicLit{Kind: token.INT, Value: "0"}},
		&ast.StarExpr{X: ident},
		&ast.ParenExpr{X: ident},
		&ast.SelectorExpr{X: &ast.IndexExpr{X: &ast.StarExpr{X: ident}, Index: ast.NewIdent("i")}, Sel: ast.NewIdent("F")},
	}
	for i, expr := range cases {
		if got := assignedObject(expr); got != obj {
			t.Errorf("case %d: assignedObject = %v, want %v", i, got, obj)
		}
	}
	if got := assignedObject(&ast.BasicLit{Kind: token.INT, Value: "1"}); got != nil {
		t.Errorf("literal expr: assignedObject = %v, want nil", got)
	}
}

func TestVersionResolutionAndCycleErrorP56(t *testing.T) {
	const dir = "core/internal/store/sqlstore"
	const file = dir + "/ver.go"
	src := `package sqlstore

const (
	vDirect = 7
	vAlias  = vDirect
	vZero   = 0
	vCycleA = vCycleB
	vCycleB = vCycleA
)
`
	in := &inventory{
		sources:  map[string]string{file: src},
		fset:     token.NewFileSet(),
		packages: map[string]map[string][]*declaration{},
		files:    map[string]*sourceFile{},
	}
	if err := in.load(dir); err != nil {
		t.Fatalf("load: %v", err)
	}
	sf := in.files[file]

	v, err := in.version(sf, ast.NewIdent("vAlias"), map[string]bool{})
	if err != nil || v != 7 {
		t.Fatalf("vAlias resolved to (%d, %v), want (7, nil)", v, err)
	}
	if _, err := in.version(sf, ast.NewIdent("vZero"), map[string]bool{}); err == nil {
		t.Error("expected non-positive version vZero to fail")
	}
	if _, err := in.version(sf, ast.NewIdent("vCycleA"), map[string]bool{}); err == nil {
		t.Error("expected cyclic constant reference to fail")
	}
	if _, err := in.version(sf, ast.NewIdent("vMissing"), map[string]bool{}); err == nil {
		t.Error("expected unresolved identifier to fail")
	}
}

func TestControlHashIgnoresAppendedMigrationElementsP56(t *testing.T) {
	parseFn := func(src string) (*token.FileSet, ast.Node) {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "m.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		return fset, f.Decls[0]
	}

	src1 := `package p
func plan() []migrate.Migration {
	ms := []migrate.Migration{{Version: 1, Name: "a"}}
	return append(ms, m2())
}`
	src2 := `package p
func plan() []migrate.Migration {
	ms := []migrate.Migration{{Version: 1, Name: "a"}, {Version: 2, Name: "b"}}
	return append(ms, m2(), m3())
}`
	srcChanged := `package p
func plan() []migrate.Migration {
	ms := []migrate.Migration{{Version: 1, Name: "a"}}
	if ready {
		return append(ms, m2())
	}
	return ms
}`

	fset1, fn1 := parseFn(src1)
	fset2, fn2 := parseFn(src2)
	fset3, fn3 := parseFn(srcChanged)

	h1 := controlHash(fset1, fn1, "Migration")
	h2 := controlHash(fset2, fn2, "Migration")
	h3 := controlHash(fset3, fn3, "Migration")

	if h1 != h2 {
		t.Fatalf("appending migration elements changed controlHash: %s vs %s", h1, h2)
	}
	if h1 == h3 {
		t.Fatal("changing control flow did not change controlHash")
	}
}

func TestBlankNoneReasonsAndRunErrorsP56(t *testing.T) {
	const dir = "core/internal/store/sqlstore"
	const file = dir + "/desc.go"
	makeSrc := func(reason string) string {
		return `package sqlstore

import "github.com/olivaresai/olivares/core/model"

func noPrincipal(why string) any { return model.None(why) }

var sampleDescriptor = []any{
	model.None("` + reason + `"),
	noPrincipal("` + reason + `"),
}
`
	}
	h1, err := fingerprints(map[string]string{file: makeSrc("reader.go:10")}, nil)
	if err != nil {
		t.Fatalf("fingerprints 1: %v", err)
	}
	h2, err := fingerprints(map[string]string{file: makeSrc("reader.go:999")}, nil)
	if err != nil {
		t.Fatalf("fingerprints 2: %v", err)
	}
	if h1["core/descriptor/sampleDescriptor"] == "" || h1["core/descriptor/sampleDescriptor"] != h2["core/descriptor/sampleDescriptor"] {
		t.Fatalf("blankNoneReasons did not stabilize descriptor hash: %q vs %q", h1["core/descriptor/sampleDescriptor"], h2["core/descriptor/sampleDescriptor"])
	}

	var out bytes.Buffer
	if err := run(strings.NewReader("not-valid-json"), &out); err == nil {
		t.Error("expected run with invalid JSON to return error")
	}
	if _, err := declarationKeys(map[string]string{"bad/x.go": "package broken ("}); err == nil {
		t.Error("expected declarationKeys with invalid Go source to return error")
	}
}
