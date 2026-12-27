// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oas

import (
	"fmt"
	"maps"
	"slices"
)

// Overlay is derived, a schema SchemaFor made from the type a handler writes, with what a
// hand-written schema says more of it: an enum, a pattern, a description, a closed object. It
// never contradicts the derived type:
//   - every key the hand-written schema sets replaces the derived one, but its properties are
//     laid over the derived properties, so a field it does not name keeps its derived schema,
//     and a property both describe is overlaid in turn (a list's rows too);
//   - where either side is an anyOf (a nullable value), the alternatives are overlaid one by
//     one; a hand-written null alternative over a value the type never leaves null is kept
//     (looser, not contradictory). A hand-written type list with null in it, such as
//     ["object", "null"], also describes a nullable value, and keeps its properties on it;
//   - the required list is what the type always writes: a hand-written required name the type
//     marks omitempty, or does not write, is not added. Over a type with no properties (a value
//     with its own MarshalJSON) the hand-written list stands;
//   - a hand-written schema that contradicts the type panics: one that forbids the null a field
//     the handler always writes may hold, one with a different number of shapes, or one of
//     another type. The documents are built in the tests and the snapshot check, which then
//     fail, so such a schema never ships.
func Overlay(derived, handwritten map[string]any) map[string]any {
	checkSameType(derived, handwritten)
	out := maps.Clone(derived)
	if out == nil {
		out = map[string]any{}
	}
	for key, value := range handwritten {
		switch key {
		case "properties":
			properties := map[string]any{}
			if own, ok := derived["properties"].(map[string]any); ok {
				maps.Copy(properties, own)
			}
			over, _ := value.(map[string]any)
			for name, property := range over {
				properties[name] = overlayProperty(name, properties[name], property)
			}
			out["properties"] = properties
		case "required":
		default:
			out[key] = value
		}
	}
	if list, ok := handwritten["required"]; ok {
		names := requiredNames(list)
		if _, typed := derived["properties"].(map[string]any); typed {
			names = requiredNames(derived["required"])
		}
		switch {
		case len(names) == 0:
			delete(out, "required")
		case isAnyList(list):
			out["required"] = Enum(names...)
		default:
			out["required"] = names
		}
	}
	return out
}

// overlayProperty is the hand-written property name over the derived one (see Overlay).
func overlayProperty(name string, derived, handwritten any) any {
	d, _ := derived.(map[string]any)
	h, _ := handwritten.(map[string]any)
	if d == nil || h == nil || isAnyValue(d) {
		return handwritten // the type says nothing to contradict: the hand-written schema stands
	}
	dShapes, dNull, dAlternatives := alternatives(d)
	hShapes, hNull, hAlternatives := alternatives(h)
	if dAlternatives || hAlternatives {
		if dNull && !hNull {
			panic(fmt.Sprintf("oas: the hand-written %q forbids the null the type writes", name))
		}
		if len(dShapes) != len(hShapes) {
			panic(fmt.Sprintf("oas: the hand-written %q has %d shapes, the type %d", name, len(hShapes), len(dShapes)))
		}
		if hNull && !hAlternatives { // its type list holds the null
			return overlayProperty(name, dShapes[0], h)
		}
		out := maps.Clone(h)
		overlaid := make([]any, 0, len(hShapes)+1)
		for i := range hShapes {
			overlaid = append(overlaid, overlayProperty(name, dShapes[i], hShapes[i]))
		}
		if hNull {
			overlaid = append(overlaid, Obj("type", "null"))
		}
		out["anyOf"] = overlaid
		return out
	}
	out := Overlay(d, h)
	dItems, _ := d["items"].(map[string]any)
	hItems, _ := h["items"].(map[string]any)
	if dItems != nil && hItems != nil {
		out["items"] = overlayProperty(name+"[]", dItems, hItems)
	}
	return out
}

// alternatives splits a schema into the shapes it allows besides null, and whether it allows
// null; anyOf reports whether it was an anyOf at all. A schema that is not an anyOf is one shape.
func alternatives(schema map[string]any) (shapes []any, null, anyOf bool) {
	list, ok := schema["anyOf"].([]any)
	if !ok {
		types, _ := schema["type"].([]any)
		return []any{schema}, schema["type"] == "null" || slices.Contains(types, any("null")), false
	}
	for _, alternative := range list {
		if a, _ := alternative.(map[string]any); a["type"] == "null" {
			null = true
			continue
		}
		shapes = append(shapes, alternative)
	}
	return shapes, null, true
}

// checkSameType panics when both schemas name a type and the hand-written one is neither the
// derived one nor a number over an integer.
func checkSameType(derived, handwritten map[string]any) {
	d, dOK := derived["type"].(string)
	h, hOK := handwritten["type"].(string)
	if dOK && hOK && d != h && (d != "integer" || h != "number") {
		panic(fmt.Sprintf("oas: a hand-written schema of type %s over a derived %s", h, d))
	}
}

// requiredNames is a required list's names, each once, sorted.
func requiredNames(list any) []string {
	var names []string
	switch list := list.(type) {
	case []string:
		names = append(names, list...)
	case []any:
		for _, name := range list {
			if s, ok := name.(string); ok {
				names = append(names, s)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// isAnyValue reports a derived schema that says nothing of the value: a type with its own
// MarshalJSON, or an interface.
func isAnyValue(schema map[string]any) bool {
	for _, key := range []string{"type", "anyOf", "properties", "items"} {
		if _, ok := schema[key]; ok {
			return false
		}
	}
	return true
}

func isAnyList(list any) bool {
	_, ok := list.([]any)
	return ok
}
