// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oas

import (
	"encoding"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
)

// SchemaFor is the JSON schema of what encoding/json writes for a value of type T, so a route
// publishes the body its handler really writes and a field added to the type is published
// with it. A struct is an object with a property per field encoding/json writes, chosen by its
// rules: an embedded struct's fields in its place, the shallowest of two of the same name
// winning, a tagged one beating an untagged one at the same depth, and two left at the same
// depth both dropped. A field without omitempty or omitzero is always written, so it is
// required, and a pointer such a field holds may be null; a field promoted through an embedded
// pointer is not written while that pointer is nil, so it is not required. A slice is an array (encoding/json
// writes a nil one as null; the handlers this documents write empty slices), a map an object
// of its values and time.Time a date-time string. A type with its own MarshalJSON, as
// json.RawMessage and api.JSONArray, writes what it decides, so it is any value unless the
// route says more with an override; a type with MarshalText is a string. The object
// stays open: a handler may add a key the type does not name.
func SchemaFor[T any]() map[string]any {
	return SchemaOf(reflect.TypeFor[T]())
}

// SchemaOf is SchemaFor for a reflected type.
func SchemaOf(t reflect.Type) map[string]any {
	return schemaOf(t, map[reflect.Type]bool{})
}

var (
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
	timeType          = reflect.TypeFor[time.Time]()
)

func implements(t, iface reflect.Type) bool {
	return t.Implements(iface) || reflect.PointerTo(t).Implements(iface)
}

func schemaOf(t reflect.Type, seen map[reflect.Type]bool) map[string]any {
	switch {
	case t == timeType:
		return Obj("type", "string", "format", "date-time")
	case t.Kind() == reflect.Pointer:
		return schemaOf(t.Elem(), seen)
	case implements(t, jsonMarshalerType):
		return Obj() // it writes what it decides: any value, unless an override says more
	case implements(t, textMarshalerType):
		return Obj("type", "string")
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8:
		return Obj("type", "string", "format", "byte")
	case t.Kind() == reflect.Slice || t.Kind() == reflect.Array:
		return Obj("type", "array", "items", schemaOf(t.Elem(), seen))
	}
	switch t.Kind() {
	case reflect.Bool:
		return Obj("type", "boolean")
	case reflect.Int, reflect.Int64, reflect.Uint, reflect.Uint64, reflect.Uintptr:
		return Obj("type", "integer", "format", "int64")
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Uint8, reflect.Uint16, reflect.Uint32:
		return Obj("type", "integer", "format", "int32")
	case reflect.Float32, reflect.Float64:
		return Obj("type", "number")
	case reflect.String:
		return Obj("type", "string")
	case reflect.Map:
		return Obj("type", "object", "additionalProperties", schemaOf(t.Elem(), seen))
	case reflect.Struct:
		if seen[t] {
			return Obj("type", "object") // a type that holds itself: published once, open below
		}
		seen[t] = true
		defer delete(seen, t)
		properties := map[string]any{}
		var required []string
		for _, f := range jsonFields(t) {
			schema := schemaOf(f.typ, seen)
			if f.quoted {
				schema = Obj("type", "string")
			}
			if f.typ.Kind() == reflect.Pointer && !f.omitted {
				schema = Obj("anyOf", []any{schema, Obj("type", "null")})
			}
			properties[f.name] = schema
			if !f.omitted && !f.behindPointer {
				required = append(required, f.name)
			}
		}
		schema := Obj("type", "object", "properties", properties)
		if len(required) > 0 {
			slices.Sort(required)
			schema["required"] = required
		}
		return schema
	}
	return Obj() // an interface or anything else: any value
}

// jsonField is one field encoding/json writes for a struct.
type jsonField struct {
	name            string
	tagged          bool
	index           []int
	typ             reflect.Type
	omitted, quoted bool
	// behindPointer: the field is promoted through an embedded pointer, which encoding/json
	// skips with all its fields when it is nil. Such a field may be absent, so it is not
	// required, but it is not nullable for that: when written, it is written as its type is.
	behindPointer bool
}

// jsonFields are the fields encoding/json writes for struct type t, selected as its typeFields
// selects them: breadth first through the structs embedded without a name, then, for each
// name, the field at the smallest depth, a tagged one before an untagged one at that depth,
// and none when two remain equal.
func jsonFields(t reflect.Type) []jsonField {
	type level struct {
		typ           reflect.Type
		index         []int
		behindPointer bool
	}
	var fields []jsonField
	next := []level{{typ: t}}
	var count map[reflect.Type]int
	nextCount := map[reflect.Type]int{t: 1}
	visited := map[reflect.Type]bool{}
	for len(next) > 0 {
		current := next
		next = nil
		count, nextCount = nextCount, map[reflect.Type]int{}
		for _, l := range current {
			if visited[l.typ] {
				continue
			}
			visited[l.typ] = true
			for i := range l.typ.NumField() {
				sf := l.typ.Field(i)
				if sf.Anonymous {
					inner := sf.Type
					if inner.Kind() == reflect.Pointer {
						inner = inner.Elem()
					}
					if !sf.IsExported() && inner.Kind() != reflect.Struct {
						continue
					}
				} else if !sf.IsExported() {
					continue
				}
				tag := sf.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name, options, _ := strings.Cut(tag, ",")
				if !validTagName(name) {
					name = ""
				}
				index := append(slices.Clone(l.index), i)
				ft := sf.Type
				if ft.Name() == "" && ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if name != "" || !sf.Anonymous || ft.Kind() != reflect.Struct {
					option := func(o string) bool { return slices.Contains(strings.Split(options, ","), o) }
					field := jsonField{name: name, tagged: name != "", index: index, typ: sf.Type,
						omitted: option("omitempty") || option("omitzero"), behindPointer: l.behindPointer}
					if field.name == "" {
						field.name = sf.Name
					}
					switch ft.Kind() {
					case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
						reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
						reflect.Float32, reflect.Float64, reflect.String:
						field.quoted = option("string")
					}
					fields = append(fields, field)
					if count[l.typ] > 1 {
						// The same struct twice at this depth: its fields annihilate each other.
						fields = append(fields, field)
					}
					continue
				}
				nextCount[ft]++
				if nextCount[ft] == 1 {
					next = append(next, level{typ: ft, index: index,
						behindPointer: l.behindPointer || sf.Type.Kind() == reflect.Pointer})
				}
			}
		}
	}
	slices.SortStableFunc(fields, func(a, b jsonField) int {
		switch {
		case a.name != b.name:
			return strings.Compare(a.name, b.name)
		case len(a.index) != len(b.index):
			return len(a.index) - len(b.index)
		case a.tagged != b.tagged:
			if a.tagged {
				return -1
			}
			return 1
		}
		return slices.Compare(a.index, b.index)
	})
	var out []jsonField
	for i := 0; i < len(fields); {
		j := i + 1
		for j < len(fields) && fields[j].name == fields[i].name {
			j++
		}
		group := fields[i:j]
		if len(group) == 1 || len(group[0].index) != len(group[1].index) || group[0].tagged != group[1].tagged {
			out = append(out, group[0])
		}
		i = j
	}
	return out
}

// validTagName is encoding/json's isValidTag: a name of letters, digits and the punctuation
// it allows. A tag name it refuses is ignored, and the field keeps its Go name.
func validTagName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		switch {
		case strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", c):
		case !unicode.IsLetter(c) && !unicode.IsDigit(c):
			return false
		}
	}
	return true
}
