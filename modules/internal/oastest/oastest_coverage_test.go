// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oastest

import (
	"reflect"
	"testing"
)

func TestStringsCoverage(t *testing.T) {
	t.Parallel()

	orig := []string{"zeta", "alpha", "mu"}
	gotOrig := Strings(orig)
	wantOrig := []string{"alpha", "mu", "zeta"}
	if !reflect.DeepEqual(gotOrig, wantOrig) {
		t.Fatalf("Strings(%v) = %v, want %v", orig, gotOrig, wantOrig)
	}
	if !reflect.DeepEqual(orig, []string{"zeta", "alpha", "mu"}) {
		t.Fatalf("Strings mutated input slice: %v", orig)
	}

	cases := []struct {
		name string
		in   any
		want []string
	}{
		{name: "empty_string_slice", in: []string{}, want: []string{}},
		{name: "any_slice_mixed_types", in: []any{"beta", 42, "alpha", nil, true, "gamma"}, want: []string{"alpha", "beta", "gamma"}},
		{name: "empty_any_slice", in: []any{}, want: []string{}},
		{name: "nil_input", in: nil, want: []string{}},
		{name: "scalar_string", in: "not-a-slice", want: []string{}},
		{name: "scalar_int", in: 99, want: []string{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Strings(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Strings(%#v) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestKeysCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   map[string]any
		want []string
	}{
		{name: "nil_map", in: nil, want: []string{}},
		{name: "empty_map", in: map[string]any{}, want: []string{}},
		{name: "unsorted_keys", in: map[string]any{"c": 3, "a": 1, "b": 2}, want: []string{"a", "b", "c"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Keys(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Keys(%#v) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestMapAndPathOpCoverage(t *testing.T) {
	t.Parallel()

	wantMap := map[string]any{"operationId": "listItems"}
	gotMap := Map(t, wantMap, "operation")
	if !reflect.DeepEqual(gotMap, wantMap) {
		t.Fatalf("Map() = %#v, want %#v", gotMap, wantMap)
	}

	paths := map[string]any{
		"/v1/m/demo/items": map[string]any{
			"get":  wantMap,
			"post": map[string]any{"operationId": "createItem"},
		},
	}

	gotGet := PathOp(t, paths, "get", "/v1/m/demo/items")
	if gotGet["operationId"] != "listItems" {
		t.Fatalf("PathOp(get) = %#v, want operationId=listItems", gotGet)
	}

	gotPost := PathOp(t, paths, "post", "/v1/m/demo/items")
	if gotPost["operationId"] != "createItem" {
		t.Fatalf("PathOp(post) = %#v, want operationId=createItem", gotPost)
	}
}
