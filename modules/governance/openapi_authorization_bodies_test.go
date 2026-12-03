// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// The authorization operations (the identity inventory, policies, the policy decision point and
// RBAC) publish every success their handlers answer, each with the body the handler's Go type
// writes: a create answers 201 and a removal 204 with no body, never the generic 200, and no
// body is the empty object.
// The writes placed above Community are checked in TestTheEditionPlacedAuthorizationWrites.
func TestTheAuthorizationOperationsPublishTheirBodies(t *testing.T) {
	one := func(t reflect.Type) map[string][]reflect.Type { return map[string][]reflect.Type{"200": {t}} }
	created := func(t reflect.Type) map[string][]reflect.Type { return map[string][]reflect.Type{"201": {t}} }
	removed := map[string][]reflect.Type{"204": nil}
	policy := reflect.TypeFor[policyDTO]()
	oastest.CheckOperations(t, (&Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodGet, Pattern: "/identities", Bodies: one(reflect.TypeFor[listResponse[identityDTO]]())},
		{Method: http.MethodGet, Pattern: "/groups", Bodies: one(reflect.TypeFor[listResponse[groupDTO]]())},
		{Method: http.MethodGet, Pattern: "/groups/{ref}/members", Bodies: one(reflect.TypeFor[membersResponse]())},
		{Method: http.MethodGet, Pattern: "/bindings", Bodies: one(reflect.TypeFor[listResponse[bindingDTO]]())},
		{Method: http.MethodGet, Pattern: "/policies", Bodies: one(reflect.TypeFor[listResponse[policyDTO]]())},
		{Method: http.MethodPost, Pattern: "/policies", Bodies: created(policy)},
		{Method: http.MethodGet, Pattern: "/policies/{id}", Bodies: one(policy)},
		{Method: http.MethodPut, Pattern: "/policies/{id}", Bodies: one(policy)},
		{Method: http.MethodDelete, Pattern: "/policies/{id}", Bodies: removed},
		{Method: http.MethodPost, Pattern: "/pdp/validate", Bodies: one(reflect.TypeFor[pdpValidateResult]())},
		{Method: http.MethodPost, Pattern: "/pdp/explain", Bodies: one(reflect.TypeFor[pdpDecision]())},
		{Method: http.MethodPost, Pattern: "/pdp/dry-run", Bodies: one(reflect.TypeFor[pdpDecision]())},
		{Method: http.MethodGet, Pattern: "/pdp/versions", Bodies: one(reflect.TypeFor[listResponse[revisionDTO]]())},
		{Method: http.MethodGet, Pattern: "/pdp/versions/{revision}", Bodies: one(reflect.TypeFor[revisionDTO]())},
		{Method: http.MethodGet, Pattern: "/pdp/active", Bodies: one(reflect.TypeFor[pdpActivePolicy]())},
		{Method: http.MethodDelete, Pattern: "/pdp/active", Bodies: one(reflect.TypeFor[pdpPublishResult]())},
		{Method: http.MethodGet, Pattern: "/pdp/tests", Bodies: one(reflect.TypeFor[pdpTestStatus]())},
		{Method: http.MethodPost, Pattern: "/pdp/publish", Bodies: one(reflect.TypeFor[pdpPublishResult]())},
		{Method: http.MethodPost, Pattern: "/pdp/rollback", Bodies: one(reflect.TypeFor[pdpRollbackResult]())},
		{Method: http.MethodGet, Pattern: "/rbac/catalog", Bodies: one(reflect.TypeFor[catalogDTO]())},
		{Method: http.MethodGet, Pattern: "/rbac/roles", Bodies: one(reflect.TypeFor[listResponse[customRoleDTO]]())},
		{Method: http.MethodGet, Pattern: "/rbac/roles/{name}", Bodies: one(reflect.TypeFor[customRoleDTO]())},
		{Method: http.MethodDelete, Pattern: "/rbac/roles/{name}", Bodies: removed},
		{Method: http.MethodGet, Pattern: "/rbac/permission-groups", Bodies: one(reflect.TypeFor[listResponse[permGroupDTO]]())},
		{Method: http.MethodGet, Pattern: "/rbac/permission-groups/{name}", Bodies: one(reflect.TypeFor[permGroupDTO]())},
		{Method: http.MethodDelete, Pattern: "/rbac/permission-groups/{name}", Bodies: removed},
		{Method: http.MethodGet, Pattern: "/rbac/grants", Bodies: one(reflect.TypeFor[listResponse[scopedGrantDTO]]())},
		{Method: http.MethodGet, Pattern: "/rbac/grants/{id}", Bodies: one(reflect.TypeFor[scopedGrantDTO]())},
		{Method: http.MethodDelete, Pattern: "/rbac/grants/{id}", Bodies: removed},
		{Method: http.MethodGet, Pattern: "/rbac/inheritance-filters", Bodies: one(reflect.TypeFor[listResponse[inheritanceFilterDTO]]())},
		{Method: http.MethodPost, Pattern: "/rbac/inheritance-filters", Bodies: created(reflect.TypeFor[inheritanceFilterDTO]())},
		{Method: http.MethodGet, Pattern: "/rbac/inheritance-filters/{id}", Bodies: one(reflect.TypeFor[inheritanceFilterDTO]())},
		{Method: http.MethodDelete, Pattern: "/rbac/inheritance-filters/{id}", Bodies: removed},
		{Method: http.MethodGet, Pattern: "/rbac/delegation-authority", Bodies: one(reflect.TypeFor[delegationAuthorityDTO]())},
	})
}

// The authorization writes placed above Community say their edition, as GET /v1/m/sessions/usage
// does, and publish the refusal this build answers:
//   - POST /rbac/grants is Olivares AI Engineer (core/api edition_routes.go, folder-grants):
//     201 with the grant where an edition holds it, 403 edition_required here;
//   - creating and changing a custom role or a permission group is Olivares AI Business: 201 or
//     200 with the role or group (the Community customRoleDTO and permGroupDTO) in that build,
//     501 here (rbac_authoring_noenterprise.go).
//
// Each success names every key its type writes; each refusal is the shared Error schema.
func TestTheEditionPlacedAuthorizationWrites(t *testing.T) {
	grant := reflect.TypeFor[scopedGrantDTO]()
	role := reflect.TypeFor[customRoleDTO]()
	group := reflect.TypeFor[permGroupDTO]()
	oastest.CheckOperations(t, (&Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodPost, Pattern: "/rbac/grants", Bodies: map[string][]reflect.Type{"201": {grant}}},
		{Method: http.MethodPost, Pattern: "/rbac/roles", Bodies: map[string][]reflect.Type{"201": {role}}},
		{Method: http.MethodPut, Pattern: "/rbac/roles/{name}", Bodies: map[string][]reflect.Type{"200": {role}}},
		{Method: http.MethodPost, Pattern: "/rbac/permission-groups", Bodies: map[string][]reflect.Type{"201": {group}}},
		{Method: http.MethodPut, Pattern: "/rbac/permission-groups/{name}", Bodies: map[string][]reflect.Type{"200": {group}}},
	})
	for _, c := range []struct {
		method, pattern, success, edition, name, refusal, says string
	}{
		{http.MethodPost, "/rbac/grants", "201", "engineer", "Olivares AI Engineer", "403", "edition_required"},
		{http.MethodPost, "/rbac/roles", "201", "business", "Olivares AI Business", "501", "requires Olivares AI Business"},
		{http.MethodPut, "/rbac/roles/{name}", "200", "business", "Olivares AI Business", "501", "requires Olivares AI Business"},
		{http.MethodPost, "/rbac/permission-groups", "201", "business", "Olivares AI Business", "501", "requires Olivares AI Business"},
		{http.MethodPut, "/rbac/permission-groups/{name}", "200", "business", "Olivares AI Business", "501", "requires Olivares AI Business"},
	} {
		doc, _ := (&Module{}).OperationDocumentation(c.method, c.pattern)
		if got := doc.Extensions["x-olivares-edition"]; got != c.edition {
			t.Errorf("%s %s x-olivares-edition = %v, want %s", c.method, c.pattern, got, c.edition)
		}
		success, _ := doc.Responses[c.success].(map[string]any)
		if description, _ := success["description"].(string); !strings.Contains(description, c.name) {
			t.Errorf("%s %s %s says %q, want it to name %s", c.method, c.pattern, c.success, description, c.name)
		}
		refusal, _ := doc.Responses[c.refusal].(map[string]any)
		description, _ := refusal["description"].(string)
		content, _ := refusal["content"].(map[string]any)
		media, _ := content["application/json"].(map[string]any)
		schema, _ := media["schema"].(map[string]any)
		if !strings.Contains(description, c.says) || schema["$ref"] != "#/components/schemas/Error" {
			t.Errorf("%s %s %s = %v, want it to say %q with the shared Error schema", c.method, c.pattern, c.refusal, refusal, c.says)
		}
	}
}
