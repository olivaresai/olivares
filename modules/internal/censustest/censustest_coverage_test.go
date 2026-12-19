// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package censustest

import (
	"reflect"
	"testing"
)

func TestDiffCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		a    map[string]bool
		b    map[string]bool
		want []string
	}{
		{name: "both_nil", a: nil, b: nil, want: nil},
		{name: "a_empty", a: map[string]bool{}, b: map[string]bool{"x": true}, want: nil},
		{name: "disjoint_sorted", a: map[string]bool{"z": true, "a": true, "m": true}, b: map[string]bool{"b": true}, want: []string{"a", "m", "z"}},
		{name: "overlapping", a: map[string]bool{"a": true, "b": true, "c": true}, b: map[string]bool{"b": true}, want: []string{"a", "c"}},
		{name: "subset", a: map[string]bool{"a": true}, b: map[string]bool{"a": true, "b": true}, want: nil},
		{name: "false_entry_in_b_counts_as_absent", a: map[string]bool{"a": true}, b: map[string]bool{"a": false}, want: []string{"a"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Diff(tc.a, tc.b)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Diff(%v, %v) = %#v, want %#v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func helperNotATest() {} //nolint:unused // intentional non-Test func for TestFuncs census test

func TestFuncsCoverage(t *testing.T) {
	t.Parallel()

	got := TestFuncs(t)
	for _, want := range []string{"TestDiffCoverage", "TestFuncsCoverage", "TestCallSitesCoverage"} {
		if !got[want] {
			t.Fatalf("TestFuncs() missing %q; got %v", want, got)
		}
	}
	if got["helperNotATest"] {
		t.Fatalf("TestFuncs() unexpectedly included non-Test helper function")
	}
}

func TestCallSitesCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		calls []string
		want  map[string]bool
	}{
		{
			name:  "finds_selector_and_ident_calls",
			calls: []string{"CutPrefix", "ReadDir", "ParseFile", "parseDir"},
			want: map[string]bool{
				"MutatingRoutes CutPrefix": true,
				"TestFuncs parseDir":       true,
				"CallSites parseDir":       true,
				"parseDir ReadDir":         true,
				"parseDir ParseFile":       true,
			},
		},
		{
			name:  "unknown_call_returns_empty",
			calls: []string{"NonExistentCallXYZ"},
			want:  map[string]bool{},
		},
		{
			name:  "no_calls_returns_empty",
			calls: nil,
			want:  map[string]bool{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := CallSites(t, tc.calls...)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("CallSites(%v) = %v, want %v", tc.calls, got, tc.want)
			}
		})
	}
}
