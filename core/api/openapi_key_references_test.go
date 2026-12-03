// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// EDITIONS P7: the governed references to provider keys (a masked hint, never a secret) are
// every edition's. The committed Community document describes their list, and each row it
// describes is the reference alone: the masked hint, never the secret or its length.
func TestTheCommunityDocumentDescribesTheMaskedKeyReferences(t *testing.T) {
	raw, err := os.ReadFile("../../web/openapi/openapi.beta.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	resolve := func(v any) any {
		if ref, _ := docAt(v, "$ref").(string); strings.HasPrefix(ref, "#/components/schemas/") {
			return docAt(doc, "components", "schemas", strings.TrimPrefix(ref, "#/components/schemas/"))
		}
		return v
	}
	get := docAt(doc, "paths", "/v1/m/models/keys", "get")
	if get == nil {
		t.Fatal("web/openapi/openapi.beta.json does not describe GET /v1/m/models/keys")
	}
	page := resolve(docAt(get, "responses", "200", "content", "application/json", "schema"))
	row := resolve(docAt(resolve(docAt(page, "properties", "items")), "items"))
	properties, _ := docAt(row, "properties").(map[string]any)
	var names []string
	for name := range properties {
		names = append(names, name)
		if strings.Contains(name, "secret") || strings.Contains(name, "len") {
			t.Errorf("a key reference row describes %q: it carries the masked hint only", name)
		}
	}
	slices.Sort(names)
	want := []string{"created_at", "ext_id", "hint", "id", "name", "owner_ref", "provider_ref", "ref_kind", "status", "workspace_ref"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("a key reference row describes %v, want %v", names, want)
	}
}
