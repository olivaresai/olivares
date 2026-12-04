// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// The enforcement operations (the agent identity binding, decision replay, the kill switch, the
// guardian, agent risk profiles and session secrets) publish every success their handlers
// answer, each with the body the handler's Go type writes: a create answers 201, a removal 204
// with no body, a re-enable waiting for approval 202, and no body is the empty object.
//
// GET /emerging-identity-standards is not here: its handler writes a map literal, so there is
// no Go type to derive its body from.
func TestTheEnforcementOperationsPublishTheirBodies(t *testing.T) {
	one := func(t reflect.Type) map[string][]reflect.Type { return map[string][]reflect.Type{"200": {t}} }
	removed := map[string][]reflect.Type{"204": nil}
	stop := reflect.TypeFor[killSwitchDTO]()
	risk := reflect.TypeFor[agentRiskProfileDTO]()
	secret := reflect.TypeFor[sessionSecretDTO]()
	oastest.CheckOperations(t, (&Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodPost, Pattern: "/agents/{agentID}/identity", Bodies: one(reflect.TypeFor[bindResponse]())},
		{Method: http.MethodDelete, Pattern: "/agents/{agentID}/identity", Bodies: removed},
		{Method: http.MethodPost, Pattern: "/decisions/replay", Bodies: one(reflect.TypeFor[ReconstructResult]())},
		{Method: http.MethodGet, Pattern: "/decisions/{id}/reconstruct", Bodies: one(reflect.TypeFor[ReconstructResult]())},
		{Method: http.MethodGet, Pattern: "/killswitch", Bodies: one(reflect.TypeFor[listResponse[killSwitchDTO]]())},
		{Method: http.MethodGet, Pattern: "/killswitch/state", Bodies: one(reflect.TypeFor[killSwitchStateDTO]())},
		{Method: http.MethodPost, Pattern: "/killswitch", Bodies: map[string][]reflect.Type{"201": {stop}}},
		{Method: http.MethodGet, Pattern: "/killswitch/{id}", Bodies: one(stop)},
		{Method: http.MethodPost, Pattern: "/killswitch/{id}/reenable", Bodies: map[string][]reflect.Type{"200": {stop}, "202": {reflect.TypeFor[reenablePendingDTO]()}}},
		{Method: http.MethodPost, Pattern: "/killswitch/{id}/review", Bodies: one(stop)},
		{Method: http.MethodGet, Pattern: "/killswitch/{id}/evidence", Bodies: one(reflect.TypeFor[ksEvidencePack]())},
		{Method: http.MethodGet, Pattern: "/agent-risk-profiles", Bodies: one(reflect.TypeFor[listResponse[agentRiskProfileDTO]]())},
		{Method: http.MethodPost, Pattern: "/agent-risk-profiles/classify", Bodies: one(risk)},
		{Method: http.MethodGet, Pattern: "/agent-risk-profiles/{id}", Bodies: one(risk)},
		{Method: http.MethodPut, Pattern: "/agent-risk-profiles/{id}/tier", Bodies: one(risk)},
		{Method: http.MethodPost, Pattern: "/agent-risk-profiles/{id}/review", Bodies: one(risk)},
		{Method: http.MethodGet, Pattern: "/session-secrets", Bodies: one(reflect.TypeFor[listResponse[sessionSecretDTO]]())},
		{Method: http.MethodPut, Pattern: "/session-secrets", Bodies: one(secret)},
		{Method: http.MethodGet, Pattern: "/session-secrets/{id}", Bodies: one(secret)},
		{Method: http.MethodDelete, Pattern: "/session-secrets/{id}", Bodies: removed},
		{Method: http.MethodPut, Pattern: "/session-secrets/{id}/grants", Bodies: one(secret)},
		{Method: http.MethodDelete, Pattern: "/session-secrets/{id}/grants", Bodies: removed},
	})
}

// Registering a session secret and granting it are Olivares AI Engineer (core/api
// edition_routes.go, session-secrets): they say so, and publish the 403 edition_required a
// Community build answers, with the shared Error schema. A grant to a group is Business.
func TestTheSessionSecretWritesSayTheirEdition(t *testing.T) {
	for _, pattern := range []string{"/session-secrets", "/session-secrets/{id}/grants"} {
		doc, _ := (&Module{}).OperationDocumentation(http.MethodPut, pattern)
		if got := doc.Extensions["x-olivares-edition"]; got != "engineer" {
			t.Errorf("PUT %s x-olivares-edition = %v, want engineer", pattern, got)
		}
		success, _ := doc.Responses["200"].(map[string]any)
		if description, _ := success["description"].(string); !strings.Contains(description, "Olivares AI Engineer") {
			t.Errorf("PUT %s 200 says %q, want it to name Olivares AI Engineer", pattern, description)
		}
		refusal, _ := doc.Responses["403"].(map[string]any)
		description, _ := refusal["description"].(string)
		content, _ := refusal["content"].(map[string]any)
		media, _ := content["application/json"].(map[string]any)
		schema, _ := media["schema"].(map[string]any)
		if !strings.Contains(description, "edition_required") || schema["$ref"] != "#/components/schemas/Error" {
			t.Errorf("PUT %s 403 = %v, want edition_required with the shared Error schema", pattern, refusal)
		}
	}
	// A grant to a group is Olivares AI Business (session_secrets.go: session-secret-groups),
	// refused in an Engineer build too: the grant's 200 and 403 say so, as POST /rbac/grants does.
	doc, _ := (&Module{}).OperationDocumentation(http.MethodPut, "/session-secrets/{id}/grants")
	success, _ := doc.Responses["200"].(map[string]any)
	if description, _ := success["description"].(string); !strings.Contains(description, "Olivares AI Business") {
		t.Errorf("the grant's 200 says %q, want it to say a grant to a group is Olivares AI Business", description)
	}
	refusal, _ := doc.Responses["403"].(map[string]any)
	if description, _ := refusal["description"].(string); !strings.Contains(description, "session-secret-groups") || !strings.Contains(description, "Olivares AI Business") {
		t.Errorf("the grant's 403 says %q, want it to name session-secret-groups and Olivares AI Business", description)
	}
}

// A listed kill switch, guardian rule or action, risk profile or session secret requires what
// its type requires read alone: the handlers write listResponse[Row], whose rows always carry
// every field without omitempty (a kill switch its id, scope_kind and status among them).
func TestTheEnforcementPagesRequireWhatTheirRowsWrite(t *testing.T) {
	for _, p := range []struct {
		pattern string
		row     map[string]any
	}{
		{"/killswitch", oas.SchemaFor[killSwitchDTO]()},
		{"/agent-risk-profiles", oas.SchemaFor[agentRiskProfileDTO]()},
		{"/session-secrets", oas.SchemaFor[sessionSecretDTO]()},
	} {
		doc, ok := (&Module{}).OperationDocumentation(http.MethodGet, p.pattern)
		if !ok {
			t.Errorf("GET %s is not documented", p.pattern)
			continue
		}
		success, _ := doc.Responses["200"].(map[string]any)
		content, _ := success["content"].(map[string]any)
		media, _ := content["application/json"].(map[string]any)
		page, _ := media["schema"].(map[string]any)
		properties, _ := page["properties"].(map[string]any)
		items, _ := properties["items"].(map[string]any)
		item, _ := items["items"].(map[string]any)
		want, _ := p.row["required"].([]string)
		if len(want) == 0 {
			t.Fatalf("GET %s: the row type requires nothing; the check would prove nothing", p.pattern)
		}
		if got := item["required"]; !reflect.DeepEqual(got, want) {
			t.Errorf("GET %s: a listed row requires %v, want %v (what the row type always writes)", p.pattern, got, want)
		}
	}
}
