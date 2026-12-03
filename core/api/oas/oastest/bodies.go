// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oastest

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

// SuccessStatuses are the 2xx statuses a module operation's documentation publishes, sorted.
// Documentation that sets no responses leaves the generic set, whose one success is 200.
func SuccessStatuses(doc api.ModuleOperationDocumentation) []string {
	responses := doc.Responses
	if responses == nil {
		responses = doc.SuccessResponses
	}
	if responses == nil {
		return []string{"200"}
	}
	var out []string
	for status := range responses {
		if strings.HasPrefix(status, "2") {
			out = append(out, status)
		}
	}
	slices.Sort(out)
	return out
}

// Body is the JSON schema a module operation's documentation publishes for status, or nil when
// it publishes none there. The generic 200 is the empty object, which has no content.
func Body(doc api.ModuleOperationDocumentation, status string) map[string]any {
	responses := doc.Responses
	if responses == nil {
		responses = doc.SuccessResponses
	}
	if responses == nil && status == "200" {
		responses = api.GenericModuleResponses()
	}
	response, _ := responses[status].(map[string]any)
	content, _ := response["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	schema, _ := media["schema"].(map[string]any)
	return schema
}

// HasContent reports whether a body names something: properties, or alternatives that each
// do. The empty object is what the generated contract renders as Record<string, never>.
func HasContent(schema map[string]any) bool {
	if alternatives, ok := schema["anyOf"].([]any); ok && len(alternatives) > 0 {
		for _, alternative := range alternatives {
			if s, _ := alternative.(map[string]any); !HasContent(s) {
				return false
			}
		}
		return true
	}
	properties, _ := schema["properties"].(map[string]any)
	return len(properties) > 0
}

// UnpublishedKeys are the keys encoding/json writes for a populated value of typ (Populated)
// that schema does not name, and, for a key holding a list of objects, the keys of its first
// row that the list's items do not name, as "key[].row_key". A body that is anyOf is checked
// alternative by alternative against types, in order.
func UnpublishedKeys(t *testing.T, schema map[string]any, types ...reflect.Type) []string {
	t.Helper()
	if alternatives, ok := schema["anyOf"].([]any); ok {
		if len(alternatives) != len(types) {
			return []string{"(the body has " + strings.Repeat("an alternative ", len(alternatives)) + "for a different number of types)"}
		}
		var out []string
		for i, typ := range types {
			alternative, _ := alternatives[i].(map[string]any)
			out = append(out, UnpublishedKeys(t, alternative, typ)...)
		}
		return out
	}
	if len(types) != 1 {
		return []string{"(the body is not anyOf, but several types answer it)"}
	}
	raw, err := json.Marshal(Populated(types[0]).Interface())
	if err != nil {
		t.Fatalf("encoding a populated %s: %v", types[0], err)
	}
	var written map[string]any
	if err := json.Unmarshal(raw, &written); err != nil {
		t.Fatalf("a populated %s writes %s, not an object: %v", types[0], raw, err)
	}
	properties, _ := schema["properties"].(map[string]any)
	var out []string
	for _, key := range sortedKeys(written) {
		property, ok := properties[key]
		if !ok {
			out = append(out, key)
			continue
		}
		rows, _ := written[key].([]any)
		if len(rows) == 0 {
			continue
		}
		row, isObject := rows[0].(map[string]any)
		if !isObject {
			continue
		}
		list, _ := property.(map[string]any)
		items, _ := list["items"].(map[string]any)
		rowProperties, _ := items["properties"].(map[string]any)
		for _, rowKey := range sortedKeys(row) {
			if _, ok := rowProperties[rowKey]; !ok {
				out = append(out, key+"[]."+rowKey)
			}
		}
	}
	return out
}

// Operation is one module operation whose answers a test pins: the success statuses its
// handler writes, each with the Go types it writes there (several make an anyOf, in order).
// A status with no types is one with no JSON body, such as a 204.
type Operation struct {
	Method, Pattern string
	Bodies          map[string][]reflect.Type
}

// CheckOperations requires of each operation that its documentation publish exactly the
// success statuses its handler writes, that each body with types have content and name every
// key those types write (UnpublishedKeys), and that a status without types publish no JSON
// body.
func CheckOperations(t *testing.T, documentation func(method, pattern string) (api.ModuleOperationDocumentation, bool), operations []Operation) {
	t.Helper()
	for _, op := range operations {
		doc, _ := documentation(op.Method, op.Pattern)
		want := make([]string, 0, len(op.Bodies))
		for status := range op.Bodies {
			want = append(want, status)
		}
		slices.Sort(want)
		if got := SuccessStatuses(doc); !slices.Equal(got, want) {
			t.Errorf("%s %s publishes the successes %v, but its handler answers %v", op.Method, op.Pattern, got, want)
		}
		for _, status := range want {
			types := op.Bodies[status]
			body := Body(doc, status)
			switch {
			case len(types) == 0 && body != nil:
				t.Errorf("%s %s %s publishes a JSON body (%v), but its handler writes none", op.Method, op.Pattern, status, body)
			case len(types) == 0:
			case !HasContent(body):
				t.Errorf("%s %s %s publishes no body (%v): the generated contract reads Record<string, never> there", op.Method, op.Pattern, status, body)
			default:
				for _, key := range UnpublishedKeys(t, body, types...) {
					t.Errorf("%s %s %s does not publish %q, which its handler writes", op.Method, op.Pattern, status, key)
				}
			}
		}
	}
}

// AlwaysWrittenKeys are the keys encoding/json writes for the zero value of typ, sorted: the
// fields it writes whatever they hold, which a body's required list names exactly.
func AlwaysWrittenKeys(t *testing.T, typ reflect.Type) []string {
	t.Helper()
	return objectKeys(t, typ, reflect.Zero(typ).Interface())
}

// Required is a schema's required list, sorted.
func Required(schema map[string]any) []string {
	var names []string
	switch list := schema["required"].(type) {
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
	return names
}
