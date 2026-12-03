// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package oastest checks a published body against what encoding/json really writes: a value
// of the handler's type with every field set is the oracle (Populated), never a walk of the
// type's fields that could share a mistake with the derivation it checks.
package oastest

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
)

// populatedDepth is how deep Populated fills nested values: a type that holds itself stops
// there with its zero value.
const populatedDepth = 6

// Populated is a value of type t with every field it can set non-zero: strings, numbers and
// booleans set, pointers, slices and maps holding one populated element, structs filled field
// by field. encoding/json then writes every key it would ever write for t, the omitempty ones
// included, so the keys of its output are the oracle a published body is compared with.
func Populated(t reflect.Type) reflect.Value {
	return populate(t, 0)
}

var populatedTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func populate(t reflect.Type, depth int) reflect.Value {
	v := reflect.New(t).Elem()
	if depth > populatedDepth {
		return v
	}
	switch t.Kind() {
	case reflect.Pointer:
		p := reflect.New(t.Elem())
		p.Elem().Set(populate(t.Elem(), depth+1))
		v.Set(p)
	case reflect.Struct:
		if t == reflect.TypeFor[time.Time]() {
			v.Set(reflect.ValueOf(populatedTime))
			return v
		}
		for i := range t.NumField() {
			if field := v.Field(i); field.CanSet() {
				field.Set(populate(t.Field(i).Type, depth+1))
			}
		}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			// Valid JSON, so a json.RawMessage marshals too; any other []byte is base64.
			v.Set(reflect.ValueOf([]byte(`"x"`)).Convert(t))
			return v
		}
		s := reflect.MakeSlice(t, 1, 1)
		s.Index(0).Set(populate(t.Elem(), depth+1))
		v.Set(s)
	case reflect.Array:
		for i := range t.Len() {
			v.Index(i).Set(populate(t.Elem(), depth+1))
		}
	case reflect.Map:
		m := reflect.MakeMap(t)
		m.SetMapIndex(populate(t.Key(), depth+1), populate(t.Elem(), depth+1))
		v.Set(m)
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Interface:
		if t.NumMethod() == 0 {
			v.Set(reflect.ValueOf("x"))
		}
	}
	return v
}

// WrittenKeys are the keys encoding/json writes for a populated value of t, which must be a
// type it writes as an object, sorted.
func WrittenKeys(t *testing.T, typ reflect.Type) []string {
	t.Helper()
	return objectKeys(t, typ, Populated(typ).Interface())
}

// WrittenRowKeys are the keys encoding/json writes for the first row of the "items" list of a
// populated value of typ (a page), sorted.
func WrittenRowKeys(t *testing.T, typ reflect.Type) []string {
	t.Helper()
	raw, err := json.Marshal(Populated(typ).Interface())
	if err != nil {
		t.Fatalf("encoding a populated %s: %v", typ, err)
	}
	var page struct {
		Items api.JSONArray[map[string]any] `json:"items"`
	}
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Items) == 0 {
		t.Fatalf("a populated %s writes %s (%v), want a page with a row", typ, raw, err)
	}
	return sortedKeys(page.Items[0])
}

func objectKeys(t *testing.T, typ reflect.Type, value any) []string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encoding a populated %s: %v", typ, err)
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("a populated %s writes %s, not an object: %v", typ, raw, err)
	}
	return sortedKeys(object)
}

func sortedKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
