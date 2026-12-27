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

func TestBuildConstraintAndWhereP55(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "no constraint",
			src:  "// header\npackage m\n\nfunc f() {}\n",
			want: "",
		},
		{
			name: "single tag",
			src:  "// SPDX\n//go:build enterprise\n\npackage m\n",
			want: "enterprise",
		},
		{
			name: "boolean expression",
			src:  "//go:build linux && !cgo\n\npackage m\n",
			want: "linux && !cgo",
		},
		{
			name: "comment after code ignored",
			src:  "package m\n\nvar x = 1\n//go:build ignored\n",
			want: "",
		},
	}
	for _, tc := range cases {
		if got := buildConstraint([]byte(tc.src)); got != tc.want {
			t.Errorf("%s: buildConstraint = %q, want %q", tc.name, got, tc.want)
		}
	}

	plain := &fn{file: "a/m.go", line: 12, name: "writeErr"}
	if got := plain.where(); got != "a/m.go:12: writeErr" {
		t.Errorf("plain.where() = %q", got)
	}
	tagged := &fn{file: "a/m_ent.go", line: 20, name: "writeErr", constraint: "enterprise"}
	if got := tagged.where(); got != "a/m_ent.go:20: writeErr  [enterprise]" {
		t.Errorf("tagged.where() = %q", got)
	}
}

func TestImportAliasAndCanonicalAliasP55(t *testing.T) {
	t.Parallel()

	parse := func(src string) *ast.File {
		t.Helper()
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "sample.go", src, 0)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		return f
	}

	fDefault := parse(`package m
import (
	"net/http"
	"` + canonicalPkg + `"
)
`)
	if got := importAlias(fDefault, "net/http"); got != "http" {
		t.Errorf("default http alias = %q, want http", got)
	}
	if got := canonicalAlias(fDefault); got != "api" {
		t.Errorf("default canonicalAlias = %q, want api", got)
	}

	fAliased := parse(`package m
import (
	h "net/http"
	coreapi "` + canonicalPkg + `"
)
`)
	if got := importAlias(fAliased, "net/http"); got != "h" {
		t.Errorf("aliased http = %q, want h", got)
	}
	if got := canonicalAlias(fAliased); got != "coreapi" {
		t.Errorf("aliased canonicalAlias = %q, want coreapi", got)
	}

	fBlankAndDot := parse(`package m
import (
	_ "net/http"
	. "` + canonicalPkg + `"
)
`)
	if got := importAlias(fBlankAndDot, "net/http"); got != "" {
		t.Errorf("blank http alias = %q, want empty", got)
	}
	if got := canonicalAlias(fBlankAndDot); got != "" {
		t.Errorf("dot canonicalAlias = %q, want empty", got)
	}
}

func TestIsFamilyAndTypeStringP55(t *testing.T) {
	t.Parallel()

	src := `package m

import h "net/http"

type S struct{}

func twoArg(w h.ResponseWriter, err error) {}
func threeArg(w h.ResponseWriter, r *h.Request, err error) {}
func (S) methodTwo(w h.ResponseWriter, err error) {}
func returnsBool(w h.ResponseWriter, err error) bool { return false }
func wrongOrder(err error, w h.ResponseWriter) {}
func wrongCount(w h.ResponseWriter) {}
func sliceParam(x []byte) {}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sig.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	httpAlias := importAlias(f, "net/http")
	want := map[string]bool{
		"twoArg":      true,
		"threeArg":    true,
		"methodTwo":   true,
		"returnsBool": false,
		"wrongOrder":  false,
		"wrongCount":  false,
		"sliceParam":  false,
	}
	var firstFunc *ast.FuncDecl
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if firstFunc == nil {
			firstFunc = fd
		}
		if got := isFamily(fd, httpAlias); got != want[fd.Name.Name] {
			t.Errorf("isFamily(%s) = %v, want %v", fd.Name.Name, got, want[fd.Name.Name])
		}
		if fd.Name.Name == "sliceParam" {
			if got := typeString(fd.Type.Params.List[0].Type); got != "?" {
				t.Errorf("typeString([]byte) = %q, want ?", got)
			}
		}
	}
	if firstFunc == nil || isFamily(firstFunc, "") {
		t.Error("expected isFamily to return false when httpAlias is empty")
	}
}

func TestScanBodyLivenessShadowAndDiscardP55(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// An `else` branch of `if false` IS live, while the `then` branch is dead.
	liveElse := `package m

import (
	"net/http"
	"` + canonicalPkg + `"
)

func writeElse(w http.ResponseWriter, r *http.Request, err error) {
	if false {
		w.WriteHeader(418)
	} else {
		status, body, _ := api.StoreErrorBodyForRequest(r.Context(), err)
		_, _ = status, body
	}
}
`
	if err := os.WriteFile(filepath.Join(dir, "live_else.go"), []byte(liveElse), 0o644); err != nil {
		t.Fatal(err)
	}
	rc, report := check(dir)
	if rc != 0 {
		t.Fatalf("live else branch: rc = %d, want 0:\n%s", rc, report)
	}

	// A `var api` value spec shadows the package identifier.
	shadowDir := t.TempDir()
	shadowSrc := `package m

import (
	"net/http"
	"` + canonicalPkg + `"
)

type stub struct{}
func (stub) StoreErrorStatus(error) (int, string, bool) { return 418, "no", true }

func writeVarShadow(w http.ResponseWriter, err error) {
	var api stub
	status, msg, _ := api.StoreErrorStatus(err)
	_, _ = status, msg
}
`
	if err := os.WriteFile(filepath.Join(shadowDir, "shadow.go"), []byte(shadowSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	rc, report = check(shadowDir)
	if rc != 1 || !strings.Contains(report, "writeVarShadow") {
		t.Fatalf("var shadow: rc = %d, want 1 naming writeVarShadow:\n%s", rc, report)
	}
}

func TestCheckEndToEndAndCyclesP55(t *testing.T) {
	t.Parallel()

	// Missing directory -> exit 2 CANNOT LOOK.
	rc, report := check(filepath.Join(t.TempDir(), "missing"))
	if rc != 2 || !strings.Contains(report, "CANNOT LOOK") {
		t.Fatalf("missing dir: rc=%d report=%s", rc, report)
	}

	// Empty directory (zero mappers) -> exit 2 CANNOT LOOK.
	emptyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(emptyDir, "empty.go"), []byte("package m\nfunc helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rc, report = check(emptyDir)
	if rc != 2 || !strings.Contains(report, "CANNOT LOOK") {
		t.Fatalf("zero mappers: rc=%d report=%s", rc, report)
	}

	// Mutual recursion + transitive delegation across two files in one package.
	cycleDir := t.TempDir()
	src := `package m

import (
	"net/http"
	"` + canonicalPkg + `"
)

func writeGood(w http.ResponseWriter, err error) {
	s, _, _ := api.StoreErrorBodyForRequest(api.RequestContext(w), err)
	w.WriteHeader(s)
}

func writeTransitive(w http.ResponseWriter, err error) {
	writeGood(w, err)
}

func writeCycleA(w http.ResponseWriter, err error) { writeCycleB(w, err) }
func writeCycleB(w http.ResponseWriter, err error) { writeCycleA(w, err) }
`
	if err := os.WriteFile(filepath.Join(cycleDir, "cycle.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rc, report = check(cycleDir)
	if rc != 1 || !strings.Contains(report, "writeCycleA") || !strings.Contains(report, "writeCycleB") {
		t.Fatalf("cycle: rc=%d report=%s", rc, report)
	}
	if strings.Contains(report, "writeTransitive") {
		t.Fatalf("writeTransitive should not be reported as offending:\n%s", report)
	}
}

// The second rule reads every way a third result can be dropped, and every declaration.
func TestLostReasonsReadsEveryDeclaration(t *testing.T) {
	t.Parallel()

	src := `package m

import (
	"context"
	"net/http"

	"` + canonicalPkg + `"
)

var ask = api.StoreErrorBody

func dropsByVar(err error) int {
	var status, _, _ = api.StoreErrorStatus(err)
	return status
}

func dropsAll(err error) { api.StoreErrorStatus(err) }

func todo(w http.ResponseWriter, err error) {
	func() { _, _, _ = api.StoreErrorBodyForRequest(context.TODO(), err) }()
}

func reads(r *http.Request, err error) bool {
	_, _, ok := api.StoreErrorStatusForRequest(r.Context(), err)
	return ok
}

func shadowed(err error) {
	api := struct{ StoreErrorBody func(error) }{}
	api.StoreErrorBody(err)
}
`
	f, err := parser.ParseFile(token.NewFileSet(), "sample.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var got []string
	for _, l := range lostReasons(f, canonicalAlias(f), importAlias(f, "context")) {
		got = append(got, l.fn+": "+l.why)
	}
	want := []string{
		"(package level): api.StoreErrorBody names no request",
		"dropsByVar: api.StoreErrorStatus drops its third result, so nobody logs an unknown error",
		"dropsAll: api.StoreErrorStatus drops its third result, so nobody logs an unknown error",
		"todo: api.StoreErrorBodyForRequest is given a context of no request",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lostReasons:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if lost := lostReasons(f, "", "context"); lost != nil {
		t.Fatalf("a file that does not import core/api has nothing to lose, got %v", lost)
	}
}
