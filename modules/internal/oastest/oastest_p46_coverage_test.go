// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oastest

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

type p46StubModule struct{}

func (p46StubModule) APINamespace() string { return "p46demo" }

func (p46StubModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle(http.MethodGet, "/widgets", auth.Permission("p46demo:widgets:read"), nil)
	reg.Handle(http.MethodPost, "/widgets", auth.Permission("p46demo:widgets:write"), nil)
}

func (p46StubModule) Permissions() []auth.Permission {
	return []auth.Permission{
		auth.Permission("p46demo:widgets:read"),
		auth.Permission("p46demo:widgets:write"),
	}
}

func TestPathOpReturnsMatchingOperationP46(t *testing.T) {
	paths := map[string]any{
		"/v1/m/p46demo/widgets": map[string]any{
			"get":  map[string]any{"operationId": "listWidgets"},
			"post": map[string]any{"operationId": "createWidget"},
		},
	}

	gotGet := PathOp(t, paths, "get", "/v1/m/p46demo/widgets")
	if gotGet["operationId"] != "listWidgets" {
		t.Fatalf("get operationId = %v, want listWidgets", gotGet["operationId"])
	}

	gotPost := PathOp(t, paths, "post", "/v1/m/p46demo/widgets")
	if gotPost["operationId"] != "createWidget" {
		t.Fatalf("post operationId = %v, want createWidget", gotPost["operationId"])
	}
}

func TestStringsSortsStringSliceWithoutMutatingInputP46(t *testing.T) {
	input := []string{"zeta", "alpha", "mid"}
	got := Strings(input)
	want := []string{"alpha", "mid", "zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Strings(%v) = %v, want %v", input, got, want)
	}
	wantInput := []string{"zeta", "alpha", "mid"}
	if !reflect.DeepEqual(input, wantInput) {
		t.Fatalf("input slice was mutated to %v, want %v", input, wantInput)
	}
}

func TestStringsHandlesAnySliceMixedTypesAndDefaultP46(t *testing.T) {
	mixed := []any{"charlie", 42, "alpha", true, nil, "bravo"}
	gotMixed := Strings(mixed)
	wantMixed := []string{"alpha", "bravo", "charlie"}
	if !reflect.DeepEqual(gotMixed, wantMixed) {
		t.Fatalf("Strings(mixed) = %v, want %v", gotMixed, wantMixed)
	}

	for _, raw := range []any{nil, 123, "scalar", map[string]any{"a": 1}, []any{}} {
		got := Strings(raw)
		if got == nil || len(got) != 0 {
			t.Fatalf("Strings(%#v) = %#v, want empty non-nil []string", raw, got)
		}
	}
}

func TestMapAndKeysReturnSortedKeysP46(t *testing.T) {
	raw := any(map[string]any{
		"zebra":  1,
		"alpha":  2,
		"middle": 3,
	})
	obj := Map(t, raw, "sample")
	gotKeys := Keys(obj)
	wantKeys := []string{"alpha", "middle", "zebra"}
	if !reflect.DeepEqual(gotKeys, wantKeys) {
		t.Fatalf("Keys(obj) = %v, want %v", gotKeys, wantKeys)
	}

	if emptyKeys := Keys(map[string]any{}); len(emptyKeys) != 0 {
		t.Fatalf("Keys(empty) = %v, want empty", emptyKeys)
	}
	if nilKeys := Keys(nil); len(nilKeys) != 0 {
		t.Fatalf("Keys(nil) = %v, want empty", nilKeys)
	}
}

func TestOpReadsPublishedModuleOperationP46(t *testing.T) {
	mod := p46StubModule{}

	getOp := Op(t, mod, "get", "/v1/m/p46demo/widgets")
	if _, ok := getOp["responses"]; !ok {
		t.Fatalf("GET operation missing responses: %#v", getOp)
	}

	postOp := Op(t, mod, "post", "/v1/m/p46demo/widgets")
	if _, ok := postOp["responses"]; !ok {
		t.Fatalf("POST operation missing responses: %#v", postOp)
	}
}
