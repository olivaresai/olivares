// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// TestCommittedCommunityDocumentsCarryNoPaidRoute fails when a committed Community API
// document describes an operation placed above Community. The web client and the SDKs are
// generated from these two files, so a paid route here reaches every Community client too.
func TestCommittedCommunityDocumentsCarryNoPaidRoute(t *testing.T) {
	for _, name := range []string{"openapi.json", "openapi.beta.json"} {
		raw, err := os.ReadFile("../../web/openapi/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Paths map[string]map[string]json.RawMessage `json:"paths"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		operations := 0
		var paid []string
		for path, item := range doc.Paths {
			for method := range item {
				if !operationMethods[strings.ToUpper(method)] {
					continue
				}
				operations++
				if !CommunityPublishes(method, path) {
					paid = append(paid, strings.ToUpper(method)+" "+path)
				}
			}
		}
		if operations == 0 {
			t.Fatalf("%s describes no operation: the check would pass on nothing", name)
		}
		sort.Strings(paid)
		if len(paid) > 0 {
			t.Errorf("web/openapi/%s describes %d operation(s) placed above Community, first %v\n"+
				"regenerate it with the Community build (`task web:codegen`)", name, len(paid), paid[:min(len(paid), 10)])
		}
	}
}

// TestCommunityPublishesFollowsThePlacement pins the predicate to rows of the placement
// tables, one per kind, so a change to how it reads them is a red test.
func TestCommunityPublishesFollowsThePlacement(t *testing.T) {
	for _, tc := range []struct {
		method, pattern string
		want            bool
	}{
		{"GET", "/v1/agents", true},
		{"GET", "/v1/m/sessions/runs", true},
		// A placedRoutes row places the verbs it names. Single sign-on's reads and removals are
		// not carried by the Community build (communityUndescribed).
		{"PUT", "/v1/console/sso", false},
		{"GET", "/v1/console/sso", false},
		{"DELETE", "/v1/console/sso", false},
		{"GET", "/v1/console/sso/tenants/{tenant}/idps/{alias}", false},
		{"POST", "/v1/agent-groups", false},
		{"GET", "/v1/agent-groups", true},
		{"POST", "/v1/m/governance/rbac/grants", false},
		{"GET", "/v1/m/governance/rbac/grants", true},
		// Only the carrying build can read or remove these stored Business policies.
		{"GET", "/v1/m/governance/pdp/versions/{revision}", false},
		{"DELETE", "/v1/m/governance/pdp/active", false},
		{"GET", "/v1/m/governance/rbac/inheritance-filters", false},
		{"DELETE", "/v1/m/governance/rbac/inheritance-filters/{id}", false},
		{"GET", "/v1/m/consoleviews/views", true},
		{"POST", "/v1/m/sourcescope/access-requests", false},
		{"POST", "/v1/m/sourcescope/access-requests/{id}/approve", false},
		{"POST", "/v1/m/sourcescope/posture-requests/{id}/reject", false},
		{"POST", "/v1/m/sourcescope/posture-requests/{id}/approve", false},
		{"GET", "/v1/m/consoleviews/access-requests", false},
		{"POST", "/v1/m/consoleviews/access-requests", false},
		{"GET", "/v1/m/sessions/cockpit", false},
		{"get", "/v1/m/identity/wif", false},
		{"GET", "/v1/m/identity/sso", true},
		// Every verb of the non-human identity lifecycle. Remediating a stored identity stays
		// open in the licensed build, and the Community build answers it only with its 501 stub.
		{"GET", "/v1/m/governance/nhi", false},
		{"PUT", "/v1/m/governance/nhi/{ref}/policy", false},
		{"POST", "/v1/m/governance/nhi/{ref}/rotate", false},
		{"POST", "/v1/m/governance/nhi/{ref}/offboard", false},
		{"POST", "/v1/m/governance/nhi/{ref}/offboard/finalize", false},
		// The one exact route: creating a shared provider account.
		{"POST", "/v1/m/sessions/provider-accounts", false},
		{"GET", "/v1/m/sessions/provider-accounts", true},
		{"POST", "/v1/m/sessions/provider-accounts/{id}/sign-in", true},
		// A module placed above Community, its reads below included.
		{"GET", "/v1/m/finops/spend", false},
		{"GET", "/v1/m/compliance/oscal/profiles", false},
		{"DELETE", "/v1/m/catalog/entries/{id}", false},
		// Work items (K2), channels (K3) and routine policies (R6): the writes are Engineer;
		// the Community documents omit the stored work-item and channel operations.
		{"POST", "/v1/m/sessions/work-items", false},
		{"PATCH", "/v1/m/sessions/work-items/{id}", false},
		{"GET", "/v1/m/sessions/work-items/{id}", false},
		{"DELETE", "/v1/m/sessions/work-items/{id}/dependencies/{dep_id}", false},
		{"GET", "/v1/m/sessions/work-items/{id}/session-attachments", false},
		{"PUT", "/v1/m/sessions/work-items/{id}/session-attachments/{ref}", false},
		{"DELETE", "/v1/m/sessions/work-items/{id}/session-attachments/{ref}", false},
		{"POST", "/v1/m/sessions/channels", false},
		{"PUT", "/v1/m/sessions/inbox/cursors/personal/{recipient}", false},
		{"GET", "/v1/m/sessions/inbox", false},
		{"POST", "/v1/m/sessions/decision-requests/{id}/responses", false},
		{"GET", "/v1/m/sessions/decisions/{id}", false},
		{"POST", "/v1/m/governance/routine-policies", false},
		{"GET", "/v1/m/governance/routine-policies", false},
		{"GET", "/v1/m/governance/routine-policies/{id}", false},
		{"GET", "/v1/m/governance/routine-policies/posture", false},
		{"DELETE", "/v1/m/governance/routine-policies/{id}", false},
		// Connections (X8), break-glass (R22), shared vaults (X7), tool version rings (FL4) and
		// the directory roster sync (I5): Business capabilities the Community build holds nothing
		// of, so it answers each route only with its refusal stub and describes none of them.
		{"GET", "/v1/m/sessions/connections", false},
		{"PUT", "/v1/m/sessions/connections/{name}", false},
		{"DELETE", "/v1/m/sessions/connections/{name}/grants/{workspace}", false},
		{"POST", "/v1/m/sessions/connections/{name}/test", false},
		{"PUT", "/v1/m/sessions/connections/{name}/subjects/{kind}/{id}", false},
		{"GET", "/v1/m/governance/breakglass/{id}/uses", false},
		{"POST", "/v1/m/governance/breakglass/consume", false},
		{"GET", "/v1/m/governance/vaults", false},
		{"DELETE", "/v1/m/governance/vaults/{id}/shares", false},
		{"GET", "/v1/m/sessions/tool-rings", false},
		{"POST", "/v1/m/sessions/tool-rings/{driver}/rollback", false},
		{"POST", "/v1/m/governance/roster/sync", false},
		// How the console looks: its styling is Engineer (V16) and the organization's branding
		// Business (V17), and the Community build answers every route only with that refusal.
		{"GET", "/v1/console/styling", false},
		{"PUT", "/v1/console/styling", false},
		{"DELETE", "/v1/console/branding", false},
		{"PUT", "/v1/console/branding/assets/{slot}", false},
		{"GET", "/v1/branding/assets/{slot}", false},
		// The inbound SCIM server (I7) is Business: the Community build answers every route
		// 501 naming Business, and describes none.
		{"GET", "/v1/scim/v2/Users", false},
		{"POST", "/v1/scim/v2/Users", false},
		{"GET", "/v1/scim/v2/ServiceProviderConfig", false},
		{"PATCH", "/v1/scim/v2/Groups/{id}", false},
		{"POST", "/v1/scim/v2/Events", false},
		// Registering a managed agent identity is the joiner of the non-human identity lifecycle
		// (M5); binding an agent to a stored identity is Engineer (M4, identity-binding), and
		// unbinding it stays in every edition.
		{"POST", "/v1/m/governance/agents", false},
		{"POST", "/v1/m/governance/agents/{agentID}/identity", false},
		{"DELETE", "/v1/m/governance/agents/{agentID}/identity", true},
		// The proof of origin and supply-chain evidence of the running binary, read through an Engineer module (V9).
		{"GET", "/v1/m/observability/attestation", true},
		{"GET", "/v1/m/observability/supply-chain", true},
		// The masked references to provider keys, listed through the Engineer models module
		// (P7); registering one stays Engineer.
		{"GET", "/v1/m/models/keys", true},
		{"POST", "/v1/m/models/keys", false},
		{"GET", "/v1/m/observability/traces", false},
	} {
		if got := CommunityPublishes(tc.method, tc.pattern); got != tc.want {
			t.Errorf("CommunityPublishes(%s, %s) = %v, want %v", tc.method, tc.pattern, got, tc.want)
		}
	}
}

// TestCommunityUndescribedStaysOpenInTheGate pins the table of routes the Community build
// answers only with its refusal stub: the three remediation routes of a stored non-human
// identity, and every route of connections (X8), break-glass (R22), shared
// vaults (X7), tool version rings (FL4), the directory roster sync (I5), access requests (R23),
// session and folder sharing (K4), a work item's session attachments (K2), FinOps' stored
// definitions and records (U4b, U5), the completion of a stored source removal, the console's
// look (V16, V17) and the inbound SCIM server (I7). The gate refuses none of them in any build, so the licensed build keeps
// serving them as it does today; the two M7 rows sit under a placed prefix and are open routes
// of the gate for that reason.
func TestCommunityUndescribedStaysOpenInTheGate(t *testing.T) {
	var got []string
	for _, r := range communityUndescribed {
		got = append(got, r.methods+" "+r.prefix)
		for _, method := range strings.Fields(r.methods) {
			if err := EditionRouteRefusal(license.EditionCommunity, method, r.prefix); err != nil {
				t.Errorf("the route gate refuses %s %s below its edition (%v): the licensed build would stop serving it without a license", method, r.prefix, err)
			}
		}
	}
	want := []string{
		"POST /v1/m/governance/nhi/{ref}/rotate",
		"POST /v1/m/governance/nhi/{ref}/offboard",
		"GET PUT DELETE POST /v1/m/sessions/connections",
		"GET POST /v1/m/governance/breakglass",
		"GET POST PUT DELETE /v1/m/governance/vaults",
		"GET PUT POST /v1/m/sessions/tool-rings",
		"POST /v1/m/governance/roster/sync",
		"GET HEAD DELETE /v1/m/sessions/templates",
		"GET HEAD DELETE /v1/m/sessions/work-items",
		"GET HEAD DELETE /v1/m/sessions/leases",
		"GET HEAD DELETE /v1/m/sessions/decisions",
		"GET HEAD DELETE /v1/m/sessions/work-events",
		"GET HEAD DELETE /v1/m/sessions/work-stream",
		"GET HEAD DELETE /v1/m/sessions/channels",
		"GET HEAD DELETE /v1/m/sessions/inbox",
		"GET HEAD DELETE /v1/m/sessions/messages",
		"GET HEAD DELETE /v1/m/sessions/deliveries",
		"GET HEAD DELETE /v1/m/sessions/handoffs",
		"GET HEAD DELETE /v1/m/sessions/decision-requests",
		"GET HEAD DELETE /v1/m/sessions/protocol-binding-specs",
		"GET HEAD DELETE /v1/m/sessions/protocol-bindings",
		"GET HEAD DELETE /v1/m/sessions/schedules",
		"GET HEAD DELETE /v1/m/sessions/bridges",
		"GET HEAD DELETE /v1/m/governance/routine-policies",
		"GET HEAD DELETE /v1/m/finops/cost-centers",
		"GET HEAD DELETE /v1/m/finops/model-rates",
		"GET HEAD /v1/m/finops/outcomes",
		"GET HEAD /v1/m/finops/statements",
		"GET HEAD DELETE /v1/m/governance/pdp",
		"GET HEAD DELETE /v1/m/governance/rbac/inheritance-filters",
		"POST /v1/m/sourcescope/posture-requests/{id}/reject",
		"POST /v1/m/sourcescope/posture-requests/{id}/approve",
		"GET HEAD POST /v1/m/consoleviews/access-requests",
		"GET POST /v1/m/sessions/runs/{ref}/shares",
		"GET POST /v1/m/sessions/shares",
		"GET POST DELETE /v1/m/sessions/workspaces/{ref}/shares",
		"GET PUT /v1/m/sessions/share-links",
		"POST /v1/m/catalog/instances/{id}/transition",
		"GET POST PUT DELETE /v1/m/governance/guardian",
		"GET HEAD DELETE /v1/m/sessions/work-items/{id}/session-attachments",
		"GET HEAD DELETE /v1/console/sso",
		"GET PUT DELETE /v1/console/styling",
		"GET PUT DELETE /v1/console/branding",
		"GET /v1/branding/assets",
		"GET HEAD POST PUT PATCH DELETE /v1/scim/v2",
		"POST /v1/ssf/events",
		"GET HEAD DELETE /v1/m/sessions/usage/limits",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("communityUndescribed = %v, want %v (one row covers offboard/finalize by prefix)", got, want)
	}
	for _, r := range communityUndescribed[:2] {
		open := false
		for _, o := range openRoutes {
			open = open || (o.prefix == r.prefix && o.methods == r.methods)
		}
		if !open {
			t.Errorf("%s %s is not an open route of the gate: the licensed build would stop serving it without a license", r.methods, r.prefix)
		}
	}
	for _, route := range []string{"/v1/m/governance/nhi/{ref}/rotate", "/v1/m/governance/nhi/{ref}/offboard", "/v1/m/governance/nhi/{ref}/offboard/finalize"} {
		if err := EditionRouteRefusal(license.EditionCommunity, "POST", route); err != nil {
			t.Errorf("the route gate refuses POST %s below Business: %v", route, err)
		}
	}
}

// Stored per-person usage limits remain readable (GET/HEAD) and removable (DELETE) when
// a paid license lapses, while writes (PUT/POST) and computed usage page reads
// (/v1/m/sessions/usage) stay gated at Engineer.
func TestUsageLimitsLapsedLicenseReadsAndDeletesOpen(t *testing.T) {
	for _, openOp := range [][2]string{
		{http.MethodGet, "/v1/m/sessions/usage/limits"},
		{http.MethodHead, "/v1/m/sessions/usage/limits"},
		{http.MethodDelete, "/v1/m/sessions/usage/limits/{id}"},
	} {
		if err := EditionRouteRefusal(license.EditionCommunity, openOp[0], openOp[1]); err != nil {
			t.Errorf("%s %s below Engineer = %v, want open for lapsed-license read/remove", openOp[0], openOp[1], err)
		}
		if CommunityPublishes(openOp[0], openOp[1]) {
			t.Errorf("CommunityPublishes(%s, %s) = true, want false (Community carries no spend-limit store)", openOp[0], openOp[1])
		}
	}
	for _, gatedOp := range [][2]string{
		{http.MethodPut, "/v1/m/sessions/usage/limits"},
		{http.MethodPost, "/v1/m/sessions/usage/limits"},
		{http.MethodGet, "/v1/m/sessions/usage"},
		{http.MethodHead, "/v1/m/sessions/usage"},
		{http.MethodGet, "/v1/m/sessions/usage/connections"},
		{http.MethodGet, "/v1/m/sessions/usage/secrets"},
	} {
		err := EditionRouteRefusal(license.EditionCommunity, gatedOp[0], gatedOp[1])
		var ed *EditionRequiredError
		if !errors.As(err, &ed) || ed.Edition != license.EditionEngineer || ed.Capability != "usage" {
			t.Errorf("%s %s below Engineer = %v, want edition_required naming Engineer (usage)", gatedOp[0], gatedOp[1], err)
		}
		if err := EditionRouteRefusal(license.EditionEngineer, gatedOp[0], gatedOp[1]); err != nil {
			t.Errorf("%s %s at Engineer = %v, want open", gatedOp[0], gatedOp[1], err)
		}
	}
}

// TestEveryStableOperationHasADescription holds the stable document the binary builds, its
// operations above Community included, to a description each. The description gate reads the
// committed Community document, so an operation that document leaves out reaches the tables
// only through its catalog row; a new one without a row is caught here.
func TestEveryStableOperationHasADescription(t *testing.T) {
	paths := OpenAPIDocument()["paths"].(map[string]any)
	for path, raw := range paths {
		for method := range raw.(map[string]any) {
			key := strings.ToUpper(method) + " " + path
			if !operationMethods[strings.ToUpper(method)] {
				continue
			}
			if operationDescriptions[key] == "" {
				t.Errorf("%s has no description: add a row to scripts/openapi-op-catalog.tsv and regenerate", key)
			}
		}
	}
}

// TestCommunityOpenAPIDropsWhatOnlyPaidOperationsReach checks the projection on a small
// document: a paid verb goes, its path stays while a Community verb remains, a path left
// with none goes, and a schema only the dropped operations reached goes with them.
func TestCommunityOpenAPIDropsWhatOnlyPaidOperationsReach(t *testing.T) {
	ref := func(name string) map[string]any {
		return map[string]any{"$ref": "#/components/schemas/" + name}
	}
	body := func(name string) map[string]any {
		return map[string]any{"requestBody": map[string]any{"content": map[string]any{
			"application/json": map[string]any{"schema": ref(name)}}}}
	}
	doc := map[string]any{
		"openapi": "3.1.0",
		"paths": map[string]any{
			"/v1/agent-groups": map[string]any{
				"parameters": []any{},
				"get":        map[string]any{"responses": map[string]any{"200": ref("Shared")}},
				"post":       body("SSOInput"),
			},
			"/v1/console/sso/test": map[string]any{"post": body("SSOInput")},
			"/v1/m/finops/spend":   map[string]any{"get": body("Spend")},
		},
		"components": map[string]any{
			"schemas": map[string]any{
				"Shared":   map[string]any{"type": "object"},
				"SSOInput": map[string]any{"properties": map[string]any{"nested": ref("Nested")}},
				"Nested":   map[string]any{"type": "string"},
				"Spend":    map[string]any{"type": "object"},
				"Unused":   map[string]any{"type": "object"},
			},
			"securitySchemes": map[string]any{"bearerAuth": map[string]any{}},
		},
	}
	got := CommunityOpenAPI(doc)
	paths := got["paths"].(map[string]any)
	if len(paths) != 1 {
		t.Fatalf("paths = %v, want only /v1/agent-groups", paths)
	}
	groups := paths["/v1/agent-groups"].(map[string]any)
	if _, ok := groups["post"]; ok {
		t.Error("POST /v1/agent-groups is placed above Community and was kept")
	}
	if _, ok := groups["get"]; !ok {
		t.Error("GET /v1/agent-groups is Community and was dropped")
	}
	if _, ok := groups["parameters"]; !ok {
		t.Error("the path's parameters were dropped with the paid verb")
	}
	components := got["components"].(map[string]any)
	schemas := components["schemas"].(map[string]any)
	for _, name := range []string{"Shared", "Unused"} {
		if _, ok := schemas[name]; !ok {
			t.Errorf("schema %s was dropped; only a schema reached by dropped operations alone may go", name)
		}
	}
	for _, name := range []string{"SSOInput", "Nested", "Spend"} {
		if _, ok := schemas[name]; ok {
			t.Errorf("schema %s is reached only by dropped operations and was kept", name)
		}
	}
	if _, ok := components["securitySchemes"]; !ok {
		t.Error("the security schemes were dropped")
	}
	if len(doc["paths"].(map[string]any)) != 3 || len(doc["components"].(map[string]any)["schemas"].(map[string]any)) != 5 {
		t.Error("CommunityOpenAPI changed the document it was given")
	}
}
