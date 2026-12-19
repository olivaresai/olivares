// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"sort"
	"testing"
)

func TestBuildInventorySchemaAndRolesP30(t *testing.T) {
	inv := build()
	if inv == nil {
		t.Fatal("build() returned nil inventory")
	}
	if inv.Schema != "olivares.permissions.inventory/1" {
		t.Fatalf("Schema = %q, want %q", inv.Schema, "olivares.permissions.inventory/1")
	}
	if len(inv.Roles) != 4 {
		t.Fatalf("len(Roles) = %d, want 4 (%v)", len(inv.Roles), inv.Roles)
	}
	if len(inv.Declared) == 0 {
		t.Fatal("Declared permissions map is empty")
	}
	if len(inv.Modules) == 0 {
		t.Fatal("Modules slice is empty")
	}
}

func TestBuildInventoryDeclarationsHaveFormsAndRoleGrantsP30(t *testing.T) {
	inv := build()
	for perm, decl := range inv.Declared {
		if decl == nil {
			t.Fatalf("permission %q has nil declaration", perm)
		}
		if len(decl.Forms) == 0 {
			t.Errorf("permission %q has no declaration forms", perm)
		}
		if !sort.StringsAreSorted(decl.Forms) {
			t.Errorf("permission %q forms are not sorted: %v", perm, decl.Forms)
		}
		for _, role := range inv.Roles {
			if _, ok := decl.Grants[role]; !ok {
				t.Errorf("permission %q missing grant entry for role %q", perm, role)
			}
		}
	}
}

func TestBuildInventoryJSONRoundTripP30(t *testing.T) {
	inv := build()
	raw, err := json.Marshal(inv)
	if err != nil {
		t.Fatalf("json.Marshal(inv): %v", err)
	}
	var decoded Inventory
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(inv): %v", err)
	}
	if decoded.Schema != inv.Schema {
		t.Fatalf("decoded Schema = %q, want %q", decoded.Schema, inv.Schema)
	}
	if len(decoded.Roles) != len(inv.Roles) {
		t.Fatalf("decoded len(Roles) = %d, want %d", len(decoded.Roles), len(inv.Roles))
	}
	if len(decoded.Modules) != len(inv.Modules) {
		t.Fatalf("decoded len(Modules) = %d, want %d", len(decoded.Modules), len(inv.Modules))
	}
	if len(decoded.Declared) != len(inv.Declared) {
		t.Fatalf("decoded len(Declared) = %d, want %d", len(decoded.Declared), len(inv.Declared))
	}
}

func TestAllModulesHaveNonEmptyNamespacesP30(t *testing.T) {
	mods := allModules()
	if len(mods) == 0 {
		t.Fatal("allModules() returned no modules")
	}
	seen := map[string]bool{}
	for i, m := range mods {
		if m == nil {
			t.Fatalf("allModules()[%d] is nil", i)
		}
		ns := m.APINamespace()
		if ns == "" {
			t.Errorf("allModules()[%d] has empty APINamespace()", i)
		}
		if seen[ns] {
			t.Errorf("duplicate module namespace %q in allModules()", ns)
		}
		seen[ns] = true
	}
}
