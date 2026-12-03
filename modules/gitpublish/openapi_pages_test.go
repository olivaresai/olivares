// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"net/http"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// A row of a list requires what the same type requires read alone: the required list
// derived from a type is what encoding/json always writes for it, in a list as much as in a
// single read. The targets and a target's intents are checked against their single reads; an
// intent's observations, which have none, against their type.
func TestAListRowRequiresWhatItsTypeAlwaysWrites(t *testing.T) {
	body := func(method, pattern string) map[string]any {
		doc, _ := (&Module{}).OperationDocumentation(method, pattern)
		return oastest.Body(doc, "200")
	}
	for _, list := range []struct {
		pattern string
		single  map[string]any
	}{
		{"/targets", body(http.MethodGet, "/targets/{id}")},
		{"/intents", body(http.MethodGet, "/intents/{id}")},
		{"/intents/{id}/observations", oas.SchemaFor[observationDTO]()},
	} {
		want := requiredOf(list.single)
		if len(want) == 0 {
			t.Errorf("GET %s: the row's type requires nothing read alone, so there is nothing to compare", list.pattern)
			continue
		}
		properties, _ := body(http.MethodGet, list.pattern)["properties"].(map[string]any)
		items, _ := properties["items"].(map[string]any)
		row, _ := items["items"].(map[string]any)
		if got := requiredOf(row); !slices.Equal(got, want) {
			t.Errorf("GET %s: a row requires %v, but its type always writes %v", list.pattern, got, want)
		}
	}
}

// requiredOf is the sorted required list of a JSON object schema.
func requiredOf(schema map[string]any) []string {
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
