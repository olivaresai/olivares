// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/modulespec"
)

// editionModules is a module selection whose state each case sets: which modules are
// selected, run and hold data now, and the last selection it was asked to save.
type editionModules struct {
	state map[string]api.ModuleStateDTO
	saved []string
}

func (m *editionModules) ModuleSelection(context.Context) (api.ModuleSelectionDTO, error) {
	out := api.ModuleSelectionDTO{}
	for _, st := range m.state {
		out.Modules = append(out.Modules, st)
	}
	return out, nil
}

func (m *editionModules) SelectModules(_ context.Context, _ auth.Principal, selected []string) (api.ModuleSelectionDTO, error) {
	m.saved = slices.Clone(selected)
	return api.ModuleSelectionDTO{}, nil
}

// The module save checks the edition. A Community server turning
// on a module placed above Community (modules.json edition) is refused with 403 edition_required
// and the edition's refusal sentence, and nothing is saved. What is on already stays on, and a
// module whose tables hold rows and whose placement keeps them readable below its edition
// (reads_below) may be turned on, so what a person stored stays readable and removable.
func TestModuleSaveRefusesAModuleAboveTheRunningEdition(t *testing.T) {
	communityGate := func(method, pattern string) error {
		return api.EditionRouteRefusal(license.EditionCommunity, method, pattern)
	}
	for _, c := range []struct {
		name     string
		gate     func(method, pattern string) error
		state    map[string]api.ModuleStateDTO
		selected []string
		// want is the refusal: capability, edition and message; empty when the save goes through.
		capability, edition, message string
	}{
		{name: "an Engineer module turned on", gate: communityGate,
			state:      map[string]api.ModuleStateDTO{"sessions": {Name: "sessions", Selected: true}},
			selected:   []string{"sessions", "accessmap"},
			capability: "accessmap", edition: "engineer", message: "The access map is part of Olivares AI Engineer."},
		{name: "a Business module without a title turned on", gate: communityGate,
			state:      map[string]api.ModuleStateDTO{"sessions": {Name: "sessions", Selected: true}},
			selected:   []string{"sessions", "orchestration"},
			capability: "orchestration", edition: "business", message: "The orchestration module is part of Olivares AI Business."},
		// Every paid module that stores data reads below its edition (2026-11-15): one that
		// holds rows may be turned on to read them, with a title or without one.
		{name: "stored evals turned on to read them", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"evals": {Name: "evals", HoldsData: true}},
			selected: []string{"evals"}},
		{name: "a stored Business module without a title turned on to read it", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"reporting": {Name: "reporting", HoldsData: true}},
			selected: []string{"reporting"}},
		// The rows the engine writes itself while the module is off are not what a person stored:
		// the spend ledger every session adds to does not open FinOps.
		{name: "FinOps holding only the engine's spend ledger", gate: communityGate,
			state:      map[string]api.ModuleStateDTO{"finops": {Name: "finops", HoldsData: true, EngineRowsOnly: true}},
			selected:   []string{"finops"},
			capability: "finops", edition: "business", message: "The finops module is part of Olivares AI Business."},
		{name: "FinOps holding what a person stored", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"finops": {Name: "finops", HoldsData: true}},
			selected: []string{"finops"}},
		{name: "the stored session cockpit turned on to read it", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"session-cockpit": {Name: "session-cockpit", HoldsData: true}},
			selected: []string{"session-cockpit"}},
		// A computed view stores nothing of its own: turning it on would serve the capability.
		{name: "a computed view that holds rows stays closed", gate: communityGate,
			state:      map[string]api.ModuleStateDTO{"accessmap": {Name: "accessmap", HoldsData: true}},
			selected:   []string{"accessmap"},
			capability: "accessmap", edition: "engineer", message: "The access map is part of Olivares AI Engineer."},
		{name: "an Engineer module already selected stays on", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"skills": {Name: "skills", Selected: true}, "documents": {Name: "documents"}},
			selected: []string{"skills", "documents"}},
		{name: "an Engineer module another one keeps running", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"sourcescope": {Name: "sourcescope", Running: true}},
			selected: []string{"sourcescope"}},
		{name: "stored knowledge turned on to read it", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"knowledge": {Name: "knowledge", HoldsData: true}},
			selected: []string{"knowledge"}},
		{name: "a module with a read every edition serves", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"observability": {Name: "observability"}},
			selected: []string{"observability"}},
		// The catalog's one open route only retires stored requests (rule 2.5). Below Business an
		// empty catalog stays closed; one that holds requests or entries may be turned on to
		// reject or remove them; one already on stays on after a Business license lapses.
		{name: "an empty catalog turned on below Business", gate: communityGate,
			state:      map[string]api.ModuleStateDTO{"catalog": {Name: "catalog"}},
			selected:   []string{"catalog"},
			capability: "catalog", edition: "business", message: "The catalog is part of Olivares AI Business."},
		{name: "a catalog holding stored requests turned on to reject them", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"catalog": {Name: "catalog", HoldsData: true}},
			selected: []string{"catalog"}},
		{name: "a catalog already on stays on after the license lapses", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"catalog": {Name: "catalog", Selected: true, Running: true}},
			selected: []string{"catalog"}},
		{name: "a Community module turned on", gate: communityGate,
			state:    map[string]api.ModuleStateDTO{"documents": {Name: "documents"}},
			selected: []string{"documents"}},
		// An engine with no edition gate (an embedder, or a test that exercises every module at
		// the edition that holds it) checks no edition, for routes and for the selection alike.
		{name: "no edition gate", gate: nil,
			state:    map[string]api.ModuleStateDTO{"accessmap": {Name: "accessmap"}},
			selected: []string{"accessmap"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			modules := &editionModules{state: c.state}
			h := newHarnessOpts(t, func(o *api.Options) {
				o.ModuleSelection = modules
				o.EditionRouteGate = c.gate
			})
			r := h.do("PUT", "/v1/console/modules", h.adminLogin(), map[string]any{"selected": c.selected}, nil)
			if c.capability == "" {
				if r.code != http.StatusOK || !slices.Equal(modules.saved, c.selected) {
					t.Fatalf("PUT /v1/console/modules %v = %d %s, saved %v; want 200 and the selection saved", c.selected, r.code, r.raw, modules.saved)
				}
				return
			}
			e, _ := r.body["error"].(map[string]any)
			if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["capability"] != c.capability ||
				e["edition"] != c.edition || e["message"] != c.message {
				t.Fatalf("PUT /v1/console/modules %v = %d %s; want 403 edition_required, capability %s, edition %s, %q",
					c.selected, r.code, r.raw, c.capability, c.edition, c.message)
			}
			if modules.saved != nil {
				t.Fatalf("a refused selection was saved: %v", modules.saved)
			}
		})
	}
}

// Every Business module that is off and holds nothing is refused below Business alike: none is
// turned on to answer a refusal on each of its routes.
func TestModuleSaveRefusesEveryBusinessModuleBelowBusiness(t *testing.T) {
	seen := 0
	for _, spec := range modulespec.All() {
		if spec.Edition != license.EditionBusiness || !spec.Selectable {
			continue
		}
		seen++
		for _, edition := range []string{license.EditionCommunity, license.EditionEngineer} {
			modules := &editionModules{state: map[string]api.ModuleStateDTO{spec.Namespace: {Name: spec.Namespace}}}
			h := newHarnessOpts(t, func(o *api.Options) {
				o.ModuleSelection = modules
				o.EditionRouteGate = func(method, pattern string) error { return api.EditionRouteRefusal(edition, method, pattern) }
			})
			r := h.do("PUT", "/v1/console/modules", h.adminLogin(), map[string]any{"selected": []string{spec.Namespace}}, nil)
			e, _ := r.body["error"].(map[string]any)
			if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != license.EditionBusiness || modules.saved != nil {
				t.Errorf("%s turned on under %s = %d %s, saved %v; want 403 edition_required business and nothing saved", spec.Namespace, edition, r.code, r.raw, modules.saved)
			}
		}
	}
	if seen < 10 {
		t.Fatalf("only %d Business modules were asked", seen)
	}
}

// A build that does not carry a placed capability registers none of its routes. The route
// gate still answers a signed-in request for one from its table of names, with the same
// refusal a registered route of it would get; a verb the table does not place there, and a
// path no row places, stay the router's 404.
func TestTheRouteGateAnswersAPlacedPathNoRouteServes(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionCommunity, method, pattern)
		}
	})
	admin := h.adminLogin()
	for _, path := range []string{"/v1/m/sessions/channels", "/v1/m/sessions/channels/c1/grants"} {
		r := h.do("POST", path, admin, map[string]any{"name": "ops"}, nil)
		e, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != "engineer" ||
			e["capability"] != "channels" || e["message"] != "Messaging between agents and people is part of Olivares AI Engineer." {
			t.Errorf("POST %s = %d %s; want 403 edition_required naming engineer and channels", path, r.code, r.raw)
		}
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/m/sessions/channels"}, // the table places the channel writes; this test build refuses no read
		{"POST", "/v1/no-such-route"},
	} {
		r := h.do(c.method, c.path, admin, map[string]any{}, nil)
		e, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusNotFound || e["code"] != "not_found" {
			t.Errorf("%s %s = %d %s; want the router's 404 not_found", c.method, c.path, r.code, r.raw)
		}
	}
}
