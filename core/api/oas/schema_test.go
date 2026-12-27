// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oas

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

type schemaInner struct {
	Shared string `json:"shared"`
	Deep   int    `json:"deep,omitempty"`
}

// ownArray is a slice with its own MarshalJSON: what it writes is its own business, so the
// schema says only "any value" unless a route overrides it.
type ownArray []string

func (a ownArray) MarshalJSON() ([]byte, error) { return json.Marshal([]string(a)) }

type opaque struct{}

func (opaque) MarshalJSON() ([]byte, error) { return []byte(`"x"`), nil }

type schemaOuter struct {
	schemaInner
	Shared  bool              `json:"shared"` // wins over the embedded one
	Name    string            `json:"name"`
	Note    string            `json:"note,omitempty"`
	Count   int64             `json:"count"`
	Ratio   float64           `json:"ratio"`
	At      time.Time         `json:"at"`
	Maybe   *string           `json:"maybe"`
	Pointed *string           `json:"pointed,omitempty"`
	Tags    ownArray          `json:"tags"`
	Labels  map[string]string `json:"labels,omitempty"`
	Raw     opaque            `json:"raw"`
	Hidden  string            `json:"-"`
	secret  string
	Self    *schemaOuter `json:"self,omitempty"`
}

// The schema of a type is what encoding/json writes for it: every field under its json name,
// an embedded struct's in its place unless an outer field took the name, required unless
// omitempty, a pointer written always as nullable, and the encodings Go gives each kind.
func TestSchemaForIsWhatEncodingJSONWrites(t *testing.T) {
	_ = schemaOuter{}.secret
	schema := SchemaFor[schemaOuter]()
	properties := schema["properties"].(map[string]any)
	want := map[string]map[string]any{
		"shared":  Obj("type", "boolean"),
		"deep":    Obj("type", "integer", "format", "int64"),
		"name":    Obj("type", "string"),
		"note":    Obj("type", "string"),
		"count":   Obj("type", "integer", "format", "int64"),
		"ratio":   Obj("type", "number"),
		"at":      Obj("type", "string", "format", "date-time"),
		"maybe":   Obj("anyOf", []any{Obj("type", "string"), Obj("type", "null")}),
		"pointed": Obj("type", "string"),
		"tags":    Obj(),
		"labels":  Obj("type", "object", "additionalProperties", Obj("type", "string")),
		"raw":     Obj(),
		"self":    Obj("type", "object"),
	}
	if len(properties) != len(want) {
		t.Errorf("properties = %v, want exactly %d", properties, len(want))
	}
	for name, schema := range want {
		if got := properties[name]; !reflect.DeepEqual(got, schema) {
			t.Errorf("%s = %v, want %v", name, got, schema)
		}
	}
	required := []string{"at", "count", "maybe", "name", "ratio", "raw", "shared", "tags"}
	if got := schema["required"]; !reflect.DeepEqual(got, required) {
		t.Errorf("required = %v, want %v", got, required)
	}
	if _, closed := schema["additionalProperties"]; closed {
		t.Errorf("the object is closed (%v), want it open", schema["additionalProperties"])
	}
}

// Fixtures of encoding/json's field selection among embedded structs.
type deepDepth struct {
	Depth string `json:"depth"`
}
type viaDeep struct{ deepDepth } // its "depth" is two levels down
type shallowDepth struct {
	Depth int `json:"depth"` // one level down: the shallowest wins
}
type untaggedTitle struct{ Title int }
type taggedTitle struct {
	Title string `json:"Title"` // same depth and name as untaggedTitle's: the tagged one wins
}

type selectionFixture struct {
	viaDeep
	shallowDepth
	untaggedTitle
	taggedTitle
	Raw     json.RawMessage `json:"raw"`
	Own     opaque          `json:"own"`
	Skipped string          `json:"-"`
	Maybe   string          `json:"maybe,omitempty"`
	Pointer *int            `json:"pointer"`
}

// The properties of a type's schema are exactly the keys encoding/json writes for a value of
// it with every field set: the oracle is json.Marshal, not a second walk of the fields. A
// json.RawMessage and a type with its own MarshalJSON are any value, and among embedded
// structs the shallowest field wins and a tagged one beats an untagged one at the same depth.
func TestSchemaForHasExactlyTheKeysEncodingJSONWrites(t *testing.T) {
	one := 1
	value := selectionFixture{
		viaDeep:       viaDeep{deepDepth{Depth: "deep"}},
		shallowDepth:  shallowDepth{Depth: 1},
		untaggedTitle: untaggedTitle{Title: 1},
		taggedTitle:   taggedTitle{Title: "tagged"},
		Raw:           json.RawMessage(`{"any":["json"]}`),
		Own:           opaque{},
		Skipped:       "never written",
		Maybe:         "written when set",
		Pointer:       &one,
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var written map[string]any
	if err := json.Unmarshal(raw, &written); err != nil {
		t.Fatal(err)
	}
	schema := SchemaFor[selectionFixture]()
	properties := schema["properties"].(map[string]any)
	for key := range written {
		if _, ok := properties[key]; !ok {
			t.Errorf("encoding/json writes %q (%s), which the schema does not name", key, raw)
		}
	}
	for key := range properties {
		if _, ok := written[key]; !ok {
			t.Errorf("the schema names %q, which encoding/json never writes (%s)", key, raw)
		}
	}
	for name, want := range map[string]map[string]any{
		"depth": Obj("type", "integer", "format", "int64"),
		"Title": Obj("type", "string"),
		"raw":   Obj(),
		"own":   Obj(),
	} {
		if got := properties[name]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}

// An overlay keeps every derived property, lays the hand-written detail over it (nested
// objects and list rows too), adds the hand-written required names and takes its other keys.
func TestOverlayKeepsEveryDerivedFieldUnderTheHandWrittenDetail(t *testing.T) {
	derived := Obj("type", "object", "required", []string{"a"}, "properties", Obj(
		"a", Obj("type", "string"),
		"b", Obj("type", "integer"),
		"row", Obj("type", "array", "items", Obj("type", "object", "properties", Obj("x", Obj("type", "string"), "y", Obj("type", "string")))),
	))
	handwritten := Obj("additionalProperties", false, "required", []any{"b"}, "properties", Obj(
		"a", Obj("type", "string", "enum", Enum("one", "two")),
		"row", Obj("type", "array", "description", "rows", "items", Obj("type", "object", "properties", Obj("x", Obj("type", "string", "pattern", "^x$")))),
	))
	got := Overlay(derived, handwritten)
	properties := got["properties"].(map[string]any)
	if !reflect.DeepEqual(properties["a"], Obj("type", "string", "enum", Enum("one", "two"))) {
		t.Errorf("a = %v, want the hand-written enum", properties["a"])
	}
	if !reflect.DeepEqual(properties["b"], Obj("type", "integer")) {
		t.Errorf("b = %v, want the derived property kept", properties["b"])
	}
	row := properties["row"].(map[string]any)
	rowProperties := row["items"].(map[string]any)["properties"].(map[string]any)
	if row["description"] != "rows" || !reflect.DeepEqual(rowProperties["x"], Obj("type", "string", "pattern", "^x$")) || !reflect.DeepEqual(rowProperties["y"], Obj("type", "string")) {
		t.Errorf("row = %v, want the hand-written row over the derived one, y kept", row)
	}
	if !reflect.DeepEqual(got["required"], []any{"a"}) || got["additionalProperties"] != false {
		t.Errorf("overlay = %v, want required [a] (b is not always written), in the hand-written list's type, and the object closed", got)
	}
}

// Where either side is an anyOf, the overlay is laid alternative by alternative, never a
// replacement of the derived property whole: a nullable object keeps every derived field
// under the hand-written enum, and a hand-written null alternative over a value the type
// never leaves null is kept (it is looser, not contradictory).
func TestOverlayLaysAnyOfAlternativeByAlternative(t *testing.T) {
	nullable := func(s map[string]any) map[string]any { return Obj("anyOf", []any{s, Obj("type", "null")}) }
	derived := Obj("type", "object", "properties", Obj(
		"p", nullable(Obj("type", "object", "properties", Obj("a", Obj("type", "string"), "b", Obj("type", "string")))),
		"q", Obj("type", "string"),
	))
	handwritten := Obj("properties", Obj(
		"p", nullable(Obj("type", "object", "properties", Obj("a", Obj("type", "string", "enum", Enum("x"))))),
		"q", nullable(Obj("type", "string", "enum", Enum("y"))),
	))
	properties := Overlay(derived, handwritten)["properties"].(map[string]any)
	p := properties["p"].(map[string]any)["anyOf"].([]any)
	pProperties := p[0].(map[string]any)["properties"].(map[string]any)
	if !reflect.DeepEqual(pProperties["a"], Obj("type", "string", "enum", Enum("x"))) || !reflect.DeepEqual(pProperties["b"], Obj("type", "string")) || !reflect.DeepEqual(p[1], Obj("type", "null")) {
		t.Errorf("p = %v, want the nullable object with a's enum over it and b kept", properties["p"])
	}
	q := properties["q"].(map[string]any)["anyOf"].([]any)
	if !reflect.DeepEqual(q[0], Obj("type", "string", "enum", Enum("y"))) || !reflect.DeepEqual(q[1], Obj("type", "null")) {
		t.Errorf("q = %v, want the hand-written enum and its null alternative", properties["q"])
	}
}

// A hand-written type list with null in it describes the same nullable object with its
// properties on it, where a reader of the document finds them as if it could not be null.
func TestOverlayKeepsANullableTypeList(t *testing.T) {
	derived := Obj("type", "object", "properties", Obj("p", Obj("anyOf", []any{
		Obj("type", "object", "required", []string{"a", "b"}, "properties", Obj("a", Obj("type", "string"), "b", Obj("type", "string"))),
		Obj("type", "null"),
	})))
	handwritten := Obj("properties", Obj("p", Obj("type", Enum("object", "null"), "description", "why",
		"properties", Obj("a", Obj("type", "string", "enum", Enum("x"))))))
	want := Obj("type", Enum("object", "null"), "description", "why", "required", []string{"a", "b"},
		"properties", Obj("a", Obj("type", "string", "enum", Enum("x")), "b", Obj("type", "string")))
	if got := Overlay(derived, handwritten)["properties"].(map[string]any)["p"]; !reflect.DeepEqual(got, want) {
		t.Errorf("p = %v, want %v", got, want)
	}
}

// A hand-written schema that contradicts the derived type fails: one that forbids the null a
// field the handler always writes may hold, or one of another type. It fails when the document
// is built, so every test that builds one, and the snapshot check, stops on it.
func TestOverlayFailsOnAHandWrittenSchemaThatContradictsTheType(t *testing.T) {
	for what, c := range map[string]struct{ derived, handwritten map[string]any }{
		"a non-null schema over a nullable field": {
			Obj("properties", Obj("p", Obj("anyOf", []any{Obj("type", "object"), Obj("type", "null")}))),
			Obj("properties", Obj("p", Obj("type", "object"))),
		},
		"a string over an integer": {
			Obj("properties", Obj("n", Obj("type", "integer", "format", "int64"))),
			Obj("properties", Obj("n", Obj("type", "string"))),
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: the overlay did not fail", what)
				}
			}()
			Overlay(c.derived, c.handwritten)
		}()
	}
}

// The required list is what the type always writes: a hand-written required name the type
// marks omitempty, or does not write at all, is not added. Over a type with no properties (a
// value with its own MarshalJSON) the hand-written list stands.
func TestOverlayRequiresOnlyWhatTheTypeAlwaysWrites(t *testing.T) {
	derived := Obj("type", "object", "required", []string{"a"}, "properties", Obj("a", Obj("type", "string"), "b", Obj("type", "string")))
	got := Overlay(derived, Obj("required", Enum("a", "b", "ghost")))
	if !reflect.DeepEqual(got["required"], []any{"a"}) {
		t.Errorf("required = %v, want [a]: b is omitempty and ghost is not written", got["required"])
	}
	opaque := Overlay(Obj(), Obj("type", "object", "required", Enum("z"), "properties", Obj("z", Obj("type", "string"))))
	if !reflect.DeepEqual(opaque["required"], []any{"z"}) {
		t.Errorf("over a value with no derived properties, required = %v, want the hand-written [z]", opaque["required"])
	}
}

// Fixtures of fields promoted through an embedded pointer: encoding/json writes them only when
// the pointer is set, through any value embedding below it too.
type pointedInner struct {
	Name  string  `json:"name"`
	Maybe *string `json:"maybe"`
}
type pointedWrap struct {
	pointedInner
	Kind string `json:"kind"`
}
type viaEmbeddedPointer struct {
	*pointedWrap
	ID string `json:"id"`
}

// A field reached through an embedded pointer is absent when that pointer is nil, so it is not
// required; when set, its fields are written as the struct's own, a pointer among them still
// nullable and the others not. The oracle is json.Marshal of both values.
func TestSchemaForFieldsBehindAnEmbeddedPointerAreNotRequired(t *testing.T) {
	schema := SchemaFor[viaEmbeddedPointer]()
	properties := schema["properties"].(map[string]any)
	if got, want := schema["required"], []string{"id"}; !reflect.DeepEqual(got, want) {
		t.Errorf("required = %v, want %v", got, want)
	}
	for name, want := range map[string]map[string]any{
		"id":    Obj("type", "string"),
		"name":  Obj("type", "string"),
		"kind":  Obj("type", "string"),
		"maybe": Obj("anyOf", []any{Obj("type", "string"), Obj("type", "null")}),
	} {
		if got := properties[name]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	for _, value := range []viaEmbeddedPointer{
		{ID: "nil"},
		{pointedWrap: &pointedWrap{pointedInner: pointedInner{Name: "n"}, Kind: "k"}, ID: "set"},
	} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var written map[string]any
		if err := json.Unmarshal(raw, &written); err != nil {
			t.Fatal(err)
		}
		for _, key := range schema["required"].([]string) {
			if _, ok := written[key]; !ok {
				t.Errorf("the schema requires %q, which encoding/json does not write (%s)", key, raw)
			}
		}
		for key := range written {
			if _, ok := properties[key]; !ok {
				t.Errorf("encoding/json writes %q (%s), which the schema does not name", key, raw)
			}
		}
	}
}
