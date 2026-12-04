// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

// The committed snapshots are the Community documents: an enterprise build registers more routes.

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// stableJourneyModulePrefixes pins the module operations published as STABLE: the ones the
// product's core journeys use (sessions, provider sign-in, tool installs, approvals, publishing).
// It is a copy on purpose. core/api holds the table that drives the generator, and a pin copied from
// the code it checks cannot disagree with it; scripts/check-stable-module-operations.py pins the same
// list for the snapshot files alone. A prefix matches a path that equals it or continues it at a
// segment boundary, so ".../providers" does not match ".../provider-accounts".
var stableJourneyModulePrefixes = []string{
	"/v1/m/sessions/runs",
	"/v1/m/sessions/workspaces",
	"/v1/m/sessions/provider-profiles",
	"/v1/m/sessions/provider-accounts",
	"/v1/m/sessions/providers",
	"/v1/m/sessions/provider-presets",
	"/v1/m/sessions/usage",
	"/v1/m/agenttools/installs",
	"/v1/m/agenttools/sign-in",
	"/v1/m/governance/approvals",
	"/v1/m/gitpublish",
}

func underStableJourneyPrefix(path string) (string, bool) {
	for _, prefix := range stableJourneyModulePrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return prefix, true
		}
	}
	return "", false
}

// readSnapshotOperations returns "METHOD path" -> x-stability for the operations of one committed
// snapshot that sit under a pinned prefix.
func readSnapshotOperations(t *testing.T, file string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return pinnedOperations(t, file, raw)
}

// pinnedOperations returns "METHOD path" -> x-stability for the operations of one OpenAPI document
// (raw JSON, named for the failure) that sit under a pinned prefix.
func pinnedOperations(t *testing.T, name string, raw []byte) map[string]string {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	methods := map[string]bool{"get": true, "put": true, "post": true, "delete": true, "options": true, "head": true, "patch": true, "trace": true}
	out := map[string]string{}
	for path, item := range doc.Paths {
		if _, ok := underStableJourneyPrefix(path); !ok {
			continue
		}
		for method, rawOp := range item {
			if !methods[method] {
				continue
			}
			var op struct {
				Stability string `json:"x-stability"`
			}
			if err := json.Unmarshal(rawOp, &op); err != nil {
				t.Fatalf("parse %s %s in %s: %v", method, path, name, err)
			}
			out[strings.ToUpper(method)+" "+path] = op.Stability
		}
	}
	return out
}

// unpinnedStableModuleOperations returns "METHOD path" for every module operation (/v1/m/...) of a
// committed stable snapshot that sits under no pinned prefix: the stable set is exactly the pinned one, so
// a prefix added to the generator's table without this pin moving goes red.
func unpinnedStableModuleOperations(t *testing.T, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	methods := map[string]bool{"get": true, "put": true, "post": true, "delete": true, "options": true, "head": true, "patch": true, "trace": true}
	var out []string
	for path, item := range doc.Paths {
		if !strings.HasPrefix(path, "/v1/m/") {
			continue
		}
		if _, ok := underStableJourneyPrefix(path); ok {
			continue
		}
		for method := range item {
			if methods[method] {
				out = append(out, strings.ToUpper(method)+" "+path)
			}
		}
	}
	sort.Strings(out)
	return out
}

// TestStableOpenAPIHoldsEveryJourneyModuleOperation is the contract for the module operations the
// journeys use: web/openapi/openapi.json holds every one of them that Community offers as stable, and
// the beta document holds none. It reads the two committed files, so it goes red when an operation is
// registered under a pinned prefix and published as beta only, and when a pinned prefix names no
// operation Community serves. The committed files are the Community documents (publishedOpenAPI): an
// operation placed above Community is in neither of them, and
// TestPinnedOperationsAreStableInEveryEditionAndPublishedWhereCommunityOffersThem holds that apart.
// It reads only the Community documents and the route gate's own table, both of which the Community
// export ships; that every pinned prefix names a route the binary registers is held beside the whole
// documents, in openapi_stable_module_ops_whole_licensed_test.go, which the export withholds with them.
func TestStableOpenAPIHoldsEveryJourneyModuleOperation(t *testing.T) {
	stable := readSnapshotOperations(t, "../../web/openapi/openapi.json")
	beta := readSnapshotOperations(t, "../../web/openapi/openapi.beta.json")

	var problems []string
	for op := range beta {
		problems = append(problems, "beta only, want it in openapi.json: "+op)
	}
	for op, stability := range stable {
		if stability != "stable" {
			problems = append(problems, "in openapi.json with x-stability "+stability+", want stable: "+op)
		}
	}
	for _, op := range unpinnedStableModuleOperations(t, "../../web/openapi/openapi.json") {
		problems = append(problems, "module operation in openapi.json under no pinned prefix (only the pinned ones are stable): "+op)
	}
	// A pinned prefix names a route Community serves, or one the route gate places above Community:
	// an operation of the Community documents sits under it, or a placed route row in an edition above
	// Community refuses its reads on the whole prefix (as the usage reads at Engineer, EDITIONS U2).
	// Any other prefix names nothing Community serves and nothing the gate refuses: red.
	seen := map[string]bool{}
	for _, side := range []map[string]string{stable, beta} {
		for op := range side {
			_, path, _ := strings.Cut(op, " ")
			prefix, _ := underStableJourneyPrefix(path)
			seen[prefix] = true
		}
	}
	placedAbove := map[string]string{}
	for _, row := range api.EditionPlacedRoutes() {
		if row.Edition == license.EditionCommunity || !slices.Contains(row.Methods, http.MethodGet) {
			continue
		}
		for _, prefix := range stableJourneyModulePrefixes {
			if prefix == row.Prefix || strings.HasPrefix(prefix, row.Prefix+"/") {
				placedAbove[prefix] = row.Edition + " (" + row.Capability + ")"
			}
		}
	}
	var placed []string
	for _, prefix := range stableJourneyModulePrefixes {
		switch where, ok := placedAbove[prefix]; {
		case seen[prefix]:
		case ok:
			placed = append(placed, prefix+" at "+where)
		default:
			problems = append(problems, "no operation under "+prefix+" in the Community documents, and no route row places its reads above Community; the pin names a route Community does not serve")
		}
	}
	sort.Strings(placed)
	t.Logf("pinned prefixes the route gate places above Community, so in neither Community document: %s", strings.Join(placed, ", "))
	if len(problems) == 0 {
		return
	}
	sort.Strings(problems)
	const shown = 15
	extra := 0
	if len(problems) > shown {
		extra = len(problems) - shown
		problems = problems[:shown]
	}
	msg := strings.Join(problems, "\n  ")
	if extra > 0 {
		msg += "\n  ... and " + strconv.Itoa(extra) + " more"
	}
	t.Fatalf("%d module operations the journeys use are %d stable, %d beta only:\n  %s\nrun `task web:codegen` after promoting them in core/api/stable_module_operations.go",
		len(stable)+len(beta), len(stable), len(beta), msg)
}

// TestStableModulePrefixTableIsExactlyThePin holds the generator's table (core/api) to this file's pin,
// both ways: a prefix added to or dropped from the table without the pin moving goes red here, before
// any snapshot is regenerated.
func TestStableModulePrefixTableIsExactlyThePin(t *testing.T) {
	got := api.StableModulePathPrefixes()
	want := append([]string(nil), stableJourneyModulePrefixes...)
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("core/api stable module prefixes = %q; the pin is %q", got, want)
	}
}

// TestPinnedOperationsAreStableInEveryEditionAndPublishedWhereCommunityOffersThem keeps «stable» and
// «published in the Community document» apart. Every operation under a pinned prefix that the binary
// registers is STABLE, in every edition: the stable document the binary builds (stableOpenAPIDocument,
// before the Community projection) stamps each one x-stability: stable. The committed openapi.json is
// the Community projection of that document, so it holds such an operation exactly when
// api.CommunityPublishes says Community offers it, and the beta document never holds it. An operation
// placed above Community (the shared provider create, Engineer) stays stable and is simply not in the
// Community document.
func TestPinnedOperationsAreStableInEveryEditionAndPublishedWhereCommunityOffersThem(t *testing.T) {
	doc, err := stableOpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	built := pinnedOperations(t, "the stable document the binary builds", raw)
	committed := readSnapshotOperations(t, "../../web/openapi/openapi.json")
	beta := readSnapshotOperations(t, "../../web/openapi/openapi.beta.json")

	var problems, withheld []string
	for op, stability := range built {
		if stability != "stable" {
			problems = append(problems, "built with x-stability "+stability+", want stable in every edition: "+op)
		}
		if _, ok := beta[op]; ok {
			problems = append(problems, "in the committed beta document, want it in no beta document: "+op)
		}
		method, path, _ := strings.Cut(op, " ")
		_, published := committed[op]
		switch offered := api.CommunityPublishes(method, path); {
		case offered && !published:
			problems = append(problems, "Community offers it and the committed openapi.json does not hold it: "+op)
		case !offered && published:
			problems = append(problems, "placed above Community and still in the committed openapi.json: "+op)
		case !offered:
			withheld = append(withheld, op)
		}
	}
	for op := range committed {
		if _, ok := built[op]; !ok {
			problems = append(problems, "in the committed openapi.json and not registered by the binary: "+op)
		}
	}
	sort.Strings(withheld)
	t.Logf("%d pinned operations are stable; %d of them are placed above Community and left out of its document: %s",
		len(built), len(withheld), strings.Join(withheld, ", "))
	if len(problems) > 0 {
		sort.Strings(problems)
		t.Fatalf("stable and published-in-Community disagree:\n  %s\nrun `task web:codegen` after changing a placement (core/api/edition_routes.go) or a prefix",
			strings.Join(problems, "\n  "))
	}
}
