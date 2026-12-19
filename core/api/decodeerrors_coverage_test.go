// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

type coverageCustomJSON string

func (c *coverageCustomJSON) UnmarshalJSON(data []byte) error {
	*c = coverageCustomJSON(string(data))
	return nil
}

type coverageCyclicSlice []coverageCyclicSlice

func TestRequestBodyErrorMessage_Coverage(t *testing.T) {
	inner := errors.New("raw decoder detail")
	fieldErr := &requestBodyFieldError{message: `invalid value for field "count"`, cause: inner}

	if got := fieldErr.Error(); got != `invalid value for field "count"` {
		t.Fatalf("Error() = %q, want %q", got, `invalid value for field "count"`)
	}
	if !errors.Is(fieldErr, inner) {
		t.Fatal("Unwrap() did not expose cause")
	}

	cases := []struct {
		name     string
		err      error
		fallback string
		want     string
	}{
		{
			name:     "direct field error",
			err:      fieldErr,
			fallback: "invalid request body",
			want:     `invalid request body: invalid value for field "count"`,
		},
		{
			name:     "wrapped field error",
			err:      fmt.Errorf("decode failed: %w", fieldErr),
			fallback: "bad payload",
			want:     `bad payload: invalid value for field "count"`,
		},
		{
			name:     "plain error retains fallback",
			err:      errors.New("json: cannot unmarshal string into Go struct field Foo.Bar of type int"),
			fallback: "invalid request body",
			want:     "invalid request body",
		},
		{
			name:     "nil error retains fallback",
			err:      nil,
			fallback: "invalid request body",
			want:     "invalid request body",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RequestBodyErrorMessage(tc.err, tc.fallback); got != tc.want {
				t.Fatalf("RequestBodyErrorMessage() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClassifyRequestBodyError_Coverage(t *testing.T) {
	type nested struct {
		Count int `json:"count"`
	}
	type payload struct {
		Name   string             `json:"name"`
		Nested nested             `json:"nested"`
		Items  []int              `json:"items"`
		Custom coverageCustomJSON `json:"custom"`
		ByNum  map[int]string     `json:"by_num"`
	}

	decodeStrict := func(body string, dst any) error {
		dec := json.NewDecoder(strings.NewReader(body))
		dec.DisallowUnknownFields()
		return dec.Decode(dst)
	}

	t.Run("type mismatch on top-level field", func(t *testing.T) {
		body := `{"name":123}`
		var dst payload
		err := decodeStrict(body, &dst)
		classified := classifyRequestBodyError(err, []byte(body), &dst)
		got := RequestBodyErrorMessage(classified, "invalid body")
		want := `invalid body: invalid value for field "name"`
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("type mismatch on nested field", func(t *testing.T) {
		body := `{"nested":{"count":"nope"}}`
		var dst payload
		err := decodeStrict(body, &dst)
		classified := classifyRequestBodyError(err, []byte(body), &dst)
		got := RequestBodyErrorMessage(classified, "invalid body")
		want := `invalid body: invalid value for field "nested.count"`
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("type mismatch on slice element", func(t *testing.T) {
		body := `{"items":[1,"bad",3]}`
		var dst payload
		idx := strings.Index(body, `"bad"`)
		err := &json.UnmarshalTypeError{
			Value:  "string",
			Type:   reflect.TypeFor[int](),
			Offset: int64(idx + len(`"bad"`)),
			Struct: "payload",
			Field:  "items",
		}
		classified := classifyRequestBodyError(err, []byte(body), &dst)
		got := RequestBodyErrorMessage(classified, "invalid body")
		want := `invalid body: invalid value for field "items[1]"`
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("type mismatch on root value uses dollar path", func(t *testing.T) {
		body := `[]`
		var dst payload
		err := decodeStrict(body, &dst)
		classified := classifyRequestBodyError(err, []byte(body), &dst)
		got := RequestBodyErrorMessage(classified, "invalid body")
		want := `invalid body: invalid value for field "$"`
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("unknown top-level field", func(t *testing.T) {
		body := `{"extra":true}`
		var dst payload
		err := decodeStrict(body, &dst)
		classified := classifyRequestBodyError(err, []byte(body), &dst)
		got := RequestBodyErrorMessage(classified, "invalid body")
		want := `invalid body: unknown field "extra"`
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("unknown nested field after custom unmarshaler sibling", func(t *testing.T) {
		body := `{"custom":{"ignored":1},"nested":{"bogus":2}}`
		var dst payload
		err := decodeStrict(body, &dst)
		classified := classifyRequestBodyError(err, []byte(body), &dst)
		got := RequestBodyErrorMessage(classified, "invalid body")
		want := `invalid body: unknown field "nested.bogus"`
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("wrapped mismatch error is not reclassified", func(t *testing.T) {
		body := `{"name":123}`
		var dst payload
		err := decodeStrict(body, &dst)
		wrapped := fmt.Errorf("outer: %w", err)
		classified := classifyRequestBodyError(wrapped, []byte(body), &dst)
		if classified != wrapped {
			t.Fatalf("expected wrapped error to pass through unchanged, got %v", classified)
		}
	})

	t.Run("non-matching error passes through unchanged", func(t *testing.T) {
		sentinel := errors.New("syntax failure")
		var dst payload
		if got := classifyRequestBodyError(sentinel, []byte(`{`), &dst); got != sentinel {
			t.Fatalf("got %v, want sentinel", got)
		}
	})
}

func TestRequestBodyUsesCustomDecoder_Coverage(t *testing.T) {
	type dotted struct {
		DottedVal coverageCustomJSON `json:"a.b"`
		PlainVal  string             `json:"plain"`
	}
	type wrapper struct {
		Direct   coverageCustomJSON   `json:"direct"`
		Ptr      *coverageCustomJSON  `json:"ptr"`
		Slice    []coverageCustomJSON `json:"slice"`
		MapVal   map[string]string    `json:"map_val"`
		Cycle    coverageCyclicSlice  `json:"cycle"`
		Dotted   dotted               `json:"dotted"`
		Exported int
	}

	cases := []struct {
		name  string
		typ   reflect.Type
		field string
		want  bool
	}{
		{name: "nil type", typ: nil, field: "", want: true},
		{name: "plain struct empty field", typ: reflect.TypeFor[wrapper](), field: "", want: false},
		{name: "direct custom unmarshaler", typ: reflect.TypeFor[wrapper](), field: "direct", want: true},
		{name: "pointer custom unmarshaler", typ: reflect.TypeFor[wrapper](), field: "ptr", want: true},
		{name: "slice of custom unmarshaler", typ: reflect.TypeFor[wrapper](), field: "slice", want: true},
		{name: "plain map field", typ: reflect.TypeFor[wrapper](), field: "map_val", want: false},
		{name: "cyclic container has no custom decoder", typ: reflect.TypeFor[wrapper](), field: "cycle", want: false},
		{name: "dotted json tag resolves to custom", typ: reflect.TypeFor[dotted](), field: "a.b", want: true},
		{name: "nested plain field", typ: reflect.TypeFor[wrapper](), field: "dotted.plain", want: false},
		{name: "go field name fallback", typ: reflect.TypeFor[wrapper](), field: "Exported", want: false},
		{name: "unknown field returns true", typ: reflect.TypeFor[wrapper](), field: "does_not_exist", want: true},
		{name: "non-struct with remaining field returns true", typ: reflect.TypeFor[string](), field: "sub", want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := requestBodyUsesCustomDecoder(tc.typ, tc.field); got != tc.want {
				t.Fatalf("requestBodyUsesCustomDecoder(%v, %q) = %v, want %v", tc.typ, tc.field, got, tc.want)
			}
		})
	}
}

func TestJSONMemberPathAndQuotedPath_Coverage(t *testing.T) {
	memberCases := []struct {
		parent string
		name   string
		want   string
	}{
		{parent: "", name: "alpha", want: "alpha"},
		{parent: "root", name: "child_2", want: "root.child_2"},
		{parent: "", name: "", want: `[""]`},
		{parent: "root", name: "", want: `root[""]`},
		{parent: "root", name: "has-dash", want: `root["has-dash"]`},
		{parent: "", name: "0leading", want: `["0leading"]`},
		{parent: "root", name: "a\nb", want: `root["a\nb"]`},
	}

	for _, tc := range memberCases {
		if got := jsonMemberPath(tc.parent, tc.name); got != tc.want {
			t.Errorf("jsonMemberPath(%q, %q) = %q, want %q", tc.parent, tc.name, got, tc.want)
		}
	}

	short := quotedJSONPath("a.b")
	if short != `"a.b"` {
		t.Fatalf("quotedJSONPath short = %q, want %q", short, `"a.b"`)
	}

	longInput := strings.Repeat("x", 300)
	longQuoted := quotedJSONPath(longInput)
	wantLong := `"` + strings.Repeat("x", 256) + `\u2026"`
	if longQuoted != wantLong {
		t.Fatalf("quotedJSONPath long = %q, want %q", longQuoted, wantLong)
	}
}

func TestJSONFieldType_Coverage(t *testing.T) {
	type deepEmbedded struct {
		Shadowed int `json:"shadowed"`
		Unique   int `json:"unique"`
	}
	type ambigA struct {
		Dup int
	}
	type ambigB struct {
		Dup string
	}
	type taggedVsUntaggedA struct {
		Mix int `json:"Mix"`
	}
	type taggedVsUntaggedB struct {
		Mix string
	}
	type sample struct {
		deepEmbedded
		ambigA
		ambigB
		taggedVsUntaggedA
		taggedVsUntaggedB
		Shadowed   string `json:"shadowed"`
		Ignored    int    `json:"-"`
		InvalidTag bool   `json:"\"bad"` //nolint:staticcheck // intentional malformed json tag test
		CaseField  int64  `json:"CamelCase"`
		unexported string //nolint:unused // intentional unexported field for reflection test
	}

	typ := reflect.TypeFor[sample]()

	cases := []struct {
		name string
		key  string
		want reflect.Type
	}{
		{name: "shallower field shadows embedded", key: "shadowed", want: reflect.TypeFor[string]()},
		{name: "promoted unique field", key: "unique", want: reflect.TypeFor[int]()},
		{name: "ambiguous equal-depth fields return nil", key: "Dup", want: nil},
		{name: "tagged beats untagged at equal depth", key: "Mix", want: reflect.TypeFor[int]()},
		{name: "json dash is ignored", key: "Ignored", want: nil},
		{name: "invalid json tag falls back to Go name", key: "InvalidTag", want: reflect.TypeFor[bool]()},
		{name: "case-insensitive fallback", key: "camelcase", want: reflect.TypeFor[int64]()},
		{name: "unexported field is ignored", key: "unexported", want: nil},
		{name: "absent key returns nil", key: "missing", want: nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jsonFieldType(typ, tc.key); got != tc.want {
				t.Fatalf("jsonFieldType(%q) = %v, want %v", tc.key, got, tc.want)
			}
		})
	}
}

func TestJSONErrorPath_MaxDepthAndInterfaceSkip_Coverage(t *testing.T) {
	// Exceeding path length 256 skips the value and returns "".
	dec := json.NewDecoder(bytes.NewReader([]byte(`{"a":1}`)))
	if got := jsonErrorPath(dec, nil, strings.Repeat("p", 257), "a", 0); got != "" {
		t.Fatalf("expected empty path beyond depth limit, got %q", got)
	}

	// Interface destination on unknown-field search (offset 0) skips the value.
	dec2 := json.NewDecoder(bytes.NewReader([]byte(`{"a":1}`)))
	if got := jsonErrorPath(dec2, reflect.TypeFor[any](), "", "a", 0); got != "" {
		t.Fatalf("expected empty path for interface destination, got %q", got)
	}
}
