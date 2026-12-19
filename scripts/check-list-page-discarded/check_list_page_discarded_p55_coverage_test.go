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
	"testing"
)

func TestIsQueryLitAndLiteralHasLimitP55(t *testing.T) {
	t.Parallel()

	parseLit := func(expr string) *ast.CompositeLit {
		t.Helper()
		e, err := parser.ParseExpr(expr)
		if err != nil {
			t.Fatalf("ParseExpr(%q): %v", expr, err)
		}
		cl, ok := e.(*ast.CompositeLit)
		if !ok {
			t.Fatalf("expected CompositeLit for %q", expr)
		}
		return cl
	}

	if !isQueryLit(parseLit("model.Query{}")) {
		t.Error("expected model.Query{} to match isQueryLit")
	}
	if !isQueryLit(parseLit("Query{}")) {
		t.Error("expected unqualified Query{} to match isQueryLit")
	}
	if isQueryLit(parseLit("other.Query{}")) {
		t.Error("other.Query{} should not match isQueryLit")
	}
	if isQueryLit(parseLit("model.Other{}")) {
		t.Error("model.Other{} should not match isQueryLit")
	}
	if isQueryLit(parseLit("[]int{}")) {
		t.Error("[]int{} should not match isQueryLit")
	}

	if !literalHasLimit(parseLit("model.Query{Limit: 10}")) {
		t.Error("expected literalHasLimit true")
	}
	if literalHasLimit(parseLit("model.Query{Offset: 5}")) {
		t.Error("expected literalHasLimit false")
	}
	if literalHasLimit(parseLit("model.Query{}")) {
		t.Error("expected empty literalHasLimit false")
	}

	if !isBlank(&ast.Ident{Name: "_"}) {
		t.Error("expected _ to be blank")
	}
	if isBlank(&ast.Ident{Name: "page"}) {
		t.Error("expected page not to be blank")
	}
}

func TestQueryFactsAndLimitStateP55(t *testing.T) {
	t.Parallel()

	src := `package p

func f(ctx, repo, outer any) {
	qLit := model.Query{Limit: 25}
	qMut := model.Query{}
	qMut.Limit = 50
	qBare := model.Query{}
	qHelper := buildQuery()
	_, _, _, _ = qLit, qMut, qBare, qHelper
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "f.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	body := f.Decls[0].(*ast.FuncDecl).Body
	limited, assigned := queryFacts(body)

	cases := []struct {
		expr string
		want limitVerdict
	}{
		{"model.Query{Limit: 1}", limitPresent},
		{"model.Query{}", limitAbsent},
		{"other.Opts{}", limitUndecided},
		{"qLit", limitPresent},
		{"qMut", limitPresent},
		{"qBare", limitAbsent},
		{"qHelper", limitUndecided},
		{"outer", limitUndecided},
		{"buildQuery()", limitUndecided},
	}
	for _, tc := range cases {
		e, err := parser.ParseExpr(tc.expr)
		if err != nil {
			t.Fatalf("ParseExpr(%q): %v", tc.expr, err)
		}
		got, _ := limitState(e, limited, assigned)
		if got != tc.want {
			t.Errorf("limitState(%q) = %v, want %v", tc.expr, got, tc.want)
		}
	}
}

func TestScanSkipsSpecialDirsAndTestsP55(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	badCall := `package p

func f(ctx, repo any) {
	recs, _, err := repo.List(ctx, model.Query{})
	_, _ = recs, err
}
`
	for _, rel := range []string{
		"vendor/v.go",
		"node_modules/n.go",
		"testdata/t.go",
		".hidden/h.go",
		"pkg/a_test.go",
	} {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(badCall), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	found, c, err := scan(root)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(found) != 0 || c.Calls != 0 {
		t.Fatalf("expected skipped dirs/tests to yield 0 findings and 0 calls, got %d findings, %d calls", len(found), c.Calls)
	}

	// An unparseable .go file must fail scan.
	if err := os.WriteFile(filepath.Join(root, "broken.go"), []byte("package p\nfunc broken( {\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := scan(root); err == nil {
		t.Fatal("expected parse error from broken.go")
	}
}

func TestScanSortingAndUndecidedBreakdownP55(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	fileB := `package p

func b(ctx, repo, outer any) {
	r1, _, e1 := repo.List(ctx, model.Query{})
	r2, _, e2 := repo.List(ctx, outer)
	r3, _, e3 := repo.List(ctx, makeQ())
	_, _, _, _, _, _ = r1, e1, r2, e2, r3, e3
}
`
	fileA := `package p

func a(ctx, repo any) {
	r1, _, e1 := repo.List(ctx, model.Query{})
	r2, _, e2 := repo.List(ctx, model.Query{})
	_, _, _, _ = r1, e1, r2, e2
}
`
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte(fileB), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(fileA), 0o644); err != nil {
		t.Fatal(err)
	}

	found, c, err := scan(root)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if c.Calls != 5 || c.Discard != 5 || c.NoLimit != 3 || c.Undecided != 2 {
		t.Fatalf("unexpected counts: %+v", c)
	}
	if len(found) != 3 {
		t.Fatalf("len(found) = %d, want 3", len(found))
	}
	if found[0].File != "a.go" || found[1].File != "a.go" || found[2].File != "b.go" {
		t.Errorf("findings not sorted by file: %+v", found)
	}
	if found[0].Line >= found[1].Line {
		t.Errorf("findings in a.go not sorted by line: %+v", found)
	}
	if len(c.UndecidedBy) != 2 {
		t.Errorf("expected 2 undecided reasons, got %+v", c.UndecidedBy)
	}
}

func TestRunSelfTestP55(t *testing.T) {
	t.Parallel()

	if err := runSelfTest(); err != nil {
		t.Fatalf("runSelfTest: %v", err)
	}

	// Non-List calls and 1-argument List calls must be ignored.
	fset := token.NewFileSet()
	src := `package p

func ignored(ctx, repo any) {
	a, _, e1 := repo.Get(ctx, model.Query{})
	b, _, e2 := repo.List(ctx)
	_, _, _, _ = a, e1, b, e2
}
`
	f, err := parser.ParseFile(fset, "ignored.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var out []finding
	var c counts
	inspectFile(fset, f, "ignored.go", &out, &c)
	if c.Calls != 0 || len(out) != 0 {
		t.Fatalf("expected 0 calls and 0 findings, got calls=%d findings=%d", c.Calls, len(out))
	}
}
