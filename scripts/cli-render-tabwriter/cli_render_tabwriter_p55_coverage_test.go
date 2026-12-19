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

func TestImportHelpersAndReturnsTabwriterP55(t *testing.T) {
	t.Parallel()

	src := `package p

import (
	"io"
	tw "text/tabwriter"
	_ "text/tabwriter"
)

func f1(w io.Writer) *tw.Writer { return nil }
func f2(w io.Writer) tw.Writer  { return tw.Writer{} }
func f3(w io.Writer)            {}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	tw := tabwriterNames(f)
	if !tw["tw"] || tw["_"] || len(tw) != 1 {
		t.Fatalf("tabwriterNames = %v, want {tw:true}", tw)
	}

	want := map[string]bool{"f1": true, "f2": false, "f3": false}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if got := returnsTabwriter(fn.Type, tw); got != want[fn.Name.Name] {
			t.Errorf("returnsTabwriter(%s) = %v, want %v", fn.Name.Name, got, want[fn.Name.Name])
		}
	}

	dotSrc := `package p
import . "text/tabwriter"
func dotFactory() *Writer { return nil }
`
	df, err := parser.ParseFile(fset, "dot.go", dotSrc, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse dot: %v", err)
	}
	dtw := tabwriterNames(df)
	if !dtw["."] {
		t.Fatalf("expected dot import in tabwriterNames: %v", dtw)
	}
	if !returnsTabwriter(df.Decls[1].(*ast.FuncDecl).Type, dtw) {
		t.Error("expected dotFactory to return tabwriter")
	}

	keys := sortedSet(map[string]bool{"b": true, "a": true, "c": true})
	if strings.Join(keys, ",") != "a,b,c" {
		t.Errorf("sortedSet = %v", keys)
	}
}

func TestWorkspaceModulesAndResolveP55(t *testing.T) {
	t.Parallel()

	// No go.work -> nil, nil.
	empty := t.TempDir()
	mods, err := workspaceModules(empty)
	if err != nil || len(mods) != 0 {
		t.Fatalf("empty workspaceModules = %v, %v", mods, err)
	}

	// Workspace with block use, comments, and nested module paths.
	root := t.TempDir()
	goWork := `go 1.26.12

use (
	./core // main core
	./core/api
)
`
	if err := os.WriteFile(filepath.Join(root, "go.work"), []byte(goWork), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, mod := range map[string]string{
		"core/go.mod":     "module example.com/proj/core\n\ngo 1.26.12\n",
		"core/api/go.mod": "module example.com/proj/core/api\n\ngo 1.26.12\n",
	} {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(mod), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mods, err = workspaceModules(root)
	if err != nil {
		t.Fatalf("workspaceModules: %v", err)
	}
	if len(mods) != 2 || mods[0].path != "example.com/proj/core/api" {
		t.Fatalf("expected longest path first, got %+v", mods)
	}
	if got := resolve("example.com/proj/core/api/sub", mods); got != filepath.Join(root, "core", "api", "sub") {
		t.Errorf("resolve nested = %q", got)
	}
	if got := resolve("example.com/external/pkg", mods); got != "" {
		t.Errorf("resolve external = %q, want empty", got)
	}
	if got := modulePath([]byte("// no module line\ngo 1.26\n")); got != "" {
		t.Errorf("modulePath empty = %q", got)
	}
}

func TestScanDirLocalFactoriesAndValuesP55(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	fileA := `package cli

import (
	"io"
	tw "text/tabwriter"
)

func makeCols(w io.Writer) *tw.Writer {
	return tw.NewWriter(w, 0, 8, 2, ' ', 0)
}
`
	fileB := `package cli

import "io"

func render(w io.Writer) {
	c := makeCols(w)
	fn := makeCols
	_, _ = c, fn
}
`
	pA := filepath.Join(dir, "a.go")
	pB := filepath.Join(dir, "b.go")
	if err := os.WriteFile(pA, []byte(fileA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pB, []byte(fileB), 0o644); err != nil {
		t.Fatal(err)
	}

	fset := token.NewFileSet()
	occ, err := scanDir(fset, []string{pA, pB}, nil)
	if err != nil {
		t.Fatalf("scanDir: %v", err)
	}
	reasons := map[string]bool{}
	for _, o := range occ {
		reasons[o.why] = true
	}
	for _, want := range []string{"tabwriter-new", "factory-call", "factory-value"} {
		if !reasons[want] {
			t.Errorf("missing expected reason %q in %+v", want, occ)
		}
	}
}

func TestImportedFactoriesAcrossWorkspaceP55(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.work"), []byte("go 1.26.12\nuse ./lib\nuse ./cmd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) string {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("lib/go.mod", "module example.com/lib\ngo 1.26.12\n")
	write("lib/cols.go", `package lib
import (
	"io"
	"text/tabwriter"
)
func Columns(w io.Writer) *tabwriter.Writer { return tabwriter.NewWriter(w, 0, 8, 2, ' ', 0) }
func internalCols(w io.Writer) *tabwriter.Writer { return nil }
`)
	write("cmd/go.mod", "module example.com/cmd\ngo 1.26.12\n")
	cmdFile := write("cmd/main.go", `package main
import (
	"io"
	"example.com/lib"
)
func show(w io.Writer) {
	tw := lib.Columns(w)
	fn := lib.Columns
	_, _ = tw, fn
}
`)

	mods, err := workspaceModules(root)
	if err != nil {
		t.Fatalf("workspaceModules: %v", err)
	}
	occ, err := scanDir(token.NewFileSet(), []string{cmdFile}, mods)
	if err != nil {
		t.Fatalf("scanDir: %v", err)
	}
	got := map[string]bool{}
	for _, o := range occ {
		got[o.why] = true
	}
	if !got["factory-call:example.com/lib"] || !got["factory-value:example.com/lib"] {
		t.Errorf("expected imported call and value occurrences, got %+v", occ)
	}
}

func TestGoFilesSkipAndRunDeduplicationP55(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	pkg := filepath.Join(root, "cmd")
	skipDir := filepath.Join(pkg, "render")
	if err := os.MkdirAll(skipDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mainSrc := `package cmd
import (
	"io"
	"text/tabwriter"
)
func twoOnOneLine(w io.Writer) {
	_, _ = tabwriter.NewWriter(w, 0, 8, 2, ' ', 0), tabwriter.NewWriter(w, 0, 8, 2, ' ', 0)
}
`
	if err := os.WriteFile(filepath.Join(pkg, "cmd.go"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "cmd_test.go"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skipDir, "render.go"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := goFiles(pkg, skipDir)
	if err != nil {
		t.Fatalf("goFiles: %v", err)
	}
	if len(files) != 1 || filepath.Base(files[0]) != "cmd.go" {
		t.Fatalf("goFiles = %v, want only cmd.go", files)
	}

	outFile, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer outFile.Close()
	if err := run(outFile, root, pkg, skipDir); err != nil {
		t.Fatalf("run: %v", err)
	}
	raw, err := os.ReadFile(outFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "\ttabwriter-new") {
		t.Fatalf("expected 1 deduplicated line, got %q", string(raw))
	}

	if err := run(outFile, root, t.TempDir(), ""); err == nil {
		t.Error("expected error when scanning directory with no .go files")
	}
}
