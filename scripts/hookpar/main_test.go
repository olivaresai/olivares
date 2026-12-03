// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// writePackage writes a single-test package and returns its directory.
func writePackage(t *testing.T, hook, test string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hook.go"), []byte(hook), 0o644); err != nil {
		t.Fatalf("cannot write hook.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(test), 0o644); err != nil {
		t.Fatalf("cannot write a_test.go: %v", err)
	}
	return dir
}

const standardHook = "package p\n\nvar observedHook string\nvar counter int\n"

// names returns the flagged `var`s, sorted, to compare without depending on map order.
func names(hs []finding) string {
	var n []string
	for _, h := range hs {
		n = append(n, h.varname)
	}
	sort.Strings(n)
	return strings.Join(n, ",")
}

func TestCases(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		test string
		want string // flagged vars, sorted; "" = clean
	}{
		{
			// The base case: the parent declares itself parallel and then overwrites the hook.
			name: "parallel parent",
			test: "package p\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n" +
				"\tt.Parallel()\n\tobservedHook = \"x\"\n\t_ = observedHook\n}\n",
			want: "observedHook",
		},
		{
			// ⛔ MEASURED REGRESSION: the awk gate that this replaces did NOT see it.
			// It used indentation as a proxy for scope and kept the MINIMUM at which it had
			// seen a t.Parallel(); here the call is at indent 2 and the assignment at 1,
			// so `indent < indent_par` let it pass. The test IS parallel from
			// that call on. Verified on 2026-08-25: old rc=0, new rc=1.
			name: "t.Parallel nested deeper than the assignment",
			test: "package p\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {\n" +
				"\tif testing.Short() {\n\t\tt.Parallel()\n\t}\n" +
				"\tobservedHook = \"overwritten\"\n\t_ = observedHook\n}\n",
			want: "observedHook",
		},
		{
			// Real scope, not indentation: spaces instead of tabs and inside a subtest.
			name: "parallel subtest with spaces",
			test: "package p\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {\n" +
				"    t.Run(\"s\", func(t *testing.T) {\n        t.Parallel()\n" +
				"        counter = 1\n        _ = counter\n    })\n}\n",
			want: "counter",
		},
		{
			// INVERSE CONTROL: the assignment is SERIAL; the parallel subtest is unrelated.
			name: "serial test with an unrelated parallel subtest",
			test: "package p\n\nimport \"testing\"\n\nfunc TestD(t *testing.T) {\n" +
				"\tobservedHook = \"serial\"\n\tt.Run(\"other\", func(t *testing.T) {\n" +
				"\t\tt.Parallel()\n\t\t_ = observedHook\n\t})\n}\n",
			want: "",
		},
		{
			// INVERSE CONTROL: a LOCAL with the same name. `:=` is a TOKEN, not a heuristic.
			name: "local variable with the same name",
			test: "package p\n\nimport \"testing\"\n\nfunc TestE(t *testing.T) {\n" +
				"\tt.Parallel()\n\tobservedHook := \"local\"\n\t_ = observedHook\n}\n",
			want: "",
		},
		{
			// INVERSE CONTROL: no t.Parallel() anywhere, even though it assigns.
			name: "entirely serial",
			test: "package p\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) {\n" +
				"\tobservedHook = \"serial\"\n\t_ = observedHook\n}\n",
			want: "",
		},
		{
			// A goroutine inside a parallel test still overwrites the same variable:
			// the literal INHERITS the parent's scope.
			name: "goroutine inside a parallel test",
			test: "package p\n\nimport \"testing\"\n\nfunc TestG(t *testing.T) {\n" +
				"\tt.Parallel()\n\tdone := make(chan struct{})\n" +
				"\tgo func() { counter = 2; close(done) }()\n\t<-done\n}\n",
			want: "counter",
		},
		{
			// Compound: `+=` also WRITES the package variable.
			name: "compound assignment",
			test: "package p\n\nimport \"testing\"\n\nfunc TestH(t *testing.T) {\n" +
				"\tt.Parallel()\n\tcounter += 1\n\t_ = counter\n}\n",
			want: "counter",
		},
		{
			// ⛔ HOLE THAT THE INHERITED BATTERY UNCOVERED IN THIS ONE. My original version only
			// had the `:=`; the real case is declaring the local and REASSIGNING it with a bare `=`,
			// which is syntactically identical to overwriting the global. Without `localsOf` this was a
			// FALSE POSITIVE — the expensive error, because a gate that shouts about correct work
			// ends up disabled.
			name: "local variable declared and REASSIGNED with =",
			test: "package p\n\nimport \"testing\"\n\nfunc TestI(t *testing.T) {\n" +
				"\tt.Parallel()\n\tobservedHook := \"a\"\n\tobservedHook = \"b\"\n\t_ = observedHook\n}\n",
			want: "",
		},
		{
			// Local declared with a body `var`, not with `:=`.
			name: "local variable declared with var in the body",
			test: "package p\n\nimport \"testing\"\n\nfunc TestJ(t *testing.T) {\n" +
				"\tt.Parallel()\n\tvar counter int\n\tcounter = 3\n\t_ = counter\n}\n",
			want: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := writePackage(t, standardHook, c.test)
			hs, n, err := reviewPackage(dir)
			if err != nil {
				t.Fatalf("reviewPackage: %v", err)
			}
			if n != 1 {
				t.Fatalf("test files = %d, want 1 (does the census see the subject?)", n)
			}
			if got := names(hs); got != c.want {
				t.Fatalf("flagged = %q, want %q", got, c.want)
			}
		})
	}
}

// A file that does not parse CANNOT come out clean: it is the third answer.
func TestUnparseableFileIsThirdAnswer(t *testing.T) {
	t.Parallel()
	dir := writePackage(t, standardHook, "package p\n\nfunc TestBroken(t *testing.T) {\n")
	if _, _, err := reviewPackage(dir); err == nil {
		t.Fatal("an unparseable file returned no error: that would be a false pass")
	}
}

// Without this control, «0 findings» does not distinguish «clean» from «I looked at nothing».
func TestCensusSeesTheSubject(t *testing.T) {
	t.Parallel()
	dir := writePackage(t, standardHook, "package p\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) { _ = 1 }\n")
	dirs, err := listPackages(dir)
	if err != nil {
		t.Fatalf("listPackages: %v", err)
	}
	if len(dirs) != 1 {
		t.Fatalf("packages counted = %d, want 1", len(dirs))
	}
}
