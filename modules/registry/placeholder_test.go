// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package registry

import (
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/modules/schema"
	"github.com/olivaresai/olivares/sdk"
)

// licensedTable: a Community build answers the withheld rows with placeholders.
const licensedTable = false

// The access map is Olivares AI Engineer and the Community export withholds its package:
// the Community table holds its namespace under its own name and nothing else, no route,
// no permission, no schema.
func TestCommunityBuildHoldsTheAccessMapPlaceholder(t *testing.T) {
	modules, err := Build(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range modules {
		if m.APINamespace() != "accessmap" {
			continue
		}
		if name := m.(sdk.Module).Descriptor().Name; name != "olivares.access-map" {
			t.Errorf("accessmap is held under %q, want olivares.access-map", name)
		}
		var reg countingRegistrar
		m.APIRoutes(&reg)
		if reg.routes != 0 || len(m.Permissions()) != 0 {
			t.Errorf("the Community build serves the access map: %d routes, permissions %v", reg.routes, m.Permissions())
		}
		if _, ok := m.(runtime.SchemaProvider); ok {
			t.Error("the access map's placeholder registers a schema")
		}
		return
	}
	t.Fatal("the Community build holds no accessmap namespace")
}

// Every row the export withholds is held by its placeholder, and something refuses there: the
// route gate, by its title and paid edition, or the refusal the row keeps (the refusal that
// clients know stays as it is).
func TestCommunityBuildHoldsAPlaceholderForEveryWithheldRow(t *testing.T) {
	modules, err := Build(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	held := map[string]bool{}
	for _, m := range modules {
		switch m.(type) {
		case *placeholder, *tablePlaceholder, *retiringPlaceholder:
			held[m.APINamespace()] = true
		}
	}
	for _, spec := range modulespec.All() {
		withheld := slices.Contains(withheldNamespaces, spec.Namespace)
		if held[spec.Namespace] != withheld {
			t.Errorf("%s: placeholder %v, withheld from the export %v", spec.Namespace, held[spec.Namespace], withheld)
		}
		if withheld && ((spec.Title == "" && spec.Refusal == nil) || spec.Edition == "community") {
			t.Errorf("withheld %s has no title, no refusal or no paid edition, so nothing would refuse there", spec.Namespace)
		}
		if spec.Title != "" && spec.Refusal != nil {
			t.Errorf("%s has a title and a refusal: the route gate would answer before its refusal", spec.Namespace)
		}
		if r := spec.Refusal; r != nil && (r.Status < 400 || r.Code == "" || r.Message == "") {
			t.Errorf("%s keeps an incomplete refusal %+v", spec.Namespace, *r)
		}
	}
}

// A withheld module that owns tables keeps them in a Community build: its placeholder
// registers what modules/schema declares for it, and only a placeholder of such a module
// registers anything.
func TestCommunityPlaceholderRegistersTheWithheldModuleTables(t *testing.T) {
	modules, err := Build(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range modules {
		ns := m.APINamespace()
		if !slices.Contains(withheldNamespaces, ns) {
			continue
		}
		_, declared := schema.For(ns)
		sp, provides := m.(runtime.SchemaProvider)
		if declared != provides {
			t.Errorf("%s: modules/schema declares tables %v, placeholder registers a schema %v", ns, declared, provides)
			continue
		}
		if !provides {
			continue
		}
		kinds := kindOwners{namespace: ns, owner: map[string]string{}}
		if err := sp.RegisterSchema(&kinds); err != nil {
			t.Fatalf("%s: %v", ns, err)
		}
		if len(kinds.owner) == 0 {
			t.Errorf("%s: the placeholder registers no table", ns)
		}
	}
}

// Regression test for A3-007: untitled Business placeholders receive human-readable
// fallback titles (never blank or leading-space descriptions), and an empty Edition
// never causes a slice-bounds panic.
func TestPlaceholderDescriptorFallbackTitleAndEmptyEdition(t *testing.T) {
	for _, spec := range modulespec.All() {
		if !slices.Contains(withheldNamespaces, spec.Namespace) {
			continue
		}
		d := placeholderFor(spec).(sdk.Module).Descriptor()
		if strings.TrimSpace(d.Title) == "" {
			t.Errorf("%s: placeholder Title is empty", spec.Namespace)
		}
		if strings.HasPrefix(d.Description, " ") {
			t.Errorf("%s: placeholder Description starts with a leading space: %q", spec.Namespace, d.Description)
		}
		if !strings.HasPrefix(d.Description, d.Title+" is part of Olivares AI ") {
			t.Errorf("%s: placeholder Description = %q, want prefix %q", spec.Namespace, d.Description, d.Title+" is part of Olivares AI ")
		}
	}

	// Empty Edition must not panic on slice indexing.
	empty := (&placeholder{spec: modulespec.Spec{Name: "olivares.custom", Namespace: "custom"}}).Descriptor()
	if empty.Title != "custom" {
		t.Errorf("empty-title fallback = %q, want %q", empty.Title, "custom")
	}
	if empty.Description != "custom is part of Olivares AI. This build holds only its namespace." {
		t.Errorf("empty-edition Description = %q", empty.Description)
	}
}
