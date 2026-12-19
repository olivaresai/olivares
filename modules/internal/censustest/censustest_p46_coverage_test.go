// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package censustest

import (
	"go/ast"
	"net/http"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

type p46CensusModule struct{}

func (p46CensusModule) APINamespace() string { return "p46census" }

func (p46CensusModule) APIRoutes(reg api.RouteRegistrar) {
	perm := auth.Permission("p46census:items:write")
	reg.Handle(http.MethodGet, "/items", auth.Permission("p46census:items:read"), nil)
	reg.Handle(http.MethodPost, "/items", perm, nil)
	reg.Handle(http.MethodPut, "/items/{id}", perm, nil)
	reg.Handle(http.MethodPatch, "/items/{id}", perm, nil)
	reg.Handle(http.MethodDelete, "/items/{id}", perm, nil)
}

func (p46CensusModule) Permissions() []auth.Permission {
	return []auth.Permission{
		auth.Permission("p46census:items:read"),
		auth.Permission("p46census:items:write"),
	}
}

func p46NonTestHelper() {}

func TestDiffSortedAndEdgeCasesP46(t *testing.T) {
	a := map[string]bool{
		"zeta":  true,
		"alpha": true,
		"keep":  true,
		"false": true,
	}
	b := map[string]bool{
		"keep":  true,
		"false": false,
		"extra": true,
	}
	got := Diff(a, b)
	want := []string{"alpha", "false", "zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff(a, b) = %v, want %v", got, want)
	}

	if same := Diff(map[string]bool{"x": true}, map[string]bool{"x": true}); len(same) != 0 {
		t.Fatalf("Diff(same) = %v, want empty", same)
	}
	if empty := Diff(nil, b); len(empty) != 0 {
		t.Fatalf("Diff(nil, b) = %v, want empty", empty)
	}
	allFromNilB := Diff(map[string]bool{"b": true, "a": true}, nil)
	if !reflect.DeepEqual(allFromNilB, []string{"a", "b"}) {
		t.Fatalf("Diff(a, nil) = %v, want [a b]", allFromNilB)
	}
}

func TestMutatingRoutesFiltersMethodsAndStemP46(t *testing.T) {
	mod := p46CensusModule{}
	got := MutatingRoutes(t, mod, "/v1/m/p46census")
	want := map[string]bool{
		"POST /items":        true,
		"PUT /items/{id}":    true,
		"PATCH /items/{id}":  true,
		"DELETE /items/{id}": true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MutatingRoutes() = %v, want %v", got, want)
	}

	unmatched := MutatingRoutes(t, mod, "/v1/m/other")
	if len(unmatched) != 0 {
		t.Fatalf("MutatingRoutes(non-matching stem) = %v, want empty", unmatched)
	}
}

func TestTestFuncsDiscoversCurrentPackageTestsP46(t *testing.T) {
	p46NonTestHelper()
	got := TestFuncs(t)
	for _, want := range []string{
		"TestDiffSortedAndEdgeCasesP46",
		"TestMutatingRoutesFiltersMethodsAndStemP46",
		"TestTestFuncsDiscoversCurrentPackageTestsP46",
		"TestCallSitesFindsMatchingSourceCallsP46",
		"TestParseDirSeparatesTestAndNonTestFilesP46",
	} {
		if !got[want] {
			t.Errorf("TestFuncs() missing %q", want)
		}
	}
	if got["p46NonTestHelper"] {
		t.Error("TestFuncs() should not include non-Test helper functions")
	}
	if got["Diff"] {
		t.Error("TestFuncs() should not include non-test source functions")
	}
}

func TestCallSitesFindsMatchingSourceCallsP46(t *testing.T) {
	got := CallSites(t, "CutPrefix", "ReadDir", "NonExistentCallP46")
	if !got["MutatingRoutes CutPrefix"] {
		t.Fatalf("expected 'MutatingRoutes CutPrefix' in %v", got)
	}
	if !got["parseDir ReadDir"] {
		t.Fatalf("expected 'parseDir ReadDir' in %v", got)
	}
	for site := range got {
		if site == "NonExistentCallP46" {
			t.Fatalf("unexpected non-existent call site %q", site)
		}
	}
}

func TestParseDirSeparatesTestAndNonTestFilesP46(t *testing.T) {
	srcFiles := parseDir(t, false)
	if len(srcFiles) == 0 {
		t.Fatal("parseDir(false) returned no source files")
	}
	foundSrcFunc := false
	for _, f := range srcFiles {
		if f.Name.Name != "censustest" {
			t.Fatalf("source file package = %q, want censustest", f.Name.Name)
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "MutatingRoutes" {
				foundSrcFunc = true
			}
		}
	}
	if !foundSrcFunc {
		t.Fatal("parseDir(false) did not contain MutatingRoutes")
	}

	testFiles := parseDir(t, true)
	if len(testFiles) == 0 {
		t.Fatal("parseDir(true) returned no test files")
	}
	foundTestFunc := false
	for _, f := range testFiles {
		if f.Name.Name != "censustest" {
			t.Fatalf("test file package = %q, want censustest", f.Name.Name)
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "TestParseDirSeparatesTestAndNonTestFilesP46" {
				foundTestFunc = true
			}
		}
	}
	if !foundTestFunc {
		t.Fatal("parseDir(true) did not contain TestParseDirSeparatesTestAndNonTestFilesP46")
	}
}
